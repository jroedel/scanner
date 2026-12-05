// Package scannersapp is the Scanners page (docs/04-scanners.md,
// docs/03-the-local-app.md "The screens"): the scanners added, each asked
// then and there whether it is still the one added; the scanners announcing
// themselves on the network, each with Add; and Add by address, for one the
// network doesn't announce.
//
// Every page that shows the added scanners asks them, as reconcile-checks'
// printer page asked its printers: a certificate that changed last week is
// said now, with both fingerprints, and accepted only when a person presses
// the button. reconcile-checks never showed the fingerprints.
//
// The handlers decide a status and a page; what a scanner is, how it is
// found and what adding one means are scannerbus's.
package scannersapp

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/escl"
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

// New parses the app's page.
func New(cfg Config) (*App, error) {
	if err := cfg.Render.Add("scanners", templates, "templates/scanners.html"); err != nil {
		return nil, err
	}

	return &App{cfg: cfg}, nil
}

// How long the page waits. Browsing takes three rounds of a second; a
// scanner that is awake answers its capabilities in well under one, and one
// waking from sleep in a few.
const (
	lookFor  = 6 * time.Second
	askEach  = 6 * time.Second
	addingIt = 15 * time.Second
)

// --- the page -------------------------------------------------------------------

type addedView struct {
	scannerbus.Scanner

	Host    string
	Problem string       // why it couldn't be asked, in a sentence
	Changed *changedView // its certificate changed
}

type changedView struct{ Was, Now string }

type pageView struct {
	Added      []addedView
	Found      []scannerbus.Found
	FoundError string

	// What a refused form said, for the page to show and keep.
	Error   string
	Field   string
	Address string
	Name    string

	Saved string
}

// Scanners is the page.
func (a *App) Scanners(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, pageView{Saved: r.URL.Query().Get("saved")})
}

// render fills in the scanners added and found, asking both at once, and
// writes the page.
func (a *App) render(w http.ResponseWriter, r *http.Request, status int, v pageView) {
	var wg sync.WaitGroup

	wg.Go(func() {
		ctx, cancel := context.WithTimeout(r.Context(), lookFor)
		defer cancel()

		found, err := a.cfg.Scanners.Found(ctx)
		if err != nil {
			v.FoundError = "Scanner couldn't look for scanners on the network: " + sentence(err)
		}

		for _, f := range found {
			if f.Added == "" {
				v.Found = append(v.Found, f)
			}
		}
	})

	wg.Go(func() { v.Added = a.added(r.Context()) })
	wg.Wait()

	if v.Error != "" && status == http.StatusOK {
		status = http.StatusUnprocessableEntity
	}

	a.cfg.Render.Render(w, r, status, "scanners", v)
}

// added is each added scanner, asked whether it is still the one added.
func (a *App) added(ctx context.Context) []addedView {
	list, err := a.cfg.Scanners.Scanners()
	if err != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, askEach)
	defer cancel()

	out := make([]addedView, len(list))

	var wg sync.WaitGroup
	for i, s := range list {
		out[i] = addedView{Scanner: s, Host: host(s.URL)}

		wg.Go(func() {
			err := a.cfg.Scanners.Check(ctx, s)

			if pc, ok := errors.AsType[escl.PinChanged](err); ok {
				out[i].Changed = &changedView{Was: fingerprint(pc.Want), Now: fingerprint(pc.Got)}
			} else if err != nil {
				out[i].Problem = sentence(err)
			}
		})
	}
	wg.Wait()

	return out
}

// --- the forms ------------------------------------------------------------------

// Add adds a scanner found on the network.
func (a *App) Add(w http.ResponseWriter, r *http.Request) {
	f := scannerbus.Found{
		Name: r.PostFormValue("found"),
		UUID: r.PostFormValue("uuid"),
		URL:  r.PostFormValue("url"),
	}

	ctx, cancel := context.WithTimeout(r.Context(), addingIt)
	defer cancel()

	if _, err := a.cfg.Scanners.Add(ctx, f, r.PostFormValue("name")); err != nil {
		a.fail(w, r, err, pageView{})
		return
	}

	http.Redirect(w, r, "/scanners?saved=added", http.StatusSeeOther)
}

// AddAddress adds a scanner by its address, asking what answers there
// first: HTTPS, then HTTP (scannerbus.Probe).
func (a *App) AddAddress(w http.ResponseWriter, r *http.Request) {
	address, name := r.PostFormValue("address"), r.PostFormValue("name")
	keep := pageView{Address: address, Name: name}

	ctx, cancel := context.WithTimeout(r.Context(), addingIt)
	defer cancel()

	f, err := a.cfg.Scanners.Probe(ctx, address)
	if err == nil {
		_, err = a.cfg.Scanners.Add(ctx, f, name)
	}

	if err != nil {
		a.fail(w, r, err, keep)
		return
	}

	http.Redirect(w, r, "/scanners?saved=added", http.StatusSeeOther)
}

// Rename names an added scanner again.
func (a *App) Rename(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Scanners.Rename(r.PathValue("id"), r.PostFormValue("name")), "renamed")
}

// Default makes an added scanner the default.
func (a *App) Default(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Scanners.SetDefault(r.PathValue("id")), "default")
}

// Remove forgets an added scanner.
func (a *App) Remove(w http.ResponseWriter, r *http.Request) {
	a.done(w, r, a.cfg.Scanners.Remove(r.PathValue("id")), "removed")
}

// Trust accepts the certificate an added scanner presents now.
func (a *App) Trust(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), addingIt)
	defer cancel()

	a.done(w, r, a.cfg.Scanners.Trust(ctx, r.PathValue("id")), "trusted")
}

// done goes back to the page, saying what was saved, or shows why not.
func (a *App) done(w http.ResponseWriter, r *http.Request, err error, saved string) {
	if err != nil {
		a.fail(w, r, err, pageView{})
		return
	}

	http.Redirect(w, r, "/scanners?saved="+saved, http.StatusSeeOther)
}

// fail shows the page again with what was wrong: 422 for a form to change,
// 404 for a scanner that isn't there, 500 for anything else.
func (a *App) fail(w http.ResponseWriter, r *http.Request, err error, v pageView) {
	status := http.StatusInternalServerError

	switch inv, ok := errors.AsType[scannerbus.Invalid](err); {
	case ok:
		status, v.Field = http.StatusUnprocessableEntity, inv.Field
	case errors.Is(err, scannerbus.ErrNotFound):
		status = http.StatusNotFound
	}

	v.Error = sentence(err)
	a.render(w, r, status, v)
}

// --- words ----------------------------------------------------------------------

// fingerprint is a certificate's pin as a person can compare it by eye:
// groups of four, the first and last twelve.
func fingerprint(pin string) string {
	pin = strings.ToUpper(pin)
	if len(pin) < 24 {
		return pin
	}

	group := func(s string) string {
		var parts []string
		for i := 0; i < len(s); i += 4 {
			parts = append(parts, s[i:min(i+4, len(s))])
		}

		return strings.Join(parts, " ")
	}

	return group(pin[:12]) + " … " + group(pin[len(pin)-12:])
}

// host is the part of an address a person recognises.
func host(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}

	return raw
}

// sentence is an error as a person reads it: a capital first letter and a
// full stop. Every error that reaches here was written to be read
// (CLAUDE.md, "House style").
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
