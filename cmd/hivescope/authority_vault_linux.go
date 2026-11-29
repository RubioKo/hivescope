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

var errRestoredAuthority = errors.New("restored authority unavailable; check the confirmed agreement and unlocked GNOME login keyring")

const boundSeedSize = sha256.Size + ed25519.SeedSize

func restoredAuthorityItem(p providerProfile) keyringItem {
	return keyringItem{"restored-authority", hex.EncodeToString(p.agreement.AgreementID[:]), "HiveScope restored authority", errRestoredAuthority}
}

func saveRestoredAuthority(ctx context.Context, p providerProfile, seed []byte) error {
	if !seedMatchesKey(seed, p.agreement.AuthorityKey) {
		return errRestoredAuthority
	}
	var encoded [2 * boundSeedSize]byte
	defer clear(encoded[:])
	if err := encodeBoundSeed(p, seed, encoded[:]); err != nil {
		return err
	}
	if err := accessVault(ctx, restoredAuthorityItem(p), encoded[:], vaultCreate); err != nil {
		return err
	}
	if withRestoredAuthority(ctx, p, nil) != nil {
		return errVaultWriteUncertain
	}
	return nil
}

func withRestoredAuthority(ctx context.Context, p providerProfile, use func([]byte) error) error {
	var encoded [2 * boundSeedSize]byte
	defer clear(encoded[:])
	if err := accessVault(ctx, restoredAuthorityItem(p), encoded[:], vaultLoad); err != nil {
		return err
	}
	return useRestoredRecord(p, encoded[:], use)
}

func useRestoredRecord(p providerProfile, encoded []byte, use func([]byte) error) error {
	var record [boundSeedSize]byte
	defer clear(record[:])
	seed := record[sha256.Size:]
	if !decodeBoundSeed(p, encoded, &record) || !seedMatchesKey(seed, p.agreement.AuthorityKey) {
		return errRestoredAuthority
	}
	if use != nil {
		return use(seed)
	}
	return nil
}

// The immutable keyring entries use separate role selectors and bind their
// seed to the digest of all nine fields of the confirmed agreement.
func encodeBoundSeed(p providerProfile, seed, encoded []byte) error {
	terms, err := encodeEnrollment(p, true)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(terms)
	hex.Encode(encoded[:2*sha256.Size], digest[:])
	hex.Encode(encoded[2*sha256.Size:], seed)
	return nil
}

func decodeBoundSeed(p providerProfile, encoded []byte, record *[boundSeedSize]byte) bool {
	terms, err := encodeEnrollment(p, true)
	if err != nil || !decodeKeyHex(record[:], encoded) {
		return false
	}
	digest := sha256.Sum256(terms)
	return bytes.Equal(record[:sha256.Size], digest[:])
}
