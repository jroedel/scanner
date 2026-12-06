package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jroedel/scanner/app/domain/launchapp"
	"github.com/jroedel/scanner/app/sdk/mid"
	"github.com/jroedel/scanner/app/sdk/muxer"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/app/sdk/presence"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/profile/stores/profilefile"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/business/domain/scanner/stores/scannerfile"
	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/browser"
	"github.com/jroedel/scanner/foundation/desktop"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/lockfile"
	"github.com/jroedel/scanner/foundation/logger"
	"github.com/jroedel/scanner/foundation/mdns"
	"github.com/jroedel/scanner/foundation/ocr"
	"github.com/jroedel/scanner/foundation/selfupdate"
	"github.com/jroedel/scanner/foundation/web"
)

// shutdownGrace is how long requests in flight get once the program decides
// to close.
const shutdownGrace = 5 * time.Second

// start runs the program: it takes the lock, or hands over to the copy that
// holds it; then it binds the port, opens the browser and serves until Quit,
// a signal, or the idle time with nothing done (docs/03-the-local-app.md,
// "When it closes").
//
// It returns a relaunch when another copy must start once this one has let go
// of everything: after a rollback at start, and to restart into an update.
func start(opt options, stdout, stderr io.Writer) (*relaunch, error) {
	cfg, err := loadConfig(opt.config)
	if err != nil {
		return nil, err
	}

	lock, err := takeLock(cfg.Data, opt.waitForLock)
	if errors.Is(err, lockfile.ErrHeld) {
		return nil, handoff(cfg.Data, opt.noBrowser, stdout)
	}
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	logFile, err := openLog(cfg.Data)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	level, err := logger.Level(cfg.LogLevel)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", cfg.file, err)
	}

	// The log goes to the file, always: opened from its icon the program has
	// no terminal, and the file is the only place a failure can be read
	// afterwards. A crash's own report goes there too.
	log := logger.New(io.MultiWriter(logFile, quiet{stderr}), level)
	if err := debug.SetCrashOutput(logFile, debug.CrashOptions{}); err != nil {
		log.Warn("crash reports will not reach the log", "err", err)
	}

	// SetCrashOutput keeps its own handle on the file for as long as it is
	// set. Let go of it on the way out, before the file is closed.
	defer debug.SetCrashOutput(nil, debug.CrashOptions{})

	log.Info("starting", "version", version, "config", cfg.file, "data", cfg.Data, "scans", cfg.Scans)

	// Kept open, Scanner starts at login; with an idle time, it doesn't.
	// Read at every start, since the setting is the config file's.
	atLogin := loginEntry(opt, cfg.CloseAfter.Duration == 0, log)

	// The last update first, before anything a bad release could break
	// (reconcile-checks' docs/10, "Rollback, twice over"). A build whose key
	// can't be read still starts: it can't update, and says so, but a person
	// can still scan.
	updater, err := newUpdater(log)
	if err != nil {
		log.Error("this copy can't update itself", "err", err)
	}

	var trial selfupdate.Start

	if updater != nil {
		smoke, cancel := context.WithTimeout(context.Background(), time.Minute)
		trial = updater.Start(smoke)
		cancel()

		if trial.Outcome == selfupdate.RolledBack {
			log.Warn("this version did not start often enough and was given up; starting the previous one",
				"gave_up_on", trial.Failed, "now", trial.Version)

			return &relaunch{updater: updater, data: cfg.Data, args: relaunchArgs(opt, opt.noBrowser)}, nil
		}
	}

	k, err := keys(cfg.Data)
	if err != nil {
		return nil, err
	}

	ln, err := listen(cfg.Port, log)
	if err != nil {
		return nil, err
	}

	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := setPort(cfg.Data, k, ln.Addr().(*net.TCPAddr).Port); err != nil {
		ln.Close()
		return nil, err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctx, quit := context.WithCancel(ctx)
	defer quit()

	sessions := mid.New(k)

	// The idle time, or none with "keep it open" (close_after = "0").
	tracker := presence.New(cfg.CloseAfter.Duration, version)

	render, err := page.New(log, sessions, version)
	if err != nil {
		ln.Close()
		return nil, err
	}

	// The scanners: kept in the config file, found on the network by mDNS,
	// asked over eSCL. The eSCL client dials .local names through mDNS too,
	// which a pure-Go build can't otherwise resolve (foundation/mdns).
	// The profiles, the Scan page's buttons, kept in the same config file
	// (docs/06).
	profiles := profilebus.New(profilebus.Config{Store: profilefile.New(cfg.file)})

	finder := &mdns.Resolver{}
	esclClient := &escl.Client{Dial: finder.Dialer(nil)}
	scanners := scannerbus.New(scannerbus.Config{
		Store:    scannerfile.New(cfg.file),
		Finder:   finder,
		ESCL:     esclClient,
		Log:      log,
		OnRemove: profiles.ForgetScanner,
	})

	// Scanning, into the scans folder. A scan holds the program open: no
	// idle close and no restart into an update until it is over (Busy,
	// below, is the tracker's).
	scans := scanbus.New(scanbus.Config{
		Scanners: scanners,
		ESCL:     esclClient,
		Folder:   cfg.Scans,
		Hold:     tracker.Hold,
		Log:      log,
	})

	// The feeder watch: a profile that chose to starts by itself when paper
	// is put in its scanner's feeder (docs/05). Asks only about scanners a
	// profile watches, and nothing at all when none does.
	go scans.Watch(ctx, profiles, scanners, scanbus.WatchEvery)

	// Find the added scanners again by their UUIDs, once, in the
	// background: an address DHCP moved overnight is right before anyone
	// presses a button (docs/04, "Knowing one again").
	go scanners.LocateAll(ctx)

	// restartInto is the version to start once this copy has let go of the
	// lock and the port: set when an update was installed, by the regular
	// check or by Update now (updatebus), which ask through Restart.
	var restartInto atomic.Pointer[string]

	// An interface holding a nil pointer is not nil; updatebus must see none.
	var canUpdate updatebus.Updater
	if updater != nil {
		canUpdate = updater
	}

	key, _ := updateKey()

	updates := updatebus.New(updatebus.Config{
		Updater: canUpdate,
		Version: version,
		HasKey:  key != nil,
		Data:    cfg.Data,
		Busy:    tracker.Busy,
		Restart: func(v string) {
			restartInto.Store(&v)
			quit()
		},
		Log: log,
	})

	handler, err := muxer.New(muxer.Config{
		Log:        log,
		Version:    version,
		Port:       func() string { return port },
		Sessions:   sessions,
		Render:     render,
		Presence:   tracker,
		Quit:       quit,
		ConfigFile: cfg.file,
		DataDir:    cfg.Data,
		ScansDir:   cfg.Scans,
		CloseAfter: cfg.CloseAfter.Duration,
		AtLogin:    atLogin,
		Updates:    updates,
		Context:    ctx,
		Scanners:   scanners,
		Scans:      scans,
		Profiles:   profiles,
		Desktop:    desktop.Desktop{},
		FindOCR:    ocr.Find,
	})
	if err != nil {
		ln.Close()
		return nil, err
	}

	// Close after the idle time with nothing done; never with "keep it
	// open", where Wait returns only when ctx ends.
	go func() {
		tracker.Wait(ctx)

		if ctx.Err() == nil {
			log.Info("closing", "reason", "idle", "after", cfg.CloseAfter.Duration)
			quit()
		}
	}()

	// Once this copy answers its own /healthz, it has read its config and
	// served a page: an update on probation has passed. Only then do the
	// checks for the next one start, since no update installs over one not
	// yet proven (reconcile-checks' docs/10, Open questions 3).
	go func() {
		self := func() int { return ln.Addr().(*net.TCPAddr).Port }
		if !waitHealthy(ctx, self, version, restartWithin) {
			log.Warn("this copy never answered its own health check", "version", version)
			return
		}

		if updater == nil {
			return
		}

		updater.Passed()
		updates.Run(ctx)
	}()

	address := "http://127.0.0.1:" + port + "/open?k=" + url.QueryEscape(sessions.Mint())
	show(address, opt.noBrowser, stdout, log)

	if err := web.Serve(ctx, log, shutdownGrace, ln, handler); err != nil {
		return nil, err
	}

	if v := restartInto.Load(); v != nil {
		return &relaunch{updater: updater, data: cfg.Data, args: relaunchArgs(opt, true), want: *v}, nil
	}

	return nil, nil
}

// takeLock takes the single-instance lock, waiting up to wait for it if asked
// (a restart into an update waits for the old copy to let go).
func takeLock(data string, wait time.Duration) (*lockfile.Lock, error) {
	path := filepath.Join(data, "instance.lock")
	deadline := time.Now().Add(wait)

	for {
		lock, err := lockfile.Acquire(path)
		if !errors.Is(err, lockfile.ErrHeld) || time.Now().After(deadline) {
			return lock, err
		}

		time.Sleep(200 * time.Millisecond)
	}
}

// listen binds 127.0.0.1 on the configured port, or on any free port when
// something else holds it. Never 0.0.0.0: nothing on the network may reach
// this app (docs/03-the-local-app.md).
func listen(port int, log *slog.Logger) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err == nil {
		return ln, nil
	}

	log.Warn("the usual port is taken; using another", "port", port, "err", err)

	ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("could not listen on 127.0.0.1: %w", err)
	}

	return ln, nil
}

// handoff is a second start: the lock is held, so a copy is running. It asks
// that copy for a fresh launch token with this install's launch key, and opens
// the browser at it.
//
// The running copy may have only just started and not yet written its port,
// so this tries for a few seconds before giving up.
func handoff(data string, noBrowser bool, stdout io.Writer) error {
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(10 * time.Second)

	var last error
	for time.Now().Before(deadline) {
		rt, err := loadRuntime(data)
		if err == nil && rt.Port > 0 {
			var path string
			path, last = askForLaunch(client, rt)

			if last == nil {
				show("http://127.0.0.1:"+strconv.Itoa(rt.Port)+path, noBrowser, stdout, nil)
				return nil
			}
		} else if err != nil {
			last = err
		}

		time.Sleep(250 * time.Millisecond)
	}

	return fmt.Errorf("a copy of Scanner is already running, but did not answer: %v", last)
}

func askForLaunch(client *http.Client, rt runtimeFile) (string, error) {
	form := url.Values{launchapp.LaunchField: {rt.LaunchKey}}

	resp, err := client.PostForm("http://127.0.0.1:"+strconv.Itoa(rt.Port)+"/launch", form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the running copy answered %s", resp.Status)
	}

	path := strings.TrimSpace(string(body))
	if !strings.HasPrefix(path, "/open?") {
		return "", fmt.Errorf("the running copy answered %q", path)
	}

	return path, nil
}

// show opens the browser at address, and prints it as well: with
// --no-browser, where there is no browser to open, or when opening one failed.
// The address carries a one-time token, so printing it is harmless.
func show(address string, noBrowser bool, stdout io.Writer, log *slog.Logger) {
	if !noBrowser {
		err := browser.Open(address)
		if err == nil {
			return
		}

		if log != nil {
			log.Warn("could not open the browser", "err", err)
		}
	}

	fmt.Fprintln(stdout, address)
}

// quiet is a writer whose failures are ignored. The terminal is a convenience:
// opened from its icon the program may have none, and writing to it then
// fails, which must not stop the same line reaching the log file.
type quiet struct{ w io.Writer }

func (q quiet) Write(b []byte) (int, error) {
	q.w.Write(b)
	return len(b), nil
}
