// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUncertainOwnerKeyringWriteKeepsOriginalEnrollment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner")
	start := time.Now().UTC()
	expiry := start.Add(time.Hour)
	var original providerProfile
	writes := 0
	save := func(_ context.Context, p providerProfile, seeds []byte) error {
		writes++
		if !ownerSeedsMatch(p, seeds) {
			t.Fatal("owner keys are not independent and correctly bound")
		}
		original = p
		return errVaultWriteUncertain
	}
	verify := func(_ context.Context, p providerProfile) error {
		if p != original {
			t.Fatal("retry did not use the original enrollment")
		}
		return nil
	}
	if _, err := initializeOwner(t.Context(), path, start, expiry, save, verify); !errors.Is(err, errInitPending) {
		t.Fatalf("lost keyring acknowledgement: %v", err)
	}
	if _, err := initializeOwner(t.Context(), path, start, expiry.Add(time.Hour), save, verify); err == nil {
		t.Fatal("different dates completed a pending enrollment")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("uncertain or mismatched initialization published an owner profile")
	}
	p, err := initializeOwner(t.Context(), path, start, expiry, save, verify)
	if err != nil || p != original || writes != 1 {
		t.Fatalf("retry failed to reuse the single owner keyring entry: %v", err)
	}
	enrollment, err := readOwnerEnrollment(filepath.Join(path, "enrollment.json"))
	if err != nil || enrollment != original {
		t.Fatalf("the provider cannot import the published owner enrollment: %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "confirmed.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("owner initialization alone must not confirm a provider")
	}
}
