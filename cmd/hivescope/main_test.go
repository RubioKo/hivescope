// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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
