// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/RubioKo/hivescope/internal/grantstore"
	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"golang.org/x/sys/unix"
)

const pendingPrefix = ".hivescope-init-"

var (
	errOwnerEnrollment = errors.New("invalid public enrollment; check the seven fields, independent public keys and UTC agreement dates")
	errInitLocation    = errors.New("choose a new profile name under an existing directory you own that other accounts cannot modify")
	errInitPending     = errors.New("could not confirm initialization; keep the .hivescope-init-* directory, unlock the original keyring and retry with the same enrollment")
	errInitExists      = errors.New("profile destination already exists; use serve for a prepared profile")
)

func initProvider(path, enrollment string) ([32]byte, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	owner, err := readOwnerEnrollment(enrollment)
	if err != nil {
		return [32]byte{}, err
	}
	return initializeProfile(ctx, path, owner, storeNewProviderIdentity, func(ctx context.Context, pin [32]byte) error {
		identity, err := loadProviderIdentity(ctx, pin)
		clearProviderIdentity(identity)
		return err
	})
}

func readOwnerEnrollment(path string) (providerProfile, error) {
	file, err := os.OpenFile(path, packageReadFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return providerProfile{}, errOwnerEnrollment
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return providerProfile{}, errOwnerEnrollment
	}
	p, err := readProfileJSON(file, false)
	if err != nil || p.agreement.Start.IsZero() || p.agreement.AuthorityKey == p.uploader ||
		!storageformat.ValidEd25519Key(p.agreement.AuthorityKey[:]) || !storageformat.ValidEd25519Key(p.uploader[:]) {
		return providerProfile{}, errOwnerEnrollment
	}
	return p, nil
}

func initializeProfile(ctx context.Context, path string, owner providerProfile,
	save func(context.Context, [32]byte, []byte) error, verify func(context.Context, [32]byte) error) ([32]byte, error) {
	var zero [32]byte
	dest, err := filepath.Abs(path)
	if err != nil {
		return zero, errInitLocation
	}
	name := filepath.Base(dest)
	if dest == "/" || strings.HasPrefix(name, pendingPrefix) {
		return zero, errInitLocation
	}
	parent, err := os.OpenFile(filepath.Dir(dest), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return zero, errInitLocation
	}
	defer parent.Close()
	pfd := int(parent.Fd())
	var st unix.Stat_t
	if unix.Fstat(pfd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return zero, errInitLocation
	}
	// Serialize creation, reconciliation and cleanup of private staging names
	// in this parent. No lock file (or directory) is left at the destination.
	if unix.Flock(pfd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return zero, errors.New("another initialization is using the parent directory; retry when it finishes")
	}
	err = unix.Fstatat(pfd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return zero, errInitExists
	}
	if !errors.Is(err, unix.ENOENT) {
		return zero, errInitLocation
	}
	stage := fmt.Sprintf("%s%x", pendingPrefix, sha256.Sum256([]byte(name)))
	err = unix.Mkdirat(pfd, stage, 0700)
	fresh := err == nil
	if !fresh && !errors.Is(err, unix.EEXIST) {
		return zero, errInitLocation
	}
	fd, err := unix.Openat(pfd, stage, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return zero, errInitPending
	}
	dir := os.NewFile(uintptr(fd), stage)
	defer dir.Close()
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		return zero, errInitPending
	}
	stagePath, err := profileDirectoryName(dir)
	if err != nil {
		return zero, errInitPending
	}

	var profile providerProfile
	if fresh {
		// Once the keyring might have committed, retain the original directory
		// and pin so a lost acknowledgement never creates a second identity.
		if parent.Sync() != nil {
			err = errors.New("could not persist the staging directory")
		} else {
			profile, err = createStagedProvider(ctx, dir, stagePath, owner, save)
		}
		if err != nil {
			if errors.Is(err, errProviderIdentityWriteUncertain) {
				return zero, errInitPending
			}
			// Only a directory created by this invocation can be discarded.
			// Check its inode again while holding the parent lock.
			if !sameStage(pfd, stage, st) || os.RemoveAll(fmt.Sprintf("/proc/self/fd/%d/%s", pfd, stage)) != nil || parent.Sync() != nil {
				return zero, errInitPending
			}
			return zero, err
		}
	} else {
		profile, err = readLocalProfile(fd, "provider.json")
		if err != nil {
			return zero, errInitPending
		}
		terms := profile
		terms.storeID, terms.agreement.ProviderKey = zero, zero
		if terms != owner {
			return zero, errors.New("pending initialization belongs to a different enrollment; keep its original files")
		}
		if err = verify(ctx, profile.agreement.ProviderKey); err != nil {
			return zero, errInitPending
		}
		provider, err := lan.OpenRecoveryProvider(filepath.Join(stagePath, "store"), profile.storeID, profile.agreement, profile.uploader)
		if err != nil || provider.Close() != nil {
			return zero, errInitPending
		}
	}
	// Renaming the whole directory preserves the inode to which SQLite is
	// bound. An unrelated file created at the requested name always wins.
	if ctx.Err() != nil || !sameStage(pfd, stage, st) || unix.Renameat2(pfd, stage, pfd, name, unix.RENAME_NOREPLACE) != nil {
		return zero, errInitPending
	}
	if parent.Sync() != nil {
		return zero, errors.New("profile published but the final directory sync failed; keep it and check the local filesystem before using serve")
	}
	return profile.agreement.ProviderKey, nil
}

func sameStage(parent int, name string, held unix.Stat_t) bool {
	var named unix.Stat_t
	return unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && named.Dev == held.Dev && named.Ino == held.Ino
}

func createStagedProvider(ctx context.Context, dir *os.File, path string, profile providerProfile,
	save func(context.Context, [32]byte, []byte) error) (providerProfile, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return profile, errors.New("could not generate provider identity")
	}
	defer clear(private)
	profile.agreement.ProviderKey = [32]byte(public)
	rand.Read(profile.storeID[:])
	provider, err := lan.CreateUploadProvider(filepath.Join(path, "store"), profile.storeID, profile.agreement, profile.uploader, grantstore.UploadLimits{})
	if err != nil || provider.Close() != nil {
		return profile, errors.New("could not prepare the empty provider store")
	}

	a := profile.agreement
	record := map[string]any{
		"version": 1, "store_id": hex.EncodeToString(profile.storeID[:]),
		"provider_key": hex.EncodeToString(a.ProviderKey[:]), "authority_key": hex.EncodeToString(a.AuthorityKey[:]),
		"uploader_key": hex.EncodeToString(profile.uploader[:]), "folder_id": hex.EncodeToString(a.FolderID[:]),
		"agreement_id": hex.EncodeToString(a.AgreementID[:]), "start": a.Start.Format(time.RFC3339Nano), "expiry": a.Expiry.Format(time.RFC3339Nano),
	}
	fd, err := unix.Openat(int(dir.Fd()), "provider.json", unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return profile, errors.New("could not create provider.json")
	}
	file := os.NewFile(uintptr(fd), "provider.json")
	if err := errors.Join(json.NewEncoder(file).Encode(record), file.Sync(), file.Close(), dir.Sync()); err != nil {
		return profile, errors.New("could not persist the provider enrollment")
	}
	if err := ctx.Err(); err != nil {
		return profile, err
	}
	// The first 32 bytes are the seed. Using the slice avoids making a
	// second long-lived private-key allocation.
	return profile, save(ctx, a.ProviderKey, private[:ed25519.SeedSize])
}
