package escl_test

import (
	"os"
	"slices"
	"testing"

	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
)

// What a real scanner said, as Scanner reads it. The documents in testdata
// are captures with a GET of ScannerCapabilities (never a scan job), their
// address, UUID and serial number replaced by invented ones; the model may be
// named, since what one model does is knowledge worth keeping (CLAUDE.md).

// captured reads a capture and serves it from the fake scanner.
func captured(t *testing.T, name string) escl.Capabilities {
	t.Helper()

	doc, err := os.ReadFile("testdata/" + name)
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

	onlyAsked(t, s)

	return caps
}

// An HP Color LaserJet Pro MFP M479fdw (found on a network, 12 Dec 2026): the
// glass scans to 1200 dpi, but its feeder only to 300; its width is letter's
// and its glass is A4 long; its feeder is legal long; it describes one
// setting profile per way in, naming "application/octet-stream" among its
// formats, and lists each format both ways, so a job must name it both ways.
func TestAnHPColorLaserJetsOffer(t *testing.T) {
	t.Parallel()

	caps := captured(t, "hp-color-laserjet-pro-mfp-m479fdw.capabilities.xml")

	if caps.MakeAndModel != "HP Color LaserJet Pro MFP M479fdw" || caps.UUID != "00000000-0000-4000-8000-00000000e5c2" {
		t.Errorf("identity: %q %q", caps.MakeAndModel, caps.UUID)
	}

	for name, src := range map[string]*escl.Source{"glass": caps.Platen, "feeder": caps.ADFSimplex, "both sides": caps.ADFDuplex} {
		if src == nil {
			t.Fatalf("no %s", name)
		}

		if !slices.Equal(src.ColorModes, []string{"BlackAndWhite1", "Grayscale8", "RGB24"}) {
			t.Errorf("%s colours: %v", name, src.ColorModes)
		}

		if !slices.Equal(src.Formats, []string{"application/octet-stream", "image/jpeg", "application/pdf"}) || !src.FormatExt {
			t.Errorf("%s formats: %v, ext %v", name, src.Formats, src.FormatExt)
		}

		if src.MaxWidth != 2550 {
			t.Errorf("%s width: %d", name, src.MaxWidth)
		}
	}

	if !slices.Equal(caps.Platen.Resolutions, []int{75, 100, 150, 200, 300, 400, 600, 1200}) || caps.Platen.MaxHeight != 3508 {
		t.Errorf("glass: %v, %d long", caps.Platen.Resolutions, caps.Platen.MaxHeight)
	}

	for _, src := range []*escl.Source{caps.ADFSimplex, caps.ADFDuplex} {
		if !slices.Equal(src.Resolutions, []int{75, 100, 150, 200, 300}) || src.MaxHeight != 4200 {
			t.Errorf("feeder: %v, %d long", src.Resolutions, src.MaxHeight)
		}
	}
}
