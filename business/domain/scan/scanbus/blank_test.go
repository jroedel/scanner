package scanbus_test

import (
	"os"
	"slices"
	"testing"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/foundation/blank"
)

// leavingOut is p leaving out blank pages.
func leavingOut(p profilebus.Profile) profilebus.Profile {
	p.LeaveOutBlank = true
	return p
}

// The empty backs of one-sided sheets in a two-sided scan are left out, the
// rest kept in order and numbered without gaps, and the scan says which.
func TestBlankPagesAreLeftOutAndSaid(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(3)
	h.fake.Blanks(2, 4)

	started, err := h.bus.Start(t.Context(), leavingOut(document))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Pages != 6 {
		t.Fatalf("over: %+v", s)
	}

	want := []string{
		"2026-12-05 14.32 Document-1.jpg", "2026-12-05 14.32 Document-2.jpg",
		"2026-12-05 14.32 Document-3.jpg", "2026-12-05 14.32 Document-4.jpg",
	}
	if got := bases(s.Files); !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}

	for _, f := range s.Files {
		if look, err := blank.File(f); err != nil || look.Blank {
			t.Fatalf("%s was kept, and is blank: %+v %v", f, look, err)
		}
	}

	if want := []string{"Pages 2 and 4 were blank, and were left out."}; !slices.Equal(s.Notes, want) {
		t.Fatalf("notes %q, want %q", s.Notes, want)
	}

	if got := h.files(t); len(got) != 4 {
		t.Fatalf("the folder holds %q: a blank page or a temporary file was left", got)
	}
}

func TestABlankPageIsLeftOutOfThePDF(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(2)
	h.fake.Blanks(2)

	started, err := h.bus.Start(t.Context(), leavingOut(pdfDocument))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 1 {
		t.Fatalf("over: %+v", s)
	}

	if n := pdfPages(t, s.Files[0]); n != 3 {
		t.Fatalf("the PDF has %d pages, want 3", n)
	}

	if !slices.Contains(s.Notes, "Page 2 was blank, and was left out.") {
		t.Fatalf("notes %q", s.Notes)
	}
}

// Every page blank is more likely paper the wrong way up than empty sheets:
// all are kept, and the scan says so.
func TestWhenEveryPageLooksBlankAllAreKept(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(2)
	h.fake.Blanks(1, 2, 3, 4)

	started, err := h.bus.Start(t.Context(), leavingOut(document))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 4 {
		t.Fatalf("over: %+v", s)
	}

	if want := []string{"Every page looked blank, so all were kept."}; !slices.Equal(s.Notes, want) {
		t.Fatalf("notes %q, want %q", s.Notes, want)
	}
}

// From one side only, every page blank may be paper face down: the scan
// says to turn it over.
func TestOneSideAllBlankSaysToTurnThePaperOver(t *testing.T) {
	h := setup(t, nil)
	h.fake.Blanks(1)

	started, err := h.bus.Start(t.Context(), leavingOut(image))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 1 {
		t.Fatalf("over: %+v", s)
	}

	if !slices.Contains(s.Notes, "Every page looked blank, so all were kept. If the paper went in the other way up, turn it over and press Image again.") {
		t.Fatalf("notes %q", s.Notes)
	}
}

// A profile that doesn't choose it keeps every page.
func TestBlankPagesAreKeptUnlessChosen(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(2)
	h.fake.Blanks(2, 4)

	started, err := h.bus.Start(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 4 || len(s.Notes) != 0 {
		t.Fatalf("over: %+v", s)
	}

	if _, err := os.Stat(s.Files[1]); err != nil {
		t.Fatal(err)
	}
}
