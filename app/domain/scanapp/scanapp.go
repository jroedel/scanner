// Package scanapp is the Scan page, the one Scanner opens at
// (docs/03-the-local-app.md, "The screens"): one big button per profile, the
// scanner each uses and whether it is ready, and the last scans.
//
// Until scanning arrives (docs/01-overview.md, "Order of work", step 3) it
// lists the scanners added, the default first, and sends a person with none
// to Scanners to add one.
package scanapp

import (
	"embed"
	"net/http"
	"slices"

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

type scanView struct {
	Scanners []scannerbus.Scanner // the default first
	Error    string
}

// Scan is the home page.
func (a *App) Scan(w http.ResponseWriter, r *http.Request) {
	var v scanView

	list, err := a.cfg.Scanners.Scanners()
	if err != nil {
		v.Error = "Scanner couldn't read its list of scanners: " + err.Error()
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

	v.Scanners = list

	a.cfg.Render.Render(w, r, http.StatusOK, "scan", v)
}
