// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"errors"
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
