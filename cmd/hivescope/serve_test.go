// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestServeRequiresExplicitListenerAndProfile(t *testing.T) {
	for _, args := range [][]string{
		{"serve"}, {"serve", "--listen", "192.0.2.2:4001"},
		{"serve", "--profile", "private"}, {"serve", "--profile", "private", "--listen", "0.0.0.0:4001"},
		{"serve", "--profile", "private", "--listen", "192.0.2.2:0"},
		{"serve", "--profile", "private", "--listen", "localhost:4001"},
		{"serve", "--profile", "private", "--listen", "[::]:4001"},
		{"serve", "--profile", "private", "--listen", "255.255.255.255:4001"},
		{"serve", "--profile", "private", "--listen", "224.0.0.1:4001"},
		{"serve", "--profile", "private", "--listen", "192.0.2.2:4001", "--seed", "private"},
		{"serve", "--profile", "private", "--listen", "192.0.2.2:4001", "--upload-quota-mib", "-1"},
		{"serve", "--profile", "private", "--listen", "192.0.2.2:4001", "--upload-quota-mib", "17592186044416"},
	} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 || out.Len() != 0 || diag.String() != serveUsage+"\n" {
			t.Errorf("expected usage error, got %d, stdout %q, stderr %q", code, &out, &diag)
		}
	}
}

func TestProviderEnrollmentFields(t *testing.T) {
	id := strings.Repeat("ab", 32)
	shortID := strings.Repeat("cd", 16)
	const expiry = "2030-01-01T00:00:00.987654321Z"
	valid := `{"version":1,"store_id":"` + id + `","provider_key":"` + id + `","authority_key":"` + id +
		`","uploader_key":"` + id + `","folder_id":"` + shortID + `","agreement_id":"` + shortID +
		`","start":"2026-01-01T00:00:00Z","expiry":"` + expiry + `"}`
	p, err := decodeEnrollment([]byte(valid), true)
	if err != nil || p.storeID[31] != 0xab || p.agreement.AgreementID[15] != 0xcd || p.agreement.Expiry.Nanosecond() != 987654321 {
		t.Fatal("lost enrollment data")
	}
	for name, bad := range map[string]string{
		"unknown secret field": strings.Replace(valid, "{", `{"seed":"unused",`, 1),
		"missing":              strings.Replace(valid, `"version":1,`, "", 1),
		"duplicate":            strings.Replace(valid, "{", `{"version":0,`, 1),
		"another version":      strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"wrong field case":     strings.Replace(valid, "store_id", "Store_id", 1),
		"wrong hex case":       strings.Replace(valid, id, strings.ToUpper(id), 1),
		"wrong length":         strings.Replace(valid, id, shortID, 1),
		"non-UTC":              strings.Replace(valid, expiry, "2030-01-01T00:00:00+01:00", 1),
		"expired before start": strings.Replace(valid, "2030", "2025", 1),
		"trailing object":      valid + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeEnrollment([]byte(bad), true); err != errProfile {
				t.Fatal("ambiguous enrollment accepted")
			}
		})
	}
}
