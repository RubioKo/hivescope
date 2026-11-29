// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const exportGrantUsage = "Usage: hivescope export-grant --profile PROVIDER_DIRECTORY --output NEW_FILE\n" +
	"Stop the provider and export its latest signed record to a new file in a private directory."

func runExportGrant(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("export-grant", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "existing private Linux provider profile")
	output := flags.String("output", "", "new file for the provider's signed grant or revocation")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, exportGrantUsage)
		return 0
	}
	if err != nil || flags.NArg() != 0 || *profile == "" || *output == "" {
		fmt.Fprintln(diagnostics, exportGrantUsage)
		return 2
	}
	pending, err := exportGrant(*profile, *output)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	status := "Provider grant exported."
	if pending {
		status = "Pending revocation exported."
	}
	if _, err := fmt.Fprintln(out, status); err != nil {
		fmt.Fprintln(diagnostics, "Could not report the export result.")
		return 1
	}
	return 0
}
