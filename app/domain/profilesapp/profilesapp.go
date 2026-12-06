// Package profilesapp is the Profiles page (docs/06-profiles.md,
// docs/03-the-local-app.md "The screens"): the Scan page's buttons, in
// their order, each with what it scans, and Edit, Move up and down, Hide or
// Show, New from this, and Delete, or Reset to defaults for Document and
// Image, which can't be deleted.
//
// A new profile is always a copy of one, as docs/06 says: a copy starts
// with settings that already work on this computer, and its edit page opens
// at once, so making one is pressing New from this and changing what
// differs.
//
// The handlers decide a status and a page; what may be saved, deleted or
// hidden is profilebus's.
package profilesapp

import (
	"embed"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"context"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/ocr"
	"time"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render   *page.Renderer
	Profiles *profilebus.Business
	Scanners *scannerbus.Business

	// ScansDir is the scans folder, which a profile with no folder of its
	// own saves into: said on the page.
	ScansDir string

	// FindOCR finds Tesseract, to mark the languages it can't read yet.
	// Nil marks none.
	FindOCR func(ctx context.Context) (ocr.Tesseract, error)
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	for name, file := range map[string]string{
		"profiles": "templates/profiles.html",
		"profile":  "templates/profile.html",
	} {
		if err := cfg.Render.Add(name, templates, file); err != nil {
			return nil, err
		}
	}

	return &App{cfg: cfg}, nil
}

// --- the list -------------------------------------------------------------------

type rowView struct {
	profilebus.Profile
	Words   string
	Scanner string // its scanner's name
	Folder  string
	First   bool // the default: the first shown
	Top     bool // first in the list: nothing to move up past
	Bottom  bool
}

type listView struct {
	Profiles []rowView
	Error    string
	Saved    string
}

// Profiles is the page.
func (a *App) Profiles(w http.ResponseWriter, r *http.Request) {
	a.list(w, r, http.StatusOK, "")
}

func (a *App) list(w http.ResponseWriter, r *http.Request, status int, problem string) {
	v := listView{Error: problem, Saved: r.URL.Query().Get("saved")}

	list, err := a.cfg.Profiles.Profiles()
	if err != nil {
		v.Error = "Scanner couldn't read its profiles: " + err.Error()
	}

	scanners, _ := a.cfg.Scanners.Scanners()
	first := slices.IndexFunc(list, func(p profilebus.Profile) bool { return !p.Hidden })

	for i, p := range list {
		v.Profiles = append(v.Profiles, rowView{
			Profile: p, Words: p.Describe(),
			Scanner: scannerName(scanners, p.Scanner),
			Folder:  folder(p, a.cfg.ScansDir),
			First:   i == first, Top: i == 0, Bottom: i == len(list)-1,
		})
	}

	a.cfg.Render.Render(w, r, status, "profiles", v)
}

// The one-button changes, each back to the list saying what was done.

// Copy makes a new profile from one, and opens it to be changed.
func (a *App) Copy(w http.ResponseWriter, r *http.Request) {
	p, err := a.cfg.Profiles.Copy(r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}

	http.Redirect(w, r, "/profiles/"+p.ID+"?saved=copied", http.StatusSeeOther)
}

// Delete deletes one of the person's own.
func (a *App) Delete(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Delete(r.PathValue("id")), "deleted")
}

// Reset puts Document or Image back as it came.
func (a *App) Reset(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Reset(r.PathValue("id")), "reset")
}

// Hide takes a button off the Scan page.
func (a *App) Hide(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Hide(r.PathValue("id")), "hidden")
}

// Show puts it back.
func (a *App) Show(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Show(r.PathValue("id")), "shown")
}

// Up moves a button one place earlier.
func (a *App) Up(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Move(r.PathValue("id"), -1), "moved")
}

// Down moves it one place later.
func (a *App) Down(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Profiles.Move(r.PathValue("id"), 1), "moved")
}

func (a *App) done(w http.ResponseWriter, r *http.Request, err error, saved string) {
	if err != nil {
		a.fail(w, r, err)
		return
	}

	// Back to the profile that changed, so a long list doesn't jump to
	// the top after each Move up.
	http.Redirect(w, r, "/profiles?saved="+saved+"#profile-"+r.PathValue("id"), http.StatusSeeOther)
}

// fail shows the list again with why: 422 for a change refused, 404 for a
// profile that isn't there.
func (a *App) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch inv, ok := errors.AsType[profilebus.Invalid](err); {
	case ok:
		a.list(w, r, http.StatusUnprocessableEntity, inv.Sentence)
	case errors.Is(err, profilebus.ErrNotFound):
		a.list(w, r, http.StatusNotFound, "That profile isn't there any more.")
	default:
		a.list(w, r, http.StatusInternalServerError, "Scanner couldn't change the profiles: "+err.Error())
	}
}

// --- one profile ----------------------------------------------------------------

type choice struct {
	Value, Words string
	Chosen       bool
}

type editView struct {
	profilebus.Profile
	Preloaded bool

	Scanners    []choice
	Sources     []choice
	Colors      []choice
	Resolutions []choice
	Makes       []choice
	Languages   []choice
	ScansDir    string

	Error string
	Field string
	Saved string
}

// Profile is one profile's form.
func (a *App) Profile(w http.ResponseWriter, r *http.Request) {
	p, err := a.cfg.Profiles.Profile(r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}

	a.edit(w, r, http.StatusOK, p, profilebus.Invalid{}, r.URL.Query().Get("saved"))
}

// Save saves its settings.
func (a *App) Save(w http.ResponseWriter, r *http.Request) {
	res, _ := strconv.Atoi(r.PostFormValue("resolution"))

	p := profilebus.Profile{
		ID:         r.PathValue("id"),
		Name:       r.PostFormValue("name"),
		Scanner:    r.PostFormValue("scanner"),
		Source:     profilebus.Source(r.PostFormValue("source")),
		Color:      profilebus.Color(r.PostFormValue("color")),
		Resolution: res,
		Languages:  r.PostForm["languages"],
		Folder:     r.PostFormValue("folder"),

		LeaveOutBlank:   r.PostFormValue("leave_out_blank") == "on",
		StartWhenLoaded: r.PostFormValue("start_when_loaded") == "on",
	}

	// One choice on the form, two settings: what it makes, and whether a
	// PDF is read.
	switch r.PostFormValue("makes") {
	case makesSearchable:
		p.Output, p.OCR = profilebus.PDF, true
	case makesPDF:
		p.Output = profilebus.PDF
	case makesPictures:
		p.Output = profilebus.Pictures
	}

	_, err := a.cfg.Profiles.Save(p)
	if inv, ok := errors.AsType[profilebus.Invalid](err); ok {
		// The form again, as typed, with the field to change.
		a.edit(w, r, http.StatusUnprocessableEntity, p, inv, "")

		return
	}

	if err != nil {
		a.fail(w, r, err)
		return
	}

	http.Redirect(w, r, "/profiles?saved=saved#profile-"+p.ID, http.StatusSeeOther)
}

func (a *App) edit(w http.ResponseWriter, r *http.Request, status int, p profilebus.Profile, inv profilebus.Invalid, saved string) {
	v := editView{
		Profile: p, Preloaded: p.Preloaded(), ScansDir: a.cfg.ScansDir,
		Error: inv.Sentence, Field: inv.Field, Saved: saved,
	}

	scanners, _ := a.cfg.Scanners.Scanners()

	v.Scanners = append(v.Scanners, choice{Value: "", Words: "The default scanner (" + scannerName(scanners, "") + ")", Chosen: p.Scanner == ""})
	for _, s := range scanners {
		v.Scanners = append(v.Scanners, choice{Value: s.ID, Words: s.Name, Chosen: s.ID == p.Scanner})
	}

	for _, s := range profilebus.Sources {
		v.Sources = append(v.Sources, choice{Value: string(s), Words: profilebus.SourceWords[s], Chosen: s == p.Source})
	}

	for _, c := range profilebus.Colors {
		// "grey" in a sentence, "Grey" as a choice of its own.
		w := profilebus.ColorWords[c]
		v.Colors = append(v.Colors, choice{Value: string(c), Words: strings.ToUpper(w[:1]) + w[1:], Chosen: c == p.Color})
	}

	// The resolutions a form offers, and the profile's own if it is
	// another (written in the file by hand), so that saving keeps it.
	res := slices.Clone(profilebus.Resolutions)
	if p.Resolution > 0 && !slices.Contains(res, p.Resolution) {
		res = append(res, p.Resolution)
		slices.Sort(res)
	}

	for _, n := range res {
		v.Resolutions = append(v.Resolutions, choice{Value: strconv.Itoa(n), Words: strconv.Itoa(n) + " dpi", Chosen: n == p.Resolution})
	}

	makes := makesPictures
	if p.Output == profilebus.PDF {
		makes = map[bool]string{true: makesSearchable, false: makesPDF}[p.OCR]
	}

	for _, m := range []choice{
		{Value: makesSearchable, Words: "A searchable PDF: one file, its text read so it can be searched and copied"},
		{Value: makesPDF, Words: "A PDF: one file, the pages as pictures"},
		{Value: makesPictures, Words: "A picture a page, as the scanner sends it (JPEG)"},
	} {
		m.Chosen = m.Value == makes
		v.Makes = append(v.Makes, m)
	}

	v.Languages = a.languages(r.Context(), p.Languages)

	a.cfg.Render.Render(w, r, status, "profile", v)
}

// The form's values for what a profile makes.
const (
	makesSearchable = "searchable-pdf"
	makesPDF        = "pdf"
	makesPictures   = "pictures"
)

// languages are the languages a form offers to read a PDF in: the default
// three, those Tesseract has, and any the profile names; each marked when
// Tesseract can't read it yet. The profile's own first, in its order.
func (a *App) languages(ctx context.Context, chosen []string) []choice {
	var tess ocr.Tesseract
	if a.cfg.FindOCR != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		tess, _ = a.cfg.FindOCR(ctx)
		cancel()
	}

	codes := slices.Clone(chosen)
	for _, l := range slices.Concat(profilebus.DefaultLanguages, tess.Languages) {
		if !slices.Contains(codes, l) {
			codes = append(codes, l)
		}
	}

	out := make([]choice, 0, len(codes))
	for _, l := range codes {
		words := ocr.Name(l)
		if tess.Path != "" && !tess.Has(l) {
			words += " (not installed: Settings says how to add it)"
		}

		out = append(out, choice{Value: l, Words: words, Chosen: slices.Contains(chosen, l)})
	}

	return out
}

// --- small things ---------------------------------------------------------------

// scannerName is the scanner id's name, or the default scanner's when id is
// empty, or "no scanner yet".
func scannerName(list []scannerbus.Scanner, id string) string {
	want := func(s scannerbus.Scanner) bool { return s.Default }
	if id != "" {
		want = func(s scannerbus.Scanner) bool { return s.ID == id }
	}

	if i := slices.IndexFunc(list, want); i >= 0 {
		return list[i].Name
	}

	return "no scanner added yet"
}

func folder(p profilebus.Profile, scans string) string {
	if p.Folder != "" {
		return p.Folder
	}

	return scans
}
