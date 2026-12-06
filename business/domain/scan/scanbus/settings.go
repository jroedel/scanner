package scanbus

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jroedel/scanner/foundation/escl"
)

// Source is where the paper is, as a person says it.
type Source string

const (
	Glass           Source = "glass"
	Feeder          Source = "feeder"
	FeederBothSides Source = "feeder, both sides"
)

// Color is how the page is seen.
type Color string

const (
	Colour        Color = "colour"
	Grey          Color = "grey"
	BlackAndWhite Color = "black and white"
)

// Preset is what one button scans: a profile, until profiles are their own
// (docs/06-profiles.md; business/domain/profile arrives with milestone 4).
type Preset struct {
	Name       string // the button, and the file's name: "Document"
	Source     Source
	Color      Color
	Resolution int // dots per inch
}

// The two preloaded (docs/06, "The two preloaded", Jeff 5 Dec 2026). Their
// output, PDF with OCR for Document and PNG for Image, arrives with
// docs/07; until then both keep the pages as the scanner sends them.
var (
	Document = Preset{Name: "Document", Source: FeederBothSides, Color: Grey, Resolution: 300}
	Image    = Preset{Name: "Image", Source: Glass, Color: Colour, Resolution: 600}
)

// colorModes is eSCL's word for each colour, the one asked for first.
var colorModes = map[Color][]string{
	Colour:        {"RGB24"},
	Grey:          {"Grayscale8"},
	BlackAndWhite: {"BlackAndWhite1"},
}

// formats are the page formats asked for, in order: JPEG, which every
// scanner seen offers and every viewer opens, then PNG. A scanner offering
// only PDF is refused for now; its pages can be kept when docs/07's PDFs
// arrive.
var formats = []string{"image/jpeg", "image/png"}

// choose turns a preset into a job's settings, from what the scanner offers:
// only what it offers is sent, and where that differs from the preset, a
// note says so (docs/05, "Only what the scanner's capabilities offer is
// sent; a profile asking for more uses the nearest offered and says so").
func choose(caps escl.Capabilities, p Preset) (escl.Settings, []string, error) {
	var notes []string

	set := escl.Settings{Intent: "Document"}
	if p.Color == Colour && p.Source == Glass {
		set.Intent = "Photo"
	}

	var src *escl.Source

	switch p.Source {
	case Glass:
		src, set.Source = caps.Platen, escl.Platen
		if src == nil {
			return set, nil, Invalid{"This scanner has no glass. Put the pages in its feeder, and use a profile that scans from the feeder."}
		}

	case Feeder, FeederBothSides:
		set.Source = escl.Feeder

		switch {
		case p.Source == FeederBothSides && caps.ADFDuplex != nil:
			src, set.Duplex = caps.ADFDuplex, true
		case caps.ADFSimplex != nil:
			src = caps.ADFSimplex
			if p.Source == FeederBothSides {
				notes = append(notes, "This scanner's feeder scans one side only, so only the front of each page was scanned.")
			}
		case caps.ADFDuplex != nil:
			src, set.Duplex = caps.ADFDuplex, true
		default:
			return set, nil, Invalid{"This scanner has no feeder. Put the page on its glass, and use Image."}
		}

	default:
		return set, nil, Invalid{fmt.Sprintf("%q is not a place paper goes in.", p.Source)}
	}

	set.Width, set.Height = src.MaxWidth, src.MaxHeight
	if set.Width == 0 || set.Height == 0 {
		set.Width, set.Height = 2550, 3300 // US Letter, for a scanner that doesn't say
	}

	// Colour: the one asked for, or the nearest that keeps the most.
	mode := ""
	for _, want := range colorModes[p.Color] {
		if slices.Contains(src.ColorModes, want) {
			mode = want
		}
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
			notes = append(notes, "This scanner can't scan in "+string(p.Color)+", so it scanned in "+describeMode(mode)+".")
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
