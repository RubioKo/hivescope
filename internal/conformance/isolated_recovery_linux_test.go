// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package conformance

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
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
	case "owner", "quota-owner":
		runIsolatedOwner(t, role)
	case "reservation-race-owner":
		runIsolatedReservationOwner(t)
	case "last-space-provider", "last-space-reopened-provider":
		runLastSpaceProvider(t, role)
	case "expiry-writer":
		requireExpiredReservationDenied(t)
	case "revoking-owner", "initialized-owner", "stale-grant-owner":
		runIsolatedRevokingOwner(t, role)
	case "provider", "reopened-provider", "revoked-provider", "disconnecting-provider",
		"quota-staging-provider", "quota-reduced-provider", "quota-restored-provider", "last-space-recovery-provider":
		runIsolatedProvider(t, role)
	case "replacement", "expiry-reader":
		runIsolatedReplacement(t, role)
	case "unconfirmed-save":
		stopAfterPublication(t)
	default:
		t.Fatal("unknown recovery role")
	}
}

// End this replacement process after an authentic LAN restore, before the
// success message or intent cleanup. This models lost confirmation; the
// filesystem itself is not made to fail its final directory sync.
func stopAfterPublication(t *testing.T) {
	t.Helper()
	file, err := os.Open("snapshot.hsrp")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	passphrase := isolatedPassphrase(t, bufio.NewReader(os.Stdin))
	defer clear(passphrase)
	err = storageformat.WithRecoveryPackage(file, passphrase, func(pkg *storageformat.RecoveryPackage) error {
		device, _, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return err
		}
		const destination = "unconfirmed.bin"
		state, err := storageformat.PrepareNewRestore(destination)
		if err != nil {
			return err
		}
		return lan.RecoverFileTo(t.Context(), pkg, device, destination, false, state)
	})
	if err != nil {
		t.Fatal(err)
	}
	os.Exit(75) // expected by the observer only at this point
}

func isolatedPassphrase(t *testing.T, input *bufio.Reader) []byte {
	t.Helper()
	line, err := input.ReadSlice('\n')
	if err != nil || len(line) < 2 || len(line) > 257 {
		t.Fatal("expected one bounded passphrase line on standard input")
	}
	return bytes.Clone(line[:len(line)-1])
}

func readObserverSignal(input *bufio.Reader, expected string) error {
	line, err := input.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("waiting for observer signal %q: %w", expected, err)
	}
	if string(line) != expected {
		return fmt.Errorf("expected observer signal %q", expected)
	}
	return nil
}

func runIsolatedReplacement(t *testing.T, role string) {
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
	input := bufio.NewReader(os.Stdin)
	passphrase := isolatedPassphrase(t, input)
	defer clear(passphrase)
	err = storageformat.WithRecoveryPackage(export, passphrase, func(pkg *storageformat.RecoveryPackage) error {
		device, public, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.Mkdir("restore-state", 0700); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		// Retain a verified catalog so the object can be requested directly
		// even when the next catalog read is denied.
		snapshot, err := lan.ReadCatalog(ctx, pkg, device)
		if err != nil {
			return err
		}
		const destination = "restored.bin"
		if err := lan.RecoverFileTo(ctx, pkg, device, destination, false, "restore-state"); err != nil {
			return err
		}
		original, err := os.Open(destination)
		if err != nil {
			return err
		}
		defer original.Close()
		before, err := original.Stat()
		if err != nil {
			return err
		}
		fmt.Println("HiveScope replacement recovered")
		raw, err := public.Raw()
		if err != nil {
			return err
		}
		key := ed25519.NewKeyFromSeed(pkg.RecoverySeed[:])
		defer clear(key)
		client := loopbackRead{pkg: pkg, device: device, deviceKey: [32]byte(raw), recovery: key}
		expected := "revoked\n"
		if role == "expiry-reader" {
			if err := recoverAfterClockCorrection(t, ctx, input, &client, snapshot); err != nil {
				return err
			}
			expected = "closed\n"
		}
		if err := readObserverSignal(input, expected); err != nil {
			return err
		}
		assertOldReadsDenied(t, ctx, &client, snapshot)
		err = lan.RecoverFileTo(ctx, pkg, device, destination, true, "restore-state")
		if !errors.Is(err, lan.ErrReadDenied) {
			return fmt.Errorf("expected provider denial when restoring over the existing copy, got %v", err)
		}
		after, err := os.Stat(destination)
		if err != nil {
			return err
		}
		if !os.SameFile(before, after) {
			return errors.New("denied recovery replaced the saved file")
		}
		if role == "expiry-reader" {
			fmt.Println("Agreement closed: catalog and object denied with zero content bytes.")
			if err := readObserverSignal(input, "restarted\n"); err != nil {
				return err
			}
			assertOldReadsDenied(t, ctx, &client, snapshot)
			fmt.Println("Restarted provider: catalog and object denied with zero content bytes after clock rollback.")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func recoverAfterClockCorrection(t *testing.T, ctx context.Context, input *bufio.Reader, client *loopbackRead, snapshot *storageformat.Snapshot) error {
	t.Helper()
	if err := readObserverSignal(input, "clock-jump\n"); err != nil {
		return err
	}
	assertEmptyReadErrors(t, ctx, client, snapshot, 7) // UNAVAILABLE
	fmt.Println("Clock jump: catalog and object UNAVAILABLE with zero content bytes.")
	if err := readObserverSignal(input, "clock-corrected\n"); err != nil {
		return err
	}
	const destination = "after-clock-correction.bin"
	state, err := storageformat.PrepareNewRestore(destination)
	if err != nil {
		return err
	}
	if err := lan.RecoverFileTo(ctx, client.pkg, client.device, destination, false, state); err != nil {
		return err
	}
	if err := storageformat.DiscardRestoreState(state); err != nil {
		return err
	}
	fmt.Println("HiveScope replacement recovered after clock correction")
	return nil
}
