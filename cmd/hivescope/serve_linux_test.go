// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestProviderProfileRejectsUnsafeEnrollment(t *testing.T) {
	record := `{"version":1,"store_id":"KEY","provider_key":"KEY","authority_key":"KEY","uploader_key":"KEY","folder_id":"ID","agreement_id":"ID","start":"2026-01-01T00:00:00Z","expiry":"2030-01-01T00:00:00Z"}`
	record = strings.NewReplacer("KEY", strings.Repeat("ab", 32), "ID", strings.Repeat("cd", 16)).Replace(record)
	for _, test := range []string{"private", "shared directory", "shared record", "hardlink", "symlink", "fifo", "too large"} {
		t.Run(test, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "provider.json")
			if err := os.WriteFile(path, []byte(record), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch test {
			case "shared directory":
				err = os.Chmod(root, 0755)
			case "shared record":
				err = os.Chmod(path, 0644)
			case "hardlink":
				err = os.Link(path, path+".link")
			case "symlink", "fifo":
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if test == "symlink" {
					err = os.Symlink(path+".old", path)
				} else {
					err = unix.Mkfifo(path, 0600)
				}
			case "too large":
				err = os.WriteFile(path, []byte(record+strings.Repeat(" ", 4096)), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			dir, _, err := openProfile(root)
			if dir != nil {
				dir.Close()
			}
			if (err == nil) != (test == "private") {
				t.Fatalf("opening %s profile returned %v", test, err)
			}
		})
	}
}
