// SPDX-License-Identifier: AGPL-3.0-only

package lan

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func grantTestKey(t *testing.T) ([32]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(pub), priv
}

func grantTestRecord(a CatalogAgreement, key [32]byte, gen uint64, authority ed25519.PrivateKey) []byte {
	record := append([]byte("HiveScope/recovery-grant/v1\x00"), a.ProviderKey[:]...)
	record = append(record, a.FolderID[:]...)
	record = append(record, a.AgreementID[:]...)
	record = binary.BigEndian.AppendUint64(record, gen)
	state := byte(1)
	if key == [32]byte{} {
		state = 2
	}
	record = append(record, state, 1)
	record = append(record, key[:]...)
	return append(record, ed25519.Sign(authority, record)...)
}

func TestFirstReadGrantSignsTheIndependentReaderAndConfirmedScope(t *testing.T) {
	provider, _ := grantTestKey(t)
	authority, signer := grantTestKey(t)
	reader, otherSigner := grantTestKey(t)
	a := CatalogAgreement{ProviderKey: provider, AuthorityKey: authority, FolderID: [16]byte{1}, AgreementID: [16]byte{2}}
	seed := [ed25519.SeedSize]byte(signer.Seed())
	signed, err := a.SignFirstReadGrant(reader, seed)
	if err != nil || !bytes.Equal(signed, grantTestRecord(a, reader, 1, signer)) {
		t.Fatalf("first grant differs from the independent v1 encoding: %v", err)
	}
	if err := a.VerifyFirstReadGrant(signed, reader); err != nil {
		t.Fatal(err)
	}
	if raw, err := a.SignFirstReadGrant(reader, [ed25519.SeedSize]byte(otherSigner.Seed())); err == nil || raw != nil {
		t.Fatal("another authority signed the grant")
	}
	for _, invalid := range [][32]byte{{}, {1}, provider, authority} {
		if raw, err := a.SignFirstReadGrant(invalid, seed); err == nil || raw != nil {
			t.Fatal("issued a first grant for a reserved or invalid reader key")
		}
		if err := a.VerifyFirstReadGrant(grantTestRecord(a, invalid, 1, signer), invalid); err == nil {
			t.Fatal("accepted a saved grant for a reserved or invalid reader key")
		}
	}
	otherReader, _ := grantTestKey(t)
	otherScope := a
	otherScope.AgreementID[0]++
	altered := bytes.Clone(signed)
	altered[len(altered)-1] ^= 1
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"different reader", grantTestRecord(a, otherReader, 1, signer)},
		{"different agreement", grantTestRecord(otherScope, reader, 1, signer)},
		{"later active grant", grantTestRecord(a, reader, 2, signer)},
		{"revocation", grantTestRecord(a, [32]byte{}, 1, signer)},
		{"altered signature", altered},
		{"truncated", signed[:len(signed)-1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := a.VerifyFirstReadGrant(tc.raw, reader); err == nil {
				t.Fatal("unexpectedly accepted saved record for retry")
			}
		})
	}
}

func TestCatalogReadWindow(t *testing.T) {
	start := time.Unix(2_000_000_000, 0)
	a := CatalogAgreement{Start: start, Expiry: start.Add(time.Hour)}
	graceEnd := a.Expiry.Add(7 * 24 * time.Hour)
	if a.readable(start.Add(-time.Nanosecond)) || !a.readable(start) || !a.readable(a.Expiry) ||
		!a.readable(graceEnd.Add(-time.Nanosecond)) || a.readable(graceEnd) {
		t.Fatal("incorrect agreement or seven-day read grace boundary")
	}
}

func TestReadCrossingGraceBoundaryRequiresDurableClosure(t *testing.T) {
	provider, _ := grantTestKey(t)
	authorityKey, authority := grantTestKey(t)
	recovery, signer := grantTestKey(t)
	replacement, _ := grantTestKey(t)
	now := time.Now()
	a := CatalogAgreement{ProviderKey: provider, AuthorityKey: authorityKey, Start: now.Add(-time.Hour), Expiry: now.Add(time.Hour)}
	sealed := make([]byte, 250)
	catalog := CommittedCatalog{Locator: [32]byte{1}, Digest: sha256.Sum256(sealed), Sealed: sealed}
	p, err := NewCatalogProvider(a, catalog)
	if err != nil {
		t.Fatal(err)
	}
	signed := grantTestRecord(a, recovery, 1, authority)
	if err := p.restoreGrant(&uncertainGrantStore{record: signed}); err != nil {
		t.Fatal(err)
	}
	current := a.graceEnd().Add(-time.Second)
	p.policyClock = func() clockSample { return clockSample{wall: current, monotonic: current} }
	request := make([]byte, 73)
	request[0] = catalogKind
	binary.BigEndian.PutUint64(request[33:41], 1)
	copy(request[41:], catalog.Locator[:])
	nonce := [32]byte{9}
	proof := ed25519.Sign(signer, readTranscript(provider, replacement, request, nonce))
	var reply bytes.Buffer
	err = p.releaseRead(func(op byte, data []byte) error {
		if op == readSizeOp {
			current = a.graceEnd()
		}
		return writeFrame(&reply, op, data)
	}, request, nonce, replacement, proof, 1, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := readFrame(&reply, 8)
	if err != nil || op != readSizeOp {
		t.Fatalf("expected authorized size before closure, got op=%d err=%v", op, err)
	}
	op, data, err := readFrame(&reply, 1)
	if err != nil || op != errorOp || !bytes.Equal(data, []byte{7}) || reply.Len() != 0 {
		t.Fatalf("expected only UNAVAILABLE after the closure commit failed, got op=%d payload=%x err=%v", op, data, err)
	}
}

func TestCatalogLoadGrant(t *testing.T) {
	authorityPub, authority := grantTestKey(t)
	providerKey, _ := grantTestKey(t)
	recovery, wrongSigner := grantTestKey(t)
	now := time.Now()
	a := CatalogAgreement{ProviderKey: providerKey, AuthorityKey: authorityPub, Start: now.Add(-time.Hour), Expiry: now.Add(time.Hour)}
	p, err := NewCatalogProvider(a, CommittedCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	active := grantTestRecord(a, recovery, 7, authority)
	if err := p.LoadGrant(active); err != nil {
		t.Fatal(err)
	}
	if err := p.LoadGrant(active); err != nil {
		t.Fatalf("identical current record rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		record []byte
	}{
		{"wrong signing authority", grantTestRecord(a, recovery, 8, wrongSigner)},
		{"superseded generation", grantTestRecord(a, recovery, 6, authority)},
		{"conflict at current generation", grantTestRecord(a, [32]byte{}, 7, authority)},
		{"maximum generation reserved for revocation", grantTestRecord(a, recovery, math.MaxUint64, authority)},
		{"small order key", grantTestRecord(a, [32]byte{1}, 8, authority)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p.LoadGrant(tc.record) == nil || p.generation != 7 || p.recovery != recovery {
				t.Fatal("invalid update changed active authorization")
			}
		})
	}
	for _, offset := range []int{0, 28, 60, 76, 100, 101} {
		record := grantTestRecord(a, recovery, 8, authority)
		record[offset] ^= 4
		copy(record[134:], ed25519.Sign(authority, record[:134]))
		if p.LoadGrant(record) == nil || p.generation != 7 {
			t.Fatalf("accepted signed update with incorrect field at offset %d", offset)
		}
	}
	if err := p.LoadGrant(grantTestRecord(a, [32]byte{}, 8, authority)); err != nil {
		t.Fatal(err)
	}
	if p.LoadGrant(active) == nil || p.generation != 8 || p.recovery != [32]byte{} {
		t.Fatal("old active grant reopened a revoked grant")
	}
}

func TestCatalogReadDenialBoundaries(t *testing.T) {
	provider, _ := grantTestKey(t)
	authorityPub, authority := grantTestKey(t)
	recovery, signer := grantTestKey(t)
	replacement, _ := grantTestKey(t)
	now := time.Now()
	a := CatalogAgreement{ProviderKey: provider, AuthorityKey: authorityPub, Start: now.Add(-time.Hour), Expiry: now.Add(time.Hour)}
	sealed := make([]byte, 250)
	item := CommittedCatalog{Locator: [32]byte{3}, Digest: sha256.Sum256(sealed), Sealed: sealed}
	p, err := NewCatalogProvider(a, item)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.LoadGrant(grantTestRecord(a, recovery, 7, authority)); err != nil {
		t.Fatal(err)
	}
	request := make([]byte, 73)
	request[0] = 1
	binary.BigEndian.PutUint64(request[33:41], 7)
	copy(request[41:], item.Locator[:])
	nonce := [32]byte{9}
	for _, tc := range []struct {
		name  string
		alter func(*CatalogProvider, []byte)
		code  byte
	}{
		{"unknown folder", func(_ *CatalogProvider, r []byte) { r[1]++ }, 2},
		{"unknown agreement", func(_ *CatalogProvider, r []byte) { r[17]++ }, 2},
		{"wrong generation", func(_ *CatalogProvider, r []byte) { r[40]++ }, 2},
		{"unknown locator", func(_ *CatalogProvider, r []byte) { r[41]++ }, 2},
		{"closed grace", func(p *CatalogProvider, _ []byte) { p.agreement.Expiry = now.Add(-8 * 24 * time.Hour) }, 2},
		{"missing grant", func(p *CatalogProvider, _ []byte) { p.recovery = [32]byte{} }, 2},
		{"damaged committed item", func(p *CatalogProvider, _ []byte) { p.catalog.Sealed = nil }, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := bytes.Clone(request)
			tc.alter(p, r)
			t.Cleanup(func() { p.agreement, p.recovery, p.catalog.Sealed = a, recovery, sealed })
			proof := ed25519.Sign(signer, readTranscript(provider, replacement, r, nonce))
			var reply bytes.Buffer
			send := func(op byte, payload []byte) error { return writeFrame(&reply, op, payload) }
			if err := p.releaseRead(send, r, nonce, replacement, proof, 7, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			want := []byte{0, 0, 0, 5, 8, 0x7f, 0x12, 1, tc.code}
			if !bytes.Equal(reply.Bytes(), want) {
				t.Fatal("expected only terminal error, with zero catalog bytes")
			}
		})
	}
	proof := ed25519.Sign(signer, readTranscript(provider, replacement, request, nonce))
	var reply bytes.Buffer
	send := func(op byte, payload []byte) error { return writeFrame(&reply, op, payload) }
	if err := p.releaseRead(send, request, nonce, replacement, proof, 7, now); err != nil ||
		!bytes.Equal(reply.Bytes(), []byte{0, 0, 0, 5, 8, 0x7f, 0x12, 1, 2}) {
		t.Fatal("expired challenge released data")
	}
}
