// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"

	"github.com/RubioKo/hivescope/internal/lan"
	"github.com/RubioKo/hivescope/internal/storageformat"
	"github.com/libp2p/go-libp2p/core/crypto"
)

const usage = "Usage: hivescope recover --package FILE --destination NEW_FILE\n" +
	"Choose a new file in a private local directory. Enter the package passphrase at the terminal prompt."

const verifySaveUsage = "Usage: hivescope verify-save --package FILE --destination ORIGINAL_FILE --state ATTEMPT_DIRECTORY\n" +
	"Check an uncertain save using the original package, destination and private .hivescope-restore-* directory."

const allUsage = initOwnerUsage + "\n\n" + initUsage + "\n\n" + confirmOwnerUsage + "\n\n" +
	grantReadUsage + "\n\n" + exportGrantUsage + "\n\n" + backupUsage + "\n\n" + exportRecoveryUsage + "\n\n" +
	exportAuthorityUsage + "\n\n" + restoreAuthorityUsage + "\n\n" + revokeAccessUsage + "\n\n" + serveUsage + "\n\n" + usage +
	"\n\n" + verifySaveUsage + "\n\n" + trialUsage + "\n\n" + trialCompareUsage

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, diagnostics io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, allUsage)
		return 0
	}
	if len(args) > 0 {
		switch args[0] {
		case "recover", "trial-recovery", "verify-save":
			return runRecovery(args[0], args[1:], out, diagnostics)
		case "trial-compare":
			return runTrialCompare(args[1:], out, diagnostics)
		case "backup", "export-recovery":
			return runSnapshot(args[0], args[1:], out, diagnostics)
		case "grant-read", "export-authority", "restore-authority", "revoke-access":
			return runAuthority(args[0], args[1:], out, diagnostics)
		case "export-grant":
			return runExportGrant(args[1:], out, diagnostics)
		case "init-owner":
			return runInitOwner(args[1:], out, diagnostics)
		case "init-provider":
			return runInitProvider(args[1:], out, diagnostics)
		case "confirm-owner":
			return runConfirmOwner(args[1:], out, diagnostics)
		case "serve":
			return runServe(args[1:], out, diagnostics)
		}
	}
	fmt.Fprintln(diagnostics, allUsage)
	return 2
}

func runRecovery(command string, args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	pkg := flags.String("package", "", "encrypted HSRP export")
	dest := flags.String("destination", "", "selected local file")
	help := usage
	var state string
	switch command {
	case "trial-recovery":
		help = trialUsage
	case "verify-save":
		help = verifySaveUsage
		flags.StringVar(&state, "state", "", "existing private restore attempt directory")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, help)
		return 0
	}
	if err != nil || *pkg == "" || *dest == "" || flags.NArg() != 0 || (command == "verify-save" && state == "") {
		fmt.Fprintln(diagnostics, help)
		return 2
	}
	err = withRecoverySession(*pkg, func(ctx context.Context, pkg *storageformat.RecoveryPackage, device crypto.PrivKey) error {
		if command == "verify-save" {
			return verifySaveResult(lan.VerifySavedFile(ctx, pkg, device, *dest, state))
		}
		saved, err := restore(ctx, pkg, device, *dest, diagnostics)
		if err != nil || command != "trial-recovery" {
			return err
		}
		return checkTrialRevocation(ctx, pkg, device, saved, os.Stdin, out)
	})
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	switch command {
	case "recover":
		fmt.Fprintln(out, "File recovered.")
	case "verify-save":
		if _, err := fmt.Fprintln(out, "Save confirmed."); err != nil {
			fmt.Fprintln(diagnostics, "Could not report the confirmation. Run verify-save again with the same files.")
			return 1
		}
	}
	return 0
}

func withRecoverySession(packagePath string, use func(context.Context, *storageformat.RecoveryPackage, crypto.PrivKey) error) error {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return errors.New("this recovery command requires Linux or Windows")
	}
	export, err := openPackage(packagePath)
	if err != nil {
		return errors.New("cannot open the recovery package; check the file and its permissions")
	}
	defer export.Close()
	passphrase, err := readPassphrase()
	if err != nil {
		return err
	}
	defer clear(passphrase)
	unlocked := false
	err = storageformat.WithRecoveryPackage(export, passphrase, func(pkg *storageformat.RecoveryPackage) error {
		clear(passphrase)
		unlocked = true
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		device, _, err := crypto.GenerateEd25519Key(rand.Reader)
		if err != nil {
			return errors.New("could not create a local recovery identity")
		}
		return use(ctx, pkg, device)
	})
	if err != nil && !unlocked {
		return errors.New("could not unlock the recovery package; check the file and passphrase")
	}
	return err
}

func restore(ctx context.Context, pkg *storageformat.RecoveryPackage, device crypto.PrivKey,
	destination string, diagnostics io.Writer) (*storageformat.Snapshot, error) {
	state, err := storageformat.PrepareNewRestore(destination)
	if errors.Is(err, fs.ErrExist) {
		return nil, errors.New("destination already exists; choose a new filename")
	}
	if err != nil {
		return nil, errors.New("choose a new filename in an existing private, writable local directory on a supported filesystem")
	}
	saved, err := lan.RecoverSnapshotTo(ctx, pkg, device, destination, false, state)
	return saved, finishRestore(state, err, diagnostics)
}

func finishRestore(state string, err error, diagnostics io.Writer) error {
	if errors.Is(err, storageformat.ErrPublicationUncertain) {
		return fmt.Errorf("could not confirm the final save. Keep the package, destination and adjacent %s directory, then run hivescope verify-save", filepath.Base(state))
	}
	if cleanupErr := storageformat.DiscardRestoreState(state); cleanupErr != nil {
		fmt.Fprintf(diagnostics, "Could not remove the %s directory used for this attempt.\n", filepath.Base(state))
	}
	if errors.Is(err, fs.ErrExist) {
		return errors.New("destination already exists; choose a new filename")
	}
	return recoveryError(err, "recovery failed during transfer, verification or local save; check the provider and destination")
}

func verifySaveResult(err error) error {
	if errors.Is(err, storageformat.ErrDestinationDiffers) {
		return errors.New("destination differs from the verified version. The file was preserved. Choose a new destination for recovery")
	}
	if errors.Is(err, lan.ErrCatalogDeniedWithoutContent) {
		return fmt.Errorf("save remains unconfirmed (the %w). Check the recovery grant", lan.ErrCatalogDeniedWithoutContent)
	}
	var stageErr *storageformat.StagingWriteError
	if errors.As(err, &stageErr) {
		return fmt.Errorf("save remains unconfirmed (could not write the comparison file: %w)", stageErr)
	}
	if err != nil {
		cause := recoveryError(err, "check the original package, destination, restore attempt directory and provider")
		return fmt.Errorf("save remains unconfirmed (%w)", cause)
	}
	return nil
}

func recoveryError(err error, fallback string) error {
	var networkErr *net.OpError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, lan.ErrReadDenied):
		return errors.New("the provider denied the read; check the recovery grant")
	case errors.Is(err, lan.ErrProviderIdentity):
		return errors.New("the provider identity differs from the recovery package")
	case errors.Is(err, context.Canceled):
		return errors.New("recovery interrupted")
	case errors.As(err, &networkErr), errors.Is(err, context.DeadlineExceeded):
		return errors.New("could not complete the transfer; check the provider and LAN connection")
	default:
		return errors.New(fallback)
	}
}
