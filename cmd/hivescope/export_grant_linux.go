// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/RubioKo/hivescope/internal/lan"
)

func exportGrant(profilePath, output string) (bool, error) {
	dir, profile, err := openProfile(profilePath)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	path, err := profileDirectoryName(dir)
	if err != nil {
		return false, err
	}
	parent, name, err := exportDirectory(output)
	if err != nil {
		return false, errors.New("choose a new grant filename in a private directory owned by your account")
	}
	defer parent.Close()

	storePath := filepath.Join(path, "store")
	var pending bool
	err = lan.WithProviderGrant(storePath, profile.storeID, profile.agreement, profile.uploader, func(record []byte, interrupted bool) error {
		// The store admits only its own files. Compare directory identities,
		// including when the output reaches the store through an alias.
		store, err := os.Lstat(storePath)
		if err != nil {
			return errors.New("cannot identify the provider store")
		}
		destination, err := parent.Stat()
		if err != nil || os.SameFile(store, destination) {
			return errors.New("choose an export directory outside the provider store")
		}
		if err := writeNewPrivateFile(parent, name, record); err != nil {
			if errors.Is(err, os.ErrExist) {
				return errors.New("grant destination already exists; choose a new filename")
			}
			return err
		}
		pending = interrupted
		return nil
	})
	if err != nil {
		return false, err
	}
	return pending, nil
}
