// Package paths resolves where this program keeps things on each operating
// system: its settings, its data (the lock, runtime.json, the log, the update
// state), and the program itself once installed.
//
//	settings        $XDG_CONFIG_HOME/<app>, or ~/.config/<app>
//	data            $XDG_DATA_HOME/<app>, or ~/.local/share/<app>
//	the program     ~/.local/bin
//	documents       XDG_DOCUMENTS_DIR in user-dirs.dirs, or ~/Documents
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
	"bufio"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Dirs is the resolved set of locations.
type Dirs struct {
	Config  string // the directory holding config.toml
	Data    string // the lock, runtime.json, the log, the update state
	Install string // where the program copies itself on its first run

	// Documents is the person's documents folder, the one the file manager
	// shows as Documents.
	Documents string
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
		Config:    filepath.Join(config, app),
		Data:      filepath.Join(data, app),
		Install:   filepath.Join(home, ".local", "bin"),
		Documents: documents(home, config),
	}, nil
}

// documents is the person's documents folder. Ubuntu names it in the
// language the account was made in, "Dokumente" or "Documentos", and writes
// the name in user-dirs.dirs (xdg-user-dirs), which is read here rather
// than by running xdg-user-dir: the file is the whole of what that program
// does, and a missing program would otherwise mean the English name. The
// file's lines look like
//
//	XDG_DOCUMENTS_DIR="$HOME/Dokumente"
//
// and only $HOME is ever expanded in them. A line naming $HOME itself means
// "no documents folder" (the format's own rule); ~/Documents is used then,
// as when there is no file.
func documents(home, config string) string {
	fallback := filepath.Join(home, "Documents")

	f, err := os.Open(filepath.Join(config, "user-dirs.dirs"))
	if err != nil {
		return fallback
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || key != "XDG_DOCUMENTS_DIR" {
			continue
		}

		value = strings.Trim(value, `"`)
		if rest, ok := strings.CutPrefix(value, "$HOME"); ok {
			value = home + rest
		}

		value = filepath.Clean(value)
		if !filepath.IsAbs(value) || value == filepath.Clean(home) {
			return fallback
		}

		return value
	}

	return fallback
}
