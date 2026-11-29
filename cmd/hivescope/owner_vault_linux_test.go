// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

func TestOwnerVaultBindsBothKeysAndPublicTerms(t *testing.T) {
	p := testOwnerTerms(t)
	var seeds [2 * ed25519.SeedSize]byte
	defer clear(seeds[:])
	for i, pin := range []*[32]byte{&p.agreement.AuthorityKey, &p.uploader} {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		copy(seeds[i*ed25519.SeedSize:], private[:ed25519.SeedSize])
		*pin = [32]byte(public)
		clear(private)
	}
	terms, err := encodeEnrollment(p, false)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(terms)
	var encoded [2 * ownerRecordSize]byte
	defer clear(encoded[:])
	hex.Encode(encoded[:2*sha256.Size], digest[:])
	hex.Encode(encoded[2*sha256.Size:], seeds[:])
	if err := verifyOwnerRecord(p, encoded[:], authoritySeedOffset, nil); err != nil {
		t.Fatal("owner could not verify the enrolled keys")
	}
	changed := p
	changed.agreement.Expiry = changed.agreement.Expiry.Add(time.Second)
	if err := verifyOwnerRecord(changed, encoded[:], authoritySeedOffset, nil); !errors.Is(err, errOwnerKeys) {
		t.Fatal("changed public terms accepted under the original keys")
	}
	for i, name := range []string{"authority", "uploader"} {
		t.Run(name, func(t *testing.T) {
			badSeeds := seeds
			defer clear(badSeeds[:])
			badSeeds[i*ed25519.SeedSize] ^= 1
			corrupt := encoded
			defer clear(corrupt[:])
			hex.Encode(corrupt[2*sha256.Size:], badSeeds[:])
			if !errors.Is(verifyOwnerRecord(p, corrupt[:], authoritySeedOffset, nil), errOwnerKeys) {
				t.Fatal("a mismatched key under the right enrollment digest was accepted")
			}
		})
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(saveOwnerKeys(cancelled, p, seeds[:]), context.Canceled) {
		t.Fatal("cancelled owner key creation must stop before a vault write")
	}
	if !errors.Is(saveOwnerKeys(cancelled, p, seeds[:ed25519.SeedSize]), errOwnerKeys) {
		t.Fatal("incomplete key pair accepted")
	}
	copy(seeds[ed25519.SeedSize:], seeds[:ed25519.SeedSize])
	p.uploader = p.agreement.AuthorityKey
	if !errors.Is(saveOwnerKeys(cancelled, p, seeds[:]), errOwnerKeys) {
		t.Fatal("same key accepted in both roles")
	}
}
