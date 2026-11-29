// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestOwnerCommandsRejectIncompleteInputs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		help string
	}{
		{[]string{"init-owner", "--profile", "owner"}, initOwnerUsage},
		{[]string{"init-owner", "--profile", "owner", "--start", "2030-01-01T00:00:00Z", "--expiry", "2029-01-01T00:00:00Z"}, initOwnerUsage},
		{[]string{"confirm-owner", "--profile", "owner", "--provider", "record"}, confirmOwnerUsage},
		{[]string{"confirm-owner", "--profile", "owner", "--provider", "record", "--fingerprint", strings.Repeat("a", 63)}, confirmOwnerUsage},
		{[]string{"confirm-owner", "--profile", "owner", "--provider", "record", "--fingerprint", strings.Repeat("g", 64)}, confirmOwnerUsage},
	} {
		var out, diag bytes.Buffer
		if run(tc.args, &out, &diag) != 2 || out.Len() != 0 || diag.String() != tc.help+"\n" {
			t.Errorf("expected only usage for invalid %s invocation", tc.args[0])
		}
	}
}
