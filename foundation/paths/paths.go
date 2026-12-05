// Package paths resolves where this program keeps things on each operating
// system: its settings, its data (the lock, runtime.json, the log, the update
// state), and the program itself once installed.
//
//	settings        $XDG_CONFIG_HOME/<app>, or ~/.config/<app>
//	data            $XDG_DATA_HOME/<app>, or ~/.local/share/<app>
//	the program     ~/.local/bin
//
// docs/02-architecture.md, "Where files live", is the reasoning. The program
// lives where its own user can write, so that it can replace itself when it
// updates, without asking for an administrator (sion-backup#69 is what
// happened when it didn't).
//
// No default path resolves inside the source tree: this repository is public,
// and a config in it, with the network's scanners, would be one `git add -A`
// away from GitHub.
//
// This is a foundation leaf: it knows about directories, not about checks.
package paths

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
)

// Dirs is the resolved set of locations.
type Dirs struct {
	Config  string // the directory holding config.toml
	Data    string // the lock, runtime.json, the log, the update state
	Install string // where the program copies itself on its first run
}

// For resolves the directories for app: XDG, since Scanner runs on Ubuntu
// only (docs/02-architecture.md, "Where files live").
func For(app string) (Dirs, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Dirs{}, fmt.Errorf("paths: there is no home directory: %w", err)
	}

	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	data := cmp.Or(os.Getenv("XDG_DATA_HOME"), filepath.Join(home, ".local", "share"))

	return Dirs{
		Config:  filepath.Join(config, app),
		Data:    filepath.Join(data, app),
		Install: filepath.Join(home, ".local", "bin"),
	}, nil
}
