// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"github.com/RubioKo/hivescope/internal/storageformat"
	"golang.org/x/sys/unix"
)

var errAuthorityScope = errors.New("authority backup does not match the independently saved confirmed agreement")

func validConfirmedAgreement(p providerProfile) bool {
	a := p.agreement
	return p.storeID != [32]byte{} && !a.Start.IsZero() && a.Expiry.After(a.Start) &&
		a.ProviderKey != a.AuthorityKey && a.ProviderKey != p.uploader && a.AuthorityKey != p.uploader &&
		storageformat.ValidEd25519Key(a.ProviderKey[:]) && storageformat.ValidEd25519Key(a.AuthorityKey[:]) &&
		storageformat.ValidEd25519Key(p.uploader[:])
}

func readAdministrativeProfile(dir *os.File) (providerProfile, error) {
	fd := int(dir.Fd())
	var st unix.Stat_t
	if !errors.Is(unix.Fstatat(fd, "owner.json", &st, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
		return providerProfile{}, errors.New("choose the restored administrative profile")
	}
	p, err := readPrivateEnrollment(fd, confirmedRecord, true)
	if err != nil || !validConfirmedAgreement(p) {
		return providerProfile{}, errors.New("cannot read the administrative profile's confirmed agreement")
	}
	return p, nil
}

const authorityPrompt = "Authority backup passphrase: "

func readConfirmedOwner(dir *os.File) (providerProfile, providerProfile, error) {
	owner, err := readPrivateEnrollment(int(dir.Fd()), "owner.json", false)
	if err != nil {
		return providerProfile{}, providerProfile{}, errors.New("cannot read the original owner enrollment")
	}
	p, err := readPrivateEnrollment(int(dir.Fd()), confirmedRecord, true)
	terms := p
	terms.storeID, terms.agreement.ProviderKey = [32]byte{}, [32]byte{}
	if err != nil || !validConfirmedAgreement(p) || terms != owner {
		return providerProfile{}, providerProfile{}, errors.New("a matching confirmed owner agreement is required")
	}
	return owner, p, nil
}

func exportAuthority(path, output string) error {
	dir, err := os.OpenFile(filepath.Clean(path), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return errors.New("cannot open the original owner profile")
	}
	defer dir.Close()
	owner, p, err := readConfirmedOwner(dir)
	if err != nil {
		return err
	}
	parent, name, err := exportDirectory(output)
	if err != nil {
		return err
	}
	defer parent.Close()
	phrase, err := newExportPassphrase(authorityPrompt)
	if err != nil {
		return err
	}
	defer clear(phrase)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var encrypted []byte
	err = withOwnerAuthority(ctx, owner, func(seed []byte) error {
		b := storageformat.AuthorityBackup{FolderID: p.agreement.FolderID, AgreementID: p.agreement.AgreementID,
			ProviderKey: p.agreement.ProviderKey, AuthoritySeed: [32]byte(seed)}
		defer clear(b.AuthoritySeed[:])
		var sealErr error
		encrypted, sealErr = storageformat.SealAuthorityBackup(&b, phrase)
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
		return errors.New("backup destination already exists; choose a new filename")
	}
	return err
}

func exportDirectory(output string) (*os.File, string, error) {
	parentPath, name := filepath.Split(output)
	if name == "" || name == "." || name == ".." {
		return nil, "", errors.New("choose a new backup filename")
	}
	parent, err := os.OpenFile(filepath.Clean(parentPath), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY, 0)
	if err != nil {
		return nil, "", errors.New("cannot open the backup directory")
	}
	var st unix.Stat_t
	if unix.Fstat(int(parent.Fd()), &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		parent.Close()
		return nil, "", errors.New("choose a private backup directory owned by your account")
	}
	return parent, name, nil
}

func newExportPassphrase(prompt string) ([]byte, error) {
	phrase, err := promptPassphrase(prompt)
	if err != nil {
		return nil, err
	}
	if len(phrase) == 0 || !utf8.Valid(phrase) {
		clear(phrase)
		return nil, errors.New("enter a nonempty UTF-8 backup passphrase")
	}
	again, err := promptPassphrase("Confirm passphrase: ")
	defer clear(again)
	if err != nil {
		clear(phrase)
		return nil, err
	}
	if !bytes.Equal(phrase, again) {
		clear(phrase)
		return nil, errors.New("backup passphrases do not match")
	}
	return phrase, nil
}

func restoreAuthority(path, backup, agreement string) error {
	file, err := openPackage(backup)
	if err != nil {
		return errors.New("cannot open the encrypted authority backup")
	}
	defer file.Close()
	phrase, err := promptPassphrase(authorityPrompt)
	if err != nil {
		return err
	}
	defer clear(phrase)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return storageformat.WithAuthorityBackup(file, phrase, func(b *storageformat.AuthorityBackup) error {
		clear(phrase)
		p, err := readPublicEnrollment(agreement, true)
		if err != nil || !validConfirmedAgreement(p) || b.FolderID != p.agreement.FolderID ||
			b.AgreementID != p.agreement.AgreementID || b.ProviderKey != p.agreement.ProviderKey ||
			!seedMatchesKey(b.AuthoritySeed[:], p.agreement.AuthorityKey) {
			return errAuthorityScope
		}
		create := func(dir *os.File, _ string) (providerProfile, error) {
			data, err := encodeEnrollment(p, true)
			if err != nil || writeNewPrivateFile(dir, confirmedRecord, data) != nil {
				return p, errors.New("could not persist the restored agreement")
			}
			return p, saveRestoredAuthority(ctx, p, b.AuthoritySeed[:])
		}
		resume := func(dir *os.File, _ string) (providerProfile, error) {
			names, err := dir.Readdirnames(-1)
			if err != nil {
				return p, errInitPending
			}
			if len(names) == 0 {
				return create(dir, "")
			}
			if len(names) != 1 || names[0] != confirmedRecord {
				return p, errInitPending
			}
			saved, err := readAdministrativeProfile(dir)
			if err != nil || saved != p {
				return p, errInitPending
			}
			// An interruption may precede the keyring write. The same
			// authenticated backup can finish it; vaultCreate never replaces.
			if withRestoredAuthority(ctx, p, nil) != nil && saveRestoredAuthority(ctx, p, b.AuthoritySeed[:]) != nil {
				return p, errInitPending
			}
			return p, nil
		}
		_, err = publishNewProfile(ctx, path, create, resume)
		return err
	})
}
