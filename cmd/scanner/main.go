// Command scanner scans from the network's scanners to this computer in one
// click (docs/01-overview.md).
//
// A person never needs its command line: opening it from its icon starts the
// app and opens the browser at it (docs/03-the-local-app.md). The command
// line is for development and support (docs/02-architecture.md, "On the
// command line"):
//
//	scanner                  start, or find the running copy, and open the browser
//	scanner --no-browser     start and print the address instead
//	scanner --config <path>  use another config, and its own data folder
//	scanner version          the version, system and architecture, and the update key's fingerprint
//	scanner update [--check] install a newer release now, or only say whether there is one
//	scanner install          copy itself to ~/.local/bin, and add its icon
//	scanner uninstall        remove the installed program and its icon; never the settings or the scans
//
// From reconcile-checks v0.1.7's cmd/reconcile-checks, less the register,
// the checks, signing in and Windows.
// A scanner's certificate may have a negative serial number: HP's printers
// built on an old firmware do (found 11 Dec 2026, adding an HP Color LaserJet
// Pro MFP M479fdw, whose handshake failed with "x509: negative serial
// number"). Go has refused to parse such a certificate since 1.23, and
// crypto/tls parses the certificate before anything of ours runs, so the
// pin check (foundation/tlspin) never sees it: the scanner can't be added or
// reached at all, and the page said it "can't be reached" when it had
// answered. This setting is the only way to accept it; there is no
// per-connection switch. It relaxes a rule about how a certificate is
// written, not whether its issuer is trusted: the pin is still what says
// which device answered. It applies to the whole program, including the
// update check against GitHub, whose certificates have positive serials.
//
//go:debug x509negativeserial=1

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"
)

// version is stamped by the build: -ldflags "-X main.version=vX.Y.Z". A build
// without it is "dev", which never updates itself.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// options are the flags.
type options struct {
	config      string
	noBrowser   bool
	waitForLock time.Duration
	noInstall   bool // run from where it is, even as a release downloaded
}

func run(args []string, stdout, stderr io.Writer) int {
	// Answered before anything else, with no side effects: the updater runs
	// a downloaded release as `version` to smoke-test it.
	if len(args) > 0 && args[0] == "version" {
		fmt.Fprintf(stdout, "scanner %s %s/%s %s %s\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version(), keyWord())
		return 0
	}

	if len(args) > 0 && args[0] == "update" {
		return updateCommand(args[1:], stdout, stderr)
	}

	if len(args) > 0 && args[0] == "install" {
		return installCommand(stdout, stderr)
	}

	if len(args) > 0 && args[0] == "uninstall" {
		return uninstallCommand(stdout, stderr)
	}

	var opt options

	fs := flag.NewFlagSet("scanner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opt.config, "config", "", "use this config file, and a data folder beside it")
	fs.BoolVar(&opt.noBrowser, "no-browser", false, "print the address instead of opening the browser")
	fs.DurationVar(&opt.waitForLock, "wait-for-lock", 0, "wait this long for a running copy to close, instead of handing over to it (used when restarting into an update)")
	fs.BoolVar(&opt.noInstall, "no-install", false, "run from where it is, without installing itself")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}

		return 2
	}

	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "scanner: %q is not a command this program has; try version\n", fs.Arg(0))
		return 2
	}

	// A release run from where it was downloaded installs itself, starts the
	// installed copy, and is done.
	if done, err := firstRun(opt, stdout, stderr); done || err != nil {
		if err != nil {
			fmt.Fprintln(stderr, "scanner:", err)
			return 1
		}

		return 0
	}

	next, err := start(opt, stdout, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "scanner:", err)
		return 1
	}

	if next != nil {
		return next.run(stderr)
	}

	return 0
}
