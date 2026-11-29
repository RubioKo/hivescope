// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/RubioKo/hivescope/internal/lan"
	"golang.org/x/sys/unix"
)

const firstReadGrantFile = "first-read.grant"

var errFirstReader = errors.New("cannot verify the first reader in the original owner's unlocked GNOME login keyring")

func grantRead(path string, endpoint netip.AddrPort) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.OpenFile(filepath.Clean(path), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return errors.New("cannot open the original owner profile")
	}
	defer dir.Close()
	return issueFirstReadGrant(ctx, dir, withOwnerAuthority, firstReaderKey, deliverGrant(endpoint))
}

func issueFirstReadGrant(ctx context.Context, dir *os.File,
	unlock func(context.Context, providerProfile, func([]byte) error) error,
	readerKey func(context.Context, providerProfile, bool) ([32]byte, error),
	submit func(context.Context, [32]byte, []byte) ([32]byte, error)) error {
	fd := int(dir.Fd())
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("cannot lock the owner profile: %w", err)
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	owner, p, err := readConfirmedOwner(dir)
	if err != nil {
		return err
	}
	record, err := readSignedGrantFile(fd, firstReadGrantFile, true)
	if err != nil {
		return fmt.Errorf("cannot read the saved first grant: %w", err)
	}
	fresh := record == nil
	err = unlock(ctx, owner, func(seed []byte) error {
		reader, err := readerKey(ctx, p, fresh)
		if err != nil {
			return err
		}
		if reader == p.uploader {
			return errors.New("the recovery key must be independent of the uploader")
		}
		if !fresh {
			return p.agreement.VerifyFirstReadGrant(record, reader)
		}
		if len(seed) != ed25519.SeedSize {
			return errOwnerKeys
		}
		record, err = p.agreement.SignFirstReadGrant(reader, [ed25519.SeedSize]byte(seed))
		return err
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if fresh {
		if err := writeNewPrivateFile(dir, firstReadGrantFile, record); err != nil {
			return fmt.Errorf("could not confirm the local save of the first grant; retry from this profile: %w", err)
		}
	} else if err := dir.Sync(); err != nil {
		// A previous publication may have linked the name but lost its final sync.
		return fmt.Errorf("could not confirm the saved first grant: %w", err)
	}
	digest := sha256.Sum256(record)
	ack, err := submit(ctx, p.agreement.ProviderKey, record)
	if errors.Is(err, lan.ErrGrantConflict) {
		return fmt.Errorf("provider has a conflicting or later grant; keep first-read.grant and reconcile the signed records: %w", err)
	}
	if err == nil && ack != digest {
		err = errors.New("provider did not acknowledge the exact signed grant")
	}
	if err != nil {
		return fmt.Errorf("first read grant saved, confirmation pending; retry from this profile: %w", err)
	}
	return nil
}

// A keyring commit can precede a crash or a failed file publication. Load the
// original seed on retry. Only an explicitly empty lookup permits creation.
func firstReaderKey(ctx context.Context, p providerProfile, allowCreate bool) ([32]byte, error) {
	var zero [32]byte
	item := firstReaderItem(p)
	var encoded [2 * boundSeedSize]byte
	defer clear(encoded[:])
	err := accessVault(ctx, item, encoded[:], vaultFind)
	if errors.Is(err, errVaultMissing) && allowCreate {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return zero, err
		}
		defer clear(private)
		if err := encodeBoundSeed(p, private[:ed25519.SeedSize], encoded[:]); err != nil {
			return zero, err
		}
		if err := accessVault(ctx, item, encoded[:], vaultCreate); err != nil {
			return zero, err
		}
		clear(encoded[:])
		if err := accessVault(ctx, item, encoded[:], vaultLoad); err != nil {
			return zero, errVaultWriteUncertain
		}
		stored, err := firstReaderPublicKey(p, encoded[:])
		if err != nil || stored != [32]byte(public) {
			return zero, errVaultWriteUncertain
		}
		return stored, nil
	}
	if err != nil {
		if errors.Is(err, errVaultMissing) {
			return zero, errors.New("the saved first grant requires the original reader key in the owner's keyring")
		}
		return zero, err
	}
	return firstReaderPublicKey(p, encoded[:])
}

func firstReaderItem(p providerProfile) keyringItem {
	return keyringItem{"first-reader", hex.EncodeToString(p.agreement.AgreementID[:]), "HiveScope first reader", errFirstReader}
}

func firstReaderPublicKey(p providerProfile, encoded []byte) ([32]byte, error) {
	var record [boundSeedSize]byte
	defer clear(record[:])
	if !decodeBoundSeed(p, encoded, &record) {
		return [32]byte{}, errFirstReader
	}
	private := ed25519.NewKeyFromSeed(record[sha256.Size:])
	defer clear(private)
	return [32]byte(private[ed25519.SeedSize:]), nil
}
