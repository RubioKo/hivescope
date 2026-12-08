// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
)

// The provider owns this address on the private link to the replacement host.
const isolatedRecoveryAddress = "192.0.2.2:4001"
const isolatedGrantGeneration = 7

type ownerEnrollment struct {
	Agreement                   lan.CatalogAgreement
	UploaderSeed, AuthoritySeed [32]byte
}

type providerEnrollment struct {
	Agreement                          lan.CatalogAgreement
	ProviderSeed, UploaderKey, StoreID [32]byte
}

func randomTestID() (id [16]byte) {
	rand.Read(id[:])
	return id
}

func randomTestKey() (key [32]byte) {
	rand.Read(key[:])
	return key
}

func testPublicKey(seed [32]byte) [32]byte {
	return [32]byte(ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey))
}

func testPeerIdentity(t *testing.T, seed [32]byte) crypto.PrivKey {
	t.Helper()
	key, err := crypto.UnmarshalEd25519PrivateKey(ed25519.NewKeyFromSeed(seed[:]))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Only the observer provisions the agreement. The provider receives its own
// TLS seed and public enrollment. Data and recovery keys are generated later
// inside the owner's process.
func provisionIsolatedPeers(t *testing.T, ownerDir, providerDir string) {
	t.Helper()
	provider, uploader, authority := randomTestKey(), randomTestKey(), randomTestKey()
	now := time.Now().UTC().Truncate(time.Second)
	agreement := lan.CatalogAgreement{
		ProviderKey: testPublicKey(provider), AuthorityKey: testPublicKey(authority),
		FolderID: randomTestID(), AgreementID: randomTestID(),
		Start: now.Add(-time.Hour), Expiry: now.Add(time.Hour),
	}
	write := func(dir string, enrollment any) {
		t.Helper()
		data, err := json.Marshal(enrollment)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "enrollment.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(ownerDir, ownerEnrollment{Agreement: agreement, UploaderSeed: uploader, AuthoritySeed: authority})
	write(providerDir, providerEnrollment{Agreement: agreement, ProviderSeed: provider, UploaderKey: testPublicKey(uploader), StoreID: randomTestKey()})
}

func readIsolatedEnrollment(t *testing.T, role any) {
	t.Helper()
	data, err := os.ReadFile("enrollment.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, role); err != nil {
		t.Fatal(err)
	}
}

func runIsolatedOwner(t *testing.T, role string) {
	t.Helper()
	input := bufio.NewReader(os.Stdin)
	passphrase := isolatedPassphrase(t, input)
	defer clear(passphrase)
	var owner ownerEnrollment
	readIsolatedEnrollment(t, &owner)
	source, err := os.ReadFile("source.bin")
	if err != nil {
		t.Fatal(err)
	}
	a := owner.Agreement
	signer := randomTestKey()
	scope := storageformat.CatalogContext{
		FolderID: a.FolderID, AgreementID: a.AgreementID, CatalogLocator: randomTestKey(),
		FolderReadKey: randomTestKey(), CatalogVerifyKey: testPublicKey(signer),
	}
	version, locator, blockKey := randomTestID(), randomTestKey(), randomTestKey()
	object := sealTestObject(t, source, a.FolderID, version, blockKey)
	entry := testCatalogEntry("source.bin", len(source), version, locator, blockKey, object)
	catalog := sealTestCatalog(t, scope, randomTestKey(), ed25519.NewKeyFromSeed(signer[:]), entry)
	manifest, err := lan.NewUploadManifest(a.ProviderKey, testPublicKey(owner.UploaderSeed),
		a.FolderID, a.AgreementID, randomTestID(),
		lan.UploadItem{Locator: locator, Digest: sha256.Sum256(object), Size: uint64(len(object))},
		lan.UploadItem{Locator: scope.CatalogLocator, Digest: sha256.Sum256(catalog), Size: uint64(len(catalog))})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := netip.MustParseAddrPort(isolatedRecoveryAddress)
	pkg := &storageformat.RecoveryPackage{
		Catalog: scope, ProviderKey: a.ProviderKey, Generation: isolatedGrantGeneration,
		Endpoint: endpoint, RecoverySeed: randomTestKey(),
	}
	recoveryKey := testPublicKey(pkg.RecoverySeed)
	grant := signTestGrant(pkg, ed25519.NewKeyFromSeed(owner.AuthoritySeed[:]), pkg.Generation, 1, recoveryKey[:])
	uploader := testPeerIdentity(t, owner.UploaderSeed)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := os.WriteFile("owner.grant", grant, 0600); err != nil {
		t.Fatal(err)
	}
	if ack, err := lan.SubmitGrantUpdate(ctx, endpoint, a.ProviderKey, uploader, grant); err != nil || ack != sha256.Sum256(grant) {
		t.Fatalf("expected acknowledgement of the owner's read grant: %v", err)
	}
	pending, err := lan.SubmitReservation(ctx, endpoint, a.ProviderKey, uploader, manifest)
	if err != nil || pending.Code != 1 || pending.Mask != 0 {
		t.Fatalf("RESERVE: state=%d mask=%d err=%v", pending.Code, pending.Mask, err)
	}
	stage := func(kind, wantMask byte, sealed []byte) {
		t.Helper()
		state, err := lan.PutUploadItem(ctx, endpoint, a.ProviderKey, uploader, manifest, kind, bytes.NewReader(sealed))
		if err != nil || state.Code != 1 || state.Mask != wantMask || state.Deadline != pending.Deadline {
			t.Fatalf("PUT %d: state=%d mask=%d err=%v", kind, state.Code, state.Mask, err)
		}
	}
	stage(lan.UploadObject, lan.UploadObject, object)
	stage(lan.UploadCatalog, lan.UploadObject|lan.UploadCatalog, catalog)
	expiry := a.Expiry.Unix()
	digest := sha256.Sum256(manifest[:])
	receiptPath := fmt.Sprintf("%x.receipt", digest)
	if role == "quota-owner" {
		fmt.Println("Quota trial: both items staged.")
		if err := readObserverSignal(input, "reduced\n"); err != nil {
			t.Fatal(err)
		}
		state, err := lan.ConfirmUpload(ctx, endpoint, a.ProviderKey, uploader, manifest, expiry, ".")
		if !errors.Is(err, grantstore.ErrUploadCapacity) || state != (grantstore.UploadState{}) {
			t.Fatalf("FINALIZE with the reduced quota: expected CAPACITY and no receipt, got state=%d err=%v", state.Code, err)
		}
		if _, err := os.Lstat(receiptPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected no receipt on the owner after CAPACITY: %v", err)
		}
		want := grantstore.UploadState{Code: 1, Mask: lan.UploadObject | lan.UploadCatalog, Deadline: pending.Deadline}
		state, err = lan.UploadStatus(ctx, endpoint, a.ProviderKey, uploader, manifest, expiry)
		if err != nil || state != want {
			t.Fatalf("STATUS after CAPACITY: expected both staged items and the original deadline, got state=%d mask=%d deadline=%d err=%v", state.Code, state.Mask, state.Deadline, err)
		}
		fmt.Println("Quota trial: FINALIZE refused for capacity; reservation still pending.")
		if err := readObserverSignal(input, "restored\n"); err != nil {
			t.Fatal(err)
		}
	}
	committed, err := lan.ConfirmUpload(ctx, endpoint, a.ProviderKey, uploader, manifest, expiry, ".")
	if err != nil || committed.Code != 2 {
		t.Fatalf("expected a confirmed upload: state=%d err=%v", committed.Code, err)
	}
	if err := grantstore.VerifyUploadReceipt(committed.Receipt, a.ProviderKey, digest, expiry); err != nil {
		t.Fatal(err)
	}
	requireFileBytes(t, receiptPath, committed.Receipt[:])
	if role == "quota-owner" {
		// Receipts timestamp publication in whole seconds. Replay in a later
		// second so a fresh signature over a new publication would differ.
		time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
		replay, err := lan.FinalizeUpload(ctx, endpoint, a.ProviderKey, uploader, manifest, expiry)
		if err != nil || replay != committed {
			t.Fatalf("replayed FINALIZE did not return the original receipt: state=%d err=%v", replay.Code, err)
		}
		fmt.Println("Quota trial: original reservation committed; replay returned the same signed receipt.")
	}
	salt := randomTestID()
	var nonce [12]byte
	rand.Read(nonce[:])
	export := encodeRecoveryExample(t, pkg, string(passphrase), salt[:], nonce[:]).seal()
	if err := os.WriteFile("snapshot.hsrp", export, 0600); err != nil {
		t.Fatal(err)
	}
}

// Request a fresh pair under the same enrollment that successfully published
// the original. Replaying a committed request would return its old receipt.
func requireExpiredReservationDenied(t *testing.T) {
	t.Helper()
	var owner ownerEnrollment
	readIsolatedEnrollment(t, &owner)
	a := owner.Agreement
	source := []byte("trial")
	snapshot, err := storageformat.SealSnapshot(bytes.NewReader(source), uint64(len(source)), "trial.bin", io.Discard,
		a.FolderID, a.AgreementID, randomTestKey(), randomTestKey())
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := lan.NewUploadManifest(a.ProviderKey, testPublicKey(owner.UploaderSeed), a.FolderID, a.AgreementID, randomTestID(),
		lan.UploadItem{Locator: snapshot.ObjectLocator, Size: snapshot.ObjectSize, Digest: snapshot.ObjectDigest},
		lan.UploadItem{Locator: snapshot.CatalogContext.CatalogLocator, Size: uint64(len(snapshot.Catalog)), Digest: sha256.Sum256(snapshot.Catalog)})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := netip.MustParseAddrPort(isolatedRecoveryAddress)
	uploader := testPeerIdentity(t, owner.UploaderSeed)
	state, err := lan.SubmitReservation(t.Context(), endpoint, a.ProviderKey, uploader, manifest)
	if !errors.Is(err, lan.ErrUploadDenied) || state != (grantstore.UploadState{}) {
		t.Fatalf("expected DENIED for a new reservation at expiry: state=%d err=%v", state.Code, err)
	}
	fmt.Println("Expired agreement denied a fresh reservation.")
}

func runIsolatedRevokingOwner(t *testing.T, role string) {
	t.Helper()
	var owner ownerEnrollment
	readIsolatedEnrollment(t, &owner)
	generation := uint64(isolatedGrantGeneration + 1)
	if role != "revoking-owner" {
		// The observer copies this public record once, over the offline channel.
		// All other agreement fields and the private authority are the owner's.
		var profile struct {
			ProviderKey string `json:"provider_key"`
		}
		if err := json.NewDecoder(os.Stdin).Decode(&profile); err != nil {
			t.Fatal("missing public enrollment for the new provider")
		}
		pin, err := hex.DecodeString(profile.ProviderKey)
		if err != nil || len(pin) != ed25519.PublicKeySize || bytes.Equal(pin, owner.Agreement.ProviderKey[:]) {
			t.Fatal("expected a freshly enrolled provider public key")
		}
		owner.Agreement.ProviderKey = [32]byte(pin)
		if role == "stale-grant-owner" {
			generation--
		}
	}
	record, err := owner.Agreement.SignRevocation(generation, owner.AuthoritySeed)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	endpoint := netip.MustParseAddrPort(isolatedRecoveryAddress)
	ack, err := lan.SubmitGrantUpdate(ctx, endpoint, owner.Agreement.ProviderKey, testPeerIdentity(t, owner.UploaderSeed), record)
	if role == "stale-grant-owner" {
		if !errors.Is(err, lan.ErrGrantConflict) || ack != [32]byte{} {
			t.Fatalf("reopened provider did not reject the older signed generation: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("confirm revocation: %v", err)
	}
	if ack != sha256.Sum256(record) {
		t.Fatal("acknowledgment differs from the signed revocation")
	}
}

func runIsolatedProvider(t *testing.T, role string) {
	t.Helper()
	var enrollment providerEnrollment
	readIsolatedEnrollment(t, &enrollment)
	limits := grantstore.UploadLimits{
		HostBytes: 64 << 20, AgreementBytes: 64 << 20, RequesterBytes: 64 << 20,
		FreeMargin: 1 << 20, MaxRequests: 1,
	}
	const (
		empty = iota
		reserved
		published
	)
	before, after := published, published
	open, exchanges := lan.OpenUploadProvider, 0
	switch role {
	case "provider":
		before = empty
		open, exchanges = lan.CreateUploadProvider, 5 // grant, reserve, two PUTs, finalize
	case "quota-staging-provider":
		before, after = empty, reserved
		open, exchanges = lan.CreateUploadProvider, 4 // grant, reserve and two PUTs
	case "quota-reduced-provider":
		before, after = reserved, reserved
		limits.HostBytes = 1 << 20
		exchanges = 2 // rejected finalize, then status
	case "quota-restored-provider":
		before = reserved
		exchanges = 2 // finalize and identical replay
	case "last-space-recovery-provider":
		limits = lastSpaceLimits()
		exchanges = 2 // catalog and object for the replacement's recovery
	case "reopened-provider":
		exchanges = 4 // catalog for the later proof, normal recovery (two reads), revocation
	case "revoked-provider":
		exchanges = 3 // two independent proofs, then a recovery attempt at the existing path
	case "disconnecting-provider":
		exchanges = 4 // catalog and object for the initial save, then both again for verify-save
	default:
		t.Fatal("unknown provider phase")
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
	checkStore := func(want int) uint64 {
		t.Helper()
		rows, charged, err := provider.UploadUsage()
		if err != nil {
			t.Fatal(err)
		}
		held, stored, err := provider.UploadAccounting()
		if err != nil ||
			(want == empty && (rows != 0 || charged != 0 || held != 0 || stored != 0)) ||
			(want == reserved && (rows != 1 || charged == 0 || held != charged || stored != 0)) ||
			(want == published && (rows != 1 || charged == 0 || held != 0 || stored != charged)) {
			t.Fatalf("provider accounting: rows=%d charged=%d reserved=%d stored=%d err=%v", rows, charged, held, stored, err)
		}
		return charged
	}
	initialCharge := checkStore(before)
	if role == "quota-reduced-provider" && initialCharge <= limits.HostBytes {
		t.Fatalf("reserved charge %d must exceed the reduced host quota %d", initialCharge, limits.HostBytes)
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
	for i := range exchanges {
		socket, err := listener.Accept()
		if err != nil {
			t.Fatalf("accept connection %d of %d: %v", i+1, exchanges, err)
		}
		if role == "disconnecting-provider" && i == exchanges-1 {
			serveUntilDisconnected(t, ctx, provider, socket, host)
			continue
		}
		if err := provider.ServeRead(ctx, socket, host); err != nil {
			t.Fatalf("serve connection %d of %d: %v", i+1, exchanges, err)
		}
	}
	charge := checkStore(after)
	if role == "last-space-recovery-provider" {
		if charge != initialCharge {
			t.Fatalf("recovery changed the stored charge from %d to %d bytes", initialCharge, charge)
		}
		fmt.Printf("After second restart and recovery: one stored charge of %d bytes; zero reserved.\n", charge)
	}
	if before == reserved || after == reserved {
		if before == reserved && initialCharge != charge {
			t.Fatalf("the same reservation changed charge from %d to %d bytes", initialCharge, charge)
		}
		fmt.Printf("Quota trial charge: %d bytes\n", charge)
	}
}
