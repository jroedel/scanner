// Package choices is the options of a scan as a form lists them: the
// scanner, where the paper goes, colour, resolution, what it makes and the
// languages a PDF is read in, each with the one a profile has marked.
//
// Two pages show them: the profile's own form (profilesapp), which saves
// them, and the scan form (scanapp), which scans with them once. They are
// here, and not in either app, because an App package never imports
// another, and because two copies of "what a person may choose" would
// drift: a new colour offered on one form and not the other.
package choices

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/ocr"
)

// Choice is one option of a field: what is sent when it is chosen, what
// the person reads, and whether it is the one now.
type Choice struct {
	Value, Words string
	Chosen       bool
}

// What a profile makes, as one field of a form: two settings (the output,
// and whether a PDF is read) behind one question.
const (
	MakesSearchable = "searchable-pdf"
	MakesPDF        = "pdf"
	MakesPictures   = "pictures"
)

// ParseMakes sets p's output, and whether it is read, from a form's value
// for what it makes. A value it doesn't know leaves both as they were, so
// profilebus says what is missing.
func ParseMakes(value string, p *profilebus.Profile) {
	switch value {
	case MakesSearchable:
		p.Output, p.OCR = profilebus.PDF, true
	case MakesPDF:
		p.Output, p.OCR = profilebus.PDF, false
	case MakesPictures:
		p.Output, p.OCR = profilebus.Pictures, false
	}
}

// ScannerName is the name of scanner id, or of the default scanner when id
// is empty, or none when there is no such scanner.
func ScannerName(list []scannerbus.Scanner, id, none string) string {
	want := func(s scannerbus.Scanner) bool { return s.Default }
	if id != "" {
		want = func(s scannerbus.Scanner) bool { return s.ID == id }
	}

	if i := slices.IndexFunc(list, want); i >= 0 {
		return list[i].Name
	}

	return none
}

// Scanners are the default scanner, and each one added; chosen is the
// scanner's ID, empty for the default.
func Scanners(list []scannerbus.Scanner, chosen string) []Choice {
	out := []Choice{{Value: "", Words: "The default scanner (" + ScannerName(list, "", "no scanner added yet") + ")", Chosen: chosen == ""}}
	for _, s := range list {
		out = append(out, Choice{Value: s.ID, Words: s.Name, Chosen: s.ID == chosen})
	}

	return out
}

// Sources are the places the paper can go.
func Sources(chosen profilebus.Source) []Choice {
	var out []Choice
	for _, s := range profilebus.Sources {
		out = append(out, Choice{Value: string(s), Words: profilebus.SourceWords[s], Chosen: s == chosen})
	}

	return out
}

// Colors are colour, grey, and black and white.
func Colors(chosen profilebus.Color) []Choice {
	var out []Choice
	for _, c := range profilebus.Colors {
		// "grey" in a sentence, "Grey" as a choice of its own.
		w := profilebus.ColorWords[c]
		out = append(out, Choice{Value: string(c), Words: strings.ToUpper(w[:1]) + w[1:], Chosen: c == chosen})
	}

	return out
}

// Resolutions are those a form offers, and the one chosen if it is another
// (written in the config file by hand), so that saving keeps it.
func Resolutions(chosen int) []Choice {
	res := slices.Clone(profilebus.Resolutions)
	if chosen > 0 && !slices.Contains(res, chosen) {
		res = append(res, chosen)
		slices.Sort(res)
	}

	out := make([]Choice, 0, len(res))
	for _, n := range res {
		out = append(out, Choice{Value: strconv.Itoa(n), Words: strconv.Itoa(n) + " dpi", Chosen: n == chosen})
	}

	return out
}

// Papers are how much of the paper can be scanned, the one chosen marked;
// none chosen is the first, as a profile written without one is read.
func Papers(chosen profilebus.Paper) []Choice {
	if chosen == "" {
		chosen = profilebus.PaperAuto
	}

	var out []Choice
	for _, p := range profilebus.Papers {
		out = append(out, Choice{Value: string(p), Words: profilebus.PaperWords[p], Chosen: p == chosen})
	}

	return out
}

// Makes are what a scan can make, the one p makes chosen.
func Makes(p profilebus.Profile) []Choice {
	makes := MakesPictures
	if p.Output == profilebus.PDF {
		makes = map[bool]string{true: MakesSearchable, false: MakesPDF}[p.OCR]
	}

	var out []Choice
	for _, m := range []Choice{
		{Value: MakesSearchable, Words: "A searchable PDF: one file, its text read so it can be searched and copied"},
		{Value: MakesPDF, Words: "A PDF: one file, the pages as pictures"},
		{Value: MakesPictures, Words: "A picture a page, as the scanner sends it (JPEG)"},
	} {
		m.Chosen = m.Value == makes
		out = append(out, m)
	}

	return out
}

// Languages are the languages a form offers to read a PDF in: the default
// three, those Tesseract has, and any the profile names; each marked when
// Tesseract can't read it yet. The chosen first, in their order. find finds
// Tesseract, and may be nil.
func Languages(ctx context.Context, find func(ctx context.Context) (ocr.Tesseract, error), chosen []string) []Choice {
	var tess ocr.Tesseract
	if find != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		tess, _ = find(ctx)
		cancel()
	}

	codes := slices.Clone(chosen)
	for _, l := range slices.Concat(profilebus.DefaultLanguages, tess.Languages) {
		if !slices.Contains(codes, l) {
			codes = append(codes, l)
		}
	}

	out := make([]Choice, 0, len(codes))
	for _, l := range codes {
		words := ocr.Name(l)
		if tess.Path != "" && !tess.Has(l) {
			words += " (not installed: Settings says how to add it)"
		}

		out = append(out, Choice{Value: l, Words: words, Chosen: slices.Contains(chosen, l)})
	}

	return out
}
