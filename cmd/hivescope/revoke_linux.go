// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/libp2p/go-libp2p/core/crypto"
	"golang.org/x/sys/unix"
)

const (
	savedRevocation  = "revocation.bin"
	stagedRevocation = "revocation.next"
)

func revokeAccess(profilePath string, endpoint netip.AddrPort, ownerRecordPath, providerRecordPath string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.OpenFile(filepath.Clean(profilePath), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return errors.New("cannot open the restored administrative profile")
	}
	defer dir.Close()
	p, err := readAdministrativeProfile(dir)
	if err != nil {
		return err
	}
	return revokeWithEvidence(ctx, dir, p, ownerRecordPath, providerRecordPath, withRestoredAuthority, deliverGrant(endpoint))
}

func deliverGrant(endpoint netip.AddrPort) func(context.Context, [32]byte, []byte) ([32]byte, error) {
	return func(ctx context.Context, pin [32]byte, record []byte) ([32]byte, error) {
		device, _, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return [32]byte{}, err
		}
		return lan.SubmitGrantUpdate(ctx, endpoint, pin, device, record)
	}
}

type grantEvidence struct {
	record     []byte
	generation uint64
	revoked    bool
}

// Local evidence is optional, but any existing record must be a privately
// held revocation for this agreement. The operator-supplied files are public.
func readGrantEvidence(a lan.CatalogAgreement, dirfd int, name string, local bool) (grantEvidence, error) {
	record, err := readSignedGrantFile(dirfd, name, local)
	if err != nil || record == nil {
		return grantEvidence{}, err
	}
	generation, revoked, err := a.InspectGrant(record)
	if err != nil {
		return grantEvidence{}, err
	}
	if local && !revoked {
		return grantEvidence{}, errors.New("invalid saved revocation")
	}
	return grantEvidence{record, generation, revoked}, nil
}

func readSignedGrantFile(dirfd int, name string, local bool) ([]byte, error) {
	fd, err := unix.Openat(dirfd, name, packageReadFlags|unix.O_NOFOLLOW, 0)
	if local && errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "signed grant")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG ||
		(local && (st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || st.Nlink != 1)) {
		return nil, errors.New("invalid signed grant file")
	}
	record, err := io.ReadAll(io.LimitReader(f, lan.SignedGrantSize+1))
	if err != nil || len(record) != lan.SignedGrantSize {
		return nil, errors.New("could not read the complete signed grant")
	}
	return record, nil
}

func newestEvidence(records ...grantEvidence) (grantEvidence, error) {
	var latest grantEvidence
	seen := make(map[uint64][]byte)
	for _, r := range records {
		if r.record == nil {
			continue
		}
		if previous, found := seen[r.generation]; found && !bytes.Equal(previous, r.record) {
			return grantEvidence{}, lan.ErrGrantConflict
		}
		seen[r.generation] = r.record
		if r.generation > latest.generation {
			latest = r
		}
	}
	return latest, nil
}

func revokeWithEvidence(ctx context.Context, dir *os.File, p providerProfile, ownerRecordPath, providerRecordPath string,
	unlock func(context.Context, providerProfile, func([]byte) error) error,
	submit func(context.Context, [32]byte, []byte) ([32]byte, error)) error {
	dirfd := int(dir.Fd())
	if err := unix.Flock(dirfd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("cannot lock the administrative profile: %w", err)
	}
	defer unix.Flock(dirfd, unix.LOCK_UN)
	a := p.agreement
	owner, err := readGrantEvidence(a, unix.AT_FDCWD, ownerRecordPath, false)
	if err != nil {
		return fmt.Errorf("invalid owner's signed grant: %w", err)
	}
	provider, err := readGrantEvidence(a, unix.AT_FDCWD, providerRecordPath, false)
	if err != nil {
		return fmt.Errorf("invalid provider's signed grant: %w", err)
	}
	saved, err := readGrantEvidence(a, dirfd, savedRevocation, true)
	if err != nil {
		return fmt.Errorf("cannot verify the saved revocation: %w", err)
	}
	staged, err := readGrantEvidence(a, dirfd, stagedRevocation, true)
	if err != nil {
		return fmt.Errorf("cannot verify the staged revocation: %w", err)
	}
	if staged.record != nil && staged.generation < saved.generation {
		return lan.ErrGrantConflict
	}
	latest, err := newestEvidence(owner, provider, saved, staged)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := latest.record
	err = unlock(ctx, p, func(seed []byte) error {
		if latest.revoked {
			return nil
		}
		if len(seed) != ed25519.SeedSize {
			return errors.New("invalid restored authority key")
		}
		// InspectGrant rejects an active grant at the final generation.
		var signErr error
		target, signErr = a.SignRevocation(latest.generation+1, [ed25519.SeedSize]byte(seed))
		return signErr
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// An interruption after staging may leave both names. Finish publishing
	// that authenticated record before preparing any newer revocation.
	if staged.record != nil {
		if err := publishStagedRevocation(dir); err != nil {
			return err
		}
		saved = staged
	}
	if !bytes.Equal(target, saved.record) {
		if err := writeNewPrivateFile(dir, stagedRevocation, target); err != nil {
			return fmt.Errorf("could not save the revocation before delivery: %w", err)
		}
		if err := publishStagedRevocation(dir); err != nil {
			return err
		}
	} else if err := dir.Sync(); err != nil {
		// A previous rename may have succeeded just before its directory
		// sync failed. Establish durability before retrying the network.
		return fmt.Errorf("could not confirm the saved revocation: %w", err)
	}
	send := func(record []byte) error {
		digest := sha256.Sum256(record)
		ack, err := submit(ctx, a.ProviderKey, record)
		if err == nil && ack != digest {
			return errors.New("provider did not acknowledge the exact revocation digest")
		}
		return err
	}
	err = send(target)
	if errors.Is(err, lan.ErrGrantConflict) && provider.revoked && !bytes.Equal(provider.record, target) {
		// A restarted provider with an unfinished revocation accepts only
		// that exact record. A stale record cannot roll its generation back.
		if err = send(provider.record); err == nil {
			err = send(target)
		}
	}
	if err != nil {
		return fmt.Errorf("revocation saved locally, provider confirmation pending: %w", err)
	}
	return nil
}

func publishStagedRevocation(dir *os.File) error {
	dirfd := int(dir.Fd())
	if err := unix.Renameat(dirfd, stagedRevocation, dirfd, savedRevocation); err != nil {
		return fmt.Errorf("could not publish the staged revocation: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("could not confirm the saved revocation: %w", err)
	}
	return nil
}
