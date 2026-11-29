// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"golang.org/x/sys/unix"
)

const firstSnapshot = "first-snapshot"

func openSpoolEntry(parent *os.File, name string, directory bool) (*os.File, error) {
	flags := packageReadFlags | unix.O_NOFOLLOW
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(parent.Fd()), name, flags, 0)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 ||
		(!directory && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1)) {
		unix.Close(fd)
		return nil, errors.New("snapshot state must be privately owned and stored in regular files")
	}
	return os.NewFile(uintptr(fd), name), nil
}

func readSpoolBytes(dir *os.File, name string, limit int64) ([]byte, error) {
	f, err := openSpoolEntry(dir, name, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("invalid snapshot state file")
	}
	return data, nil
}

// No network operation can see a partial pair. A completed staging directory
// is renamed exactly once; an interrupted delivery can only use that directory.
func prepareSnapshot(ctx context.Context, owner *os.File, p providerProfile, source string, keys *[64]byte) error {
	input, err := openPackage(source)
	if err != nil {
		return errors.New("choose a readable regular source file")
	}
	defer input.Close()
	var before unix.Stat_t
	if unix.Fstat(int(input.Fd()), &before) != nil || before.Size < 0 || before.Size > storageformat.MaxSnapshotSize {
		return errors.New("the first snapshot supports regular files up to 64 MiB")
	}
	name := ".snapshot-build-" + rand.Text()
	ownerFD := int(owner.Fd())
	if err := unix.Mkdirat(ownerFD, name, 0700); err != nil {
		return errors.New("cannot prepare a private snapshot staging directory")
	}
	dir, err := openSpoolEntry(owner, name, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	published := false
	defer func() {
		if !published {
			for _, file := range []string{"object", "catalog", "manifest", "manifest.sha256"} {
				unix.Unlinkat(int(dir.Fd()), file, 0)
			}
			unix.Unlinkat(ownerFD, name, unix.AT_REMOVEDIR)
		}
	}()
	fd, err := unix.Openat(int(dir.Fd()), "object", unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	object := os.NewFile(uintptr(fd), "object")
	a := p.agreement
	sealed, sealErr := storageformat.SealSnapshot(input, uint64(before.Size), filepath.Base(source), object,
		a.FolderID, a.AgreementID, [32]byte(keys[:32]), [32]byte(keys[32:]))
	if err := errors.Join(sealErr, object.Sync(), object.Close()); err != nil {
		return err
	}
	defer clear(sealed.CatalogContext.FolderReadKey[:])
	var after unix.Stat_t
	if unix.Stat(source, &after) != nil || before.Dev != after.Dev || before.Ino != after.Ino ||
		before.Size != after.Size || before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		return errors.New("source changed while preparing the snapshot; retry with a stable file")
	}
	var request [16]byte
	rand.Read(request[:])
	manifest, err := lan.NewUploadManifest(a.ProviderKey, p.uploader, a.FolderID, a.AgreementID, request,
		lan.UploadItem{Locator: sealed.ObjectLocator, Digest: sealed.ObjectDigest, Size: sealed.ObjectSize},
		lan.UploadItem{Locator: sealed.CatalogContext.CatalogLocator, Digest: sha256.Sum256(sealed.Catalog), Size: uint64(len(sealed.Catalog))})
	if err != nil {
		return err
	}
	if err := writeNewPrivateFile(dir, "catalog", sealed.Catalog); err != nil {
		return err
	}
	if err := writeNewPrivateFile(dir, "manifest", manifest[:]); err != nil {
		return err
	}
	checksum := sha256.Sum256(manifest[:])
	if err := writeNewPrivateFile(dir, "manifest.sha256", checksum[:]); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.Renameat2(ownerFD, name, ownerFD, firstSnapshot, unix.RENAME_NOREPLACE); err != nil {
		return errors.New("could not publish the new local snapshot; keep any existing copy")
	}
	published = true
	return owner.Sync()
}

type savedSnapshot struct {
	manifest [276]byte
	catalog  []byte
	scope    storageformat.CatalogContext
	entry    *storageformat.Snapshot
}

// Reconstruct the entire manifest from the confirmed enrollment and the
// authenticated catalog before trusting any locator, size or digest on disk.
func readSavedSnapshot(dir *os.File, p providerProfile, keys *[64]byte) (*savedSnapshot, error) {
	raw, err := readSpoolBytes(dir, "manifest", 276)
	if err != nil || len(raw) != 276 {
		return nil, errors.New("cannot read the complete saved snapshot manifest")
	}
	digest := sha256.Sum256(raw)
	checksum, err := readSpoolBytes(dir, "manifest.sha256", sha256.Size)
	if err != nil || !bytes.Equal(checksum, digest[:]) {
		return nil, errors.New("saved manifest checksum mismatch; keep the original snapshot")
	}
	catalog, err := readSpoolBytes(dir, "catalog", 497)
	if err != nil {
		return nil, errors.New("cannot read the saved encrypted catalog")
	}
	signer := ed25519.NewKeyFromSeed(keys[32:])
	a := p.agreement
	scope := storageformat.CatalogContext{FolderID: a.FolderID, AgreementID: a.AgreementID,
		CatalogLocator: [32]byte(raw[204:236]), FolderReadKey: [32]byte(keys[:32]), CatalogVerifyKey: [32]byte(signer[32:])}
	clear(signer)
	defer clear(scope.FolderReadKey[:])
	entry, err := storageformat.OpenCatalog(bytes.NewReader(catalog), scope)
	if err != nil {
		return nil, errors.New("could not authenticate the saved catalog for this agreement")
	}
	m, err := lan.NewUploadManifest(a.ProviderKey, p.uploader, a.FolderID, a.AgreementID, [16]byte(raw[116:132]),
		lan.UploadItem{Locator: entry.ObjectLocator(), Digest: entry.ObjectDigest(), Size: entry.SealedObjectSize()},
		lan.UploadItem{Locator: scope.CatalogLocator, Digest: sha256.Sum256(catalog), Size: uint64(len(catalog))})
	if err != nil || m != [276]byte(raw) {
		return nil, errors.New("saved manifest does not match the authenticated catalog and confirmed agreement")
	}
	return &savedSnapshot{m, catalog, scope, entry}, nil
}

func openSnapshotObject(dir *os.File, entry *storageformat.Snapshot) (*os.File, error) {
	f, err := openSpoolEntry(dir, "object", false)
	if err != nil {
		return nil, err
	}
	digest := sha256.New()
	size := int64(entry.SealedObjectSize())
	n, err := io.Copy(digest, io.LimitReader(f, size+1))
	if err != nil || n != size || [32]byte(digest.Sum(nil)) != entry.ObjectDigest() {
		f.Close()
		return nil, errors.New("the saved encrypted object differs from its signed catalog")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
