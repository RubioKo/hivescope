// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
)

const initOwnerUsage = "Usage: hivescope init-owner --profile NEW_DIRECTORY --start UTC --expiry UTC\n" +
	"Create enrollment.json in the new Linux owner profile. Use RFC 3339 dates ending in Z."

const confirmOwnerUsage = "Usage: hivescope confirm-owner --profile DIRECTORY --provider FILE --fingerprint SHA256_HEX\n" +
	"Pin the provider using its public provider.json and the full fingerprint obtained independently."

func runInitOwner(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("init-owner", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("profile", "", "new owner profile")
	start := flags.String("start", "", "UTC agreement start")
	expiry := flags.String("expiry", "", "UTC agreement expiry")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, initOwnerUsage)
		return 0
	}
	from, fromErr := parseEnrollmentTime(*start)
	until, untilErr := parseEnrollmentTime(*expiry)
	if err != nil || flags.NArg() != 0 || *path == "" || fromErr != nil || from.IsZero() || untilErr != nil || !until.After(from) {
		fmt.Fprintln(diagnostics, initOwnerUsage)
		return 2
	}
	p, err := initOwner(*path, from, until)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintf(out, "Owner initialized.\nAuthority key SHA-256: %x\nUploader key SHA-256: %x\n",
		sha256.Sum256(p.agreement.AuthorityKey[:]), sha256.Sum256(p.uploader[:]))
	return 0
}

func runConfirmOwner(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("confirm-owner", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("profile", "", "existing owner profile")
	provider := flags.String("provider", "", "public record returned by the provider")
	digest := flags.String("fingerprint", "", "independently obtained full SHA-256")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, confirmOwnerUsage)
		return 0
	}
	var fingerprint [sha256.Size]byte
	if err != nil || flags.NArg() != 0 || *path == "" || *provider == "" || len(*digest) != hex.EncodedLen(len(fingerprint)) {
		fmt.Fprintln(diagnostics, confirmOwnerUsage)
		return 2
	}
	if _, err := hex.Decode(fingerprint[:], []byte(*digest)); err != nil {
		fmt.Fprintln(diagnostics, confirmOwnerUsage)
		return 2
	}
	if err := confirmOwner(*path, *provider, fingerprint); err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintln(out, "Agreement confirmed.")
	return 0
}
