// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const grantReadUsage = "Usage: hivescope grant-read --profile OWNER_DIRECTORY --provider IPv4:PORT\n" +
	"Issue or resend the confirmed agreement's first read grant from the original Linux owner profile."
const exportAuthorityUsage = "Usage: hivescope export-authority --profile OWNER_DIRECTORY --output NEW_FILE\n" +
	"Export the confirmed authority using a separate passphrase entered at the terminal."
const restoreAuthorityUsage = "Usage: hivescope restore-authority --backup FILE --agreement CONFIRMED_JSON --profile NEW_DIRECTORY\n" +
	"Restore administrative authority using your independently saved public agreement."
const revokeAccessUsage = "Usage: hivescope revoke-access --profile DIRECTORY --provider IPv4:PORT --owner-grant FILE --provider-grant FILE\n" +
	"Use the provider's latest signed record and the owner's latest signed grant, even if its receipt is pending."

func runAuthority(command string, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var path, output, backup, agreement, endpoint, ownerGrant, providerGrant string
	var usage, success string
	flags.StringVar(&path, "profile", "", "private profile directory")
	switch command {
	case "grant-read":
		usage, success = grantReadUsage, "Read grant confirmed."
		flags.StringVar(&endpoint, "provider", "", "enrolled provider's LAN endpoint")
	case "export-authority":
		usage, success = exportAuthorityUsage, "Authority backup exported."
		flags.StringVar(&output, "output", "", "new encrypted backup file")
	case "restore-authority":
		usage, success = restoreAuthorityUsage, "Authority restored."
		flags.StringVar(&backup, "backup", "", "encrypted authority backup")
		flags.StringVar(&agreement, "agreement", "", "independently saved confirmed agreement")
	case "revoke-access":
		usage, success = revokeAccessUsage, "Revocation confirmed."
		flags.StringVar(&endpoint, "provider", "", "enrolled provider's LAN endpoint")
		flags.StringVar(&ownerGrant, "owner-grant", "", "latest grant signed by the owner, including a pending update")
		flags.StringVar(&providerGrant, "provider-grant", "", "latest signed grant from the provider operator")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	}
	addr, validEndpoint := lanEndpoint(endpoint)
	if err != nil || flags.NArg() != 0 || path == "" ||
		(command == "export-authority" && output == "") ||
		(command == "restore-authority" && (backup == "" || agreement == "")) ||
		((command == "revoke-access" || command == "grant-read") && !validEndpoint) ||
		(command == "revoke-access" && (ownerGrant == "" || providerGrant == "")) {
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	switch command {
	case "grant-read":
		err = grantRead(path, addr)
	case "export-authority":
		err = exportAuthority(path, output)
	case "restore-authority":
		err = restoreAuthority(path, backup, agreement)
	case "revoke-access":
		err = revokeAccess(path, addr, ownerGrant, providerGrant)
	}
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintln(out, success)
	return 0
}
