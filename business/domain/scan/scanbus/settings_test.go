package scanbus

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/foundation/escl"
)

var (
	document, _ = profilebus.Default(profilebus.DocumentID)
	image, _    = profilebus.Default(profilebus.ImageID)
)

// source is a scanner's input with the usual offer: three colour modes,
// JPEG and PDF, 100 to 600 dpi.
func source() *escl.Source {
	return &escl.Source{
		ColorModes:  []string{"BlackAndWhite1", "Grayscale8", "RGB24"},
		Formats:     []string{"image/jpeg", "application/pdf"},
		Resolutions: []int{100, 200, 300, 600},
		MaxWidth:    2550, MaxHeight: 3508,
	}
}

func TestChooseAsksForWhatThePresetSaysWhenItIsOffered(t *testing.T) {
	caps := escl.Capabilities{Platen: source(), ADFSimplex: source(), ADFDuplex: source()}

	set, notes, err := choose(caps, document)
	if err != nil || len(notes) != 0 {
		t.Fatalf("err %v, notes %q", err, notes)
	}

	want := escl.Settings{Source: escl.Feeder, Duplex: true, ColorMode: "Grayscale8", Resolution: 300,
		Format: "image/jpeg", Intent: "Document", Width: 2550, Height: 3508}
	if set != want {
		t.Fatalf("got  %+v\nwant %+v", set, want)
	}

	set, _, _ = choose(caps, image)
	if set.Source != escl.Platen || set.Duplex || set.ColorMode != "RGB24" || set.Resolution != 600 || set.Intent != "Photo" {
		t.Fatalf("Image: %+v", set)
	}
}

func TestChooseUsesTheNearestOfferedAndSaysSo(t *testing.T) {
	src := source()
	src.ColorModes = []string{"Grayscale8"}
	src.Resolutions = []int{150, 450}

	set, notes, err := choose(escl.Capabilities{Platen: src}, profilebus.Profile{Name: "Photo", Source: profilebus.Glass, Color: profilebus.Colour, Resolution: 300})
	if err != nil {
		t.Fatal(err)
	}

	// 150 and 450 are equally near 300: the higher keeps more.
	if set.ColorMode != "Grayscale8" || set.Resolution != 450 {
		t.Fatalf("%+v", set)
	}

	want := []string{"This scanner can't scan in colour, so it scanned in grey.", "Scanned at 450 dpi: this scanner offers no 300."}
	if !slices.Equal(notes, want) {
		t.Fatalf("notes %q, want %q", notes, want)
	}
}

func TestChooseKeepsWithinARangeOfResolutions(t *testing.T) {
	src := source()
	src.Resolutions, src.MinResolution, src.MaxResolution = nil, 75, 400

	set, notes, err := choose(escl.Capabilities{Platen: src}, image)
	if err != nil || set.Resolution != 400 || len(notes) != 1 {
		t.Fatalf("err %v, set %+v, notes %q", err, set, notes)
	}
}

func TestChooseTakesTheFeederThereIs(t *testing.T) {
	// Asked for one side, offered only both: both, which is still every front.
	set, notes, err := choose(escl.Capabilities{ADFDuplex: source()}, profilebus.Profile{Name: "Fronts", Source: profilebus.Feeder, Color: profilebus.Grey, Resolution: 300})
	if err != nil || !set.Duplex || len(notes) != 0 {
		t.Fatalf("err %v, set %+v, notes %q", err, set, notes)
	}

	// Asked for both, offered one: the fronts, and a note.
	set, notes, err = choose(escl.Capabilities{ADFSimplex: source()}, document)
	if err != nil || set.Duplex || len(notes) != 1 {
		t.Fatalf("err %v, set %+v, notes %q", err, set, notes)
	}
}

func TestChooseRefusesWhatCannotBeAsked(t *testing.T) {
	pdfOnly := source()
	pdfOnly.Formats = []string{"application/pdf"}

	cases := []struct {
		name string
		caps escl.Capabilities
		p    profilebus.Profile
		want string
	}{
		{"no glass", escl.Capabilities{ADFSimplex: source()}, image, "This scanner has no glass."},
		{"no feeder", escl.Capabilities{Platen: source()}, document, "This scanner has no feeder."},
		{"only PDF", escl.Capabilities{Platen: pdfOnly}, image, "only as application/pdf"},
		{"no colours", escl.Capabilities{Platen: &escl.Source{Formats: []string{"image/jpeg"}, Resolutions: []int{300}}}, image, "which colours"},
		{"no resolutions", escl.Capabilities{Platen: &escl.Source{Formats: []string{"image/jpeg"}, ColorModes: []string{"RGB24"}}}, image, "which resolutions"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := choose(c.caps, c.p)

			inv, ok := errors.AsType[Invalid](err)
			if !ok || !strings.Contains(inv.Sentence, c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestASizeUnsaidIsLetter(t *testing.T) {
	src := source()
	src.MaxWidth, src.MaxHeight = 0, 0

	set, _, _ := choose(escl.Capabilities{Platen: src}, image)
	if set.Width != 2550 || set.Height != 3300 {
		t.Fatalf("%dx%d", set.Width, set.Height)
	}
}
