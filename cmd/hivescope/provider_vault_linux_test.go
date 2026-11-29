// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"testing"
)

func TestCancelledProviderVaultLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if key, err := loadProviderIdentity(ctx, [32]byte{}); key != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled identity lookup did not stop")
	}
	if err := checkProviderVault(ctx, [32]byte{}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled vault check did not stop")
	}
}

func TestProviderVaultRefusesCreationBeforeWriting(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "no-session-bus"))
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	seed := private.Seed()
	defer clear(seed)
	pin := [32]byte(public)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := storeNewProviderIdentity(ctx, pin, seed); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled enrollment attempted to create a keyring item")
	}
	if err := storeNewProviderIdentity(t.Context(), pin, seed[:len(seed)-1]); err != errProviderIdentity {
		t.Fatal("accepted a truncated seed")
	}
	pin[0] ^= 1
	if err := storeNewProviderIdentity(t.Context(), pin, seed); err != errProviderIdentity {
		t.Fatal("accepted a secret for a different enrollment")
	}
}
