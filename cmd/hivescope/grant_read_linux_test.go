// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

type firstGrantTrial struct {
	t           *testing.T
	dir         *os.File
	confirmed   providerProfile
	authority   ed25519.PrivateKey
	reader      [32]byte
	unlocked    bool
	allowCreate []bool
	deliveries  int
}

func newFirstGrantTrial(t *testing.T) *firstGrantTrial {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	owner := testOwnerTerms(t)
	pub, authority, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	owner.agreement.AuthorityKey = [32]byte(pub)
	confirmed := testReturnedRecord(t, owner)
	writeTestEnrollment(t, filepath.Join(root, "owner.json"), owner, false)
	writeTestEnrollment(t, filepath.Join(root, confirmedRecord), confirmed, true)
	reader, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &firstGrantTrial{t: t, dir: dir, confirmed: confirmed, authority: authority, reader: [32]byte(reader)}
}

func (f *firstGrantTrial) grantPath() string {
	return filepath.Join(f.dir.Name(), "first-read.grant")
}

func (f *firstGrantTrial) unlock(_ context.Context, _ providerProfile, use func([]byte) error) error {
	f.unlocked = true
	defer func() { f.unlocked = false }()
	seed := f.authority.Seed()
	defer clear(seed)
	return use(seed)
}

func (f *firstGrantTrial) readerKey(_ context.Context, profile providerProfile, create bool) ([32]byte, error) {
	if profile != f.confirmed {
		f.t.Fatal("reader key was not scoped to the confirmed agreement")
	}
	f.allowCreate = append(f.allowCreate, create)
	return f.reader, nil
}

func (f *firstGrantTrial) send(_ context.Context, pin [32]byte, raw []byte) ([32]byte, error) {
	f.deliveries++
	if f.unlocked || pin != f.confirmed.agreement.ProviderKey {
		f.t.Fatal("sent a grant with an exposed authority or the wrong provider pin")
	}
	saved, err := os.ReadFile(f.grantPath())
	if err != nil || !bytes.Equal(saved, raw) || f.confirmed.agreement.VerifyFirstReadGrant(raw, f.reader) != nil {
		f.t.Fatal("sent a grant before saving the exact signed record")
	}
	return sha256.Sum256(raw), nil
}

func TestIssueFirstReadGrantRetriesAfterWrongAcknowledgment(t *testing.T) {
	f := newFirstGrantTrial(t)
	err := issueFirstReadGrant(t.Context(), f.dir, f.unlock, f.readerKey, func(ctx context.Context, pin [32]byte, raw []byte) ([32]byte, error) {
		digest, err := f.send(ctx, pin, raw)
		digest[0] ^= 1
		return digest, err
	})
	if err == nil || f.deliveries != 1 {
		t.Fatal("expected an unconfirmed delivery after the wrong acknowledgement")
	}
	original, err := os.Stat(f.grantPath())
	if err != nil || original.Mode().Perm() != 0600 {
		t.Fatal("missing private evidence for the retry")
	}
	first, err := os.ReadFile(f.grantPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := issueFirstReadGrant(t.Context(), f.dir, f.unlock, f.readerKey, f.send); err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(f.grantPath())
	if err != nil || !os.SameFile(original, current) {
		t.Fatal("replaced the signed evidence during retry")
	}
	again, err := os.ReadFile(f.grantPath())
	if err != nil || !bytes.Equal(first, again) || f.deliveries != 2 || len(f.allowCreate) != 2 ||
		!f.allowCreate[0] || f.allowCreate[1] {
		t.Fatal("retry did not reuse the original retained grant and reader identity")
	}
}

func TestIssueFirstReadGrantRejectsUnsafeOrConflictingEvidence(t *testing.T) {
	for _, tc := range []string{"pending enrollment", "uploader as reader", "corrupt", "different reader", "public permissions", "symlink"} {
		t.Run(tc, func(t *testing.T) {
			f := newFirstGrantTrial(t)
			path := f.grantPath()
			var original []byte
			switch tc {
			case "pending enrollment":
				if err := os.Remove(filepath.Join(f.dir.Name(), confirmedRecord)); err != nil {
					t.Fatal(err)
				}
			case "uploader as reader":
				f.reader = f.confirmed.uploader
			default:
				signed, err := f.confirmed.agreement.SignFirstReadGrant(f.reader, [32]byte(f.authority.Seed()))
				if err != nil {
					t.Fatal(err)
				}
				original = signed
				if tc == "corrupt" {
					original[len(original)-1] ^= 1
				}
				target := path
				if tc == "symlink" {
					target = filepath.Join(f.dir.Name(), "existing")
					if err := os.Symlink(target, path); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(target, original, 0600); err != nil {
					t.Fatal(err)
				}
				if tc == "public permissions" {
					if err := os.Chmod(target, 0644); err != nil {
						t.Fatal(err)
					}
				}
				if tc == "different reader" {
					pub, _, err := ed25519.GenerateKey(rand.Reader)
					if err != nil {
						t.Fatal(err)
					}
					f.reader = [32]byte(pub)
				}
			}
			if err := issueFirstReadGrant(t.Context(), f.dir, f.unlock, f.readerKey, f.send); err == nil || f.deliveries != 0 {
				t.Fatal("unexpected grant delivery")
			}
			if tc == "pending enrollment" && len(f.allowCreate) != 0 {
				t.Fatal("an unconfirmed owner reached the recovery keyring")
			}
			got, err := os.ReadFile(path)
			if original == nil {
				if !os.IsNotExist(err) {
					t.Fatal("created a grant without a valid enrollment and reader")
				}
			} else if err != nil || !bytes.Equal(got, original) {
				t.Fatal("changed the existing signed evidence")
			}
		})
	}
}

func TestIssueFirstReadGrantPreservesCompetingFile(t *testing.T) {
	f := newFirstGrantTrial(t)
	foreign := []byte("existing file")
	unlock := func(ctx context.Context, p providerProfile, use func([]byte) error) error {
		// Another writer takes the final name after the first local lookup.
		if err := os.WriteFile(f.grantPath(), foreign, 0600); err != nil {
			t.Fatal(err)
		}
		return f.unlock(ctx, p, use)
	}
	if err := issueFirstReadGrant(t.Context(), f.dir, unlock, f.readerKey, f.send); err == nil || f.deliveries != 0 {
		t.Fatal("reported delivery despite a competing file")
	}
	saved, err := os.ReadFile(f.grantPath())
	if err != nil || !bytes.Equal(saved, foreign) {
		t.Fatal("overwrote the competing file")
	}
}
