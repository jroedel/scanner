// Package profilebus is the profiles (docs/06-profiles.md): each one a button
// on the Scan page, holding everything about a scan so that scanning is one
// click.
//
// Two are preloaded, Document and Image, with the values Jeff chose on 5 Dec
// 2026. They are always there: they can be changed, renamed and hidden from
// the Scan page, but not deleted, and Reset to defaults puts one back as it
// came (docs/06 Open questions 2, decided 5 Dec 2026). The person's own are
// made as a copy of another, and can be deleted.
//
// The order of the list is the order of the buttons, and the first shown is
// the default: there is no separate "default" mark to keep in step with the
// order, which is what reordering already says.
//
// Each profile names its scanner, or none for the default scanner
// (docs/04 Open questions 3, decided 5 Dec 2026), and may name its own
// folder, or none for the scans folder.
//
// Kept in config.toml as [[profile]] tables (stores/profilefile). A
// preloaded profile not in the file is there with its default values, so a
// config written before profiles existed, or with none at all, still has
// both buttons.
package profilebus

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// Source is where the paper is. The values are what the config file holds.
type Source string

const (
	Glass           Source = "glass"
	Feeder          Source = "feeder"
	FeederBothSides Source = "feeder-both-sides"
)

// Sources is every source, in the order a form lists them.
var Sources = []Source{FeederBothSides, Feeder, Glass}

// Color is how the page is seen.
type Color string

const (
	Colour        Color = "colour"
	Grey          Color = "grey"
	BlackAndWhite Color = "black-and-white"
)

// Colors is every colour, in the order a form lists them.
var Colors = []Color{Colour, Grey, BlackAndWhite}

// Output is what a scan makes.
type Output string

const (
	// PDF is one PDF of every page; searchable when the profile reads
	// them (OCR).
	PDF Output = "pdf"

	// Pictures is a file per page, as the scanner sent it: JPEG, or PNG
	// from a scanner that sends only that (docs/07, "Images").
	Pictures Output = "jpeg"
)

// Outputs is every output, in the order a form lists them.
var Outputs = []Output{PDF, Pictures}

// DefaultLanguages are those a PDF is read in unless a profile says others:
// English, Spanish and German (Jeff, 5 Dec 2026; docs/07). Tesseract's
// codes.
var DefaultLanguages = []string{"eng", "spa", "deu"}

// Resolutions are those a form offers. A scanner that offers none of them
// gets the nearest it does, and the scan says so (scanbus).
var Resolutions = []int{100, 150, 200, 300, 400, 600, 1200}

// Paper is how much of the paper is scanned. A scanner asked for its largest
// area doesn't crop to the sheet: an HP Color LaserJet Pro MFP M479fdw
// returned 8.5 × 14 in pages, white below the end of a letter sheet (found
// 12 Dec 2026), so the size is the profile's to say. The values are what the
// config file holds.
type Paper string

const (
	// PaperAuto is letter, and longer when a sheet needs it: the scanner is
	// asked for a legal-length page, and what is below the 11th inch is cut
	// off only when nothing is printed there. A legal sheet with writing
	// low on it is kept whole; one with nothing there is a letter page.
	// What is left is white paper, never ink.
	PaperAuto Paper = "letter-or-longer"

	// PaperLetter is cut at 11 inches whatever is below.
	PaperLetter Paper = "letter"

	PaperA4    Paper = "a4"
	PaperLegal Paper = "legal"

	// PaperLargest is the largest area the scanner offers, as it was
	// before there was a choice.
	PaperLargest Paper = "largest"
)

// Papers is every paper size, in the order a form lists them.
var Papers = []Paper{PaperAuto, PaperLetter, PaperA4, PaperLegal, PaperLargest}

// PaperWords is each as a form says it.
var PaperWords = map[Paper]string{
	PaperAuto:    "Letter, longer when the sheet is: legal sheets with anything on their last 3 inches are kept whole",
	PaperLetter:  "Letter only: cut at 11 inches",
	PaperA4:      "A4",
	PaperLegal:   "Legal: 14 inches long",
	PaperLargest: "The largest the scanner scans",
}

// Profile is one button.
type Profile struct {
	ID   string
	Name string

	// Scanner is the scanner's ID, or empty for the default scanner.
	Scanner string

	Source     Source
	Color      Color
	Resolution int // dots per inch

	// Paper is how much of the page is scanned; empty is PaperAuto, which
	// is what a profile written before there was a choice gets.
	Paper Paper

	// Output is what it makes; OCR, for a PDF, whether its pages are read
	// so it can be searched, in Languages (Tesseract's codes, "eng").
	Output    Output
	OCR       bool
	Languages []string

	// Folder is where its scans are saved, an absolute path, or empty for
	// the scans folder.
	Folder string

	// Hidden is a button not shown on the Scan page.
	Hidden bool

	// LeaveOutBlank leaves out the pages with nothing on them, such as
	// the empty backs of one-sided sheets in a two-sided scan (docs/07,
	// "Blank pages"; Jeff, 5 Dec 2026). Off unless chosen: a page left out
	// is a page nobody sees again.
	LeaveOutBlank bool

	// StartWhenLoaded is a profile that starts by itself when paper is
	// put in its scanner's feeder (docs/05, "Start when paper is loaded";
	// Jeff, 5 Dec 2026): off unless chosen, for a feeder profile only, one
	// per scanner. A hidden profile doesn't: nothing on the Scan page would
	// say what started.
	StartWhenLoaded bool
}

// Describe is what p scans, in a sentence: "Both sides of every sheet in
// the feeder, in grey, at 300 dpi, as a searchable PDF.", and a second when
// it leaves out blank pages. Under its button, and on the Profiles page.
func (p Profile) Describe() string {
	d := fmt.Sprintf("%s, in %s, at %d dpi, %s.", SourceWords[p.Source], ColorWords[p.Color], p.Resolution, p.makes())
	if p.Paper != "" && p.Paper != PaperAuto {
		d += " Paper: " + PaperWords[p.Paper] + "."
	}
	if p.LeaveOutBlank {
		d += " Blank pages are left out."
	}

	return d
}

// makes is what it makes, as Describe ends.
func (p Profile) makes() string {
	switch {
	case p.Output == Pictures:
		return "as a picture a page"
	case p.OCR:
		return "as a searchable PDF"
	}

	return "as a PDF"
}

// SourceWords and ColorWords are a profile's settings as a person says
// them.
var (
	SourceWords = map[Source]string{
		Glass:           "From the glass",
		Feeder:          "Every sheet in the feeder",
		FeederBothSides: "Both sides of every sheet in the feeder",
	}
	ColorWords = map[Color]string{
		Colour:        "colour",
		Grey:          "grey",
		BlackAndWhite: "black and white",
	}
)

// Preloaded reports whether p is one of the two that came with the program.
func (p Profile) Preloaded() bool { return p.ID == DocumentID || p.ID == ImageID }

// The two preloaded (docs/06, "The two preloaded"). Their output, a
// searchable PDF for Document and JPEG for Image (Jeff, 5 Dec 2026), comes
// with docs/07; until then both keep the pages as the scanner sends them.
const (
	DocumentID = "document"
	ImageID    = "image"
)

var preloaded = []Profile{
	{ID: DocumentID, Name: "Document", Source: FeederBothSides, Color: Grey, Resolution: 300, Paper: PaperAuto, Output: PDF, OCR: true, Languages: DefaultLanguages},
	{ID: ImageID, Name: "Image", Source: Glass, Color: Colour, Resolution: 600, Paper: PaperAuto, Output: Pictures},
}

// Default is the preloaded profile id as it came.
func Default(id string) (Profile, bool) {
	i := slices.IndexFunc(preloaded, func(p Profile) bool { return p.ID == id })
	if i < 0 {
		return Profile{}, false
	}

	p := preloaded[i]
	p.Languages = slices.Clone(p.Languages)

	return p, true
}

// Storer keeps the profiles.
type Storer interface {
	Load() ([]Profile, error)
	Save([]Profile) error
}

// Config is what the profiles need.
type Config struct {
	Store Storer

	// Home is the home folder, for a folder written "~/Scans". Empty is
	// the user's own.
	Home string
}

// Invalid is a change refused, with the field it is about and a sentence
// that says what to do.
type Invalid struct {
	Field    string
	Sentence string
}

func (e Invalid) Error() string { return e.Sentence }

// ErrNotFound is a profile ID that names none.
var ErrNotFound = errors.New("there is no such profile")

// Business is the rules.
type Business struct {
	cfg Config

	// mu makes each change one read and one write: two pages saving at
	// once must not each read the old list.
	mu sync.Mutex
}

// New makes one.
func New(cfg Config) *Business {
	return &Business{cfg: cfg}
}

// Profiles is every profile, in the order of the buttons.
func (b *Business) Profiles() ([]Profile, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.load()
}

// Shown is the profiles on the Scan page, the default first.
func (b *Business) Shown() ([]Profile, error) {
	list, err := b.Profiles()

	return slices.DeleteFunc(list, func(p Profile) bool { return p.Hidden }), err
}

// Profile is the profile id.
func (b *Business) Profile(id string) (Profile, error) {
	list, err := b.Profiles()
	if err != nil {
		return Profile{}, err
	}

	i := slices.IndexFunc(list, func(p Profile) bool { return p.ID == id })
	if i < 0 {
		return Profile{}, ErrNotFound
	}

	return list[i], nil
}

// load is the stored list, with each preloaded profile it lacks added where
// it came: Document first and Image second in a list that has neither.
func (b *Business) load() ([]Profile, error) {
	list, err := b.cfg.Store.Load()
	if err != nil {
		return nil, err
	}

	for i, p := range preloaded {
		if !slices.ContainsFunc(list, func(q Profile) bool { return q.ID == p.ID }) {
			p.Languages = slices.Clone(p.Languages)
			list = slices.Insert(list, min(i, len(list)), p)
		}
	}

	// A profile written before outputs existed (milestone 4) keeps what it
	// made then: pictures. Document, which was to be a searchable PDF all
	// along, becomes one.
	for i := range list {
		if list[i].Output != "" {
			continue
		}

		list[i].Output = Pictures
		if list[i].ID == DocumentID {
			list[i].Output, list[i].OCR = PDF, true
		}
	}

	for i := range list {
		if list[i].Paper == "" {
			list[i].Paper = PaperAuto
		}

		if len(list[i].Languages) == 0 {
			list[i].Languages = slices.Clone(DefaultLanguages)
		}
	}

	return list, nil
}

// change is one read, an edit, and one write.
func (b *Business) change(edit func(list []Profile) ([]Profile, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	list, err := b.load()
	if err != nil {
		return err
	}

	list, err = edit(list)
	if err != nil {
		return err
	}

	return b.cfg.Store.Save(list)
}

// at is the index of id in list, or ErrNotFound.
func at(list []Profile, id string) (int, error) {
	i := slices.IndexFunc(list, func(p Profile) bool { return p.ID == id })
	if i < 0 {
		return 0, ErrNotFound
	}

	return i, nil
}

// Save changes a profile's settings. The ID says which; Hidden is kept as
// it was (Hide and Show change it).
func (b *Business) Save(p Profile) (Profile, error) {
	err := b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, p.ID)
		if err != nil {
			return nil, err
		}

		p.Hidden = list[i].Hidden

		if p, err = b.valid(p, list); err != nil {
			return nil, err
		}

		list[i] = p

		return list, nil
	})

	return p, err
}

// Copy makes a new profile from another: "Copy of Document", just after
// it, with its settings, shown.
func (b *Business) Copy(id string) (Profile, error) {
	var made Profile

	err := b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		made = list[i]
		made.ID = strings.ToLower(rand.Text()[:8])
		made.Hidden = false
		made.StartWhenLoaded = false // one per scanner: the original keeps it
		made.Name = freeName(list, "Copy of "+list[i].Name)

		return slices.Insert(list, i+1, made), nil
	})

	return made, err
}

// freeName is name, or name with " 2", " 3" on, the first no profile has.
func freeName(list []Profile, name string) string {
	try := name
	for n := 2; taken(list, try, ""); n++ {
		try = fmt.Sprintf("%s %d", name, n)
	}

	return try
}

// taken reports whether a profile other than except is called name, as a
// person reads names: "document" is Document.
func taken(list []Profile, name, except string) bool {
	return slices.ContainsFunc(list, func(p Profile) bool {
		return p.ID != except && strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(name))
	})
}

// Delete removes one of the person's own profiles. A preloaded one can be
// hidden instead.
func (b *Business) Delete(id string) error {
	return b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		if list[i].Preloaded() {
			return nil, Invalid{Sentence: list[i].Name + " came with Scanner and can't be deleted. Hide it to take it off the Scan page."}
		}

		if len(shown(slices.Delete(slices.Clone(list), i, i+1))) == 0 {
			return nil, Invalid{Sentence: "This is the only button on the Scan page. Show another before deleting it."}
		}

		return slices.Delete(list, i, i+1), nil
	})
}

// Reset puts a preloaded profile back as it came, in its place in the list,
// and shown.
func (b *Business) Reset(id string) error {
	def, ok := Default(id)
	if !ok {
		return Invalid{Sentence: "Only Document and Image have defaults to go back to."}
	}

	return b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		// Its own name back, unless one of the person's profiles has taken
		// it meanwhile: then it keeps the name it has.
		if taken(list, def.Name, id) {
			def.Name = list[i].Name
		}

		list[i] = def

		return list, nil
	})
}

// Hide takes a profile off the Scan page. The last one shown stays.
func (b *Business) Hide(id string) error {
	return b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		list[i].Hidden = true
		if len(shown(list)) == 0 {
			return nil, Invalid{Sentence: "This is the only button on the Scan page. Show another before hiding it."}
		}

		return list, nil
	})
}

// Show puts a hidden profile back on the Scan page.
func (b *Business) Show(id string) error {
	return b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		list[i].Hidden = false

		return list, nil
	})
}

// Move moves a profile one place up (by -1) or down (by 1). The first
// shown is the default.
func (b *Business) Move(id string, by int) error {
	return b.change(func(list []Profile) ([]Profile, error) {
		i, err := at(list, id)
		if err != nil {
			return nil, err
		}

		j := i + by
		if by != -1 && by != 1 || j < 0 || j >= len(list) {
			return list, nil // already first, or last: nothing to do
		}

		list[i], list[j] = list[j], list[i]

		return list, nil
	})
}

// ForgetScanner sends the profiles that named a removed scanner to the
// default one, so that no button names a scanner that isn't there.
func (b *Business) ForgetScanner(scannerID string) error {
	return b.change(func(list []Profile) ([]Profile, error) {
		for i := range list {
			if list[i].Scanner == scannerID {
				list[i].Scanner = ""
			}
		}

		return list, nil
	})
}

func shown(list []Profile) []Profile {
	return slices.DeleteFunc(slices.Clone(list), func(p Profile) bool { return p.Hidden })
}

// maxName is the longest name a button holds without wrapping badly; and a
// file name carries it.
const maxName = 40

// valid checks a profile's settings, and tidies what a person typed: the
// name's spaces, a folder written "~/Scans".
func (b *Business) valid(p Profile, list []Profile) (Profile, error) {
	p.Name = strings.Join(strings.Fields(p.Name), " ")

	switch {
	case p.Name == "":
		return p, Invalid{"name", "Give the profile a name: it is what its button says."}
	case utf8.RuneCountInString(p.Name) > maxName:
		return p, Invalid{"name", fmt.Sprintf("Make the name shorter: %d letters at most.", maxName)}
	case strings.ContainsAny(p.Name, `/\`):
		return p, Invalid{"name", "Leave / and \\ out of the name: it is part of each file's name."}
	case taken(list, p.Name, p.ID):
		return p, Invalid{"name", "Another profile is called " + p.Name + ". Choose another name."}
	}

	p, err := settings(p)
	if err != nil {
		return p, err
	}

	if p.StartWhenLoaded {
		if p.Source == Glass {
			return p, Invalid{"start", "Only a profile that scans from the feeder can start when paper is put in it."}
		}

		// One per scanner, or two scans would race for the same paper.
		// Profiles naming the default scanner in two ways ("the default"
		// and its name) can't be told apart here; the watch takes the
		// first of them (scanbus, Watch).
		if i := slices.IndexFunc(list, func(q Profile) bool {
			return q.ID != p.ID && q.StartWhenLoaded && q.Scanner == p.Scanner
		}); i >= 0 {
			return p, Invalid{"start", list[i].Name + " already starts by itself when paper is put in that scanner's feeder. Turn it off there first."}
		}
	}

	folder, err := b.folder(p.Folder)
	if err != nil {
		return p, err
	}

	p.Folder = folder

	return p, nil
}

// Check validates the settings of a scan made once, from the scan form, and
// tidies them: the folder written "~/Scans" is made absolute. It is what
// Save asks of a profile except for what only a saved profile has: a name
// of its own, and starting by itself. Nothing is saved.
func (b *Business) Check(p Profile) (Profile, error) {
	p, err := settings(p)
	if err != nil {
		return p, err
	}

	p.StartWhenLoaded, p.Hidden = false, false

	folder, err := b.folder(p.Folder)
	if err != nil {
		return p, err
	}

	p.Folder = folder

	return p, nil
}

// settings checks what is scanned, how and what it makes: everything but
// the name, the folder and starting by itself.
func settings(p Profile) (Profile, error) {
	if !slices.Contains(Sources, p.Source) {
		return p, Invalid{"source", "Choose where the paper goes: the glass or the feeder."}
	}

	if !slices.Contains(Colors, p.Color) {
		return p, Invalid{"color", "Choose colour, grey, or black and white."}
	}

	if p.Paper == "" {
		p.Paper = PaperAuto
	}

	if !slices.Contains(Papers, p.Paper) {
		return p, Invalid{"paper", "Choose how much of the paper to scan: letter, A4, legal, or the largest the scanner scans."}
	}

	if !slices.Contains(Outputs, p.Output) {
		return p, Invalid{"output", "Choose what it makes: a PDF, or a picture a page."}
	}

	if p.Output != PDF {
		p.OCR = false // only a PDF is read
	}

	// In the order given, which Tesseract reads as most likely first; each
	// once.
	var langs []string
	for _, l := range p.Languages {
		if validLanguage(l) && !slices.Contains(langs, l) {
			langs = append(langs, l)
		}
	}

	p.Languages = langs

	if p.OCR && len(p.Languages) == 0 {
		return p, Invalid{"languages", "Choose at least one language for the PDF to be read in."}
	}

	if len(p.Languages) == 0 {
		p.Languages = slices.Clone(DefaultLanguages)
	}

	if p.Resolution < 50 || p.Resolution > 2400 {
		return p, Invalid{"resolution", "Choose a resolution between 50 and 2400 dpi; 300 is usual for documents."}
	}

	return p, nil
}

// folder is a folder as a person typed it, made absolute: "~/Scans" is in
// the home folder. A relative one is refused: relative to what would be a
// guess.
func (b *Business) folder(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", nil
	}

	if rest, ok := strings.CutPrefix(typed, "~"); ok && (rest == "" || rest[0] == '/') {
		home := b.cfg.Home
		if home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return "", Invalid{"folder", "Scanner can't tell where your home folder is. Write the folder's whole path, starting with /."}
			}

			home = h
		}

		typed = home + rest
	}

	if !filepath.IsAbs(typed) {
		return "", Invalid{"folder", "Write the folder's whole path, starting with / or ~/, or leave it empty for the scans folder."}
	}

	return filepath.Clean(typed), nil
}

// validLanguage is a Tesseract language code: "eng", "chi_sim". Anything
// else would be passed to Tesseract as part of an argument.
func validLanguage(l string) bool {
	if l == "" || len(l) > 20 {
		return false
	}

	for _, r := range l {
		if (r < 'a' || r > 'z') && r != '_' {
			return false
		}
	}

	return true
}
