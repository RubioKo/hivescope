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

// UnmarshalEd25519PrivateKey keeps the supplied 64-byte backing slice. Retain
// it so the caller can clear that allocation after the handshake finishes.
type providerIdentity struct {
	crypto.PrivKey
	material ed25519.PrivateKey
}

func decodeProviderIdentity(encoded []byte, pin [32]byte) (crypto.PrivKey, error) {
	if len(encoded) != 2*ed25519.SeedSize {
		return nil, errProviderIdentity
	}
	for _, c := range encoded {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return nil, errProviderIdentity
		}
	}
	var seed [ed25519.SeedSize]byte
	defer clear(seed[:])
	if _, err := hex.Decode(seed[:], encoded); err != nil {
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
