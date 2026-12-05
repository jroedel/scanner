// Package updatebus is when this program updates itself, and what Settings
// says about it (docs/08-install-and-update.md, "Updating itself"): a check
// at start and every 20 minutes while it runs, backing off when GitHub
// refuses or can't be reached; Update now; waiting for no scan to be under
// way before restarting; and the state of all that, for the page.
//
// From reconcile-checks v0.1.7, whose check was once a day at start. The 20
// minutes are what make a merge reach every computer within about 25
// (docs/09-releases-and-ci.md).
//
// foundation/selfupdate does the updating: finding, verifying, staging and
// swapping a release, and probation. Restarting into it is main's, which
// alone holds the lock and the port; this package asks for it through
// Config.Restart once no scan is under way.
package updatebus

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode"

	"github.com/jroedel/scanner/foundation/selfupdate"
)

// Updater is the part of foundation/selfupdate this package uses.
type Updater interface {
	Apply(ctx context.Context) (selfupdate.Release, bool, error)
	Writable() error
	Refused() []string
	Forget() error
}

// Config is what the rules need.
type Config struct {
	// Updater is nil when this build can't update: its key couldn't be read.
	Updater Updater

	Version string // this build's
	HasKey  bool   // whether it was built with the release key
	Data    string // the data folder, where the last check is recorded

	// Busy reports whether a scan is under way or a file is being made
	// (presence.Tracker.Busy). No restart happens while it is
	// (docs/08-install-and-update.md, step 3).
	Busy func() bool

	// Restart is main's: let go of the lock and the port and start the
	// version just installed (cmd/scanner, relaunch).
	Restart func(version string)

	Log *slog.Logger
	Now func() time.Time

	// Wait is how Run waits between checks: false when ctx ended first. Nil
	// is a real timer; the tests record the waits instead of sleeping them.
	Wait func(ctx context.Context, d time.Duration) bool
}

// State is where updating is.
type State string

const (
	Idle       State = "idle"       // nothing happening
	Checking   State = "checking"   // asking GitHub, downloading, verifying
	Waiting    State = "waiting"    // installed; waiting for a scan to finish
	Restarting State = "restarting" // letting go, to start the new version
)

// Status is what Settings shows.
type Status struct {
	Version string
	State   State

	// CantUpdate is why this copy doesn't update itself, in a sentence; ""
	// when it does.
	CantUpdate string

	Checked   time.Time // the last check that reached an answer; zero for never
	Installed string    // the version installed, while waiting or restarting
	Problem   string    // why the last check failed, if it did; the next tries again
	Latest    bool      // the last check found nothing newer
	Refused   []string  // versions this computer gave up on
}

// Business is the rules.
type Business struct {
	cfg Config

	mu        sync.Mutex
	state     State
	installed string
	problem   string
	latest    bool
}

// New makes one.
func New(cfg Config) *Business {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}

	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	if cfg.Wait == nil {
		cfg.Wait = func(ctx context.Context, d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()

			select {
			case <-ctx.Done():
				return false
			case <-t.C:
				return true
			}
		}
	}

	return &Business{cfg: cfg, state: Idle}
}

// checkEvery is how often a running copy asks GitHub for a newer release
// (docs/08-install-and-update.md, "Updating itself"; Jeff, 5 Dec 2026).
//
// Each check is one request to GitHub's API without a key, which allows 60
// an hour per public address, shared by every computer behind the same
// router; the downloads that follow an update use the release's ordinary
// links, which don't count. Three an hour per copy, at most five computers
// (docs/01), is 15 of the 60: room for restarts, Update now and the back-off
// below. Five minutes would have been 60 of 60, which is why it isn't.
//
// The API rather than the release page's redirect, which no limit counts:
// the API is GitHub's documented answer to "which release is the latest",
// and says which files the release carries before any is fetched (docs/08,
// Open questions 3).
const checkEvery = 20 * time.Minute

// backOffMax is the longest wait after checks that failed: GitHub refusing
// (403 or 429, the limit above spent), or not reachable at all. Each failure
// doubles the wait from checkEvery up to this, and an answer resets it.
const backOffMax = time.Hour

// checkedPath is the file whose time is the last check that reached an
// answer. In the data folder: it is this computer's, not this version's.
func (b *Business) checkedPath() string { return filepath.Join(b.cfg.Data, "update-checked") }

// Status is where things stand.
func (b *Business) Status() Status {
	b.mu.Lock()
	s := Status{Version: b.cfg.Version, State: b.state, Installed: b.installed, Problem: b.problem, Latest: b.latest}
	b.mu.Unlock()

	if info, err := os.Stat(b.checkedPath()); err == nil {
		s.Checked = info.ModTime()
	}

	s.CantUpdate = b.cantUpdate()

	if b.cfg.Updater != nil {
		s.Refused = b.cfg.Updater.Refused()
	}

	return s
}

// cantUpdate is why this copy doesn't update itself, or "".
func (b *Business) cantUpdate() string {
	switch {
	case !selfupdate.Newer("v0.0.0", b.cfg.Version):
		return "This is a development build (" + b.cfg.Version + "), which never updates itself."
	case !b.cfg.HasKey || b.cfg.Updater == nil:
		return "This copy was built without the key that checks updates, so it doesn't update itself. Download the latest release by hand."
	}

	if err := b.cfg.Updater.Writable(); err != nil {
		return sentence(err)
	}

	return ""
}

// Run checks now, then every checkEvery until ctx is done, waiting longer
// after each check that failed. A copy that can't update (a development
// build, no key, a folder it can't write) never asks.
//
// "Now" is unless a check reached an answer less than checkEvery ago, as it
// has when the copy before this one checked and restarted into it: then the
// first check waits out the rest of the interval, so that a restart doesn't
// spend a request of GitHub's limit on a question just answered.
//
// It is started once the copy has passed its own health check, since no
// update installs over one not yet proven (reconcile-checks' docs/10, Open
// questions 3).
func (b *Business) Run(ctx context.Context) {
	if b.cantUpdate() != "" {
		return
	}

	if info, err := os.Stat(b.checkedPath()); err == nil {
		if since := b.cfg.Now().Sub(info.ModTime()); since >= 0 && since < checkEvery {
			if !b.cfg.Wait(ctx, checkEvery-since) {
				return
			}
		}
	}

	wait := checkEvery

	for {
		if b.check(ctx) {
			wait = checkEvery
		} else {
			wait = min(2*wait, backOffMax)
		}

		if !b.cfg.Wait(ctx, wait) {
			return
		}
	}
}

// CheckNow is Update now: it starts a check in the background, unless one
// is already under way, and returns at once. ctx is the program's own, not
// the request's, which ends with the page.
func (b *Business) CheckNow(ctx context.Context) error {
	if why := b.cantUpdate(); why != "" {
		return errors.New(why)
	}

	b.mu.Lock()
	busy := b.state != Idle
	if !busy {
		b.state = Checking
	}
	b.mu.Unlock()

	if !busy {
		go b.run(ctx)
	}

	return nil
}

// Forget lets this computer install again the versions it gave up on.
func (b *Business) Forget() error {
	if b.cfg.Updater == nil {
		return nil
	}

	return b.cfg.Updater.Forget()
}

// check takes the state from Idle and runs, unless something else already
// is. It reports false when the check failed, for Run's back-off; a check
// skipped because Update now is already under way is not a failure.
func (b *Business) check(ctx context.Context) bool {
	b.mu.Lock()
	if b.state != Idle {
		b.mu.Unlock()
		return true
	}
	b.state = Checking
	b.mu.Unlock()

	return b.run(ctx)
}

// run checks, installs, waits for any scan to finish and asks for the
// restart. The state is Checking when it starts. It reports whether the
// check reached an answer.
func (b *Business) run(ctx context.Context) bool {
	rel, ok, err := b.cfg.Updater.Apply(ctx)

	if err != nil {
		b.cfg.Log.Warn("the check for an update failed", "err", err)
		b.set(Idle, "", sentence(err), false)

		return false
	}

	b.recordCheck()

	if !ok {
		b.set(Idle, "", "", true)
		return true
	}

	b.set(Waiting, rel.Version, "", false)

	// Never mid-scan, and never while a PDF is being made
	// (docs/08-install-and-update.md, step 3).
	for b.cfg.Busy != nil && b.cfg.Busy() {
		select {
		case <-ctx.Done():
			// Closing anyway: the next start is the new version.
			return true
		case <-time.After(5 * time.Second):
		}
	}

	b.set(Restarting, rel.Version, "", false)
	b.cfg.Restart(rel.Version)

	return true
}

func (b *Business) set(s State, installed, problem string, latest bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.state, b.installed, b.problem, b.latest = s, installed, problem, latest
}

// recordCheck marks a check that reached an answer: something installed, or
// nothing to install. One that failed (offline, GitHub down) is not, so
// Settings shows when the program last really heard from GitHub.
func (b *Business) recordCheck() {
	path := b.checkedPath()
	now := b.cfg.Now()

	if err := os.WriteFile(path, nil, 0o600); err == nil {
		err = os.Chtimes(path, now, now)
		if err == nil {
			return
		}
	}

	b.cfg.Log.Warn("could not record the check for an update", "path", path)
}

// sentence is an error as a person reads it: a capital first letter and a
// full stop.
func sentence(err error) string {
	r := []rune(err.Error())
	if len(r) == 0 {
		return ""
	}

	r[0] = unicode.ToUpper(r[0])

	if last := r[len(r)-1]; last != '.' && last != '?' && last != '!' {
		r = append(r, '.')
	}

	return string(r)
}
