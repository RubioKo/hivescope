// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const backupUsage = "Usage: hivescope backup --profile OWNER_DIRECTORY --provider IPv4:PORT (--source FILE | --resume)\n" +
	"Prepare and store the first encrypted snapshot, or retry delivery of the saved pair."
const exportRecoveryUsage = "Usage: hivescope export-recovery --profile OWNER_DIRECTORY --provider IPv4:PORT --output NEW_FILE\n" +
	"Export the confirmed snapshot's encrypted recovery package for a replacement computer."

func runSnapshot(command string, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "confirmed original owner profile")
	provider := flags.String("provider", "", "enrolled provider's LAN endpoint")
	var source, output string
	var resume bool
	usage, success := backupUsage, "Snapshot stored."
	if command == "backup" {
		flags.StringVar(&source, "source", "", "original file")
		flags.BoolVar(&resume, "resume", false, "deliver the existing snapshot")
	} else {
		usage, success = exportRecoveryUsage, "Recovery package exported."
		flags.StringVar(&output, "output", "", "new encrypted package file")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	}
	endpoint, valid := lanEndpoint(*provider)
	if err != nil || flags.NArg() != 0 || *profile == "" || !valid ||
		(command == "backup" && (source != "") == resume) || (command == "export-recovery" && output == "") {
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	if err := ownerSnapshot(*profile, endpoint, source, output); err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintln(out, success)
	return 0
}
