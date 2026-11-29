// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"golang.org/x/sys/unix"
)

func ownerSnapshot(profile string, endpoint netip.AddrPort, source, output string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.OpenFile(filepath.Clean(profile), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return errors.New("cannot open the confirmed owner profile")
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("the owner profile is busy; retry when the other operation finishes")
	}
	defer unix.Flock(int(dir.Fd()), unix.LOCK_UN)
	owner, p, err := readConfirmedOwner(dir)
	if err != nil {
		return err
	}
	if err := verifyOwnerKeys(ctx, owner); err != nil {
		return err
	}
	if output == "" {
		if err := snapshotReader(ctx, dir, p, nil); err != nil {
			return err
		}
	}
	var keys [64]byte
	defer clear(keys[:])
	spool, err := openSpoolEntry(dir, firstSnapshot, true)
	if err == nil && source != "" {
		spool.Close()
		return errors.New("this profile already has its first snapshot; use backup --resume to deliver that version")
	}
	if err != nil && (!errors.Is(err, unix.ENOENT) || source == "") {
		return errors.New("cannot open the private first snapshot; prepare it with backup --source first")
	}
	if spool != nil {
		defer spool.Close()
	}
	if err := snapshotKeys(ctx, p, source != "", &keys); err != nil {
		return err
	}
	if source != "" {
		if err := prepareSnapshot(ctx, dir, p, source, &keys); err != nil {
			return err
		}
		spool, err = openSpoolEntry(dir, firstSnapshot, true)
		if err != nil {
			return err
		}
		defer spool.Close()
	}
	// A prior process may have completed the rename but missed its final sync.
	if err := dir.Sync(); err != nil {
		return errors.New("could not confirm local publication of the first snapshot")
	}
	saved, err := readSavedSnapshot(spool, p, &keys)
	clear(keys[:])
	if err != nil {
		return err
	}
	defer clear(saved.scope.FolderReadKey[:])
	if output != "" {
		return exportSnapshot(ctx, dir, spool, p, saved, endpoint, output)
	}

	object, err := openSnapshotObject(spool, saved.entry)
	if err != nil {
		return err
	}
	defer object.Close()
	path, err := profileDirectoryName(spool)
	if err != nil {
		return err
	}
	uploader, err := snapshotUploader(ctx, owner)
	if err != nil {
		return err
	}
	defer clearProviderIdentity(uploader)
	err = lan.PublishSnapshot(ctx, endpoint, p.agreement, uploader, saved.manifest, object, bytes.NewReader(saved.catalog), path)
	if err != nil {
		return fmt.Errorf("snapshot kept locally, storage unconfirmed: %w", err)
	}
	return nil
}

// Export is offline. The provider receipt identifies the confirmed snapshot,
// and the owner's reader key must still match the original signed grant.
func exportSnapshot(ctx context.Context, owner, spool *os.File, p providerProfile, saved *savedSnapshot, endpoint netip.AddrPort, output string) error {
	fingerprint := sha256.Sum256(saved.manifest[:])
	receipt, err := readSpoolBytes(spool, hex.EncodeToString(fingerprint[:])+".receipt", 132)
	if err != nil || len(receipt) != 132 ||
		grantstore.VerifyUploadReceipt([132]byte(receipt), p.agreement.ProviderKey, fingerprint, p.agreement.Expiry.Unix()) != nil {
		return errors.New("a verified storage receipt is required; run backup --resume before exporting")
	}
	parent, name, err := exportDirectory(output)
	if err != nil {
		return err
	}
	defer parent.Close()
	phrase, err := newExportPassphrase("Recovery package passphrase: ")
	if err != nil {
		return err
	}
	defer clear(phrase)
	var encrypted []byte
	err = snapshotReader(ctx, owner, p, func(seed []byte) error {
		pkg := storageformat.RecoveryPackage{Catalog: saved.scope, Generation: 1,
			ProviderKey: p.agreement.ProviderKey, Endpoint: endpoint, RecoverySeed: [32]byte(seed)}
		defer clear(pkg.RecoverySeed[:])
		defer clear(pkg.Catalog.FolderReadKey[:])
		var sealErr error
		encrypted, sealErr = storageformat.SealRecoveryPackage(&pkg, phrase)
		return sealErr
	})
	clear(phrase)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = writeNewPrivateFile(parent, name, encrypted)
	if errors.Is(err, unix.EEXIST) {
		return errors.New("recovery package destination already exists; choose a new filename")
	}
	return err
}
