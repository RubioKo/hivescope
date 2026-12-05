// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
)

func TestRecoverAcceptsPassphraseOnlyAtPrompt(t *testing.T) {
	for _, args := range [][]string{
		{"recover", "--package", "test.hsrp"},
		{"recover", "--package", "test.hsrp", "--destination", "output", "synthetic-passphrase"},
		{"recover", "--package", "test.hsrp", "--destination", "output", "--password=synthetic-passphrase"},
	} {
		var output bytes.Buffer
		if run(args, &output, &output) != 2 || !strings.Contains(output.String(), usage) ||
			strings.Contains(output.String(), "synthetic-passphrase") {
			t.Fatal("invalid invocation must print usage without repeating arguments")
		}
	}
}

func TestVerifySaveRequiresExplicitAttemptAndHiddenPassphrase(t *testing.T) {
	for _, args := range [][]string{
		{"verify-save", "--package", "bundle", "--destination", "existing"},
		{"verify-save", "--package", "bundle", "--state", "attempt"},
		{"verify-save", "--destination", "existing", "--state", "attempt"},
		{"verify-save", "--package", "bundle", "--destination", "existing", "--state", "attempt", "--password=test-secret"},
	} {
		var out, diagnostics bytes.Buffer
		if code := run(args, &out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.String() != verifySaveUsage+"\n" {
			t.Fatalf("expected only verify-save usage, got exit %d, %q, %q", code, &out, &diagnostics)
		}
	}
}

func TestVerifySaveDistinguishesConflictFromUnavailableEvidence(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{storageformat.ErrDestinationDiffers, "destination differs from the verified version"},
		{storageformat.ErrPublicationUncertain, "save remains unconfirmed"},
		{errors.Join(storageformat.ErrPublicationUncertain, lan.ErrReadDenied), "the provider denied the read"},
		{errors.Join(storageformat.ErrPublicationUncertain, lan.ErrCatalogDeniedWithoutContent), "save remains unconfirmed (the provider denied the read and sent 0 catalog content bytes)"},
		{lan.ErrProviderIdentity, "the provider identity differs"},
	} {
		err := verifySaveResult(tc.err)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("result for %v: %v", tc.err, err)
		}
		if strings.Contains(err.Error(), "0 catalog content bytes") != errors.Is(tc.err, lan.ErrCatalogDeniedWithoutContent) {
			t.Fatalf("incorrect catalog byte evidence for %v: %v", tc.err, err)
		}
	}
}

func TestVerifySaveReportsFullComparisonWrite(t *testing.T) {
	native := &os.PathError{Op: "write", Path: "private-synthetic-path", Err: syscall.ENOSPC}
	result := verifySaveResult(errors.Join(storageformat.ErrPublicationUncertain, &storageformat.StagingWriteError{Err: native}))
	want := "save remains unconfirmed (could not write the comparison file: " + syscall.ENOSPC.Error() + ")"
	if result == nil || result.Error() != want || !errors.Is(result, syscall.ENOSPC) {
		t.Fatalf("expected a path-free local write diagnostic, got %v", result)
	}
	// A full volume during any other operation does not establish that a
	// verified block reached the comparison file.
	if result := verifySaveResult(native); result == nil || strings.Contains(result.Error(), "write the comparison file") {
		t.Fatalf("unclassified error misreported as a comparison write: %v", result)
	}
}

func TestRestoreStateAfterSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		keep bool
	}{
		{"confirmed", nil, false},
		{"denied", lan.ErrReadDenied, false},
		{"uncertain", errors.Join(storageformat.ErrPublicationUncertain, errors.New("sync failed")), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			record := filepath.Join(state, "restore-v1")
			if err := os.WriteFile(record, []byte("synthetic restore record"), 0600); err != nil {
				t.Fatal(err)
			}
			err := finishRestore(state, tc.err, io.Discard)
			if (err == nil) != (tc.err == nil) {
				t.Fatal("only a confirmed save should report success")
			}
			if tc.keep {
				if _, statErr := os.Stat(record); statErr != nil || !strings.Contains(err.Error(), filepath.Base(state)) {
					t.Fatal("an uncertain save must retain and identify its record")
				}
			} else if _, statErr := os.Stat(state); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("attempt directory still exists: %v", statErr)
			}
		})
	}
}
