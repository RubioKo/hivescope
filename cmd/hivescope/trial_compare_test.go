// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrialCompare(t *testing.T) {
	edge := bytes.Repeat([]byte{0xa7}, 4<<20+1)
	changed := bytes.Clone(edge)
	changed[len(changed)-1] ^= 1
	for _, tc := range []struct {
		name      string
		reference []byte
		recovered []byte
		equal     bool
	}{
		{"empty", nil, nil, true},
		{"five bytes", []byte("hive\n"), []byte("hive\n"), true},
		{"partial final block", edge, edge, true},
		{"last byte differs", edge, changed, false},
		{"missing final byte", edge, edge[:len(edge)-1], false},
		{"unexpected final byte", edge[:len(edge)-1], edge, false},
		{"empty versus nonempty", nil, []byte{0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			reference, recovered := filepath.Join(dir, "reference.bin"), filepath.Join(dir, "copy.bin")
			if err := os.WriteFile(reference, tc.reference, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(recovered, tc.recovered, 0600); err != nil {
				t.Fatal(err)
			}
			var out, diagnostics bytes.Buffer
			code := run([]string{"trial-compare", "--reference", reference, "--recovered", recovered}, &out, &diagnostics)
			if tc.equal {
				if code != 0 || out.String() != fmt.Sprintf("Identical: %d bytes\n", len(tc.reference)) || diagnostics.Len() != 0 {
					t.Fatalf("equal files: exit=%d out=%q err=%q", code, out.String(), diagnostics.String())
				}
			} else if code != 1 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "differ") {
				t.Fatalf("different files: exit=%d out=%q err=%q", code, out.String(), diagnostics.String())
			}
		})
	}
}

func TestTrialCompareRequiresIndependentRegularFiles(t *testing.T) {
	dir := t.TempDir()
	reference := filepath.Join(dir, "private-reference")
	alias := filepath.Join(dir, "second-name")
	if err := os.WriteFile(reference, []byte("hive\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(reference, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{reference, alias, dir, filepath.Join(dir, "missing")} {
		var out, diagnostics bytes.Buffer
		code := run([]string{"trial-compare", "--reference", reference, "--recovered", path}, &out, &diagnostics)
		if code != 1 || out.Len() != 0 || diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), dir) {
			t.Fatalf("invalid comparison: exit=%d out=%q err=%q", code, out.String(), diagnostics.String())
		}
	}
}
