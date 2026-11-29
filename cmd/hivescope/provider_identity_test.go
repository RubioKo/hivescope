// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
)

func TestProviderIdentityPinnedToEnrollment(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pin := [32]byte(public)
	encoded := hex.AppendEncode(nil, private.Seed())
	identity, err := decodeProviderIdentity(encoded, pin)
	if err != nil {
		t.Fatal(err)
	}
	message := []byte("synthetic provider handshake")
	signature, err := identity.Sign(message)
	if err != nil || !ed25519.Verify(public, message, signature) {
		t.Fatal("provider identity could not sign with the enrolled key")
	}
	clearProviderIdentity(identity)
	raw, err := identity.Raw()
	if err != nil || !bytes.Equal(raw, make([]byte, ed25519.PrivateKeySize)) {
		t.Fatal("released provider key still contains key material")
	}

	wrongPin := pin
	wrongPin[0] ^= 1
	for _, tc := range []struct {
		name    string
		encoded []byte
		pin     [32]byte
	}{
		{"different enrolled key", encoded, wrongPin},
		{"short", encoded[:len(encoded)-1], pin},
		{"trailing newline", append(bytes.Clone(encoded), '\n'), pin},
		{"upper case", append([]byte{'A'}, encoded[1:]...), pin},
		{"invalid character", append([]byte{'!'}, encoded[1:]...), pin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := decodeProviderIdentity(tc.encoded, tc.pin)
			if !errors.Is(err, errProviderIdentity) || key != nil {
				t.Fatal("invalid provider entry accepted or leaked a distinct error")
			}
		})
	}
}
