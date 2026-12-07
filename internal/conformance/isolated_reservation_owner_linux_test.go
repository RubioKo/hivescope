// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
)

// PutUploadItem probes the source for EOF only after sending every DATA frame.
// Hold that EOF (and therefore END) until the observer confirms a full volume.
type putEndGate struct {
	observer *bufio.Reader
	released bool
}

func (g *putEndGate) Read([]byte) (int, error) {
	fmt.Println("Winning PUT: all DATA sent; END held.")
	if err := readObserverSignal(g.observer, "volume-full\n"); err != nil {
		return 0, err
	}
	g.released = true
	return 0, io.EOF
}

func runIsolatedReservationOwner(t *testing.T) {
	t.Helper()
	observer := bufio.NewReader(os.Stdin)
	passphrase := isolatedPassphrase(t, observer)
	defer clear(passphrase)
	var owner ownerEnrollment
	readIsolatedEnrollment(t, &owner)
	a := owner.Agreement
	uploader := testPeerIdentity(t, owner.UploaderSeed)
	endpoint := netip.MustParseAddrPort(isolatedRecoveryAddress)
	var manifests [2][276]byte
	var objects [2]bytes.Buffer
	var snapshots [2]*storageformat.SealedSnapshot
	// Eight authenticated blocks add sixteen bytes each, for exactly 32 MiB sealed.
	plaintext, err := os.ReadFile("source.bin")
	if err != nil {
		t.Fatal(err)
	}
	if len(plaintext) != lastSpaceObjectBytes-16*(lastSpaceObjectBytes/fixtureBlockSize) {
		t.Fatalf("unexpected source size: %d bytes", len(plaintext))
	}
	for i := range manifests {
		objects[i].Grow(lastSpaceObjectBytes)
		snapshot, err := storageformat.SealSnapshot(bytes.NewReader(plaintext), uint64(len(plaintext)), "race.bin",
			&objects[i], a.FolderID, a.AgreementID, randomTestKey(), randomTestKey())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.ObjectSize != lastSpaceObjectBytes || objects[i].Len() != lastSpaceObjectBytes || len(snapshot.Catalog) != 250 {
			t.Fatal("expected a 32 MiB sealed object and a 250-byte catalog")
		}
		m, err := lan.NewUploadManifest(a.ProviderKey, testPublicKey(owner.UploaderSeed),
			a.FolderID, a.AgreementID, randomTestID(),
			lan.UploadItem{Locator: snapshot.ObjectLocator, Digest: snapshot.ObjectDigest, Size: snapshot.ObjectSize},
			lan.UploadItem{Locator: snapshot.CatalogContext.CatalogLocator, Digest: sha256.Sum256(snapshot.Catalog), Size: uint64(len(snapshot.Catalog))})
		if err != nil {
			t.Fatal(err)
		}
		manifests[i] = m
		snapshots[i] = snapshot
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

	winner := -1
	var want [2]grantstore.UploadState
	for i, got := range exchange(lan.SubmitReservation) {
		if errors.Is(got.err, grantstore.ErrUploadCapacity) && got.state == (grantstore.UploadState{}) {
			continue
		}
		if got.err != nil || got.state.Deadline <= 0 || got.state != (grantstore.UploadState{Code: 1, Deadline: got.state.Deadline}) {
			t.Fatalf("RESERVE %d: expected unstaged PENDING or CAPACITY, got state=%+v err=%v", i, got.state, got.err)
		}
		if winner >= 0 {
			t.Fatal("both requests obtained the last space")
		}
		winner = i
		want[i] = got.state
	}
	if winner < 0 {
		t.Fatal("neither request obtained the last space")
	}
	fmt.Println("Concurrent RESERVE: one PENDING and one CAPACITY.")
	gate := putEndGate{observer: observer}
	manifest := manifests[winner]
	object := objects[winner].Bytes()
	got, err := lan.PutUploadItem(t.Context(), endpoint, a.ProviderKey, uploader, manifest, lan.UploadObject,
		io.MultiReader(bytes.NewReader(object), &gate))
	if !gate.released || !errors.Is(err, grantstore.ErrUploadCapacity) || got != (grantstore.UploadState{}) {
		t.Fatalf("winning PUT: END released=%t, state=%d mask=%d err=%v", gate.released, got.Code, got.Mask, err)
	}
	fmt.Println("Winning PUT: CAPACITY without a receipt.")
	if err := readObserverSignal(observer, "restarted\n"); err != nil {
		t.Fatal(err)
	}
	for i, got := range exchange(lan.ReservationStatus) {
		if got.err != nil || got.state != want[i] {
			t.Fatalf("STATUS %d after restart: got=%+v want=%+v err=%v", i, got.state, want[i], got.err)
		}
	}
	fmt.Println("After restart: winner still PENDING and losing request UNKNOWN.")
	expiry := a.Expiry.Unix()
	got, err = lan.FinalizeUpload(t.Context(), endpoint, a.ProviderKey, uploader, manifest, expiry)
	if err != nil || got != want[winner] {
		t.Fatalf("FINALIZE after full disk and restart: expected original pending state with no receipt, got state=%d mask=%d err=%v", got.Code, got.Mask, err)
	}
	fmt.Println("After restart: FINALIZE kept the winner pending without a receipt.")

	stage := func(kind, mask byte, sealed []byte) {
		t.Helper()
		source := bytes.NewReader(sealed)
		state, err := lan.PutUploadItem(t.Context(), endpoint, a.ProviderKey, uploader, manifest, kind, source)
		expected := want[winner]
		expected.Mask = mask
		if err != nil || state != expected || source.Len() != 0 {
			t.Fatalf("retry PUT %d: state=%d mask=%d deadline=%d, %d of %d bytes unread, err=%v",
				kind, state.Code, state.Mask, state.Deadline, source.Len(), len(sealed), err)
		}
	}
	stage(lan.UploadObject, lan.UploadObject, object)
	stage(lan.UploadCatalog, lan.UploadObject|lan.UploadCatalog, snapshots[winner].Catalog)
	fmt.Println("Winning PUT retry: object and catalog uploaded in full under the original reservation.")

	committed, err := lan.ConfirmUpload(t.Context(), endpoint, a.ProviderKey, uploader, manifest, expiry, ".")
	if err != nil || committed.Code != 2 {
		t.Fatalf("FINALIZE after retry: state=%d err=%v", committed.Code, err)
	}
	digest := sha256.Sum256(manifest[:])
	if err := grantstore.VerifyUploadReceipt(committed.Receipt, a.ProviderKey, digest, expiry); err != nil {
		t.Fatal(err)
	}
	requireFileBytes(t, fmt.Sprintf("%x.receipt", digest), committed.Receipt[:])

	// A newly issued receipt in the next second would have a different timestamp.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	replay, err := lan.FinalizeUpload(t.Context(), endpoint, a.ProviderKey, uploader, manifest, expiry)
	if err != nil || replay != committed {
		t.Fatalf("replayed FINALIZE: expected the same signed receipt, got state=%d err=%v", replay.Code, err)
	}
	fmt.Println("Winning FINALIZE retry: original signed receipt returned byte for byte.")

	pkg := &storageformat.RecoveryPackage{
		Catalog: snapshots[winner].CatalogContext, Generation: 1,
		ProviderKey: a.ProviderKey, Endpoint: endpoint, RecoverySeed: randomTestKey(),
	}
	grant, err := a.SignFirstReadGrant(testPublicKey(pkg.RecoverySeed), owner.AuthoritySeed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("owner.grant", grant, 0600); err != nil {
		t.Fatal(err)
	}
	if ack, err := lan.SubmitGrantUpdate(t.Context(), endpoint, a.ProviderKey, uploader, grant); err != nil || ack != sha256.Sum256(grant) {
		t.Fatalf("provider did not acknowledge the winner's read grant: %v", err)
	}
	export, err := storageformat.SealRecoveryPackage(pkg, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("snapshot.hsrp", export, 0600); err != nil {
		t.Fatal(err)
	}
}
