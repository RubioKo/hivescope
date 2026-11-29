// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android

package conformance

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifySavedFileRequiresReadableIntactVersion(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	checkSavedFileEvidence(t, parent)
}
