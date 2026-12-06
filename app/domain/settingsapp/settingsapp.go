// Package settingsapp is the Settings page (docs/03-the-local-app.md, "The
// screens"): when the program closes, updating itself, and where it keeps
// things.
//
// This is the skeleton's Settings (docs/01-overview.md, "Order of work",
// step 1): what a program that installs itself, shows a page and updates
// itself needs to show. The scans folder and whether Tesseract is installed
// arrive with the scanning they belong to (docs/07), and changing when it
// closes from the page with the config writing that profiles need anyway
// (docs/06); until then that setting is read from the config file and shown.
//
// The updates part is reconcile-checks' (v0.1.7, app/domain/settingsapp),
// with printing replaced by scanning in what it says.
package settingsapp

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"errors"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/ocr"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render *page.Renderer

	// Shown under About, so that a person asked "where is it keeping
	// things?" can answer.
	ConfigFile string
	DataDir    string
	ScansDir   string // where scans are saved (docs/07); set with scans = in the file

	// FindOCR finds Tesseract (foundation/ocr), asked each time the page is
	// made, so that one installed meanwhile is seen without a restart.
	FindOCR func(ctx context.Context) (ocr.Tesseract, error)

	// CloseAfter is how long without a request before the program closes;
	// 0 is "keep it open" (docs/03, "When it closes").
	CloseAfter time.Duration

	// AtLogin is whether Scanner starts at login, which it does when kept
	// open (cmd/scanner, loginEntry).
	AtLogin bool

	// Updates is updating itself; nil hides the section (tests). Context is
	// the program's own: a check started from the page outlives the request.
	Updates *updatebus.Business
	Context context.Context
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	for name, file := range map[string]string{
		"settings": "templates/settings.html",
		"updating": "templates/updating.html",
	} {
		if err := cfg.Render.Add(name, templates, file); err != nil {
			return nil, err
		}
	}

	return &App{cfg: cfg}, nil
}

// --- the overview -------------------------------------------------------------

type settingsView struct {
	Error   string
	Config  string
	Data    string
	Scans   string
	Closing string // when it closes, in a sentence
	Saved   string
	Updated bool // back from restarting into an update: this version
	Updates *updatesView
	OCR     ocrView
}

// ocrView is Tesseract as Settings shows it (docs/07, "Tesseract").
type ocrView struct {
	Installed bool
	Version   string
	Reads     string // the languages it can read, by name: "English and Spanish"
	Missing   string // the default languages it can't
	Several   bool   // more than one missing: "them", not "it"
	Install   string // the line that installs what is missing
	Problem   string
}

// Settings is the overview.
func (a *App) Settings(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "")
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, problem string) {
	a.cfg.Render.Render(w, r, status, "settings", settingsView{
		Error:   problem,
		Config:  a.cfg.ConfigFile,
		Data:    a.cfg.DataDir,
		Scans:   a.cfg.ScansDir,
		Closing: closing(a.cfg.CloseAfter, a.cfg.AtLogin),
		Saved:   r.URL.Query().Get("saved"),
		Updates: a.updates(),
		OCR:     a.ocr(r.Context()),
		Updated: a.cfg.Updates != nil && r.URL.Query().Get("updated") == a.cfg.Updates.Status().Version,
	})
}

// ocr is whether Tesseract is installed and which of the default languages
// it reads, with the line to install what is missing. Tesseract's English
// comes with it on Ubuntu (tesseract-ocr depends on tesseract-ocr-eng).
func (a *App) ocr(ctx context.Context) ocrView {
	if a.cfg.FindOCR == nil {
		return ocrView{}
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	tess, err := a.cfg.FindOCR(ctx)

	var v ocrView

	switch {
	case errors.Is(err, ocr.ErrNotInstalled):
		pkgs := []string{"tesseract-ocr"}
		for _, l := range profilebus.DefaultLanguages {
			if l != "eng" {
				pkgs = append(pkgs, ocr.Package(l))
			}
		}

		v.Install = "sudo apt install " + strings.Join(pkgs, " ")

		return v
	case err != nil:
		v.Problem = "Scanner couldn't ask Tesseract what it reads: " + err.Error()
		return v
	}

	v.Installed, v.Version = true, tess.Version

	var reads, missing, pkgs []string
	for _, l := range tess.Languages {
		reads = append(reads, ocr.Name(l))
	}

	for _, l := range profilebus.DefaultLanguages {
		if !tess.Has(l) {
			missing = append(missing, ocr.Name(l))
			pkgs = append(pkgs, ocr.Package(l))
		}
	}

	v.Reads, v.Missing, v.Several = sentenceList(reads), sentenceList(missing), len(missing) > 1

	if len(pkgs) > 0 {
		v.Install = "sudo apt install " + strings.Join(pkgs, " ")
	}

	return v
}

// sentenceList is names as a sentence lists them: "English, Spanish and
// German".
func sentenceList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}

	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// closing is when the program closes, as Settings says it.
func closing(after time.Duration, atLogin bool) string {
	if after == 0 && atLogin {
		return "Scanner stays open until you choose Quit, or log out, and starts by itself when you log in, without opening a page."
	}

	if after == 0 {
		return "Scanner stays open until you choose Quit, or log out."
	}

	return "Scanner closes by itself after " + length(after) + " with no scan and nothing done on its pages. " +
		"Open it again from its icon."
}

// length is a duration as a person says it: "2 hours", "90 minutes".
func length(d time.Duration) string {
	switch h, m := int(d/time.Hour), max(int(d.Round(time.Minute)/time.Minute), 1); {
	case d%time.Hour == 0 && h == 1:
		return "an hour"
	case d%time.Hour == 0:
		return strconv.Itoa(h) + " hours"
	case m == 1:
		return "a minute"
	default:
		return strconv.Itoa(m) + " minutes"
	}
}

// --- updates ------------------------------------------------------------------

// updatesView is updating itself, as Settings shows it.
type updatesView struct {
	Status  updatebus.Status
	Words   string // where it stands, in a sentence
	Checked string // "today at 9:14", "" for never
}

func (a *App) updates() *updatesView {
	if a.cfg.Updates == nil {
		return nil
	}

	st := a.cfg.Updates.Status()

	return &updatesView{Status: st, Words: updateWords(st), Checked: when(st.Checked, time.Now())}
}

// updateWords is where updating stands, as the page and its script say it.
func updateWords(st updatebus.Status) string {
	switch {
	case st.CantUpdate != "":
		return st.CantUpdate
	case st.State == updatebus.Checking:
		return "Looking for a newer version, and checking any it finds before installing it."
	case st.State == updatebus.Waiting:
		return "Installed " + st.Installed + ". Scanner restarts into it once no scan is under way."
	case st.State == updatebus.Restarting:
		return "Restarting into " + st.Installed + ". This page comes back by itself."
	case st.Problem != "":
		return "The check didn't finish: " + st.Problem + " It tries again in a few minutes."
	case st.Latest:
		return st.Version + " is the latest version."
	}

	return ""
}

// when is a time as the page says it: "today at 9:14", "yesterday at
// 16:02", or the date.
func when(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}

	day := func(t time.Time) string { return t.Format(time.DateOnly) }

	switch day(t) {
	case day(now):
		return "today at " + t.Format("15:04")
	case day(now.AddDate(0, 0, -1)):
		return "yesterday at " + t.Format("15:04")
	}

	return t.Format("January 2, 2006")
}

// UpdateNow starts a check for a newer version, and shows it under way.
func (a *App) UpdateNow(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Updates == nil {
		http.NotFound(w, r)
		return
	}

	if err := a.cfg.Updates.CheckNow(a.cfg.Context); err != nil {
		a.render(w, r, http.StatusUnprocessableEntity, sentence(err))
		return
	}

	http.Redirect(w, r, "/settings/update", http.StatusSeeOther)
}

// Updating is the page that follows a check, and the restart after it.
func (a *App) Updating(w http.ResponseWriter, r *http.Request) {
	v := a.updates()
	if v == nil {
		http.NotFound(w, r)
		return
	}

	a.cfg.Render.Render(w, r, http.StatusOK, "updating", v)
}

// UpdateStatus is where updating stands, for the updating page's script.
func (a *App) UpdateStatus(w http.ResponseWriter, r *http.Request) {
	v := a.updates()
	if v == nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(struct {
		State     updatebus.State `json:"state"`
		Version   string          `json:"version"`
		Installed string          `json:"installed"`
		Words     string          `json:"words"`
	}{v.Status.State, v.Status.Version, v.Status.Installed, v.Words})
}

// ForgetRefused lets this computer install again the versions it gave up on.
func (a *App) ForgetRefused(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Updates == nil {
		http.NotFound(w, r)
		return
	}

	if err := a.cfg.Updates.Forget(); err != nil {
		a.render(w, r, http.StatusInternalServerError, sentence(err))
		return
	}

	http.Redirect(w, r, "/settings?saved=forgot", http.StatusSeeOther)
}

// sentence is an error as a person reads it: its first letter capitalised and
// a full stop at the end. Every error that reaches here was written to be
// read (CLAUDE.md, "House style").
func sentence(err error) string {
	if err == nil {
		return ""
	}

	s := err.Error()
	if s == "" {
		return ""
	}

	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}

	return s
}
