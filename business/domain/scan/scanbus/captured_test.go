package scanbus

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
)

// capturedCaps is what a real scanner said (foundation/escl/testdata), read
// as Scanner reads it.
func capturedCaps(t *testing.T, name string) escl.Capabilities {
	t.Helper()

	doc, err := os.ReadFile("../../../../foundation/escl/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}

	s := escltest.New()
	t.Cleanup(s.Close)
	s.UseCapabilities(doc)

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL})
	if err != nil {
		t.Fatal(err)
	}

	return caps
}

// Every profile a person can make, against what a real scanner offers: what
// is asked of it must be something it said it does. The hand-made scanners
// of the other tests are all of one make's shape; this is the one test of
// what a real offer does to the choice (CLAUDE.md: no scan is sent).
//
// The values are logged (go test -v) for whoever is reading how a scanner
// differs from the profile: the feeder of the M479fdw stops at 300 dpi, so a
// 600 dpi profile on it is a note and not an error.
func TestEveryProfileAgainstAnHPColorLaserJetsOffer(t *testing.T) {
	t.Parallel()

	caps := capturedCaps(t, "hp-color-laserjet-pro-mfp-m479fdw.capabilities.xml")

	for _, source := range profilebus.Sources {
		for _, color := range profilebus.Colors {
			for _, dpi := range profilebus.Resolutions {
				p := profilebus.Profile{Name: "Any", Source: source, Color: color, Resolution: dpi, Output: profilebus.PDF}

				set, notes, err := choose(caps, p)
				if err != nil {
					t.Errorf("%s, %s, %d dpi: %v", source, color, dpi, err)
					continue
				}

				src := map[escl.InputSource]*escl.Source{escl.Platen: caps.Platen, escl.Feeder: caps.ADFSimplex}[set.Source]
				if set.Duplex {
					src = caps.ADFDuplex
				}

				switch {
				case !slices.Contains(src.Resolutions, set.Resolution):
					t.Errorf("%s, %s, %d dpi: asked for %d dpi, not offered", source, color, dpi, set.Resolution)
				case !slices.Contains(src.ColorModes, set.ColorMode):
					t.Errorf("%s, %s, %d dpi: asked for %s, not offered", source, color, dpi, set.ColorMode)
				case !slices.Contains(src.Formats, set.Format):
					t.Errorf("%s, %s, %d dpi: asked for %s, not offered", source, color, dpi, set.Format)
				case set.Width > src.MaxWidth || set.Height > src.MaxHeight:
					t.Errorf("%s, %s, %d dpi: a region of %d × %d, beyond %d × %d", source, color, dpi, set.Width, set.Height, src.MaxWidth, src.MaxHeight)
				case !set.FormatExt:
					t.Errorf("%s, %s, %d dpi: the format wasn't named both ways, as this scanner lists it", source, color, dpi)
				case (set.Resolution != dpi) != hasNote(notes, "dpi"):
					t.Errorf("%s, %s, %d dpi: scanned at %d, notes %q", source, color, dpi, set.Resolution, notes)
				case source == profilebus.FeederBothSides && !set.Duplex:
					t.Errorf("%s, %s, %d dpi: a scanner with a duplex feeder scanned one side", source, color, dpi)
				}

				t.Logf("%-18s %-15s %4d dpi → %-6s %-9s %-14s %4d dpi, region %d × %d, duplex %v, %q",
					source, color, dpi, set.Source, set.Intent, set.ColorMode, set.Resolution, set.Width, set.Height, set.Duplex, notes)
			}
		}
	}
}

func hasNote(notes []string, word string) bool {
	return slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, word) })
}
