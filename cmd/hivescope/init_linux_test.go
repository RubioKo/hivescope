// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testOwnerTerms(t *testing.T) providerProfile {
	t.Helper()
	var p providerProfile
	for _, key := range []*[32]byte{&p.agreement.AuthorityKey, &p.uploader} {
		public, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		*key = [32]byte(public)
	}
	rand.Read(p.agreement.AgreementID[:])
	rand.Read(p.agreement.FolderID[:])
	p.agreement.Start = time.Now().UTC().Truncate(time.Second)
	p.agreement.Expiry = p.agreement.Start.Add(time.Hour)
	return p
}

func TestInitRetriesOnlyTheOriginalStoreAndKey(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "provider")
	owner := testOwnerTerms(t)
	var storedPin [32]byte
	writes := 0
	save := func(_ context.Context, pin [32]byte, seed []byte) error {
		writes++
		key := ed25519.NewKeyFromSeed(seed)
		defer clear(key)
		if pin != [32]byte(key[ed25519.SeedSize:]) {
			t.Fatal("the staged provider pin does not match the seed")
		}
		storedPin = pin
		return errProviderIdentityWriteUncertain // item committed, acknowledgement lost
	}
	available := false
	verify := func(_ context.Context, pin [32]byte) error {
		if pin != storedPin || !available {
			return errProviderIdentity
		}
		return nil
	}
	if _, err := initializeProfile(t.Context(), dest, owner, save, verify); !errors.Is(err, errInitPending) {
		t.Fatalf("uncertain keyring write: %v", err)
	}
	stages, err := filepath.Glob(filepath.Join(parent, pendingPrefix+"*"))
	if err != nil || len(stages) != 1 {
		t.Fatal("the pending profile must identify the original store")
	}
	index := filepath.Join("store", "grants.sqlite")
	original, err := os.Stat(filepath.Join(stages[0], index))
	if err != nil {
		t.Fatal(err)
	}
	different := owner
	different.agreement.Expiry = different.agreement.Expiry.Add(time.Hour)
	available = true
	if _, err := initializeProfile(t.Context(), dest, different, save, verify); err == nil {
		t.Fatal("a different enrollment completed the pending provider")
	}
	available = false
	if _, err := initializeProfile(t.Context(), dest, owner, save, verify); !errors.Is(err, errInitPending) {
		t.Fatalf("missing original key: %v", err)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published a profile without verifying its key")
	}
	available = true
	got, err := initializeProfile(t.Context(), dest, owner, save, verify)
	if err != nil || got != storedPin || writes != 1 {
		t.Fatalf("retry failed to recover the original identity after %d writes: %v", writes, err)
	}
	restored, err := os.Stat(filepath.Join(dest, index))
	if err != nil || !os.SameFile(original, restored) {
		t.Fatal("retry replaced the original SQLite index")
	}
}

func TestInitNeverReplacesConcurrentDestination(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "provider")
	other := filepath.Join(parent, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	owner := testOwnerTerms(t)
	writes := 0
	save := func(context.Context, [32]byte, []byte) error {
		writes++
		// The destination was absent during staging and appears just before publication.
		return os.Symlink(other, dest)
	}
	verify := func(context.Context, [32]byte) error { return nil }
	if _, err := initializeProfile(t.Context(), dest, owner, save, verify); !errors.Is(err, errInitPending) {
		t.Fatalf("publication raced an occupied name: %v", err)
	}
	if _, err := initializeProfile(t.Context(), dest, owner, save, verify); !errors.Is(err, errInitExists) {
		t.Fatalf("initialization on an existing symlink: %v", err)
	}
	link, err := os.Readlink(dest)
	if err != nil || link != other || writes != 1 {
		t.Fatal("initialization replaced the symlink or created another vault item")
	}
	files, err := os.ReadDir(other)
	if err != nil || len(files) != 0 {
		t.Fatal("initialization modified the symlink target")
	}
}
