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
		{[]string{"export-authority", "--profile", "owner"}, exportAuthorityUsage},
		{[]string{"export-grant", "--profile", "provider"}, exportGrantUsage},
		{[]string{"export-grant", "--output", "provider.grant"}, exportGrantUsage},
		{[]string{"export-grant", "--profile", "provider", "--output", "provider.grant", "--provider", "127.0.0.1:4001"}, exportGrantUsage},
		{[]string{"backup", "--profile", "owner", "--provider", "127.0.0.1:4001"}, backupUsage},
		{[]string{"backup", "--profile", "owner", "--provider", "127.0.0.1:4001", "--source", "file", "--resume"}, backupUsage},
		{[]string{"export-recovery", "--profile", "owner", "--provider", "127.0.0.1:4001"}, exportRecoveryUsage},
		{[]string{"grant-read", "--profile", "owner"}, grantReadUsage},
		{[]string{"grant-read", "--provider", "127.0.0.1:4001"}, grantReadUsage},
		{[]string{"grant-read", "--profile", "owner", "--provider", "0.0.0.0:4001"}, grantReadUsage},
		{[]string{"grant-read", "--profile", "owner", "--provider", "127.0.0.1:4001", "--generation", "2"}, grantReadUsage},
		{[]string{"export-authority", "--profile", "owner", "--output", "backup", "--passphrase", "example"}, exportAuthorityUsage},
		{[]string{"restore-authority", "--profile", "new", "--backup", "backup"}, restoreAuthorityUsage},
		{[]string{"revoke-access", "--profile", "new", "--provider", "127.0.0.1:5000", "--owner-grant", "grant"}, revokeAccessUsage},
		{[]string{"revoke-access", "--profile", "new", "--provider", "0.0.0.0:5000", "--owner-grant", "grant", "--provider-grant", "other"}, revokeAccessUsage},
	} {
		var out, diag bytes.Buffer
		if run(tc.args, &out, &diag) != 2 || out.Len() != 0 || diag.String() != tc.help+"\n" {
			t.Errorf("expected only usage for invalid %s invocation", tc.args[0])
		}
	}
}
