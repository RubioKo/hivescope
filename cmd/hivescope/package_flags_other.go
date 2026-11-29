// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package main

import "os"

const packageReadFlags = os.O_RDONLY
