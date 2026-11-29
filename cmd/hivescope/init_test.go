// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestInitProviderUsage(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if run([]string{"--help"}, &out, &diagnostics) != 0 || !strings.Contains(out.String(), initUsage) {
		t.Fatal("top-level help must list init-provider")
	}
	for _, args := range [][]string{
		{"init-provider"}, {"init-provider", "--profile", "new"}, {"init-provider", "--enrollment", "public"},
		{"init-provider", "--profile", "new", "--enrollment", "public", "--seed", "sensitive"},
	} {
		out.Reset()
		diagnostics.Reset()
		if run(args, &out, &diagnostics) != 2 || out.Len() != 0 || diagnostics.String() != initUsage+"\n" {
			t.Fatal("invalid options must print only init-provider usage")
		}
	}
}

func TestOwnerEnrollmentCannotSupplyProviderIdentity(t *testing.T) {
	key := strings.Repeat("ab", 32)
	id := strings.Repeat("cd", 16)
	public := `{"version":1,"authority_key":"` + key + `","uploader_key":"` + key + `","folder_id":"` + id + `","agreement_id":"` + id +
		`","start":"2026-01-01T00:00:00Z","expiry":"2027-01-01T00:00:00Z"}`
	if _, err := decodeEnrollment([]byte(public), false); err != nil {
		t.Fatal("public enrollment fields should parse")
	}
	for _, field := range []string{"provider_key", "store_id", "provider_seed", "authority_key"} {
		bad := strings.Replace(public, "{", `{"`+field+`":"`+key+`",`, 1)
		if _, err := decodeEnrollment([]byte(bad), false); err == nil {
			t.Errorf("unexpected or duplicate field %s accepted", field)
		}
	}
}
