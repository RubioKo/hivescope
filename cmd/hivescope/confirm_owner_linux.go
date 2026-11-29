// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/RubioKo/hivescope/internal/storageformat"
	"golang.org/x/sys/unix"
)

var (
	errOwnerFingerprint           = errors.New("provider fingerprint does not match the trusted fingerprint")
	errReturnedTerms              = errors.New("the provider returned different enrollment terms")
	errOwnerConfirmationConflict  = errors.New("the existing confirmation is invalid or belongs to a different provider or store")
	errOwnerConfirmationUncertain = errors.New("could not confirm the final save; retry with the same provider record and trusted fingerprint")
)

func confirmOwner(profilePath, providerRecordPath string, fingerprint [32]byte) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return confirmOwnerAgreement(ctx, profilePath, providerRecordPath, fingerprint, verifyOwnerKeys)
}

func confirmOwnerAgreement(ctx context.Context, profilePath, providerRecordPath string, fingerprint [32]byte,
	verifyKeys func(context.Context, providerProfile) error) error {
	dir, err := os.OpenFile(filepath.Clean(profilePath), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return errors.New("cannot open the owner's private profile")
	}
	defer dir.Close()
	owner, err := readPrivateEnrollment(int(dir.Fd()), "owner.json", false)
	if err != nil {
		return errors.New("cannot read the original enrollment in the owner's private profile")
	}
	provider, err := readPublicEnrollment(providerRecordPath, true)
	if err != nil {
		return errors.New("cannot read the returned public provider record")
	}
	key := provider.agreement.ProviderKey
	if provider.storeID == [32]byte{} || !storageformat.ValidEd25519Key(key[:]) ||
		key == owner.agreement.AuthorityKey || key == owner.uploader {
		return errors.New("invalid provider public key or store identifier")
	}
	if sha256.Sum256(key[:]) != fingerprint {
		return errOwnerFingerprint
	}
	expected := owner
	expected.storeID, expected.agreement.ProviderKey = provider.storeID, key
	if provider != expected {
		return errReturnedTerms
	}
	if err := verifyKeys(ctx, owner); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publishOwnerConfirmation(dir, provider)
}

const confirmedRecord = "confirmed.json"

func publishOwnerConfirmation(dir *os.File, record providerProfile) error {
	dirfd := int(dir.Fd())
	var st unix.Stat_t
	err := unix.Fstatat(dirfd, confirmedRecord, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		// Retrying a published confirmation needs no additional disk space.
		return verifySavedConfirmation(dir, record)
	}
	if !errors.Is(err, unix.ENOENT) {
		return errOwnerConfirmationConflict
	}
	data, err := encodeEnrollment(record, true)
	if err != nil {
		return errors.New("could not encode provider confirmation")
	}
	err = writeNewPrivateFile(dir, confirmedRecord, data)
	if errors.Is(err, unix.EEXIST) {
		return verifySavedConfirmation(dir, record)
	}
	if errors.Is(err, errPrivatePublicationUncertain) {
		return errOwnerConfirmationUncertain
	}
	return err
}

var errPrivatePublicationUncertain = errors.New("file published but its final save could not be confirmed")

// Stage privately and publish exactly once, including when a destination races us.
func writeNewPrivateFile(dir *os.File, name string, data []byte) error {
	dirfd := int(dir.Fd())
	fd, err := unix.Openat(dirfd, ".", unix.O_TMPFILE|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if err != nil {
		return errors.New("could not stage the file; the filesystem must support unnamed temporary files")
	}
	file := os.NewFile(uintptr(fd), name)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err != nil {
		file.Close()
		return errors.New("could not persist the staged file")
	}
	// The link is the single publication point. Two processes may prepare
	// different records, but only the first can acquire the final name.
	err = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), dirfd, name, unix.AT_SYMLINK_FOLLOW)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if err := dir.Sync(); err != nil || closeErr != nil {
		return errPrivatePublicationUncertain
	}
	return nil
}

func verifySavedConfirmation(dir *os.File, record providerProfile) error {
	previous, err := readPrivateEnrollment(int(dir.Fd()), confirmedRecord, true)
	if err != nil || previous != record {
		return errOwnerConfirmationConflict
	}
	// The earlier writer may have lost its reply before the directory sync.
	if dir.Sync() != nil {
		return errOwnerConfirmationUncertain
	}
	return nil
}
