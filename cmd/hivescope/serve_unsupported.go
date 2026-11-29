// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux || android || !cgo

package main

import (
	"errors"
	"io"
	"net/netip"
	"time"
)

func servePrepared(string, netip.AddrPort, uint64, io.Writer) error {
	return errors.New("serving a prepared store requires a Linux build with cgo, SQLite and libsecret")
}

func exportGrant(string, string) (bool, error) {
	return false, errors.New("exporting a provider grant requires a Linux build with cgo and SQLite")
}

func initProvider(string, string) ([32]byte, error) {
	return [32]byte{}, errors.New("preparing a provider requires a Linux build with cgo, SQLite and libsecret")
}

func initOwner(string, time.Time, time.Time) (providerProfile, error) {
	return providerProfile{}, errors.New("owner enrollment requires a Linux build with cgo and the GNOME login keyring")
}

func confirmOwner(string, string, [32]byte) error {
	return errors.New("owner confirmation requires a Linux build with cgo and the GNOME login keyring")
}

var errNoAuthorityVault = errors.New("authority administration requires a Linux build with cgo and the GNOME login keyring")

func grantRead(string, netip.AddrPort) error                    { return errNoAuthorityVault }
func exportAuthority(string, string) error                      { return errNoAuthorityVault }
func restoreAuthority(string, string, string) error             { return errNoAuthorityVault }
func revokeAccess(string, netip.AddrPort, string, string) error { return errNoAuthorityVault }
