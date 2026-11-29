// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux || android || !cgo

package main

import (
	"errors"
	"net/netip"
)

func ownerSnapshot(string, netip.AddrPort, string, string) error {
	return errors.New("preparing or exporting an owner snapshot requires Linux with cgo and the GNOME login keyring")
}
