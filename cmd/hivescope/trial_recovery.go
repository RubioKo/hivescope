// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
)

const trialUsage = "Usage: hivescope trial-recovery --package FILE --destination NEW_FILE\n" +
	"Recover a test file and keep the reader open for both post-restart denial checks."

const trialCheckpoint = "Recovery saved. Compare the destination with the independent reference, confirm revocation, restart the provider, then type revoked."

func checkTrialRevocation(ctx context.Context, pkg *storageformat.RecoveryPackage, device crypto.PrivKey,
	saved *storageformat.Snapshot, input io.Reader, out io.Writer) error {
	if _, err := fmt.Fprintln(out, trialCheckpoint); err != nil {
		return err
	}
	if err := waitForRestart(ctx, input); err != nil {
		return err
	}
	if err := lan.VerifyRevokedReads(ctx, pkg, device, saved); err != nil {
		return fmt.Errorf("revocation trial failed: %w", err)
	}
	_, err := fmt.Fprintln(out, "Catalog: DENIED, 0 content bytes\nObject: DENIED, 0 content bytes")
	return err
}

// The operator may need several minutes to compare the file and restart the
// provider. Ctrl+C must still end the trial while a terminal read is blocked.
func waitForRestart(ctx context.Context, input io.Reader) error {
	result := make(chan bool, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(input, int64(len("revoked\r\n")))).ReadString('\n')
		result <- err == nil && (line == "revoked\n" || line == "revoked\r\n")
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case confirmed := <-result:
		if !confirmed {
			return errors.New("trial stopped before the operator confirmed revocation and restart")
		}
		return ctx.Err()
	}
}
