// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android

package storageformat

import "testing"

func TestPrivateRestoreDirectoryMode(t *testing.T) {
	dir, err := openPublishDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.Chmod(0700); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateRestoreDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := dir.Chmod(0710); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateRestoreDir(dir); err == nil {
		t.Fatal("accepted a destination folder that permits group access")
	}
}
