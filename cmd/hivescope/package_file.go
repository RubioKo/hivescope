// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io/fs"
	"os"
)

// Follow a user-selected symlink to a regular file. Check the open handle
// as well, since the target can change after the initial path lookup.
func openPackage(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	file, err := os.OpenFile(path, packageReadFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err = file.Stat()
	if err == nil && info.Mode().IsRegular() {
		return file, nil
	}
	file.Close()
	if err == nil {
		err = fs.ErrInvalid
	}
	return nil, err
}
