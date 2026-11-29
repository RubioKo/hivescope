// SPDX-License-Identifier: AGPL-3.0-only

package lan

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/network"
)

// VerifyRevokedReads proves that both known locators reject the old credential
// after a signed proof on a pinned connection. The caller retains the verified
// snapshot from before revocation to test the object independently of the catalog.
func VerifyRevokedReads(ctx context.Context, pkg *storageformat.RecoveryPackage, device crypto.PrivKey,
	snapshot *storageformat.Snapshot) error {
	object, err := objectRequest(pkg, snapshot)
	if err != nil {
		return err
	}
	var previous *[32]byte
	var result error
	for _, probe := range []struct {
		name    string
		request []byte
	}{
		{"catalog", catalogRequest(pkg)},
		{"object", object},
	} {
		err := withReadChallenge(ctx, pkg, device, probe.request, func(challenge [32]byte, stream network.MuxedStream) error {
			if previous != nil && *previous == challenge {
				return errors.New("provider reused the catalog challenge")
			}
			previous = &challenge
			if err := sendReadProof(stream, pkg, device, probe.request, challenge); err != nil {
				return err
			}
			return requireReadDenial(idleReadStream{stream})
		})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s revocation probe: %w", probe.name, err))
		}
	}
	return result
}

// Accept only DENIED followed by orderly EOF as the first response to the
// proof. Even an authorized response advertising a zero-length item fails.
func requireReadDenial(r io.Reader) error {
	_, err := readSealedSize(r)
	if err == ErrReadDenied {
		return nil
	}
	if err == nil {
		return errors.New("provider authorized a revoked read")
	}
	return err
}
