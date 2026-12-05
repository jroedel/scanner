// Package scanapp is the Scan page, the one Scanner opens at
// (docs/03-the-local-app.md, "The screens"): one big button per profile, the
// scanner each uses and whether it is ready, and the last scans.
//
// In the skeleton (docs/01-overview.md, "Order of work", step 1) there is
// nothing to scan with yet: the page says so, and that adding scanners comes
// next. It exists now so that the program has a page to open at, and so that
// the push-to-deploy pipeline has something visible to carry.
package scanapp

import (
	"embed"
	"net/http"

	"github.com/jroedel/scanner/app/sdk/page"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render *page.Renderer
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

// Scan is the home page.
func (a *App) Scan(w http.ResponseWriter, r *http.Request) {
	a.cfg.Render.Render(w, r, http.StatusOK, "scan", nil)
}
