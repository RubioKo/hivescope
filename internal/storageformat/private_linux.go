// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android

package storageformat

import (
	"errors"
	"os"
	"syscall"
)

func checkPrivateRestoreDir(dir *os.File) error {
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return errors.New("choose a private destination folder owned by your account (mode 0700)")
	}
	return nil
}
