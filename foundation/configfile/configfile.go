// Package configfile reads and rewrites one TOML file that several parts of
// the program share: config.toml, where the person's settings, the scanners
// added and (later) the profiles all live (docs/02-architecture.md, "The
// config, sketched").
//
// Each part owns its own top-level keys and rewrites only those. Update
// reads the whole file, hands it over as a map for the part to change its
// keys in, and writes the whole file back, keeping every key it didn't
// touch: the port, the idle time, another part's tables, a key a later
// version wrote.
//
// Two things a shared file needs, and reconcile-checks' settingsfile (v0.1.7,
// where this comes from) had only the first of:
//
//   - The write is whole or not at all: a temporary file beside the real
//     one, synced, then renamed over it. A crash leaves the old file or the
//     new, never half of one.
//   - One lock per file for the whole process, not per store, so that the
//     scanners' Update and the profiles' Update can't each read the old
//     file and the second write lose the first's change.
//
// What doesn't survive a rewrite: comments and the order of keys, which
// encoding the map again can't keep. config.example.toml says so.
//
// This is a foundation leaf: it knows files and TOML, not what is in them.
package configfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/BurntSushi/toml"
)

// locks is one mutex per file, by absolute path.
var locks sync.Map // string → *sync.Mutex

func lock(path string) (unlock func(), err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	m, _ := locks.LoadOrStore(abs, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()

	return mu.Unlock, nil
}

// Header is written at the top of the file each time it is rewritten.
const Header = `# Scanner's settings. Scanner rewrites this file when something is changed on
# its pages, so comments written here by hand are not kept. Every setting is
# documented in config.example.toml, in the source code.

`

// Read decodes the file into v, under the file's lock so that it never sees
// a write half done. A file that doesn't exist leaves v as it was.
func Read(path string, v any) error {
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()

	switch _, err := toml.DecodeFile(path, v); {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("reading %s: %w", path, err)
	}
}

// Update reads the file as a map, lets change alter it, and writes it back
// whole. A file that doesn't exist is an empty map, and is made, with its
// folder. If change returns an error, nothing is written.
//
// change is called with the file's lock held: it must not call Read or
// Update on the same file.
func Update(path string, change func(m map[string]any) error) error {
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()

	m := map[string]any{}

	switch _, err := toml.DecodeFile(path, &m); {
	case err == nil, errors.Is(err, fs.ErrNotExist):
	default:
		return fmt.Errorf("reading %s: %w", path, err)
	}

	if err := change(m); err != nil {
		return err
	}

	var buf bytes.Buffer
	buf.WriteString(Header)

	if err := toml.NewEncoder(&buf).Encode(m); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return write(path, buf.Bytes())
}

// write replaces path with b, whole or not at all, readable only by this
// user: the file names the network's scanners and their addresses.
func write(path string, b []byte) error {
	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("making the folder %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer os.Remove(tmp.Name()) // harmless once renamed

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}

	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return nil
}
