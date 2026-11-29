// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestTrialWaitsForExplicitRestartConfirmation(t *testing.T) {
	for _, line := range []string{"revoked\n", "revoked\r\n"} {
		if err := waitForRestart(t.Context(), strings.NewReader(line)); err != nil {
			t.Fatalf("valid confirmation: %v", err)
		}
	}
	for _, line := range []string{"", "\n", "revoked", "restart\n", "revoked later\n"} {
		if err := waitForRestart(t.Context(), strings.NewReader(line)); err == nil {
			t.Fatalf("accepted incomplete or incorrect confirmation %q", line)
		}
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitForRestart(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled operator wait: %v", err)
	}
}

func TestTrialUsesInteractivePassphrase(t *testing.T) {
	var output bytes.Buffer
	args := []string{"trial-recovery", "--package", "sample.hsrp", "--destination", "output", "--password=test-secret"}
	if run(args, &output, &output) != 2 || !strings.Contains(output.String(), trialUsage) ||
		strings.Contains(output.String(), "test-secret") {
		t.Fatal("trial should print only its usage for a passphrase on the command line")
	}
}
