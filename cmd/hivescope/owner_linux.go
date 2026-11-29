// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func initOwner(path string, start, expiry time.Time) (providerProfile, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return initializeOwner(ctx, path, start, expiry, saveOwnerKeys, verifyOwnerKeys)
}

func initializeOwner(ctx context.Context, path string, start, expiry time.Time,
	save func(context.Context, providerProfile, []byte) error, verify func(context.Context, providerProfile) error) (providerProfile, error) {
	create := func(dir *os.File, _ string) (providerProfile, error) {
		var p providerProfile
		p.agreement.Start, p.agreement.Expiry = start, expiry
		rand.Read(p.agreement.FolderID[:])
		rand.Read(p.agreement.AgreementID[:])
		var seeds [2 * ed25519.SeedSize]byte
		defer clear(seeds[:])
		rand.Read(seeds[:])
		for i, pub := range []*[32]byte{&p.agreement.AuthorityKey, &p.uploader} {
			key := ed25519.NewKeyFromSeed(seeds[i*ed25519.SeedSize : (i+1)*ed25519.SeedSize])
			copy(pub[:], key[ed25519.SeedSize:])
			clear(key)
		}
		if p.agreement.AuthorityKey == p.uploader {
			return p, errors.New("could not generate independent owner identities")
		}
		// Keep the owner's local record independent of the file carried to
		// the provider, even when the user has multiple enrollments.
		if err := writeStagedEnrollment(dir, "owner.json", p, false); err != nil {
			return p, errors.New("could not persist the original owner agreement")
		}
		if err := writeStagedEnrollment(dir, "enrollment.json", p, false); err != nil {
			return p, errors.New("could not persist the public owner enrollment")
		}
		return p, save(ctx, p, seeds[:])
	}
	resume := func(dir *os.File, _ string) (providerProfile, error) {
		p, err := readPrivateEnrollment(int(dir.Fd()), "owner.json", false)
		if err != nil {
			return p, errInitPending
		}
		export, err := readPrivateEnrollment(int(dir.Fd()), "enrollment.json", false)
		if err != nil || export != p {
			return p, errInitPending
		}
		if !p.agreement.Start.Equal(start) || !p.agreement.Expiry.Equal(expiry) {
			return p, errors.New("pending owner enrollment has different dates; retry with its original term")
		}
		if verify(ctx, p) != nil {
			return p, errInitPending
		}
		return p, nil
	}
	return publishNewProfile(ctx, path, create, resume)
}
