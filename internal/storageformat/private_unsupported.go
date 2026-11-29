// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows && (!linux || android)

package storageformat

import (
	"errors"
	"os"
)

func checkPrivateRestoreDir(*os.File) error { return errors.ErrUnsupported }
