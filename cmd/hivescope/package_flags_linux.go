// SPDX-License-Identifier: AGPL-3.0-only

package main

import "golang.org/x/sys/unix"

// A FIFO substituted after Stat must never wait for a writer.
const packageReadFlags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC
