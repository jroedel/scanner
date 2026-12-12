// Package profilefile keeps the profiles in config.toml, as [[profile]]
// tables, through foundation/configfile, which keeps every other key in the
// file as it was.
//
//	[[profile]]
//	id         = "document"
//	name       = "Document"
//	scanner    = ""                    # a scanner's id; empty: the default scanner
//	source     = "feeder-both-sides"   # glass, feeder, feeder-both-sides
//	color      = "grey"                # colour, grey, black-and-white
//	resolution = 300
//	output     = "pdf"                 # pdf, or jpeg: a picture a page
//	ocr        = true                  # a PDF read so it can be searched
//	languages  = ["eng", "spa", "deu"] # Tesseract's codes
//	folder     = ""                    # empty: the scans folder
//	hidden     = false
//	start_when_loaded = false          # starts by itself when paper is put in the feeder
//
// Written by the program; config.example.toml documents it.
package profilefile

import (
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/foundation/configfile"
)

// key is the config's top-level key this store owns.
const key = "profile"

// File is the store.
type File struct{ path string }

// New is the store for the config at path.
func New(path string) *File { return &File{path: path} }

type row struct {
	ID         string   `toml:"id"`
	Name       string   `toml:"name"`
	Scanner    string   `toml:"scanner,omitempty"`
	Source     string   `toml:"source"`
	Color      string   `toml:"color"`
	Resolution int      `toml:"resolution"`
	Paper      string   `toml:"paper,omitempty"`
	Output     string   `toml:"output,omitempty"`
	OCR        bool     `toml:"ocr,omitempty"`
	Languages  []string `toml:"languages,omitempty"`
	Folder     string   `toml:"folder,omitempty"`
	Hidden     bool     `toml:"hidden,omitempty"`
	NoBlank    bool     `toml:"leave_out_blank,omitempty"`
	Start      bool     `toml:"start_when_loaded,omitempty"`
}

// Load reads the profiles; none when the file or the key isn't there.
func (f *File) Load() ([]profilebus.Profile, error) {
	var t struct {
		Profile []row `toml:"profile"`
	}

	if err := configfile.Read(f.path, &t); err != nil {
		return nil, err
	}

	out := make([]profilebus.Profile, 0, len(t.Profile))
	for _, r := range t.Profile {
		if r.ID == "" || r.Name == "" {
			continue // a table edited by hand into something unusable
		}

		out = append(out, profilebus.Profile{
			ID: r.ID, Name: r.Name, Scanner: r.Scanner,
			Source: profilebus.Source(r.Source), Color: profilebus.Color(r.Color), Resolution: r.Resolution, Paper: profilebus.Paper(r.Paper),
			Output: profilebus.Output(r.Output), OCR: r.OCR, Languages: r.Languages,
			Folder: r.Folder, Hidden: r.Hidden, LeaveOutBlank: r.NoBlank, StartWhenLoaded: r.Start,
		})
	}

	return out, nil
}

// Save writes the profiles, replacing the [[profile]] tables and nothing
// else.
func (f *File) Save(list []profilebus.Profile) error {
	rows := make([]row, 0, len(list))
	for _, p := range list {
		rows = append(rows, row{
			ID: p.ID, Name: p.Name, Scanner: p.Scanner,
			Source: string(p.Source), Color: string(p.Color), Resolution: p.Resolution, Paper: string(p.Paper),
			Output: string(p.Output), OCR: p.OCR, Languages: p.Languages,
			Folder: p.Folder, Hidden: p.Hidden, NoBlank: p.LeaveOutBlank, Start: p.StartWhenLoaded,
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
