// SPDX-License-Identifier: AGPL-3.0-only

package storageformat

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

func TestSealSnapshotProducesRecoverableVersion(t *testing.T) {
	var folder, agreement [16]byte
	var readKey, catalogSeed [32]byte
	rand.Read(folder[:])
	rand.Read(agreement[:])
	rand.Read(readKey[:])
	rand.Read(catalogSeed[:])
	for _, size := range []int{0, 5, blockSize, blockSize + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			want := bytes.Repeat([]byte("Hive\n"), size/5+1)[:size]
			var object bytes.Buffer
			const name = "grabación 🎙.bin"
			sealed, err := SealSnapshot(bytes.NewReader(want), uint64(size), name, &object, folder, agreement, readKey, catalogSeed)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := OpenCatalog(bytes.NewReader(sealed.Catalog), sealed.CatalogContext)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Name() != name || snapshot.Size() != uint64(size) || snapshot.ObjectLocator() != sealed.ObjectLocator ||
				snapshot.ObjectDigest() != sha256.Sum256(object.Bytes()) || snapshot.ObjectDigest() != sealed.ObjectDigest ||
				uint64(object.Len()) != sealed.ObjectSize || snapshot.SealedObjectSize() != sealed.ObjectSize {
				t.Fatal("signed catalog differs from the source or the sealed object")
			}
			if bytes.Contains(sealed.Catalog, []byte(name)) || bytes.Contains(sealed.Catalog, snapshot.versionKey[:]) {
				t.Fatal("catalog disclosed private entry fields")
			}
			r, err := snapshot.OpenObject(iotest.HalfReader(bytes.NewReader(object.Bytes())), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			if closeErr := r.Close(); err != nil || closeErr != nil || !bytes.Equal(want, got) {
				t.Fatal("recovery did not reproduce the source file")
			}
		})
	}
}

func TestSeparateSealsUseFreshVersionMaterial(t *testing.T) {
	var seeds [2][32]byte
	for i := range seeds {
		rand.Read(seeds[i][:])
	}
	makeVersion := func() (*SealedSnapshot, *Snapshot) {
		t.Helper()
		s, err := SealSnapshot(strings.NewReader("Hive\n"), 5, "same.txt", io.Discard, [16]byte{1}, [16]byte{2}, seeds[0], seeds[1])
		if err != nil {
			t.Fatal(err)
		}
		entry, err := OpenCatalog(bytes.NewReader(s.Catalog), s.CatalogContext)
		if err != nil {
			t.Fatal(err)
		}
		return s, entry
	}
	first, a := makeVersion()
	second, b := makeVersion()
	if a.versionKey == b.versionKey || a.versionID == b.versionID || first.ObjectDigest == second.ObjectDigest ||
		first.ObjectLocator == second.ObjectLocator || first.CatalogContext.CatalogLocator == second.CatalogContext.CatalogLocator ||
		bytes.Equal(first.Catalog[4:36], second.Catalog[4:36]) {
		t.Fatal("sealing again reused an immutable identifier, key, salt or encrypted object")
	}
}

func TestSealObjectMatchesPublishedFiveByteCiphertext(t *testing.T) {
	// The independent reference in docs/en/file-catalog.md fixes these
	// synthetic inputs. Production callers generate a new key and version.
	folder := [16]byte(bytes.Repeat([]byte{0xa1}, 16))
	version := [16]byte(bytes.Repeat([]byte{0x71}, 16))
	key := [32]byte(bytes.Repeat([]byte{0x81}, 32))
	var sealed bytes.Buffer
	if err := sealObject(strings.NewReader("Hive\n"), &sealed, folder, version, key, 5); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(sealed.Bytes()) != "bac6d517956355ed4498a00c916ef93307ce8c69f8" {
		t.Fatal("block encryption differs from the published v1 reference")
	}
}

type shortSnapshotWriter struct{}

func (shortSnapshotWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestSealSnapshotFailuresReturnNoCatalog(t *testing.T) {
	for _, tc := range []struct {
		label  string
		src    io.Reader
		size   uint64
		name   string
		output io.Writer
	}{
		{"too large", strings.NewReader(""), MaxSnapshotSize + 1, "f", io.Discard},
		{"empty name", strings.NewReader(""), 0, "", io.Discard},
		{"name too long", strings.NewReader(""), 0, strings.Repeat("á", 128), io.Discard},
		{"invalid UTF-8", strings.NewReader(""), 0, string([]byte{0xff}), io.Discard},
		{"source shrank", strings.NewReader("a"), 2, "f", io.Discard},
		{"source grew", strings.NewReader("ab"), 1, "f", io.Discard},
		{"read failure", iotest.ErrReader(errors.New("source unavailable")), 1, "f", io.Discard},
		{"end check failed", iotest.ErrReader(errors.New("source unavailable")), 0, "f", io.Discard},
		{"incomplete staging write", strings.NewReader("x"), 1, "f", shortSnapshotWriter{}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s, err := SealSnapshot(tc.src, tc.size, tc.name, tc.output, [16]byte{1}, [16]byte{2}, [32]byte{3}, [32]byte{4})
			if err == nil || s != nil {
				t.Fatal("returned a snapshot for an invalid or incomplete seal")
			}
		})
	}
}

func TestSealRecoveryPackageOpensWithTheExistingReader(t *testing.T) {
	pkg := RecoveryPackage{Endpoint: netip.MustParseAddrPort("192.0.2.2:4001"), Generation: 1}
	rand.Read(pkg.Catalog.FolderID[:])
	rand.Read(pkg.Catalog.AgreementID[:])
	rand.Read(pkg.Catalog.CatalogLocator[:])
	rand.Read(pkg.Catalog.FolderReadKey[:])
	rand.Read(pkg.RecoverySeed[:])
	for _, pin := range []*[32]byte{&pkg.ProviderKey, &pkg.Catalog.CatalogVerifyKey} {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		*pin = [32]byte(pub)
	}
	phrase := []byte("  contraseña de prueba  ")
	encoded, err := SealRecoveryPackage(&pkg, phrase)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) != 255 || string(encoded[:5]) != "HSRP\x01" {
		t.Fatal("expected a single v1 recovery export")
	}
	if err := WithRecoveryPackage(bytes.NewReader(encoded), phrase, func(opened *RecoveryPackage) error {
		if *opened != pkg {
			t.Fatal("opening the export changed its locator, trusted keys or enrollment")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	again, err := SealRecoveryPackage(&pkg, phrase)
	if err != nil || bytes.Equal(again[5:21], encoded[5:21]) || bytes.Equal(again[21:33], encoded[21:33]) {
		t.Fatal("each recovery export needs a fresh salt and nonce")
	}
	if _, err := SealRecoveryPackage(&pkg, nil); err == nil {
		t.Fatal("export accepted an empty passphrase")
	}
	reader := ed25519.NewKeyFromSeed(pkg.RecoverySeed[:])
	readerKey := [32]byte(reader[ed25519.SeedSize:])
	clear(reader)
	for _, pin := range []*[32]byte{&pkg.ProviderKey, &pkg.Catalog.CatalogVerifyKey} {
		original := *pin
		*pin = readerKey
		if _, err := SealRecoveryPackage(&pkg, phrase); err == nil {
			t.Fatal("export would disclose a provider or catalog signing seed as a reader credential")
		}
		*pin = original
	}
	pkg.Endpoint = netip.MustParseAddrPort("[::1]:4001")
	if _, err := SealRecoveryPackage(&pkg, phrase); err == nil {
		t.Fatal("export accepted an endpoint outside the v1 wire format")
	}
}
