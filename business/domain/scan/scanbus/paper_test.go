package scanbus_test

import (
	pic "image"
	"os"
	"strings"
	"testing"

	_ "image/jpeg"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
)

// heights are the pixels tall each file is.
func heights(t *testing.T, files []string) []int {
	t.Helper()

	var out []int

	for _, f := range files {
		r, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}

		cfg, _, err := pic.DecodeConfig(r)
		r.Close()

		if err != nil {
			t.Fatal(err)
		}

		out = append(out, cfg.Height)
	}

	return out
}

// onePicturePerSide is a profile whose files can be measured: 100 dpi, so
// that a letter page is 1100 pixels tall and a legal one 1400.
func onePicturePerSide(paper profilebus.Paper) profilebus.Profile {
	p := on(document, "office")
	p.Source, p.Resolution, p.Color = profilebus.Feeder, 100, profilebus.Grey
	p.Output, p.OCR, p.Paper = profilebus.Pictures, false, paper

	return p
}

// A letter sheet scanned as legal comes back with white below it, and is cut
// to letter; a sheet with writing low on it is a legal sheet, and is kept
// whole: nothing printed is ever lost (docs/05, "Paper size").
func TestALetterSheetIsCutAndALegalSheetWithWritingIsKept(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(3)
	h.fake.Tall(850, 1400, 2) // the second sheet has writing near its bottom

	started, err := h.bus.Start(t.Context(), onePicturePerSide(profilebus.PaperAuto))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Pages != 3 {
		t.Fatalf("over: %+v", s)
	}

	if got := heights(t, s.Files); len(got) != 3 || got[0] != 1100 || got[1] != 1400 || got[2] != 1100 {
		t.Errorf("the pages are %v pixels tall, want 1100, 1400, 1100", got)
	}

	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "kept whole: 1 page (2)") {
		t.Errorf("notes %q", s.Notes)
	}

	// What was asked of the scanner: a legal area, to be able to see one.
	if set := h.fake.Settings()[0]; !strings.Contains(set, "<pwg:Height>4200</pwg:Height>") {
		t.Errorf("asked for\n%s", set)
	}
}

// With a paper size chosen nothing is cut afterwards: the scanner is asked
// for that size, and what it gives is the page.
func TestAChosenPaperSizeIsAskedForAndNotCut(t *testing.T) {
	for paper, height := range map[profilebus.Paper]string{
		profilebus.PaperLetter: "3300",
		profilebus.PaperA4:     "3508",
		profilebus.PaperLegal:  "4200",
	} {
		h := setup(t, nil)
		h.fake.LoadFeeder(1)
		h.fake.Tall(850, 1400)

		started, err := h.bus.Start(t.Context(), onePicturePerSide(paper))
		if err != nil {
			t.Fatal(err)
		}

		s := h.wait(t, started.ID)
		if s.State != scanbus.Done {
			t.Fatalf("%s: %+v", paper, s)
		}

		if set := h.fake.Settings()[0]; !strings.Contains(set, "<pwg:Height>"+height+"</pwg:Height>") {
			t.Errorf("%s: asked for\n%s", paper, set)
		}

		if got := heights(t, s.Files); got[0] != 1400 {
			t.Errorf("%s: the page was cut to %v pixels", paper, got)
		}
	}
}

// A scanner whose pages are no longer than letter has nothing to cut, and
// its pages are not touched, not even written again.
func TestAPageNoLongerThanLetterIsNotTouched(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(1) // the fake's own pages are 110 pixels tall

	started, err := h.bus.Start(t.Context(), onePicturePerSide(profilebus.PaperAuto))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Notes) != 0 {
		t.Fatalf("over: %+v", s)
	}

	if got := heights(t, s.Files); got[0] != 110 {
		t.Errorf("the page is %v pixels tall", got)
	}
}
