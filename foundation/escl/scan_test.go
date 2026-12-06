package escl_test

// Every test here sends scan jobs, and only ever to escltest's fake
// scanner on loopback (CLAUDE.md, section 6).

import (
	"bytes"
	"errors"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
)

// pinned is the fake scanner as an added scanner is: its certificate
// remembered.
func pinned(s *escltest.Server) escl.Scanner {
	if s.Certificate() == nil {
		return escl.Scanner{URL: s.URL}
	}

	return escl.Scanner{URL: s.URL, Pin: pinOf(s)}
}

func feederSettings(duplex bool) escl.Settings {
	return escl.Settings{
		Source: escl.Feeder, Duplex: duplex, ColorMode: "Grayscale8", Resolution: 300,
		Format: "image/jpeg", FormatExt: true, Intent: "Document", Width: 2550, Height: 3300,
	}
}

// pages collects every page of a job.
func pages(t *testing.T, c *escl.Client, j escl.Job) [][]byte {
	t.Helper()

	var out [][]byte

	for {
		var buf bytes.Buffer

		format, err := c.NextPage(t.Context(), j, &buf)
		if errors.Is(err, escl.ErrNoMorePages) {
			return out
		}
		if err != nil {
			t.Fatalf("page %d: %v", len(out)+1, err)
		}

		if format != "image/jpeg" {
			t.Errorf("page %d is %q", len(out)+1, format)
		}

		out = append(out, buf.Bytes())
	}
}

func TestTheGlassGivesOnePage(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	set := escl.Settings{Source: escl.Platen, ColorMode: "RGB24", Resolution: 600, Format: "image/jpeg", Intent: "Photo", Width: 2550, Height: 3508}

	j, err := c.Start(t.Context(), pinned(s), set)
	if err != nil {
		t.Fatal(err)
	}

	got := pages(t, &c, j)
	if len(got) != 1 {
		t.Fatalf("%d pages from the glass", len(got))
	}

	if _, err := jpeg.Decode(bytes.NewReader(got[0])); err != nil {
		t.Errorf("the page isn't a JPEG: %v", err)
	}

	sent := s.Settings()[0]
	for _, want := range []string{
		"<pwg:InputSource>Platen</pwg:InputSource>", "<scan:ColorMode>RGB24</scan:ColorMode>",
		"<scan:XResolution>600</scan:XResolution>", "<pwg:Height>3508</pwg:Height>", "<scan:Intent>Photo</scan:Intent>",
		"<pwg:ContentRegionUnits>escl:ThreeHundredthsOfInches</pwg:ContentRegionUnits>",
	} {
		if !strings.Contains(sent, want) {
			t.Errorf("the settings lack %s:\n%s", want, sent)
		}
	}

	// Duplex is the feeder's alone, and the extended format only when the
	// scanner lists it.
	if strings.Contains(sent, "Duplex") || strings.Contains(sent, "DocumentFormatExt") {
		t.Errorf("settings for the glass name duplex or the extended format:\n%s", sent)
	}
}

// The feeder gives a page per sheet, two with duplex, in order; and the
// job's Location naming "localhost" still reaches the scanner pinned.
func TestTheFeederGivesEverySheetInOrder(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	// In this order, not a map's: the duplex job must be the last one sent,
	// for the check of its settings below.
	for _, c2 := range []struct {
		duplex bool
		want   int
	}{{false, 3}, {true, 6}} {
		duplex, want := c2.duplex, c2.want

		s.LoadFeeder(3)

		j, err := c.Start(t.Context(), pinned(s), feederSettings(duplex))
		if err != nil {
			t.Fatal(err)
		}

		if !strings.HasPrefix(j.Path, "/eSCL/ScanJobs/") {
			t.Errorf("job path %q", j.Path)
		}

		got := pages(t, &c, j)
		if len(got) != want {
			t.Errorf("duplex %v: %d pages from 3 sheets, want %d", duplex, len(got), want)
		}

		// Each page is a shade darker than the one before: they came in order.
		var last uint8 = 255
		for i, b := range got {
			img, err := jpeg.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("page %d: %v", i+1, err)
			}

			r, _, _, _ := img.At(40, 50).RGBA()
			if shade := uint8(r >> 8); shade >= last {
				t.Errorf("page %d (shade %d) after one of shade %d: out of order", i+1, shade, last)
			} else {
				last = shade
			}
		}
	}

	last := s.Settings()[len(s.Settings())-1]
	if !strings.Contains(last, "<scan:Duplex>true</scan:Duplex>") || !strings.Contains(last, "<scan:DocumentFormatExt>image/jpeg</scan:DocumentFormatExt>") {
		t.Errorf("the duplex job's settings:\n%s", last)
	}
}

// A page not ready yet is asked for again, and comes.
func TestAPageNotReadyYetIsWaitedFor(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	s.LoadFeeder(2)
	s.NotReady(3)

	c := escl.Client{Wait: time.Millisecond}

	j, err := c.Start(t.Context(), pinned(s), feederSettings(false))
	if err != nil {
		t.Fatal(err)
	}

	if got := pages(t, &c, j); len(got) != 2 {
		t.Errorf("%d pages after waiting, want 2", len(got))
	}
}

func TestAnEmptyFeederAndABusyScannerAreRefused(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	if _, err := c.Start(t.Context(), pinned(s), feederSettings(false)); !isA[escl.Busy](err) {
		t.Errorf("an empty feeder: %v", err)
	}

	s.Sleep(true)
	if _, err := c.Start(t.Context(), pinned(s), escl.Settings{Source: escl.Platen}); !isA[escl.Busy](err) {
		t.Errorf("asleep: %v", err)
	}
}

// A jam part way stops the job with what came before it.
func TestAJamStopsTheJob(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	s.LoadFeeder(4)
	s.JamAfter(2)

	var c escl.Client

	j, err := c.Start(t.Context(), pinned(s), feederSettings(false))
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if _, err := c.NextPage(t.Context(), j, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := c.NextPage(t.Context(), j, &bytes.Buffer{}); !isA[escl.Refused](err) {
		t.Errorf("the page after the jam: %v", err)
	}

	st, err := c.Status(t.Context(), pinned(s))
	if err != nil || st.State != escl.Stopped || st.ADF != escl.ADFJam {
		t.Errorf("status after the jam: %+v, %v", st, err)
	}
}

func TestCancelDeletesTheJob(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	s.LoadFeeder(5)

	var c escl.Client

	j, err := c.Start(t.Context(), pinned(s), feederSettings(false))
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Cancel(t.Context(), j); err != nil {
		t.Fatal(err)
	}

	if got := s.Cancelled(); len(got) != 1 || got[0] != j.Path {
		t.Errorf("cancelled %v, want %s", got, j.Path)
	}

	// A job already gone is cancelled as far as anyone can tell.
	if err := c.Cancel(t.Context(), j); err != nil {
		t.Errorf("cancelling twice: %v", err)
	}
}

// A job over HTTPS needs the remembered certificate, as everything after
// adding does.
func TestAJobNeedsThePin(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	if _, err := c.Start(t.Context(), escl.Scanner{URL: s.URL}, escl.Settings{Source: escl.Platen}); !errors.Is(err, escl.ErrNotPinned) {
		t.Errorf("no pin: %v", err)
	}

	if _, err := c.Start(t.Context(), escl.Scanner{URL: s.URL, Pin: strings.Repeat("0", 64)}, escl.Settings{Source: escl.Platen}); !isA[escl.PinChanged](err) {
		t.Errorf("the wrong pin: %v", err)
	}

	if got := s.Settings(); len(got) != 0 {
		t.Errorf("a job reached a scanner that wasn't pinned: %v", got)
	}
}

// Values from a scanner's capabilities are escaped, not trusted, when sent
// back.
func TestSettingsAreEscaped(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	var c escl.Client

	if _, err := c.Start(t.Context(), pinned(s), escl.Settings{Source: escl.Platen, ColorMode: "RGB24</scan:ColorMode><evil/>"}); err != nil {
		t.Fatal(err)
	}

	if sent := s.Settings()[0]; strings.Contains(sent, "<evil/>") || !strings.Contains(sent, "RGB24&lt;/scan:ColorMode&gt;&lt;evil/&gt;") {
		t.Errorf("not escaped:\n%s", sent)
	}
}
