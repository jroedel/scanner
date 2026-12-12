package choices_test

import (
	"testing"

	"github.com/jroedel/scanner/app/sdk/choices"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
)

func chosen(list []choices.Choice) string {
	for _, c := range list {
		if c.Chosen {
			return c.Value
		}
	}

	return ""
}

// What a profile makes is two settings behind one question, and the
// question and the settings must agree both ways.
func TestWhatItMakesRoundTrips(t *testing.T) {
	t.Parallel()

	for _, value := range []string{choices.MakesSearchable, choices.MakesPDF, choices.MakesPictures} {
		var p profilebus.Profile

		choices.ParseMakes(value, &p)

		if got := chosen(choices.Makes(p)); got != value {
			t.Errorf("%s came back as %q", value, got)
		}
	}

	p := profilebus.Profile{Output: profilebus.PDF, OCR: true}
	choices.ParseMakes("nonsense", &p)

	if !p.OCR || p.Output != profilebus.PDF {
		t.Error("a value that isn't one changed the profile")
	}
}

// A resolution written in the config by hand is offered, so that a form
// doesn't silently change it.
func TestAnUnusualResolutionIsKept(t *testing.T) {
	t.Parallel()

	if got := chosen(choices.Resolutions(450)); got != "450" {
		t.Errorf("chose %q", got)
	}

	if got := chosen(choices.Resolutions(300)); got != "300" {
		t.Errorf("chose %q", got)
	}
}
