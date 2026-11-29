// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
)

const serveUsage = "Usage: hivescope serve --profile DIRECTORY --listen IPv4:PORT\n" +
	"Open a prepared Linux provider store on the local address recorded in the recovery package."

func runServe(args []string, out, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "existing provider profile")
	listen := flags.String("listen", "", "local IPv4 address and port")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, serveUsage)
		return 0
	}
	addr, ok := lanEndpoint(*listen)
	if err != nil || flags.NArg() != 0 || *profile == "" || !ok {
		fmt.Fprintln(diagnostics, serveUsage)
		return 2
	}
	if err := servePrepared(*profile, addr, out); err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	return 0
}

func lanEndpoint(s string) (netip.AddrPort, bool) {
	addr, err := netip.ParseAddrPort(s)
	ip := addr.Addr()
	return addr, err == nil && ip.Is4() && addr.Port() != 0 &&
		(ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}
