// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
)

const lastSpaceObjectBytes = 32 << 20

func runLastSpaceProvider(t *testing.T, role string) {
	t.Helper()
	var enrollment providerEnrollment
	readIsolatedEnrollment(t, &enrollment)
	// Even without allocation overhead, two objects exceed the host's disk
	// offer. The other quotas and the request-count limit admit both.
	limits := grantstore.UploadLimits{
		HostBytes: 60 << 20, AgreementBytes: 128 << 20, RequesterBytes: 128 << 20,
		MaxRequests: 2,
	}
	reopened := role == "last-space-reopened-provider"
	open := lan.CreateUploadProvider
	if reopened {
		open = lan.OpenUploadProvider
	}
	provider, err := open("store", enrollment.StoreID, enrollment.Agreement, enrollment.UploaderKey, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := provider.Close(); err != nil {
			t.Error(err)
		}
	})
	checkLedger := func(wantRows int) uint64 {
		t.Helper()
		rows, charge, err := provider.UploadUsage()
		if err != nil {
			t.Fatal(err)
		}
		reserved, stored, err := provider.UploadAccounting()
		if err != nil || rows != wantRows || reserved != charge || stored != 0 ||
			(wantRows == 0 && charge != 0) || (wantRows == 1 && (charge < lastSpaceObjectBytes || charge > limits.HostBytes)) {
			t.Fatalf("reservation ledger: rows=%d charge=%d reserved=%d stored=%d err=%v", rows, charge, reserved, stored, err)
		}
		return reserved
	}
	var before uint64
	if reopened {
		before = checkLedger(1)
	} else {
		checkLedger(0)
	}

	host := testPeerIdentity(t, enrollment.ProviderSeed)
	listener, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.MustParseAddrPort(isolatedRecoveryAddress)))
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
	// Hold both independent TCP sockets before starting either protocol
	// handler. Neither client can finish a request before its peer connects.
	var sockets [2]net.Conn
	for i := range sockets {
		socket, err := listener.Accept()
		if err != nil {
			t.Fatalf("accept connection %d: %v", i+1, err)
		}
		defer socket.Close()
		sockets[i] = socket
	}
	first := make(chan error, 1)
	go func() { first <- provider.ServeRead(ctx, sockets[0], host) }()
	second := provider.ServeRead(ctx, sockets[1], host)
	if err := errors.Join(<-first, second); err != nil {
		t.Fatal(err)
	}
	after := checkLedger(1)
	if reopened && after != before {
		t.Fatalf("STATUS changed the single reserved charge from %d to %d bytes", before, after)
	}
	fmt.Printf("Last-space reserved charge: %d bytes\n", after)
}
