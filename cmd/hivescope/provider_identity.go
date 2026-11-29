// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"

	"github.com/libp2p/go-libp2p/core/crypto"
)

var errProviderIdentity = errors.New("provider identity unavailable; check the enrollment and unlocked GNOME login keyring")

func seedMatchesKey(seed []byte, pin [32]byte) bool {
	if len(seed) != ed25519.SeedSize {
		return false
	}
	private := ed25519.NewKeyFromSeed(seed)
	defer clear(private)
	return bytes.Equal(private[ed25519.SeedSize:], pin[:])
}

// UnmarshalEd25519PrivateKey keeps the supplied 64-byte backing slice. Retain
// it so the caller can clear that allocation after the handshake finishes.
type providerIdentity struct {
	crypto.PrivKey
	material ed25519.PrivateKey
}

func decodeKeyHex(dst, encoded []byte) bool {
	if len(encoded) != hex.EncodedLen(len(dst)) {
		return false
	}
	for _, c := range encoded {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	_, err := hex.Decode(dst, encoded)
	return err == nil
}

func decodeProviderIdentity(encoded []byte, pin [32]byte) (crypto.PrivKey, error) {
	var seed [ed25519.SeedSize]byte
	defer clear(seed[:])
	if !decodeKeyHex(seed[:], encoded) {
		return nil, errProviderIdentity
	}
	private := ed25519.NewKeyFromSeed(seed[:])
	if !bytes.Equal(private[ed25519.SeedSize:], pin[:]) {
		clear(private)
		return nil, errProviderIdentity
	}
	identity, err := crypto.UnmarshalEd25519PrivateKey(private)
	if err != nil {
		clear(private)
		return nil, errProviderIdentity
	}
	return &providerIdentity{PrivKey: identity, material: private}, nil
}

func clearProviderIdentity(identity crypto.PrivKey) {
	if key, ok := identity.(*providerIdentity); ok {
		clear(key.material)
	}
}
