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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestEnrollment(t *testing.T, path string, record providerProfile, full bool) {
	t.Helper()
	data, err := encodeEnrollment(record, full)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func testReturnedRecord(t *testing.T, owner providerProfile) providerProfile {
	t.Helper()
	pk, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	owner.agreement.ProviderKey = [32]byte(pk)
	rand.Read(owner.storeID[:])
	return owner
}

func TestConfirmOwnerRequiresTrustedFingerprintAndOriginalTerms(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	owner := testOwnerTerms(t)
	writeTestEnrollment(t, filepath.Join(dir, "enrollment.json"), owner, false)
	record := testReturnedRecord(t, owner)
	pin := sha256.Sum256(record.agreement.ProviderKey[:])
	changed := record
	changed.agreement.Expiry = changed.agreement.Expiry.Add(time.Nanosecond)
	other := testReturnedRecord(t, owner)
	zeroStore := record
	zeroStore.storeID = [32]byte{}
	badKey := record
	badKey.agreement.ProviderKey = owner.uploader
	path := filepath.Join(t.TempDir(), "returned.json")
	for _, tc := range []struct {
		name        string
		candidate   providerProfile
		fingerprint [32]byte
		want        error
	}{
		{"changed fingerprint", record, sha256.Sum256(pin[:]), errOwnerFingerprint},
		{"different key at same terms", other, pin, errOwnerFingerprint},
		{"changed term at same key", changed, pin, errReturnedTerms},
		{"missing store", zeroStore, pin, nil},
		{"uploader cannot stand for provider", badKey, sha256.Sum256(owner.uploader[:]), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeTestEnrollment(t, path, tc.candidate, true)
			err := confirmOwnerAgreement(t.Context(), dir, path, tc.fingerprint, func(context.Context, providerProfile) error {
				t.Fatal("rejected public data must not reach the owner's keys")
				return nil
			})
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("unexpected confirmation result: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(dir, confirmedRecord)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a failed confirmation published state")
			}
		})
	}
	writeTestEnrollment(t, path, record, true)
	err := confirmOwnerAgreement(t.Context(), dir, path, pin, func(_ context.Context, p providerProfile) error {
		if p != owner {
			t.Fatal("vault check did not receive the original owner enrollment")
		}
		return errors.New("synthetic locked owner")
	})
	if err == nil {
		t.Fatal("confirmed with a locked owner profile")
	}
	if _, err := os.Lstat(filepath.Join(dir, confirmedRecord)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a locked owner published state")
	}
}

func TestConfirmOwnerRetriesPreserveFirstProviderAndStore(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	owner := testOwnerTerms(t)
	writeTestEnrollment(t, filepath.Join(dir, "enrollment.json"), owner, false)
	provider := testReturnedRecord(t, owner)
	pin := sha256.Sum256(provider.agreement.ProviderKey[:])
	path := filepath.Join(t.TempDir(), "provider.json")
	writeTestEnrollment(t, path, provider, true)

	// Both callers have validated their inputs before either can publish.
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			results <- confirmOwnerAgreement(t.Context(), dir, path, pin, func(context.Context, providerProfile) error {
				ready <- struct{}{}
				<-release
				return nil
			})
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case err := <-results:
			close(release)
			t.Fatalf("a caller did not reach publication: %v", err)
		}
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatalf("identical confirmation was not idempotent: %v", err)
		}
	}

	confirmedPath := filepath.Join(dir, confirmedRecord)
	expected, err := encodeEnrollment(provider, true)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(confirmedPath)
	if err != nil || original.Mode().Perm() != 0600 {
		t.Fatal("missing or nonprivate confirmed record")
	}
	otherStore := provider
	otherStore.storeID[0] ^= 1
	for _, candidate := range []providerProfile{otherStore, testReturnedRecord(t, owner)} {
		writeTestEnrollment(t, path, candidate, true)
		newFingerprint := sha256.Sum256(candidate.agreement.ProviderKey[:])
		err := confirmOwnerAgreement(t.Context(), dir, path, newFingerprint, func(context.Context, providerProfile) error { return nil })
		if !errors.Is(err, errOwnerConfirmationConflict) {
			t.Fatalf("replace original confirmation: %v", err)
		}
	}
	current, err := os.Stat(confirmedPath)
	if err != nil || !os.SameFile(original, current) {
		t.Fatal("a conflicting confirmation replaced the file")
	}
	data, err := os.ReadFile(confirmedPath)
	if err != nil || !bytes.Equal(expected, data) {
		t.Fatal("the first verified provider binding was not preserved")
	}
}
