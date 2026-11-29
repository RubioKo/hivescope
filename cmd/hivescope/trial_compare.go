// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

const trialCompareUsage = "Usage: hivescope trial-compare --reference FILE --recovered FILE\n" +
	"Compare two independent local files byte for byte."

func runTrialCompare(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("trial-compare", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	reference := flags.String("reference", "", "independent reference file")
	recovered := flags.String("recovered", "", "copy recovered in the trial")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, trialCompareUsage)
		return 0
	}
	if err != nil || flags.NArg() != 0 || *reference == "" || *recovered == "" {
		fmt.Fprintln(diagnostics, trialCompareUsage)
		return 2
	}
	n, err := compareTrialFiles(*reference, *recovered)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	if _, err := fmt.Fprintf(out, "Identical: %d bytes\n", n); err != nil {
		fmt.Fprintln(diagnostics, "Could not report the comparison result.")
		return 1
	}
	return 0
}

func compareTrialFiles(reference, recovered string) (int64, error) {
	a, err := openPackage(reference)
	if err != nil {
		return 0, errors.New("could not open the reference as a regular file")
	}
	defer a.Close()
	b, err := openPackage(recovered)
	if err != nil {
		return 0, errors.New("could not open the recovered copy as a regular file")
	}
	defer b.Close()
	first, err := a.Stat()
	if err != nil {
		return 0, errors.New("could not inspect the reference")
	}
	second, err := b.Stat()
	if err != nil {
		return 0, errors.New("could not inspect the recovered copy")
	}
	if os.SameFile(first, second) {
		return 0, errors.New("the reference and recovered copy must be different files")
	}

	var left, right [32 << 10]byte
	var total int64
	for {
		n, lerr := io.ReadFull(a, left[:])
		m, rerr := io.ReadFull(b, right[:])
		if (lerr != nil && lerr != io.EOF && lerr != io.ErrUnexpectedEOF) ||
			(rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF) {
			return 0, errors.New("could not read both files completely")
		}
		if n != m || !bytes.Equal(left[:n], right[:m]) {
			return 0, errors.New("the files differ")
		}
		total += int64(n)
		if lerr != nil { // both reads ended at EOF with the same final length
			break
		}
	}

	// Check that the selected names still designate the inputs just compared.
	for _, start := range []struct {
		path string
		info os.FileInfo
	}{{reference, first}, {recovered, second}} {
		now, err := os.Stat(start.path)
		if err != nil || !os.SameFile(start.info, now) || now.Size() != total ||
			start.info.Size() != total || !start.info.ModTime().Equal(now.ModTime()) {
			return 0, errors.New("an input changed during the comparison")
		}
	}
	return total, nil
}
