// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package lan

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/libp2p/go-libp2p/core/crypto"
)

// The isolated trial launches this test binary as the provider. The same
// confirmed agreement, durable store and grant serve the boundaries and restart.
func TestIsolatedExpiryProvider(t *testing.T) {
	mode := os.Getenv("HIVESCOPE_EXPIRY_PROVIDER")
	if mode == "" {
		t.Skip("run bash scripts/test-recovery-processes.sh")
	}
	if mode != "1" && mode != "restart-grace" {
		t.Fatal("unknown expiry provider role")
	}
	if os.Geteuid() == 0 {
		t.Fatal("expiry provider must run unprivileged")
	}
	var enrollment struct {
		Agreement                          CatalogAgreement
		ProviderSeed, UploaderKey, StoreID [32]byte
	}
	data, err := os.ReadFile("enrollment.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &enrollment); err != nil {
		t.Fatal(err)
	}
	host, err := crypto.UnmarshalEd25519PrivateKey(ed25519.NewKeyFromSeed(enrollment.ProviderSeed[:]))
	if err != nil {
		t.Fatal(err)
	}
	limits := grantstore.UploadLimits{
		HostBytes: 64 << 20, AgreementBytes: 64 << 20, RequesterBytes: 64 << 20,
		FreeMargin: 1 << 20, MaxRequests: 2,
	}
	expiry := enrollment.Agreement.Expiry
	closure := expiry.Add(7 * 24 * time.Hour)
	lastGrace := closure.Add(-time.Second)
	instants := []time.Time{expiry, lastGrace, closure}
	exchanges := 3
	var clock func() time.Time
	if mode == "restart-grace" {
		// Reopen at the exact instant at which the previous reader succeeded.
		// Supply the clock before opening SQLite and restoring the signed grant.
		clock = func() time.Time { return lastGrace }
		instants = []time.Time{lastGrace}
		exchanges = 2 // independent catalog and object proofs
	}
	p, err := openUploadProvider("store", enrollment.StoreID, enrollment.Agreement, enrollment.UploaderKey, limits, false, clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	measure := func() uint64 {
		t.Helper()
		rows, charged, err := p.UploadUsage()
		if err != nil {
			t.Fatal(err)
		}
		reserved, stored, err := p.UploadAccounting()
		if err != nil || rows != 1 || reserved != 0 || charged != stored || stored == 0 || stored >= limits.HostBytes {
			t.Fatalf("published copy: rows=%d charged=%d reserved=%d stored=%d err=%v", rows, charged, reserved, stored, err)
		}
		return stored
	}
	initial := measure()
	fmt.Printf("Published storage charge: %d bytes\n", initial)
	if mode == "restart-grace" {
		closed, err := p.store.AgreementClosed()
		if err != nil || !closed || !enrollment.Agreement.readable(p.policyTime()) {
			t.Fatalf("expected persisted closure with clock inside grace: closed=%v err=%v", closed, err)
		}
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 4001})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	fmt.Println("HiveScope recovery provider ready")
	for _, instant := range instants {
		// Advance wall and monotonic time together from the actual store open.
		// Socket, TLS and proof deadlines continue to use real elapsed time.
		sample := p.opened.Add(instant.Sub(p.opened))
		p.policyClock = func() time.Time { return sample }
		for range exchanges {
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			if err := p.ServeRead(ctx, conn, host); err != nil {
				t.Fatalf("serving at %s: %v", instant, err)
			}
		}
		if stored := measure(); stored != initial {
			t.Fatalf("stored charge changed at %s: got %d, want %d", instant, stored, initial)
		}
	}
}
