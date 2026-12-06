package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/jroedel/scanner/foundation/paths"
)

// app is the name of the program's folders on every system.
const app = "scanner"

// defaultPort is the port the app is served on unless the config says
// otherwise, or something else already holds it (then any free port).
//
// A fixed port, so that an open tab finds the program again after it restarts
// into an update (docs/03-the-local-app.md, "The port"). Below 32768, so it is
// never one the system hands out to outgoing connections, and not one any
// common program listens on. Not reconcile-checks' 7461, so that the two can
// run on one computer each on its usual port.
const defaultPort = 7470

// defaultCloseAfter is how long the program waits with no scan and no
// request from a page before it closes (docs/03-the-local-app.md, "When it
// closes"; Jeff, 5 Dec 2026). close_after = "0" keeps it open.
const defaultCloseAfter = 2 * time.Hour

// config is config.toml. config.example.toml is its documentation.
type config struct {
	// Data is where the lock, runtime.json, the log and the update state
	// live. Empty means the system's place for it (foundation/paths); with
	// --config, a folder named data beside the config file, so that a
	// development run never touches the real one (CLAUDE.md, section 6).
	Data string `toml:"data"`

	// Scans is the folder scans are saved in (docs/07, "Folders and
	// names"). Empty means Scans in the person's documents folder; with
	// --config, a folder named scans beside the config file, so that a
	// development run's invented pages never land among the person's real
	// scans (CLAUDE.md, section 6). It is made at the first scan, not here:
	// someone who only opens the program to look at it gets no new folder.
	Scans string `toml:"scans"`

	Port int `toml:"port"`

	// CloseAfter is how long without a scan or a request before the program
	// closes. Unset is defaultCloseAfter; "0" is "keep it open", which is
	// why duration remembers whether it was set at all.
	CloseAfter duration `toml:"close_after"`

	LogLevel string `toml:"log_level"`

	// Where the file was read from, and the folder it chose: shown in
	// Settings.
	file string

	// explicit is --config: development and the tests.
	explicit bool
}

// duration reads "2h" or "90m" from TOML, and "0" as zero. set is whether
// the file gave one, since zero means something of its own here.
type duration struct {
	time.Duration
	set bool
}

func (d *duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil || v < 0 {
		return fmt.Errorf("%q is not a length of time such as 2h or 90m, or 0", b)
	}

	d.Duration, d.set = v, true

	return nil
}

// loadConfig reads the config at path, or, when path is empty, the one in the
// system's place for it, which need not exist.
func loadConfig(path string) (config, error) {
	var c config

	explicit := path != ""
	if !explicit {
		dirs, err := paths.For(app)
		if err != nil {
			return c, err
		}

		path = filepath.Join(dirs.Config, "config.toml")
		c.Data = dirs.Data
		c.Scans = filepath.Join(dirs.Documents, "Scans")
	} else {
		abs, err := filepath.Abs(path)
		if err != nil {
			return c, err
		}

		path = abs
		c.Data = filepath.Join(filepath.Dir(path), "data")
		c.Scans = filepath.Join(filepath.Dir(path), "scans")
	}

	c.file = path
	c.explicit = explicit

	switch _, err := toml.DecodeFile(path, &c); {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist) && !explicit:
		// No config yet: the defaults are the whole configuration.
	default:
		return c, fmt.Errorf("reading %s: %w", path, err)
	}

	c.Port = cmp.Or(c.Port, defaultPort)

	if !c.CloseAfter.set {
		c.CloseAfter.Duration = defaultCloseAfter
	}

	if c.Port < 1024 || c.Port > 65535 {
		return c, fmt.Errorf("%s: port %d is not one this program can use; choose one between 1024 and 65535", path, c.Port)
	}

	if !filepath.IsAbs(c.Data) {
		c.Data = filepath.Join(filepath.Dir(path), c.Data)
	}

	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(c.Scans, "~/"); ok {
			c.Scans = filepath.Join(home, rest)
		}
	}

	if !filepath.IsAbs(c.Scans) {
		c.Scans = filepath.Join(filepath.Dir(path), c.Scans)
	}

	if err := os.MkdirAll(c.Data, 0o700); err != nil {
		return c, fmt.Errorf("making the data folder %s: %w", c.Data, err)
	}

	return c, nil
}
