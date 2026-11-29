// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// The one immutable keyring value binds both keys to the original public
// terms. Retrying a partially acknowledged creation can never mix key pairs.
const ownerRecordSize = sha256.Size + 2*ed25519.SeedSize

var errOwnerKeys = errors.New("owner keys unavailable; check the original enrollment and unlocked GNOME login keyring")

func ownerKeyringItem(p providerProfile) keyringItem {
	return keyringItem{"owner-agreement", hex.EncodeToString(p.agreement.AgreementID[:]), "HiveScope owner agreement", errOwnerKeys}
}

func ownerSeedsMatch(p providerProfile, seeds []byte) bool {
	return len(seeds) == 2*ed25519.SeedSize && p.agreement.AuthorityKey != p.uploader &&
		seedMatchesKey(seeds[:ed25519.SeedSize], p.agreement.AuthorityKey) &&
		seedMatchesKey(seeds[ed25519.SeedSize:], p.uploader)
}

func saveOwnerKeys(ctx context.Context, p providerProfile, seeds []byte) error {
	if !ownerSeedsMatch(p, seeds) {
		return errOwnerKeys
	}
	terms, err := encodeEnrollment(p, false)
	if err != nil {
		return errOwnerKeys
	}
	digest := sha256.Sum256(terms)
	var encoded [2 * ownerRecordSize]byte
	defer clear(encoded[:])
	hex.Encode(encoded[:2*sha256.Size], digest[:])
	hex.Encode(encoded[2*sha256.Size:], seeds)
	if err := accessVault(ctx, ownerKeyringItem(p), encoded[:], vaultCreate); err != nil {
		return err
	}
	if err := verifyOwnerKeys(ctx, p); err != nil {
		return errVaultWriteUncertain
	}
	return nil
}

func verifyOwnerKeys(ctx context.Context, p providerProfile) error {
	return withOwnerAuthority(ctx, p, nil)
}

func withOwnerAuthority(ctx context.Context, p providerProfile, use func([]byte) error) error {
	return withOwnerSeed(ctx, p, authoritySeedOffset, use)
}

const authoritySeedOffset = sha256.Size
const uploaderSeedOffset = authoritySeedOffset + ed25519.SeedSize

func withOwnerSeed(ctx context.Context, p providerProfile, offset int, use func([]byte) error) error {
	var encoded [2 * ownerRecordSize]byte
	defer clear(encoded[:])
	if err := accessVault(ctx, ownerKeyringItem(p), encoded[:], vaultLoad); err != nil {
		return err
	}
	return verifyOwnerRecord(p, encoded[:], offset, use)
}

func verifyOwnerRecord(p providerProfile, encoded []byte, offset int, use func([]byte) error) error {
	var record [ownerRecordSize]byte
	defer clear(record[:])
	if !decodeKeyHex(record[:], encoded) {
		return errOwnerKeys
	}
	terms, err := encodeEnrollment(p, false)
	if err != nil {
		return errOwnerKeys
	}
	digest := sha256.Sum256(terms)
	if !bytes.Equal(digest[:], record[:sha256.Size]) || !ownerSeedsMatch(p, record[sha256.Size:]) {
		return errOwnerKeys
	}
	if use != nil {
		return use(record[offset : offset+ed25519.SeedSize : offset+ed25519.SeedSize])
	}
	return nil
}
