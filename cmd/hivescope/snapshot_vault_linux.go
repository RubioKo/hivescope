// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"

	"github.com/libp2p/go-libp2p/core/crypto"
)

// The separate folder read key and catalog signing seed are created together.
// A failed or uncertain keyring write must resolve to the original key pair.
func snapshotKeys(ctx context.Context, p providerProfile, create bool, keys *[64]byte) error {
	unavailable := errors.New("cannot verify snapshot keys in the original owner's unlocked keyring")
	item := keyringItem{"snapshot-keys", hex.EncodeToString(p.agreement.AgreementID[:]), "HiveScope folder snapshot keys", unavailable}
	terms, err := encodeEnrollment(p, true)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(terms)
	var encoded [2 * (sha256.Size + 64)]byte
	defer clear(encoded[:])
	err = accessVault(ctx, item, encoded[:], vaultFind)
	if create && errors.Is(err, errVaultMissing) {
		var fresh [64]byte
		defer clear(fresh[:])
		rand.Read(fresh[:])
		hex.Encode(encoded[:64], digest[:])
		hex.Encode(encoded[64:], fresh[:])
		if err := accessVault(ctx, item, encoded[:], vaultCreate); err != nil {
			return err
		}
		clear(encoded[:])
		if err := accessVault(ctx, item, encoded[:], vaultLoad); err != nil || !decodeSnapshotKeys(encoded[:], digest, keys) || *keys != fresh {
			return errVaultWriteUncertain
		}
		return nil
	}
	if err != nil || !decodeSnapshotKeys(encoded[:], digest, keys) {
		return unavailable
	}
	return nil
}

func decodeSnapshotKeys(encoded []byte, digest [32]byte, keys *[64]byte) bool {
	var record [sha256.Size + 64]byte
	defer clear(record[:])
	if !decodeKeyHex(record[:], encoded) || !bytes.Equal(record[:sha256.Size], digest[:]) {
		return false
	}
	copy(keys[:], record[sha256.Size:])
	return true
}

func snapshotReader(ctx context.Context, dir *os.File, p providerProfile, use func([]byte) error) error {
	grant, err := readSignedGrantFile(int(dir.Fd()), firstReadGrantFile, true)
	if err != nil || grant == nil {
		return errors.New("issue the first read grant from this owner profile before backing up")
	}
	var encoded [2 * boundSeedSize]byte
	defer clear(encoded[:])
	var record [boundSeedSize]byte
	defer clear(record[:])
	if err := accessVault(ctx, firstReaderItem(p), encoded[:], vaultLoad); err != nil || !decodeBoundSeed(p, encoded[:], &record) {
		return errFirstReader
	}
	seed := record[sha256.Size:]
	private := ed25519.NewKeyFromSeed(seed)
	reader := [32]byte(private[ed25519.SeedSize:])
	clear(private)
	if reader == p.uploader || p.agreement.VerifyFirstReadGrant(grant, reader) != nil {
		return errors.New("the saved first grant does not authorize this reader for the confirmed agreement")
	}
	if use != nil {
		return use(seed)
	}
	return nil
}

func snapshotUploader(ctx context.Context, owner providerProfile) (*providerIdentity, error) {
	var uploader *providerIdentity
	err := withOwnerSeed(ctx, owner, uploaderSeedOffset, func(seed []byte) error {
		private := ed25519.NewKeyFromSeed(seed)
		device, err := crypto.UnmarshalEd25519PrivateKey(private)
		if err != nil {
			clear(private)
			return err
		}
		uploader = &providerIdentity{PrivKey: device, material: private}
		return nil
	})
	return uploader, err
}
