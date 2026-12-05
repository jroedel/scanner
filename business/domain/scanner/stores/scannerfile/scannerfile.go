// Package scannerfile keeps the scanners added in config.toml, as
// [[scanner]] tables, through foundation/configfile, which keeps every
// other key in the file as it was.
//
//	[[scanner]]
//	id      = "00000000-0000-4000-8000-00000000e5c1"
//	name    = "Office scanner"
//	uuid    = "00000000-0000-4000-8000-00000000e5c1"
//	model   = "Example Scanner ES-1"
//	url     = "https://192.0.2.10:443/eSCL"
//	pin     = "…64 hex digits…"
//	default = true
//
// Written by the program; config.example.toml documents it.
package scannerfile

import (
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/configfile"
)

// key is the config's top-level key this store owns.
const key = "scanner"

// File is the store.
type File struct{ path string }

// New is the store for the config at path.
func New(path string) *File { return &File{path: path} }

type row struct {
	ID      string `toml:"id"`
	Name    string `toml:"name"`
	UUID    string `toml:"uuid,omitempty"`
	Model   string `toml:"model,omitempty"`
	URL     string `toml:"url"`
	Pin     string `toml:"pin,omitempty"`
	Default bool   `toml:"default,omitempty"`
}

// Load reads the scanners; none when the file or the key isn't there.
func (f *File) Load() ([]scannerbus.Scanner, error) {
	var t struct {
		Scanner []row `toml:"scanner"`
	}

	if err := configfile.Read(f.path, &t); err != nil {
		return nil, err
	}

	out := make([]scannerbus.Scanner, 0, len(t.Scanner))
	for _, r := range t.Scanner {
		if r.ID == "" || r.URL == "" {
			continue // a table edited by hand into something unusable
		}

		out = append(out, scannerbus.Scanner{
			ID: r.ID, Name: r.Name, UUID: r.UUID, Model: r.Model, URL: r.URL, Pin: r.Pin, Default: r.Default,
		})
	}

	return out, nil
}

// Save writes the scanners, replacing the [[scanner]] tables and nothing
// else.
func (f *File) Save(list []scannerbus.Scanner) error {
	rows := make([]row, 0, len(list))
	for _, s := range list {
		rows = append(rows, row{
			ID: s.ID, Name: s.Name, UUID: s.UUID, Model: s.Model, URL: s.URL, Pin: s.Pin, Default: s.Default,
		})
	}

	return configfile.Update(f.path, func(m map[string]any) error {
		if len(rows) == 0 {
			delete(m, key)
		} else {
			m[key] = rows
		}

		return nil
	})
}
