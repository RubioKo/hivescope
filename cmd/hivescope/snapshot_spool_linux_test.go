// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/RubioKo/hivescope/internal/storageformat"
)

func testSnapshotProfile(t *testing.T) (*os.File, providerProfile, *[64]byte) {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	var keys [64]byte
	rand.Read(keys[:])
	t.Cleanup(func() { clear(keys[:]) })
	return dir, testReturnedRecord(t, testOwnerTerms(t)), &keys
}

func TestFirstSnapshotPublishesOneImmutableVersion(t *testing.T) {
	for _, content := range []string{"", "Hive\n"} {
		name := "five bytes"
		if content == "" {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			owner, p, keys := testSnapshotProfile(t)
			source := filepath.Join(t.TempDir(), "notes.txt")
			if err := os.WriteFile(source, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := prepareSnapshot(t.Context(), owner, p, source, keys); err != nil {
				t.Fatal(err)
			}
			dir, err := openSpoolEntry(owner, firstSnapshot, true)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			before, err := readSavedSnapshot(dir, p, keys)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source, []byte("edited source"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := prepareSnapshot(t.Context(), owner, p, source, keys); err == nil {
				t.Fatal("a second source replaced the saved snapshot")
			}
			// Reopen by name so a detached original spool cannot mask replacement.
			published, err := openSpoolEntry(owner, firstSnapshot, true)
			if err != nil {
				t.Fatal(err)
			}
			defer published.Close()
			saved, err := readSavedSnapshot(published, p, keys)
			if err != nil || saved.manifest != before.manifest || !bytes.Equal(saved.catalog, before.catalog) {
				t.Fatal("reselecting the source changed the published manifest or catalog")
			}
			if saved.entry.Name() != "notes.txt" || saved.entry.Size() != uint64(len(content)) {
				t.Fatal("the catalog does not identify the original source")
			}
			object, err := openSnapshotObject(published, saved.entry)
			if err != nil {
				t.Fatal(err)
			}
			defer object.Close()
			cleartext, err := saved.entry.OpenObject(object, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer cleartext.Close()
			got, err := io.ReadAll(cleartext)
			if err != nil || string(got) != content {
				t.Fatal("reopening the saved snapshot did not return the exact original bytes")
			}
		})
	}
}

func TestFirstSnapshotRejectsDamagedOrForeignState(t *testing.T) {
	owner, p, keys := testSnapshotProfile(t)
	source := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(source, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareSnapshot(t.Context(), owner, p, source, keys); err != nil {
		t.Fatal(err)
	}
	dir, err := openSpoolEntry(owner, firstSnapshot, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	saved, err := readSavedSnapshot(dir, p, keys)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file   string
		offset int
	}{{"manifest", 100}, {"catalog", 40}, {"object", 0}} {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(owner.Name(), firstSnapshot, tc.file)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Alter the manifest's agreement ID, the catalog ciphertext or
			// the first object block without changing any lengths.
			data[tc.offset] ^= 1
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				data[tc.offset] ^= 1
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Error(err)
				}
			})
			if tc.file == "object" {
				f, err := openSnapshotObject(dir, saved.entry)
				if err == nil {
					f.Close()
					t.Fatal("accepted damaged object bytes for delivery")
				}
			} else if _, err := readSavedSnapshot(dir, p, keys); err == nil {
				t.Fatal("accepted foreign or unauthenticated snapshot metadata")
			}
		})
	}
}

func TestFirstSnapshotRejectsOversizeSourceBeforePublication(t *testing.T) {
	owner, p, keys := testSnapshotProfile(t)
	source := filepath.Join(t.TempDir(), "oversize")
	if err := os.WriteFile(source, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(source, storageformat.MaxSnapshotSize+1); err != nil {
		t.Fatal(err)
	}
	if err := prepareSnapshot(t.Context(), owner, p, source, keys); err == nil {
		t.Fatal("accepted a source above the first snapshot size limit")
	}
	files, err := os.ReadDir(owner.Name())
	if err != nil || len(files) != 0 {
		t.Fatal("rejecting the oversized source left snapshot state")
	}
}
