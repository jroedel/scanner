package profilebus_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/profile/stores/profilefile"
)

// setup is the profiles kept in a config file of the test's own.
func setup(t *testing.T) (*profilebus.Business, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")

	return profilebus.New(profilebus.Config{Store: profilefile.New(path), Home: "/home/someone"}), path
}

func names(t *testing.T, b *profilebus.Business) []string {
	t.Helper()

	list, err := b.Profiles()
	if err != nil {
		t.Fatal(err)
	}

	var out []string
	for _, p := range list {
		n := p.Name
		if p.Hidden {
			n += " (hidden)"
		}

		out = append(out, n)
	}

	return out
}

func want(t *testing.T, b *profilebus.Business, w ...string) {
	t.Helper()

	if got := names(t, b); !slices.Equal(got, w) {
		t.Fatalf("profiles %q, want %q", got, w)
	}
}

func invalid(t *testing.T, err error, field, words string) {
	t.Helper()

	inv, ok := errors.AsType[profilebus.Invalid](err)
	if !ok || inv.Field != field || !strings.Contains(inv.Sentence, words) {
		t.Fatalf("got %#v, want %s: %q", err, field, words)
	}
}

func TestWithNothingStoredTheTwoPreloadedAreThere(t *testing.T) {
	b, _ := setup(t)

	want(t, b, "Document", "Image")

	doc, err := b.Profile(profilebus.DocumentID)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Source != profilebus.FeederBothSides || doc.Color != profilebus.Grey || doc.Resolution != 300 || doc.Scanner != "" || doc.Folder != "" {
		t.Fatalf("Document: %+v", doc)
	}

	if got := doc.Describe(); got != "Both sides of every sheet in the feeder, in grey, at 300 dpi, as a searchable PDF." {
		t.Fatalf("Describe: %q", got)
	}

	// Off as it comes: a page left out is one nobody sees again.
	if doc.LeaveOutBlank {
		t.Fatal("Document leaves out blank pages as it comes")
	}

	doc.LeaveOutBlank = true
	if got := doc.Describe(); got != "Both sides of every sheet in the feeder, in grey, at 300 dpi, as a searchable PDF. Blank pages are left out." {
		t.Fatalf("Describe, leaving out blank pages: %q", got)
	}

	if _, err := b.Profile("nope"); !errors.Is(err, profilebus.ErrNotFound) {
		t.Fatalf("an unknown profile: %v", err)
	}
}

func TestAPreloadedProfileCanBeChangedRenamedAndReset(t *testing.T) {
	b, _ := setup(t)

	doc, _ := b.Profile(profilebus.DocumentID)
	doc.Name, doc.Color, doc.Resolution, doc.Folder, doc.Scanner = "  Letters  ", profilebus.BlackAndWhite, 200, "~/Letters", "office"

	saved, err := b.Save(doc)
	if err != nil {
		t.Fatal(err)
	}

	if saved.Name != "Letters" || saved.Folder != "/home/someone/Letters" {
		t.Fatalf("saved %+v: the name's spaces and the ~ should be tidied", saved)
	}

	want(t, b, "Letters", "Image")

	if err := b.Reset(profilebus.DocumentID); err != nil {
		t.Fatal(err)
	}

	back, _ := b.Profile(profilebus.DocumentID)
	if def, _ := profilebus.Default(profilebus.DocumentID); !reflect.DeepEqual(back, def) {
		t.Fatalf("after Reset: %+v, want %+v", back, def)
	}
}

func TestAProfileIsCheckedBeforeItIsSaved(t *testing.T) {
	b, _ := setup(t)

	base, _ := b.Profile(profilebus.ImageID)

	cases := []struct {
		change      func(*profilebus.Profile)
		field, says string
	}{
		{func(p *profilebus.Profile) { p.Name = " " }, "name", "Give the profile a name"},
		{func(p *profilebus.Profile) { p.Name = strings.Repeat("x", 41) }, "name", "40 letters at most"},
		{func(p *profilebus.Profile) { p.Name = "Tax/2026" }, "name", "Leave / and \\ out"},
		{func(p *profilebus.Profile) { p.Name = "DOCUMENT" }, "name", "Another profile is called DOCUMENT"},
		{func(p *profilebus.Profile) { p.Source = "roof" }, "source", "Choose where the paper goes"},
		{func(p *profilebus.Profile) { p.Color = "sepia" }, "color", "Choose colour, grey"},
		{func(p *profilebus.Profile) { p.Resolution = 9600 }, "resolution", "between 50 and 2400"},
		{func(p *profilebus.Profile) { p.Folder = "Scans" }, "folder", "whole path"},
		{func(p *profilebus.Profile) { p.Output = "tiff" }, "output", "Choose what it makes"},
		{func(p *profilebus.Profile) { p.Output, p.OCR, p.Languages = profilebus.PDF, true, []string{"../x"} }, "languages", "at least one language"},
	}

	for _, c := range cases {
		p := base
		c.change(&p)

		_, err := b.Save(p)
		invalid(t, err, c.field, c.says)
	}

	want(t, b, "Document", "Image") // nothing refused was kept
}

func TestACopyComesJustAfterItsOriginalAndCanBeDeleted(t *testing.T) {
	b, _ := setup(t)

	c1, err := b.Copy(profilebus.DocumentID)
	if err != nil {
		t.Fatal(err)
	}

	c2, _ := b.Copy(profilebus.DocumentID)
	want(t, b, "Document", "Copy of Document 2", "Copy of Document", "Image")

	if c1.ID == c2.ID || c1.Preloaded() || c1.Source != profilebus.FeederBothSides {
		t.Fatalf("copies %+v %+v", c1, c2)
	}

	if err := b.Delete(c1.ID); err != nil {
		t.Fatal(err)
	}

	want(t, b, "Document", "Copy of Document 2", "Image")

	invalid(t, b.Delete(profilebus.ImageID), "", "came with Scanner and can't be deleted. Hide it")
}

func TestHidingAndOrderingTheButtons(t *testing.T) {
	b, _ := setup(t)

	if err := b.Hide(profilebus.ImageID); err != nil {
		t.Fatal(err)
	}

	want(t, b, "Document", "Image (hidden)")

	shown, _ := b.Shown()
	if len(shown) != 1 || shown[0].ID != profilebus.DocumentID {
		t.Fatalf("shown %+v", shown)
	}

	// The last button shown stays: a Scan page with none would be no use.
	invalid(t, b.Hide(profilebus.DocumentID), "", "the only button")

	if err := b.Show(profilebus.ImageID); err != nil {
		t.Fatal(err)
	}

	// Up makes Image the default; past the top does nothing.
	if err := b.Move(profilebus.ImageID, -1); err != nil {
		t.Fatal(err)
	}

	b.Move(profilebus.ImageID, -1)
	want(t, b, "Image", "Document")

	// Saving keeps the order and whether it is hidden.
	b.Hide(profilebus.DocumentID)

	doc, _ := b.Profile(profilebus.DocumentID)
	doc.Hidden = false
	doc.Resolution = 150

	if _, err := b.Save(doc); err != nil {
		t.Fatal(err)
	}

	want(t, b, "Image", "Document (hidden)")

	// Reset shows it again, in its place.
	b.Reset(profilebus.DocumentID)
	want(t, b, "Image", "Document")
}

func TestARemovedScannerSendsItsProfilesToTheDefault(t *testing.T) {
	b, _ := setup(t)

	img, _ := b.Profile(profilebus.ImageID)
	img.Scanner = "flatbed"
	b.Save(img)

	if err := b.ForgetScanner("flatbed"); err != nil {
		t.Fatal(err)
	}

	if img, _ = b.Profile(profilebus.ImageID); img.Scanner != "" {
		t.Fatalf("Image still names %q", img.Scanner)
	}
}

func TestResetKeepsANameTakenMeanwhile(t *testing.T) {
	b, _ := setup(t)

	doc, _ := b.Profile(profilebus.DocumentID)
	doc.Name = "Letters"
	b.Save(doc)

	c, _ := b.Copy(profilebus.ImageID)
	c.Name = "Document"
	if _, err := b.Save(c); err != nil {
		t.Fatal(err)
	}

	b.Reset(profilebus.DocumentID)
	want(t, b, "Letters", "Image", "Document")
}

// What each preloaded makes, as Jeff chose (docs/07): Document a searchable
// PDF read in English, Spanish and German; Image a picture a page.
func TestWhatThePreloadedMake(t *testing.T) {
	b, _ := setup(t)

	doc, _ := b.Profile(profilebus.DocumentID)
	img, _ := b.Profile(profilebus.ImageID)

	if doc.Output != profilebus.PDF || !doc.OCR || !slices.Equal(doc.Languages, []string{"eng", "spa", "deu"}) {
		t.Errorf("Document: %+v", doc)
	}

	if img.Output != profilebus.Pictures || img.OCR {
		t.Errorf("Image: %+v", img)
	}

	if got := img.Describe(); !strings.HasSuffix(got, "at 600 dpi, as a picture a page.") {
		t.Errorf("Image says %q", got)
	}
}

// A profile saved before outputs existed keeps making pictures, except
// Document, which becomes the searchable PDF it was meant to be.
func TestProfilesWrittenBeforeOutputsKeepWhatTheyMade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	old := "[[profile]]\nid = \"document\"\nname = \"Document\"\nsource = \"feeder\"\ncolor = \"grey\"\nresolution = 300\n\n" +
		"[[profile]]\nid = \"letters\"\nname = \"Letters\"\nsource = \"feeder\"\ncolor = \"grey\"\nresolution = 200\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	b := profilebus.New(profilebus.Config{Store: profilefile.New(path)})

	doc, _ := b.Profile(profilebus.DocumentID)
	letters, _ := b.Profile("letters")

	if doc.Output != profilebus.PDF || !doc.OCR {
		t.Errorf("Document: %+v", doc)
	}

	if letters.Output != profilebus.Pictures || letters.OCR || len(letters.Languages) != 3 {
		t.Errorf("Letters: %+v", letters)
	}
}

// Only a PDF is read; the languages keep their order, each once.
func TestOnlyAPDFIsReadInTheLanguagesGiven(t *testing.T) {
	b, _ := setup(t)

	img, _ := b.Profile(profilebus.ImageID)
	img.OCR = true

	saved, err := b.Save(img)
	if err != nil || saved.OCR {
		t.Fatalf("pictures read: %+v %v", saved, err)
	}

	doc, _ := b.Profile(profilebus.DocumentID)
	doc.Languages = []string{"spa", "eng", "spa"}

	if saved, err = b.Save(doc); err != nil || !slices.Equal(saved.Languages, []string{"spa", "eng"}) {
		t.Fatalf("languages %q %v", saved.Languages, err)
	}
}

// Starting when paper is loaded: a feeder profile only, one per scanner,
// and a copy doesn't take it from the original.
func TestOneProfileStartsWhenPaperIsLoaded(t *testing.T) {
	b, _ := setup(t)

	img, _ := b.Profile(profilebus.ImageID)
	img.StartWhenLoaded = true

	_, err := b.Save(img)
	invalid(t, err, "start", "Only a profile that scans from the feeder")

	doc, _ := b.Profile(profilebus.DocumentID)
	doc.StartWhenLoaded = true

	if _, err := b.Save(doc); err != nil {
		t.Fatal(err)
	}

	c, err := b.Copy(profilebus.DocumentID)
	if err != nil || c.StartWhenLoaded {
		t.Fatalf("the copy: %+v %v", c, err)
	}

	c.StartWhenLoaded = true
	_, err = b.Save(c)
	invalid(t, err, "start", "Document already starts by itself")

	// On another scanner, it may.
	c.Scanner = "flatbed"
	if _, err := b.Save(c); err != nil {
		t.Fatal(err)
	}
}

// Check is what the scan form asks of its settings: the same as a saved
// profile's, less what only a saved one has, and nothing is saved.
func TestASettingsFormIsCheckedAndTidiedButNotSaved(t *testing.T) {
	t.Parallel()

	b, _ := setup(t)

	good := profilebus.Profile{
		Name: "Manual", Source: profilebus.Feeder, Color: profilebus.Grey, Resolution: 300,
		Output: profilebus.PDF, OCR: true, Languages: []string{"eng"}, Folder: "~/Scans",
		StartWhenLoaded: true, Hidden: true,
	}

	got, err := b.Check(good)
	if err != nil {
		t.Fatal(err)
	}

	if got.Folder != "/home/someone/Scans" || got.StartWhenLoaded || got.Hidden {
		t.Errorf("tidied to folder %q, start %v, hidden %v", got.Folder, got.StartWhenLoaded, got.Hidden)
	}

	// A name another profile has is no matter: nothing is saved under it.
	good.Name = "Document"
	if _, err := b.Check(good); err != nil {
		t.Errorf("a name in use: %v", err)
	}

	want(t, b, "Document", "Image")

	bad := good
	bad.Source = "roof"
	_, err = b.Check(bad)
	invalid(t, err, "source", "where the paper goes")

	bad = good
	bad.Resolution = 10
	_, err = b.Check(bad)
	invalid(t, err, "resolution", "Choose a resolution")

	bad = good
	bad.Folder = "Scans"
	_, err = b.Check(bad)
	invalid(t, err, "folder", "whole path")

	bad = good
	bad.Languages = nil
	_, err = b.Check(bad)
	invalid(t, err, "languages", "at least one language")
}

// How much of the paper is scanned is the profile's to say: letter-or-longer
// unless it says otherwise, which a profile written before the choice also
// gets, and kept when saved.
func TestHowMuchOfThePaperDefaultsAndIsKept(t *testing.T) {
	t.Parallel()

	b, _ := setup(t)

	list, err := b.Profiles()
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range list {
		if p.Paper != profilebus.PaperAuto {
			t.Errorf("%s: paper %q, want letter-or-longer", p.Name, p.Paper)
		}
	}

	doc, err := b.Profile(profilebus.DocumentID)
	if err != nil {
		t.Fatal(err)
	}

	doc.Paper = profilebus.PaperA4
	if _, err := b.Save(doc); err != nil {
		t.Fatal(err)
	}

	got, _ := b.Profile(profilebus.DocumentID)
	if got.Paper != profilebus.PaperA4 || !strings.Contains(got.Describe(), "Paper: A4.") {
		t.Errorf("saved as %q, described %q", got.Paper, got.Describe())
	}

	// A profile saved with none gets the default, and one that isn't a size
	// is refused.
	doc.Paper = ""
	saved, err := b.Save(doc)
	if err != nil || saved.Paper != profilebus.PaperAuto {
		t.Errorf("none became %q: %v", saved.Paper, err)
	}

	doc.Paper = "foolscap"
	_, err = b.Save(doc)
	invalid(t, err, "paper", "how much of the paper")

	if d := (profilebus.Profile{Source: profilebus.Glass, Color: profilebus.Grey, Resolution: 300, Output: profilebus.PDF}).Describe(); strings.Contains(d, "Paper") {
		t.Errorf("the usual choice is said in %q", d)
	}
}
