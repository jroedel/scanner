package scanbus

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/foundation/escl"
)

// colorModes is eSCL's word for each colour.
var colorModes = map[profilebus.Color]string{
	profilebus.Colour:        "RGB24",
	profilebus.Grey:          "Grayscale8",
	profilebus.BlackAndWhite: "BlackAndWhite1",
}

// formats are the page formats asked for, in order: JPEG, which every
// scanner seen offers and every viewer opens, then PNG. A scanner offering
// only PDF is refused for now; its pages can be kept when docs/07's PDFs
// arrive.
var formats = []string{"image/jpeg", "image/png"}

// choose turns a profile into a job's settings, from what the scanner
// offers: only what it offers is sent, and where that differs from the
// profile, a
// note says so (docs/05, "Only what the scanner's capabilities offer is
// sent; a profile asking for more uses the nearest offered and says so").
func choose(caps escl.Capabilities, p profilebus.Profile) (escl.Settings, []string, error) {
	var notes []string

	set := escl.Settings{Intent: "Document"}
	if p.Color == profilebus.Colour && p.Source == profilebus.Glass {
		set.Intent = "Photo"
	}

	var src *escl.Source

	switch p.Source {
	case profilebus.Glass:
		src, set.Source = caps.Platen, escl.Platen
		if src == nil {
			return set, nil, Invalid{"This scanner has no glass. Put the pages in its feeder, and use a profile that scans from the feeder."}
		}

	case profilebus.Feeder, profilebus.FeederBothSides:
		set.Source = escl.Feeder

		switch {
		case p.Source == profilebus.FeederBothSides && caps.ADFDuplex != nil:
			src, set.Duplex = caps.ADFDuplex, true
		case caps.ADFSimplex != nil:
			src = caps.ADFSimplex
			if p.Source == profilebus.FeederBothSides {
				notes = append(notes, "This scanner's feeder scans one side only, so only the front of each page was scanned.")
			}
		case caps.ADFDuplex != nil:
			src, set.Duplex = caps.ADFDuplex, true
		default:
			return set, nil, Invalid{"This scanner has no feeder. Put the page on its glass, and use a profile that scans from the glass."}
		}

	default:
		return set, nil, Invalid{fmt.Sprintf("%q is not a place paper goes in.", p.Source)}
	}

	set.Width, set.Height = region(p.Paper, src)

	// Colour: the one asked for, or the nearest that keeps the most.
	mode := ""
	if want := colorModes[p.Color]; slices.Contains(src.ColorModes, want) {
		mode = want
	}

	if mode == "" {
		for _, fallback := range []string{"Grayscale8", "RGB24", "BlackAndWhite1"} {
			if slices.Contains(src.ColorModes, fallback) {
				mode = fallback
				break
			}
		}

		if mode == "" && len(src.ColorModes) > 0 {
			mode = src.ColorModes[0]
		}

		if mode != "" {
			notes = append(notes, "This scanner can't scan in "+describeMode(colorModes[p.Color])+", so it scanned in "+describeMode(mode)+".")
		}
	}

	if mode == "" {
		return set, nil, Invalid{"This scanner doesn't say which colours it scans in, so Scanner can't ask it to scan."}
	}

	set.ColorMode = mode

	// Resolution: the nearest offered, the higher of two equally near.
	res, ok := nearest(src, p.Resolution)
	if !ok {
		return set, nil, Invalid{"This scanner doesn't say which resolutions it scans at, so Scanner can't ask it to scan."}
	}

	if res != p.Resolution {
		notes = append(notes, fmt.Sprintf("Scanned at %d dpi: this scanner offers no %d.", res, p.Resolution))
	}

	set.Resolution = res

	// Format.
	for _, f := range formats {
		if slices.Contains(src.Formats, f) {
			set.Format = f
			break
		}
	}

	if set.Format == "" {
		return set, nil, Invalid{"This scanner sends its pages only as " + strings.Join(src.Formats, ", ") +
			", which Scanner can't keep yet."}
	}

	set.FormatExt = src.FormatExt

	return set, notes, nil
}

// Paper sizes in 300ths of an inch, eSCL's unit: 2550 × 3300 is US Letter.
const (
	letterWidth, letterHeight = 2550, 3300
	a4Width, a4Height         = 2480, 3508
	legalHeight               = 4200
)

// region is the area to scan: the paper's, and never more than the scanner
// scans. A scanner given more than the sheet hands back all of it, white
// below the sheet's end (an HP Color LaserJet Pro MFP M479fdw, 12 Dec 2026),
// so for PaperAuto the area is a legal sheet's and the pages are cut to
// letter afterwards when nothing is printed below (trimPages). A scanner that
// doesn't say how large it scans is taken to scan letter.
func region(paper profilebus.Paper, src *escl.Source) (int, int) {
	maxW, maxH := cmp.Or(src.MaxWidth, letterWidth), cmp.Or(src.MaxHeight, letterHeight)

	w, h := maxW, maxH // PaperLargest

	switch paper {
	case profilebus.PaperLetter:
		w, h = letterWidth, letterHeight
	case profilebus.PaperA4:
		w, h = a4Width, a4Height
	case profilebus.PaperLegal, profilebus.PaperAuto, "":
		w, h = letterWidth, legalHeight
	}

	return min(w, maxW), min(h, maxH)
}

// nearest is the resolution offered nearest to want.
func nearest(src *escl.Source, want int) (int, bool) {
	if len(src.Resolutions) == 0 {
		if src.MaxResolution == 0 {
			return 0, false
		}

		return min(max(want, src.MinResolution), src.MaxResolution), true
	}

	best := src.Resolutions[0]
	for _, r := range src.Resolutions {
		if d, bd := abs(r-want), abs(best-want); d < bd || (d == bd && r > best) {
			best = r
		}
	}

	return best, true
}

func abs(n int) int { return max(n, -n) }

// describeMode is eSCL's colour mode as a person says it.
func describeMode(mode string) string {
	switch mode {
	case "RGB24":
		return "colour"
	case "Grayscale8":
		return "grey"
	case "BlackAndWhite1":
		return "black and white"
	}

	return mode
}

// extension is a page's file extension for its MIME type.
func extension(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/tiff":
		return ".tif"
	case "application/pdf":
		return ".pdf"
	default:
		return ".jpg"
	}
}
