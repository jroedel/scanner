// Package scanapp is the Scan page, the one Scanner opens at
// (docs/03-the-local-app.md, "The screens"): one big button per profile, the
// scanner each uses and whether it is ready, and the last scans.
//
// Until scanning arrives (docs/01-overview.md, "Order of work", step 3) it
// lists the scanners added, the default first, each with whether it is
// ready and what is in its feeder (docs/04-scanners.md, "Status"), and sends
// a person with none to Scanners to add one.
//
// The status is asked when the page is made, so the page is right without
// its script; the script (status.mjs) then asks StatusPath every few
// seconds while the page is on screen and puts the server's words in
// place. Those requests don't count as someone using the program
// (presence.Ignore), so a page left open doesn't keep it running.
package scanapp

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render   *page.Renderer
	Scanners *scannerbus.Business
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	if err := cfg.Render.Add("scan", templates, "templates/scan.html"); err != nil {
		return nil, err
	}

	return &App{cfg: cfg}, nil
}

// StatusPath is where the page's script asks for the scanners' status.
const StatusPath = "/scan/status"

// askFor bounds asking every scanner for its status, all at once. A scanner
// that is on answers in well under a second; one that isn't is said to be
// unreachable rather than waited for.
const askFor = 4 * time.Second

type scannerView struct {
	scannerbus.Scanner
	Status scannerbus.Status
}

type scanView struct {
	Scanners []scannerView // the default first
	Error    string
}

// Scan is the home page.
func (a *App) Scan(w http.ResponseWriter, r *http.Request) {
	list, err := a.scanners(r.Context())

	v := scanView{Scanners: list}
	if err != nil {
		v.Error = "Scanner couldn't read its list of scanners: " + err.Error()
	}

	a.cfg.Render.Render(w, r, http.StatusOK, "scan", v)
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

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(struct {
		Scanners []statusJSON `json:"scanners"`
	}{out})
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
