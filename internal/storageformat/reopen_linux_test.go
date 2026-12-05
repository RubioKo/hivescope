// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android

package storageformat

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"golang.org/x/sys/unix"
)

func TestStagingWriteIdentifiesOnlyLocalSpaceFailure(t *testing.T) {
	snapshot, sealed := publicationVector(t)
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	var writeErr *StagingWriteError
	err = snapshot.decryptObject(bytes.NewReader(sealed), full)
	if !errors.As(err, &writeErr) || !errors.Is(writeErr, unix.ENOSPC) {
		t.Fatalf("local write to the full device: %v", err)
	}
	err = snapshot.decryptObject(iotest.ErrReader(unix.ENOSPC), full)
	if !errors.Is(err, unix.ENOSPC) || errors.As(err, &writeErr) {
		t.Fatalf("read failure mislabeled as a staging write: %v", err)
	}
}

func TestCLIReopenRequiresPrivateSiblingAttempt(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openPublishDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	state, err := PrepareNewRestore(filepath.Join(root, "result"))
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := openRestoreAttempt(state, dir); err != nil {
		t.Fatal(err)
	} else if err := opened.close(); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, attemptPrefix+"alias")
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), filepath.Base(state))
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, alias, other} {
		if opened, err := openRestoreAttempt(path, dir); err == nil {
			opened.close()
			t.Fatalf("unexpected attempt accepted: %s", path)
		}
	}
	if err := os.Chmod(state, 0755); err != nil {
		t.Fatal(err)
	}
	if opened, err := openRestoreAttempt(state, dir); err == nil {
		opened.close()
		t.Fatal("accepted shared state for staging the verified plaintext")
	}
}

func TestComparedFileRejectsSpecialEntries(t *testing.T) {
	parent := t.TempDir()
	dir, err := openPublishDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.WriteFile(filepath.Join(parent, "real"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(parent, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(parent, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "fifo"} {
		if f, err := openComparedFile(dir, name); err == nil {
			f.Close()
			t.Errorf("opened %s for comparison", name)
		}
	}
}

func TestComparedFileDetectsConcurrentEditAndReplacement(t *testing.T) {
	parent := t.TempDir()
	dir, err := openPublishDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	path := filepath.Join(parent, "chosen")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openComparedFile(dir, "chosen")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("longer"), 0600); err != nil {
		t.Fatal(err)
	}
	if stable, err := comparedFileUnchanged(dir, "chosen", before); stable || err != nil {
		t.Fatalf("after in-place edit: stable=%t err=%v", stable, err)
	}

	before, err = f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(parent, "new")
	if err := os.WriteFile(replacement, []byte("longer"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if stable, err := comparedFileUnchanged(dir, "chosen", before); stable || err != nil {
		t.Fatalf("after replacing name with identical bytes: stable=%t err=%v", stable, err)
	}
}
