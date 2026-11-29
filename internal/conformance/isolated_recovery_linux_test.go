// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
)

// The shell observer launches one role per process with a private working
// directory. A normal go test has neither the role identity nor its inputs.
func TestIsolatedRecoveryRole(t *testing.T) {
	role := os.Getenv("HIVESCOPE_RECOVERY_ROLE")
	if role == "" {
		t.Skip("run bash scripts/test-recovery-processes.sh")
	}
	if os.Geteuid() == 0 {
		t.Fatal("recovery roles must run unprivileged")
	}
	switch role {
	case "setup":
		provisionIsolatedPeers(t, "owner", "provider")
	case "owner":
		runIsolatedOwner(t, string(isolatedPassphrase(t)))
	case "provider":
		runIsolatedProvider(t, false)
	case "reopened-provider":
		runIsolatedProvider(t, true)
	case "replacement":
		runIsolatedReplacement(t)
	default:
		t.Fatal("unknown recovery role")
	}
}

func isolatedPassphrase(t *testing.T) []byte {
	t.Helper()
	line, err := io.ReadAll(io.LimitReader(os.Stdin, 258))
	phrase, terminated := bytes.CutSuffix(line, []byte{'\n'})
	if err != nil || !terminated || len(phrase) == 0 || len(phrase) > 256 || bytes.ContainsRune(phrase, '\n') {
		t.Fatal("expected one bounded passphrase line on standard input")
	}
	return phrase
}

func runIsolatedReplacement(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "snapshot.hsrp" || !entries[0].Type().IsRegular() {
		t.Fatal("expected only the encrypted recovery export in the replacement profile")
	}
	for _, private := range []string{
		"../owner/source.bin", "../owner/enrollment.json",
		"../provider/enrollment.json", "../provider/store/grants.sqlite",
		"../observer/reference.bin", "../observer/passphrase",
	} {
		f, err := os.Open(private)
		if err == nil {
			f.Close()
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("expected permission denied opening %s, got %v", private, err)
		}
	}

	export, err := os.Open("snapshot.hsrp")
	if err != nil {
		t.Fatal(err)
	}
	defer export.Close()
	passphrase := isolatedPassphrase(t)
	defer clear(passphrase)
	err = storageformat.WithRecoveryPackage(export, passphrase, func(pkg *storageformat.RecoveryPackage) error {
		device, _, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.Mkdir("restore-state", 0700); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		return lan.RecoverFileTo(ctx, pkg, device, "restored.bin", false, "restore-state")
	})
	if err != nil {
		t.Fatal(err)
	}
}
