// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
)

func TestExportGrantPublishesOutsideStoreWithoutReplacement(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "provider")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	owner := newFirstGrantTrial(t)
	p := owner.confirmed
	writeTestEnrollment(t, filepath.Join(profile, "provider.json"), p, true)
	store := filepath.Join(profile, "store")
	provider, err := lan.CreateUploadProvider(store, p.storeID, p.agreement, p.uploader, grantstore.UploadLimits{})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	record, err := p.agreement.SignFirstReadGrant(owner.reader, [ed25519.SeedSize]byte(owner.authority.Seed()))
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.LoadGrant(record); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(profile, "provider.grant")
	if _, err := exportGrant(profile, output); err == nil {
		t.Fatal("exported while the running provider owned the store")
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed export left a destination: %v", err)
	}
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(profile, alias); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{store, filepath.Join(alias, "store")} {
		reserved := filepath.Join(dir, "grant.pending")
		if _, err := exportGrant(profile, reserved); err == nil {
			t.Fatal("allowed the export to create a store control file")
		}
		if _, err := os.Lstat(reserved); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("changed a store control file: %v", err)
		}
	}
	var stdout, stderr bytes.Buffer
	args := []string{"export-grant", "--profile", profile, "--output", output}
	if code := run(args, &stdout, &stderr); code != 0 || stdout.String() != "Provider grant exported.\n" || stderr.Len() != 0 {
		t.Fatalf("settled export: exit %d, stdout %q, stderr %q", code, &stdout, &stderr)
	}
	info, err := os.Stat(output)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected a private exported file: %v", err)
	}
	data, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(data, record) {
		t.Fatalf("export differs from the signed grant: %v", err)
	}
	if err := os.WriteFile(output, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := run(args, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
		t.Fatal("repeat export reported success for an occupied destination")
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "keep" {
		t.Fatalf("overwrote an existing file: %v", err)
	}
}
