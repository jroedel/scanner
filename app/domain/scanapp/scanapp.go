// Package scanapp is the Scan page, the one Scanner opens at
// (docs/03-the-local-app.md, "The screens"): one big button per profile, the
// scanner each uses and whether it is ready, and the last scans, each with
// Open and Show in folder.
//
// The buttons are the profiles shown (business/domain/profile), in their
// order, each on the scanner it names or the default one, and saying which
// and where its scans go. A person with no scanner is sent to Scanners to
// add one.
//
// Pressing a button opens the scan form (NewScan), with that profile's
// settings filled in, and a Manual scan tile opens it with the default's.
// Pressing the form's Scan is a form post with whatever is on it: the
// server asks the scanner to start, which takes a second or a few (a
// scanner asleep is woken first), and then sends the browser to that scan's
// own page, where its pages are counted as they arrive, with Cancel. What
// was changed on the form is for that scan alone; the profile is untouched.
// A scan refused, by Scanner or by the scanner, is said on the form itself,
// in scanbus's words ("The feeder is empty. Put the pages in…"), with what
// was chosen kept.
//
// A scan that is over offers Scan again on its page: the same settings, on
// the same scanner, with no form between (Again). It is for the glass above
// all, where every page is a scan of its own.
//
// Both pages are right without their scripts: the status of each scanner is
// asked when the Scan page is made, and a scan's page reloads itself every
// few seconds while it runs (a <noscript> refresh). The scripts make them
// live: status.mjs asks StatusPath, scan.mjs asks ScanStatusPath, and the
// program doesn't count those as someone using it (presence.Ignore), so a
// page left open doesn't keep it running. A running scan holds it open
// anyway (scanbus, Config.Hold).
//
// Open and Show in folder name a file by its place in the scan's list, never
// by a path: the page can only open what a scan made.
package scanapp

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jroedel/scanner/app/sdk/choices"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/desktop"
	"github.com/jroedel/scanner/foundation/ocr"
)

//go:embed templates
var templates embed.FS

// Desktop opens a scan's files on this computer (foundation/desktop); the
// tests give one that only records.
type Desktop interface {
	Open(path string) error
	Show(paths ...string) error
}

// Config is what the app needs.
type Config struct {
	Render   *page.Renderer
	Scanners *scannerbus.Business
	Scans    *scanbus.Business
	Profiles *profilebus.Business
	Desktop  Desktop

	// Context is the program's own: a scan outlives the request that
	// started it.
	Context context.Context

	// CloseAfter is the idle time, 0 for "keep it open": the feeder watch
	// stops when the program closes, which the Scan page says.
	CloseAfter time.Duration

	// FindOCR finds Tesseract, to mark the languages it can't read yet on
	// the scan form. Nil marks none.
	FindOCR func(ctx context.Context) (ocr.Tesseract, error)
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	if err := cfg.Render.Add("scan", templates, "templates/scan.html"); err != nil {
		return nil, err
	}

	if err := cfg.Render.Add("scanning", templates, "templates/scanning.html"); err != nil {
		return nil, err
	}

	if err := cfg.Render.Add("newscan", templates, "templates/newscan.html"); err != nil {
		return nil, err
	}

	return &App{cfg: cfg}, nil
}

// StatusPath is where the Scan page's script asks for the scanners' status.
const StatusPath = "/scan/status"

// ScanStatusPath is where a scan's page asks how it is going, with ?id=. A
// fixed path rather than /scans/{id}/status, so that presence.Ignore, which
// matches paths exactly, can name it.
const ScanStatusPath = "/scans/status"

// askFor bounds asking every scanner for its status, all at once. A scanner
// that is on answers in well under a second; one that isn't is said to be
// unreachable rather than waited for.
const askFor = 4 * time.Second

// --- the Scan page --------------------------------------------------------------

type scannerView struct {
	scannerbus.Scanner
	Status scannerbus.Status
}

type buttonView struct {
	ID, Name, Words string
	Scanner         string // the scanner's name
	Folder          string
	Watching        bool // starts by itself when paper is put in the feeder
}

type scanView struct {
	Scanners []scannerView // the default first
	Buttons  []buttonView
	Latest   string // the newest scan's ID: the page's script reloads when another is newer
	Closes   string // when a profile watches the feeder and the program would close
	Recent   []scanSummary
	Folder   string
	Error    string
}

// Scan is the home page.
func (a *App) Scan(w http.ResponseWriter, r *http.Request) {
	a.home(w, r, http.StatusOK, "")
}

func (a *App) home(w http.ResponseWriter, r *http.Request, status int, problem string) {
	list, err := a.scanners(r.Context())

	v := scanView{Scanners: list, Folder: a.cfg.Scans.Folder(), Error: problem}
	if err != nil {
		v.Error = "Scanner couldn't read its list of scanners: " + err.Error()
	}

	if len(list) > 0 {
		profiles, err := a.cfg.Profiles.Shown()
		if err != nil && v.Error == "" {
			v.Error = "Scanner couldn't read its profiles: " + err.Error()
		}

		for _, p := range profiles {
			watching := p.StartWhenLoaded && p.Source != profilebus.Glass

			v.Buttons = append(v.Buttons, buttonView{
				ID: p.ID, Name: p.Name, Words: p.Describe(),
				Scanner:  scannerName(list, p.Scanner),
				Folder:   cmp.Or(p.Folder, a.cfg.Scans.Folder()),
				Watching: watching,
			})

			if watching && a.cfg.CloseAfter > 0 {
				v.Closes = "Scanner closes after " + span(a.cfg.CloseAfter) + " with nothing done, and stops watching the feeder until it is opened again. " +
					"To watch it all day, set close_after = \"0\" in the settings file: Scanner then stays open until you choose Quit, and starts when you log in."
			}
		}
	}

	if recent := a.cfg.Scans.Recent(); len(recent) > 0 {
		v.Latest = recent[0].ID
	}

	for _, s := range a.cfg.Scans.Recent() {
		v.Recent = append(v.Recent, summary(s))
	}

	a.cfg.Render.Render(w, r, status, "scan", v)
}

// statusJSON is one scanner's status, for the page's script: the same
// words the page was made with.
type statusJSON struct {
	ID          string `json:"id"`
	Readiness   string `json:"readiness"`
	Words       string `json:"words"`
	Feeder      string `json:"feeder"`
	FeederWords string `json:"feeder_words"`
}

// Status is every added scanner's status, as JSON, for the page's script.
func (a *App) Status(w http.ResponseWriter, r *http.Request) {
	list, err := a.scanners(r.Context())
	if err != nil {
		http.Error(w, "Scanner couldn't read its list of scanners.", http.StatusInternalServerError)
		return
	}

	out := make([]statusJSON, 0, len(list))
	for _, s := range list {
		out = append(out, statusJSON{
			ID: s.ID, Readiness: string(s.Status.Readiness), Words: s.Status.Words,
			Feeder: string(s.Status.Feeder), FeederWords: s.Status.FeederWords,
		})
	}

	var latest string
	if recent := a.cfg.Scans.Recent(); len(recent) > 0 {
		latest = recent[0].ID
	}

	writeJSON(w, struct {
		Scanners []statusJSON `json:"scanners"`
		Latest   string       `json:"latest"`
	}{out, latest})
}

// scanners is the added scanners, the default first, each asked how it is.
func (a *App) scanners(ctx context.Context) ([]scannerView, error) {
	list, err := a.cfg.Scanners.Scanners()
	if err != nil {
		return nil, err
	}

	// The default first, then the others in the order they were added.
	slices.SortStableFunc(list, func(x, y scannerbus.Scanner) int {
		switch {
		case x.Default == y.Default:
			return 0
		case x.Default:
			return -1
		}

		return 1
	})

	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()

	out := make([]scannerView, len(list))

	var wg sync.WaitGroup
	for i, s := range list {
		out[i].Scanner = s
		wg.Go(func() { out[i].Status = a.cfg.Scanners.Status(ctx, s) })
	}
	wg.Wait()

	return out, nil
}

// --- a scan ---------------------------------------------------------------------

// manualName is what a scan made from the form without a preset is called:
// in its file's name, and among the last scans.
const manualName = "Manual"

// formView is the scan form: the settings it starts with, or those the
// person typed that were refused, and the choices for each.
type formView struct {
	profilebus.Profile
	Preset string // the profile's ID it was opened from, empty for a manual scan
	Title  string

	Scanners    []choices.Choice
	Sources     []choices.Choice
	Colors      []choices.Choice
	Resolutions []choices.Choice
	Papers      []choices.Choice
	Makes       []choices.Choice
	Languages   []choices.Choice
	ScansDir    string

	Error string
	Field string
}

// NewScan is the scan form, filled in from a preset, or from the default
// profile for a manual scan. Nothing is scanned until its Scan button is
// pressed, and what is changed in it applies to that scan only.
func (a *App) NewScan(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("profile")

	if id == "" {
		p, err := a.defaults()
		if err != nil {
			a.home(w, r, http.StatusInternalServerError, "Scanner couldn't read its profiles: "+err.Error())
			return
		}

		a.form(w, r, http.StatusOK, "", manualName, p, "", "")

		return
	}

	p, err := a.cfg.Profiles.Profile(id)
	if err != nil {
		a.home(w, r, http.StatusNotFound, "That profile isn't there any more. Press one of the buttons below.")
		return
	}

	a.form(w, r, http.StatusOK, id, p.Name, p, "", "")
}

// defaults are the settings a manual scan starts with: the default
// profile's, the first one shown.
func (a *App) defaults() (profilebus.Profile, error) {
	shown, err := a.cfg.Profiles.Shown()
	if err != nil {
		return profilebus.Profile{}, err
	}

	if len(shown) > 0 {
		return shown[0], nil
	}

	p, _ := profilebus.Default(profilebus.DocumentID)

	return p, nil
}

func (a *App) form(w http.ResponseWriter, r *http.Request, status int, preset, title string, p profilebus.Profile, problem, field string) {
	scanners, _ := a.cfg.Scanners.Scanners()

	v := formView{
		Profile: p, Preset: preset, Title: title, ScansDir: a.cfg.Scans.Folder(),
		Scanners:    choices.Scanners(scanners, p.Scanner),
		Sources:     choices.Sources(p.Source),
		Colors:      choices.Colors(p.Color),
		Resolutions: choices.Resolutions(p.Resolution),
		Papers:      choices.Papers(p.Paper),
		Makes:       choices.Makes(p),
		Languages:   choices.Languages(r.Context(), a.cfg.FindOCR, p.Languages),
		Error:       problem, Field: field,
	}

	a.cfg.Render.Render(w, r, status, "newscan", v)
}

// Start is the scan form's Scan button pressed: start a scan with the
// settings on the form, then go to its page. The settings come from the
// form and not from the saved profile, so a change made there applies to
// this scan only; the profile is read for its name alone. A scan refused,
// by Scanner or by the scanner, is said on the form with what was typed
// kept, so that it can be fixed and pressed again.
func (a *App) Start(w http.ResponseWriter, r *http.Request) {
	preset := r.PostFormValue("profile")
	name := manualName

	if saved, err := a.cfg.Profiles.Profile(preset); preset != "" && err == nil {
		name = saved.Name
	} else {
		preset = ""
	}

	res, _ := strconv.Atoi(r.PostFormValue("resolution"))

	typed := profilebus.Profile{
		Name:          name,
		Scanner:       r.PostFormValue("scanner"),
		Source:        profilebus.Source(r.PostFormValue("source")),
		Color:         profilebus.Color(r.PostFormValue("color")),
		Resolution:    res,
		Paper:         profilebus.Paper(r.PostFormValue("paper")),
		Languages:     r.PostForm["languages"],
		Folder:        r.PostFormValue("folder"),
		LeaveOutBlank: r.PostFormValue("leave_out_blank") == "on",
	}

	choices.ParseMakes(r.PostFormValue("makes"), &typed)

	p, err := a.cfg.Profiles.Check(typed)
	if err != nil {
		if inv, ok := errors.AsType[profilebus.Invalid](err); ok {
			a.form(w, r, http.StatusUnprocessableEntity, preset, name, typed, inv.Sentence, inv.Field)
			return
		}

		a.form(w, r, http.StatusInternalServerError, preset, name, typed, "Scanner couldn't check the settings: "+err.Error(), "")

		return
	}

	s, err := a.cfg.Scans.Start(a.cfg.Context, p)
	if err != nil {
		if inv, ok := errors.AsType[scanbus.Invalid](err); ok {
			a.form(w, r, http.StatusConflict, preset, name, p, inv.Sentence, "")
			return
		}

		a.form(w, r, http.StatusInternalServerError, preset, name, p, "Scanner couldn't start the scan: "+err.Error(), "")

		return
	}

	http.Redirect(w, r, "/scans/"+s.ID, http.StatusSeeOther)
}

// Again is a finished scan's Scan again button: the same scan once more,
// then its page. A refusal is said on the page the button is on, rather than
// on the form, so that once the feeder is loaded the button is still there to
// press. The browser is sent to that page rather than answered with it, so
// that reloading it can't press the button; ?refused says to show why, which
// a later visit to the scan doesn't.
func (a *App) Again(w http.ResponseWriter, r *http.Request) {
	s, err := a.cfg.Scans.Again(a.cfg.Context, r.PathValue("id"))
	if err == nil {
		http.Redirect(w, r, "/scans/"+s.ID, http.StatusSeeOther)
		return
	}

	if errors.Is(err, scanbus.ErrNotFound) {
		a.scanning(w, r, http.StatusNotFound, "") // says that it isn't remembered
		return
	}

	http.Redirect(w, r, "/scans/"+r.PathValue("id")+"?refused=1", http.StatusSeeOther)
}

type fileView struct {
	Index int
	Name  string
}

// scanSummary is a scan as both pages show it.
type scanSummary struct {
	ID, Profile, Scanner string
	Folder               string
	State                string
	Running              bool
	Words                string
	Notes                []string
	Files                []fileView
	When                 string
}

type scanningView struct {
	scanSummary
	Settings string // what Scan again repeats
	Next     string // what to do with the paper before pressing it
	Error    string
}

// Scanning is a scan's own page.
func (a *App) Scanning(w http.ResponseWriter, r *http.Request) {
	a.scanning(w, r, http.StatusOK, "")
}

func (a *App) scanning(w http.ResponseWriter, r *http.Request, status int, problem string) {
	s, err := a.cfg.Scans.Scan(r.PathValue("id"))
	if errors.Is(err, scanbus.ErrNotFound) {
		// Scans are remembered while the program runs; after a restart
		// the files are in the folder, and the page says where.
		a.home(w, r, http.StatusNotFound, "That scan isn't remembered any more: Scanner has restarted since. Its files are in "+a.cfg.Scans.Folder()+".")
		return
	}

	if problem == "" && r.URL.Query().Has("refused") {
		problem = s.Refused
	}

	a.cfg.Render.Render(w, r, status, "scanning", scanningView{
		scanSummary: summary(s), Settings: s.Settings.Describe(), Next: a.next(s), Error: problem,
	})
}

// next is what to do with the paper before pressing Scan again. Where the
// feeder is watched, loading it would start the watching profile, with its
// settings and not this scan's: said here, before the paper goes in.
func (a *App) next(s scanbus.Scan) string {
	if s.Settings.Source == profilebus.Glass {
		return "Put the next page on the glass first."
	}

	// Profiles that can't be read are the Scan page's to say.
	shown, _ := a.cfg.Profiles.Shown()
	if p, ok := a.cfg.Scans.WatchedBy(shown, s.Settings.Scanner); ok {
		return "Putting paper in this feeder starts " + p.Name + " by itself, with its own settings. To repeat this scan's settings instead, first turn that off in Profiles."
	}

	return "Put the next pages in the feeder first."
}

// scanJSON is how a scan is going, for its page's script.
type scanJSON struct {
	State string `json:"state"`
	Pages int    `json:"pages"`
	Words string `json:"words"`
}

// ScanStatus is how a scan is going, as JSON.
func (a *App) ScanStatus(w http.ResponseWriter, r *http.Request) {
	s, err := a.cfg.Scans.Scan(r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, "There is no such scan.", http.StatusNotFound)
		return
	}

	writeJSON(w, scanJSON{State: string(s.State), Pages: s.Pages, Words: words(s)})
}

// Cancel stops a scan; its page then says so.
func (a *App) Cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.cfg.Scans.Cancel(id); err != nil {
		http.Error(w, "There is no such scan.", http.StatusNotFound)
		return
	}

	// Cancel returns once it has asked; give the scan a moment to be over,
	// so that the page it lands on says "Cancelled" rather than "Scanning".
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if s, err := a.cfg.Scans.Scan(id); err != nil || s.State != scanbus.Scanning {
			break
		}
	}

	http.Redirect(w, r, "/scans/"+id, http.StatusSeeOther)
}

// Open opens one of a scan's files, named by its place in the list.
func (a *App) Open(w http.ResponseWriter, r *http.Request) {
	a.onDesktop(w, r, func(files []string) error {
		n, err := strconv.Atoi(r.PostFormValue("file"))
		if err != nil || n < 0 || n >= len(files) {
			return errNoSuchFile
		}

		return a.cfg.Desktop.Open(files[n])
	})
}

// Show opens the scans folder with a scan's files selected.
func (a *App) Show(w http.ResponseWriter, r *http.Request) {
	a.onDesktop(w, r, func(files []string) error { return a.cfg.Desktop.Show(files...) })
}

var errNoSuchFile = errors.New("that file isn't one of this scan's")

// onDesktop does something with a scan's files, then goes back to the page
// the button was on: the Scan page's last scans, or the scan's own.
func (a *App) onDesktop(w http.ResponseWriter, r *http.Request, do func(files []string) error) {
	id := r.PathValue("id")

	s, err := a.cfg.Scans.Scan(id)
	if err != nil {
		http.Error(w, "There is no such scan.", http.StatusNotFound)
		return
	}

	err = errNoSuchFile
	if len(s.Files) > 0 {
		err = do(s.Files)
	}

	var problem string

	switch {
	case err == nil:
	case errors.Is(err, desktop.ErrNoDisplay):
		problem = "There is no desktop on this computer to open it on. The files are in " + s.Folder + "."
	case errors.Is(err, errNoSuchFile):
		problem = "That file isn't one this scan made."
	default:
		problem = "Ubuntu couldn't open it: " + err.Error() + ". The files are in " + s.Folder + "."
	}

	back := "/scans/" + id
	if r.PostFormValue("from") == "home" {
		back = "/"
	}

	if problem == "" {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	if back == "/" {
		a.home(w, r, http.StatusInternalServerError, problem)
		return
	}

	a.scanning(w, r, http.StatusInternalServerError, problem)
}

// --- words ----------------------------------------------------------------------

// span is a length of time as a person says it: "2 hours", "90 minutes".
func span(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		return strconv.Itoa(int(d/time.Hour)) + map[bool]string{true: " hour", false: " hours"}[d == time.Hour]
	}

	return strconv.Itoa(int(d.Round(time.Minute)/time.Minute)) + " minutes"
}

// scannerName is the name of the scanner id, or of the default scanner when
// id is empty or names none.
func scannerName(list []scannerView, id string) string {
	if i := slices.IndexFunc(list, func(s scannerView) bool { return s.ID == id }); id != "" && i >= 0 {
		return list[i].Name
	}

	if i := slices.IndexFunc(list, func(s scannerView) bool { return s.Default }); i >= 0 {
		return list[i].Name
	}

	return ""
}

func summary(s scanbus.Scan) scanSummary {
	v := scanSummary{
		ID: s.ID, Profile: s.Profile, Scanner: s.Scanner, Folder: s.Folder, State: string(s.State),
		Running: s.State == scanbus.Scanning, Words: words(s), Notes: s.Notes,
		When: s.Started.Format("15.04"),
	}

	for i, f := range s.Files {
		v.Files = append(v.Files, fileView{Index: i, Name: filepath.Base(f)})
	}

	return v
}

// words is where a scan is, in a sentence.
func words(s scanbus.Scan) string {
	switch s.State {
	case scanbus.Scanning:
		switch s.Step {
		case scanbus.Checking:
			return pages(s.Pages) + " scanned. Looking for blank pages…"
		case scanbus.Reading:
			return pages(s.Pages) + " scanned. Making it searchable…"
		case scanbus.Assembling:
			return pages(s.Pages) + " scanned. Making the PDF…"
		}

		if s.Pages == 0 {
			return "Scanning on " + s.Scanner + "…"
		}

		return "Scanning on " + s.Scanner + "… " + pages(s.Pages) + " so far."
	case scanbus.Done:
		return "Done: " + pages(s.Pages) + ", saved in " + s.Folder + "."
	case scanbus.Cancelled:
		return "Cancelled. Nothing was kept."
	}

	return s.Problem
}

func pages(n int) string {
	if n == 1 {
		return "1 page"
	}

	return strconv.Itoa(n) + " pages"
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}
