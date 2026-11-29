// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
)

const initUsage = "Usage: hivescope init-provider --profile NEW_DIRECTORY --enrollment FILE\n" +
	"Prepare an empty Linux store using the owner's public enrollment and your unlocked GNOME login keyring."

func runInitProvider(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("init-provider", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "new provider directory")
	enrollment := flags.String("enrollment", "", "public agreement from the owner")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, initUsage)
		return 0
	}
	if err != nil || *profile == "" || *enrollment == "" || flags.NArg() != 0 {
		fmt.Fprintln(diagnostics, initUsage)
		return 2
	}
	key, err := initProvider(*profile, *enrollment)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintf(out, "Provider initialized.\nProvider key SHA-256: %x\n", sha256.Sum256(key[:]))
	return 0
}
