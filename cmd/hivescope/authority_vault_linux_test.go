// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

func TestRestoredKeyringEntryBindsFullConfirmedAgreement(t *testing.T) {
	p := testReturnedRecord(t, testOwnerTerms(t))
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	p.agreement.AuthorityKey = [32]byte(key)
	terms, err := encodeEnrollment(p, true)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(terms)
	var encoded [2 * restoredRecordSize]byte
	defer clear(encoded[:])
	hex.Encode(encoded[:2*sha256.Size], digest[:])
	hex.Encode(encoded[2*sha256.Size:], private[:ed25519.SeedSize])
	var borrowed []byte
	if err := useRestoredRecord(p, encoded[:], func(seed []byte) error {
		if !bytes.Equal(seed, private[:ed25519.SeedSize]) {
			t.Fatal("wrong authority")
		}
		borrowed = seed
		return nil
	}); err != nil || len(borrowed) != ed25519.SeedSize || !bytes.Equal(borrowed, make([]byte, ed25519.SeedSize)) {
		t.Fatal("expected temporary access to the restored seed, cleared on return")
	}
	// These independently saved fields are outside HSAB but become part
	// of the immutable keyring binding as soon as the owner restores it.
	for _, change := range []func(*providerProfile){
		func(p *providerProfile) { p.storeID[0] ^= 1 },
		func(p *providerProfile) { p.uploader[0] ^= 1 },
		func(p *providerProfile) { p.agreement.Expiry = p.agreement.Expiry.Add(time.Second) },
	} {
		other := p
		change(&other)
		if !errors.Is(useRestoredRecord(other, encoded[:], nil), errRestoredAuthority) {
			t.Fatal("accepted different confirmed terms")
		}
	}
	hex.Encode(encoded[2*sha256.Size:], make([]byte, ed25519.SeedSize))
	if !errors.Is(useRestoredRecord(p, encoded[:], nil), errRestoredAuthority) {
		t.Fatal("accepted a mismatched seed under the correct agreement digest")
	}
}
