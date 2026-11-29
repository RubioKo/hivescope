// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"
)

// SealedSnapshot identifies the exact object and signed catalog to upload.
// CatalogContext includes the secret folder read key and stays with the owner.
type SealedSnapshot struct {
	CatalogContext CatalogContext
	Catalog        []byte
	ObjectLocator  [32]byte
	ObjectDigest   [sha256.Size]byte
	ObjectSize     uint64
}

// SealSnapshot reads one stable, size-bounded input. object must be private,
// unpublished staging: on failure it may contain partial ciphertext. Retry
// delivery using the completed pair, or start a new seal with fresh material.
func SealSnapshot(src io.Reader, size uint64, name string, object io.Writer, folderID, agreementID [16]byte,
	folderReadKey, catalogSeed [32]byte) (*SealedSnapshot, error) {
	defer clear(catalogSeed[:])
	defer clear(folderReadKey[:])
	if src == nil || object == nil || size > MaxSnapshotSize {
		return nil, errors.New("snapshot requires a source and staging writer for a file of at most 64 MiB")
	}
	if len(name) == 0 || len(name) > 255 || !utf8.ValidString(name) {
		return nil, errors.New("display name must contain 1 to 255 valid UTF-8 bytes")
	}
	signer := ed25519.NewKeyFromSeed(catalogSeed[:])
	defer clear(signer)
	ctx := CatalogContext{
		FolderID: folderID, AgreementID: agreementID,
		FolderReadKey: folderReadKey, CatalogVerifyKey: [32]byte(signer[ed25519.SeedSize:]),
	}
	defer clear(ctx.FolderReadKey[:])
	rand.Read(ctx.CatalogLocator[:])
	var versionID [16]byte
	var versionKey, locator [32]byte
	defer clear(versionKey[:])
	rand.Read(versionID[:])
	rand.Read(versionKey[:])
	rand.Read(locator[:])
	for locator == ctx.CatalogLocator {
		rand.Read(locator[:])
	}

	hash := sha256.New()
	if err := sealObject(src, io.MultiWriter(object, hash), folderID, versionID, versionKey, size); err != nil {
		return nil, err
	}
	digest := [sha256.Size]byte(hash.Sum(nil))
	// Fixed offsets from the v1 single-file catalog entry. The name and
	// version key appear only inside authenticated ciphertext.
	entry := make([]byte, 122+len(name))
	defer clear(entry)
	copy(entry[:16], versionID[:])
	copy(entry[16:48], locator[:])
	copy(entry[48:80], versionKey[:])
	binary.BigEndian.PutUint64(entry[80:88], size)
	binary.BigEndian.PutUint16(entry[88:90], uint16(len(name)))
	copy(entry[90:], name)
	copy(entry[90+len(name):], digest[:])
	catalog, err := sealCatalog(&ctx, entry, signer)
	if err != nil {
		return nil, err
	}
	return &SealedSnapshot{CatalogContext: ctx, Catalog: catalog, ObjectLocator: locator,
		ObjectDigest: digest, ObjectSize: sealedObjectSize(size)}, nil
}

func sealObject(src io.Reader, dst io.Writer, folder, version [16]byte, key [32]byte, size uint64) error {
	defer clear(key[:])
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	buffer := make([]byte, int(min(size, blockSize))+gcm.Overhead())
	defer clear(buffer)
	remaining := size
	for index := uint32(0); ; index++ {
		count := min(remaining, blockSize)
		plain := buffer[:int(count)]
		if _, err := io.ReadFull(src, plain); err != nil {
			return fmt.Errorf("read source block %d: %w", index, err)
		}
		nonce, aad := blockParameters(folder, version, size, index, uint32(count))
		sealed := gcm.Seal(buffer[:0], nonce[:], plain, aad)
		if _, err := dst.Write(sealed); err != nil {
			return fmt.Errorf("stage encrypted block %d: %w", index, err)
		}
		remaining -= count
		if remaining == 0 {
			break
		}
	}
	var extra [1]byte
	if _, err := io.ReadFull(src, extra[:]); err != io.EOF {
		if err == nil {
			return errors.New("source exceeds its declared size")
		}
		return fmt.Errorf("read end of source: %w", err)
	}
	return nil
}

func sealCatalog(ctx *CatalogContext, entry []byte, signer ed25519.PrivateKey) ([]byte, error) {
	var header [40]byte
	copy(header[:4], "HSC1")
	rand.Read(header[4:36])
	binary.BigEndian.PutUint32(header[36:], uint32(len(entry)))
	gcm, err := ctx.catalogCipher(header[4:36])
	if err != nil {
		return nil, err
	}
	ids := ctx.boundIdentifiers()
	aad := slices.Concat([]byte("HiveScope/catalog/v1\x00"), ids, header[:])
	// One catalog per derived key, obtained using the new random header salt.
	sealed := gcm.Seal(nil, make([]byte, gcm.NonceSize()), entry, aad)
	signed := slices.Concat([]byte("HiveScope/catalog-sign/v1\x00"), ids, header[:], sealed)
	return slices.Concat(header[:], sealed, ed25519.Sign(signer, signed)), nil
}
