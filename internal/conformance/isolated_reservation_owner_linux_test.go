// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
)

func runIsolatedReservationOwner(t *testing.T) {
	t.Helper()
	var owner ownerEnrollment
	readIsolatedEnrollment(t, &owner)
	a := owner.Agreement
	uploader := testPeerIdentity(t, owner.UploaderSeed)
	endpoint := netip.MustParseAddrPort(isolatedRecoveryAddress)
	var manifests [2][276]byte
	for i := range manifests {
		// RESERVE sends only the manifest. Each request names its own pair of
		// synthetic sealed items of the same size, under the same agreement.
		m, err := lan.NewUploadManifest(a.ProviderKey, testPublicKey(owner.UploaderSeed),
			a.FolderID, a.AgreementID, randomTestID(),
			lan.UploadItem{Locator: randomTestKey(), Digest: randomTestKey(), Size: lastSpaceObjectBytes},
			lan.UploadItem{Locator: randomTestKey(), Digest: randomTestKey(), Size: 250})
		if err != nil {
			t.Fatal(err)
		}
		manifests[i] = m
	}
	type reply struct {
		state grantstore.UploadState
		err   error
	}
	exchange := func(call reservationCall) [2]reply {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var replies [2]reply
		var ready, done sync.WaitGroup
		ready.Add(len(manifests))
		start := make(chan struct{})
		for i := range manifests {
			done.Go(func() {
				ready.Done()
				<-start
				replies[i].state, replies[i].err = call(ctx, endpoint, a.ProviderKey, uploader, manifests[i])
			})
		}
		ready.Wait()
		close(start)
		done.Wait()
		return replies
	}

	accepted := 0
	var want [2]grantstore.UploadState
	for i, got := range exchange(lan.SubmitReservation) {
		if errors.Is(got.err, grantstore.ErrUploadCapacity) && got.state == (grantstore.UploadState{}) {
			continue
		}
		if got.err != nil || got.state.Deadline <= 0 || got.state != (grantstore.UploadState{Code: 1, Deadline: got.state.Deadline}) {
			t.Fatalf("RESERVE %d: expected unstaged PENDING or CAPACITY, got state=%+v err=%v", i, got.state, got.err)
		}
		accepted++
		want[i] = got.state
	}
	if accepted != 1 {
		t.Fatalf("expected one PENDING and one CAPACITY; %d reservations accepted", accepted)
	}
	fmt.Println("Concurrent RESERVE: one PENDING and one CAPACITY.")
	if err := readObserverSignal(bufio.NewReader(os.Stdin), "restarted\n"); err != nil {
		t.Fatal(err)
	}
	for i, got := range exchange(lan.ReservationStatus) {
		if got.err != nil || got.state != want[i] {
			t.Fatalf("STATUS %d after restart: got=%+v want=%+v err=%v", i, got.state, want[i], got.err)
		}
	}
	fmt.Println("After restart: winner still PENDING and losing request UNKNOWN.")
}
