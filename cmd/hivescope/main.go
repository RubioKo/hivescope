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

const allUsage = initOwnerUsage + "\n\n" + initUsage + "\n\n" + confirmOwnerUsage + "\n\n" +
	grantReadUsage + "\n\n" + backupUsage + "\n\n" + exportRecoveryUsage + "\n\n" +
	exportAuthorityUsage + "\n\n" + restoreAuthorityUsage + "\n\n" + revokeAccessUsage + "\n\n" + serveUsage + "\n\n" + usage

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
		case "backup", "export-recovery":
			return runSnapshot(args[0], args[1:], out, diagnostics)
		case "grant-read", "export-authority", "restore-authority", "revoke-access":
			return runAuthority(args[0], args[1:], out, diagnostics)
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
	if len(args) == 0 || args[0] != "recover" {
		fmt.Fprintln(diagnostics, allUsage)
		return 2
	}
	flags := flag.NewFlagSet("recover", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	pkg := flags.String("package", "", "encrypted HSRP export")
	dest := flags.String("destination", "", "new local file")
	err := flags.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	}
	if err != nil || *pkg == "" || *dest == "" || flags.NArg() != 0 {
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	if err := recoverPackage(*pkg, *dest, diagnostics); err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	fmt.Fprintln(out, "File recovered.")
	return 0
}

func recoverPackage(packagePath, destination string, diagnostics io.Writer) error {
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
		return restore(ctx, pkg, destination, diagnostics)
	})
	if err != nil && !unlocked {
		return errors.New("could not unlock the recovery package; check the file and passphrase")
	}
	return err
}

func restore(ctx context.Context, pkg *storageformat.RecoveryPackage, destination string, diagnostics io.Writer) error {
	device, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return errors.New("could not create a local recovery identity")
	}
	state, err := storageformat.PrepareNewRestore(destination)
	if errors.Is(err, fs.ErrExist) {
		return errors.New("destination already exists; choose a new filename")
	}
	if err != nil {
		return errors.New("choose a new filename in an existing private, writable local directory on a supported filesystem")
	}
	err = lan.RecoverFileTo(ctx, pkg, device, destination, false, state)
	return finishRestore(state, err, diagnostics)
}

func finishRestore(state string, err error, diagnostics io.Writer) error {
	if errors.Is(err, storageformat.ErrPublicationUncertain) {
		return fmt.Errorf("could not confirm the final save; keep the destination, package and %s directory for verification", filepath.Base(state))
	}
	if cleanupErr := storageformat.DiscardRestoreState(state); cleanupErr != nil {
		fmt.Fprintf(diagnostics, "Could not remove the %s directory used for this attempt.\n", filepath.Base(state))
	}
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
	case errors.Is(err, fs.ErrExist):
		return errors.New("destination already exists; choose a new filename")
	default:
		return errors.New("recovery failed during transfer, verification or local save; check the provider and destination")
	}
}
