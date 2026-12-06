package main

// Installing itself (docs/08-install-and-update.md, "Installing"): a
// release run from where it was downloaded copies itself to ~/.local/bin,
// adds its icon to Ubuntu's list of applications, starts from there, and is
// done. No package, no sudo.
//
// From reconcile-checks v0.1.7, less Windows.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/foundation/install"
	"github.com/jroedel/scanner/foundation/lockfile"
	"github.com/jroedel/scanner/foundation/paths"
	"github.com/jroedel/scanner/foundation/selfupdate"
	"github.com/jroedel/scanner/foundation/shortcut"
)

// installName is the program's file name once installed.
func installName() string { return app }

// menuEntry is the program's icon in the list of applications.
func menuEntry(target string) shortcut.Shortcut {
	return shortcut.Shortcut{
		ID:      app,
		Name:    "Scanner",
		Comment: "Scan from the network's scanners to this computer in one click",
		// Graphics is the main category scanning programs are listed under,
		// with Scanning beside it (Desktop Menu Specification).
		Categories: "Graphics;Scanning;",
		Target:     target,
		Icon:       page.Icon(),
	}
}

// installedAt is where the program is installed, on this computer.
func installedAt() (string, paths.Dirs, error) {
	dirs, err := paths.For(app)
	if err != nil {
		return "", paths.Dirs{}, err
	}

	return filepath.Join(dirs.Install, installName()), dirs, nil
}

// wantsInstalling reports whether a start should install first: only a
// release, only started as a person starts it (no --config, which is
// development and the tests, and no --no-install), and only when not
// running from where it is installed.
func wantsInstalling(v string, opt options, self, target string) bool {
	return selfupdate.Newer("v0.0.0", v) && opt.config == "" && !opt.noInstall && !sameFile(self, target)
}

// firstRun installs a release run from where it was downloaded, and starts
// the installed copy. It reports true when it did, and the start is over.
// Started from where it is installed, it puts the menu shortcut back if it
// is missing, and reports false.
func firstRun(opt options, stdout, stderr io.Writer) (bool, error) {
	if !selfupdate.Newer("v0.0.0", version) || opt.config != "" || opt.noInstall {
		return false, nil
	}

	self, err := selfupdate.Self()
	if err != nil {
		return false, err
	}

	target, dirs, err := installedAt()
	if err != nil {
		return false, err
	}

	if !wantsInstalling(version, opt, self, target) {
		// The installed copy: its icon, put back if someone removed it.
		if err := shortcut.Ensure(menuEntry(target)); err != nil {
			fmt.Fprintln(quiet{stderr}, "scanner: couldn't put back the icon in the list of applications:", err)
		}

		return false, nil
	}

	// A copy already running is handed over to as at any second start, by
	// start; this download replaces nothing that is running.
	if running(dirs.Data) {
		return false, nil
	}

	if installed := installedVersion(target); installed == "" || selfupdate.Newer(installed, version) {
		if _, err := install.Copy(self, dirs.Install, installName()); err != nil {
			return true, err
		}
	}

	if err := shortcut.Ensure(menuEntry(target)); err != nil {
		fmt.Fprintln(quiet{stderr}, "scanner: installed, but couldn't add the icon to the list of applications:", err)
	}

	// The first start opens at the Scan page (docs/08, "Installing"), as
	// every start does. reconcile-checks opened its first at Settings,
	// where a printer had to be set up first; here, finding a scanner will
	// be on the Scan page itself (docs/04).
	cmd, err := startCopy(target, nil)
	if err != nil {
		return true, fmt.Errorf("installed at %s, but couldn't start it: %w", target, err)
	}

	_ = cmd.Process.Release()

	fmt.Fprintf(quiet{stdout}, "Scanner is installed at %s, and in your list of applications. This download can be deleted.\n", target)

	return true, nil
}

// keepsLoginEntry reports whether this copy looks after the entry that
// starts Scanner at login: the installed release, run as the person runs
// it. A development run (--config, a development build, a copy run from
// elsewhere) never touches it, so that trying a change never makes the
// computer start that change at the next login (CLAUDE.md, section 6).
func keepsLoginEntry(v string, opt options, self, target string) bool {
	return selfupdate.Newer("v0.0.0", v) && opt.config == "" && !opt.noInstall && sameFile(self, target)
}

// loginEntry starts Scanner at login when it is kept open, and stops doing
// so when it isn't (docs/03 Open questions 1; Jeff, 5 Dec 2026): the feeder
// watch works only while Scanner runs, and a computer restarted overnight
// should be watching again by morning. Started at login it opens no page
// (--no-browser); its icon opens one, through the copy already running.
// It reports whether Scanner now starts at login.
func loginEntry(opt options, keepOpen bool, log *slog.Logger) bool {
	self, err := selfupdate.Self()
	if err != nil {
		return false
	}

	target, _, err := installedAt()
	if err != nil || !keepsLoginEntry(version, opt, self, target) {
		return false
	}

	entry := menuEntry(target)

	if !keepOpen {
		if err := shortcut.RemoveAutostart(entry); err != nil {
			log.Warn("couldn't remove the entry that starts Scanner at login", "err", err)
		}

		return false
	}

	if err := shortcut.Autostart(entry, "--no-browser"); err != nil {
		log.Warn("couldn't add the entry that starts Scanner at login", "err", err)
		return false
	}

	return true
}

// installCommand is `scanner install`: copy and icon, without starting
// anything. For support, and the install check in CI.
func installCommand(stdout, stderr io.Writer) int {
	self, err := selfupdate.Self()
	if err == nil {
		var target string
		var dirs paths.Dirs

		target, dirs, err = installedAt()
		if err == nil && !sameFile(self, target) {
			if running(dirs.Data) {
				err = errors.New("the program is running: quit Scanner first, from the menu on its page")
			} else {
				_, err = install.Copy(self, dirs.Install, installName())
			}
		}

		if err == nil {
			err = shortcut.Ensure(menuEntry(target))
		}

		if err == nil {
			fmt.Fprintf(stdout, "Installed at %s, and in your list of applications.\n", target)
			return 0
		}
	}

	fmt.Fprintln(stderr, "scanner:", err)

	return 1
}

// uninstallCommand is `scanner uninstall`: the program and its icon go;
// the settings and the scans stay, and it says where
// (docs/08-install-and-update.md, "Installing").
func uninstallCommand(stdout, stderr io.Writer) int {
	target, dirs, err := installedAt()
	if err != nil {
		fmt.Fprintln(stderr, "scanner:", err)
		return 1
	}

	if running(dirs.Data) {
		fmt.Fprintln(stderr, "scanner: the program is running: quit Scanner first, from the menu on its page")
		return 1
	}

	if err := shortcut.Remove(menuEntry(target)); err != nil {
		fmt.Fprintln(stderr, "scanner: couldn't remove the icon from the list of applications:", err)
		return 1
	}

	if err := shortcut.RemoveAutostart(menuEntry(target)); err != nil {
		fmt.Fprintln(stderr, "scanner: couldn't remove the entry that starts Scanner at login:", err)
		return 1
	}

	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stderr, "scanner: couldn't remove the program:", err)
		return 1
	}

	fmt.Fprintf(stdout, "Removed the program and its icon.\n")
	fmt.Fprintf(stdout, "The settings are kept, in %s and %s, and the scans where they were saved. Delete them by hand only if they are no longer needed.\n", dirs.Config, dirs.Data)

	return 0
}

// running reports whether a copy of the program holds the lock in data.
func running(data string) bool {
	lock, err := lockfile.Acquire(filepath.Join(data, "instance.lock"))
	if errors.Is(err, lockfile.ErrHeld) {
		return true
	}

	if err == nil {
		lock.Release()
	}

	return false
}

// installedVersion is the version the program at path says it is, "" when
// it isn't there or doesn't run.
func installedVersion(path string) string {
	if _, err := os.Stat(path); err != nil {
		return ""
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return ""
	}

	if f := strings.Fields(string(out)); len(f) >= 2 && f[0] == app {
		return f[1]
	}

	return ""
}

// sameFile reports whether a and b are one file.
func sameFile(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}

	ib, err := os.Stat(b)
	if err != nil {
		return false
	}

	return os.SameFile(ia, ib)
}
