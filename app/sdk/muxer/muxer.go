// Package muxer assembles the one handler the server answers with: every route,
// and what each sits behind. Adding a route should be one line in the right
// list below, and the thing most easily got wrong about a new route is which
// list that is.
//
// The chain, outermost first (.claude/skills/writing-go-web/SKILL.md):
//
//	RequestID              mints the id every line of this request will carry
//	Logging                writes the one "request" line, whatever answers
//	Panics                 recovers, logs it, answers 500
//	SecureHeaders          the Content-Security-Policy and the rest, on everything
//	RequireLocalHost       refuses a Host that is not 127.0.0.1:{port}: DNS rebinding
//	Authenticate           reads the session cookie, and refuses nobody
//	MaxBody                caps every body
//	  -- the open routes: the embedded files, /healthz, /open, /launch
//	  Require              refuses a request with no session
//	    RequireSameOrigin  refuses a write that no page of this server asked for
//	      Touches          counts the request as something done (presence)
//	        the app
//
// The open routes, and why each is outside the session:
//
//   - /static/ is the stylesheet, the script and the icons, which the page
//     saying "open the program from its icon" needs too.
//   - /healthz is asked by an update restart, a program and not a browser
//     (app/sdk/health); it says the version and nothing else.
//   - /open is how a session begins (app/domain/launchapp).
//   - /launch is a second start of the program asking for a fresh token. It
//     carries no cookie, and proves itself with the launch key instead; it
//     sits behind SameOriginOnly, which lets a program through and refuses
//     another website.
//
// From reconcile-checks v0.1.7, less its routes for checks, payees, printers
// and signing in to Reconcile.
package muxer

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jroedel/scanner/app/domain/launchapp"
	"github.com/jroedel/scanner/app/domain/profilesapp"
	"github.com/jroedel/scanner/app/domain/scanapp"
	"github.com/jroedel/scanner/app/domain/scannersapp"
	"github.com/jroedel/scanner/app/domain/settingsapp"
	"github.com/jroedel/scanner/app/sdk/health"
	"github.com/jroedel/scanner/app/sdk/mid"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/app/sdk/presence"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/ocr"
	"github.com/jroedel/scanner/foundation/web"
)

// maxBody is the most any request may send. Nothing here sends more than a
// form of a few fields.
const maxBody = 64 << 10

// Policy is the response headers for every answer. Nothing from the internet:
// the page never talks to a scanner or to GitHub, the server does.
var Policy = web.Policy{
	ContentSecurityPolicy: "default-src 'none'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; " +
		"form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
	ReferrerPolicy: "same-origin",
	CacheControl:   "no-store",
	FrameOptions:   "DENY",
}

// Config is everything the routes need.
type Config struct {
	Log      *slog.Logger
	Version  string
	Port     func() string // the port this server is bound to, known once bound
	Sessions *mid.Sessions
	Render   *page.Renderer
	Presence *presence.Tracker
	Quit     func()

	ConfigFile string // shown in Settings
	DataDir    string
	ScansDir   string

	// CloseAfter is how long without a request before the program closes,
	// 0 for never: shown in Settings.
	CloseAfter time.Duration

	// AtLogin is whether Scanner starts at login (kept open, the installed
	// copy): said in Settings.
	AtLogin bool

	// Updates is updating itself, for Settings: nil in tests that don't
	// need it. Context is the program's own, which a check for an update
	// started from a page outlives the page with.
	Updates *updatebus.Business
	Context context.Context

	// Scanners is the scanners added and found (docs/04).
	Scanners *scannerbus.Business

	// Scans is scanning (docs/05), and Desktop opens what it made.
	Scans    *scanbus.Business
	Profiles *profilebus.Business
	Desktop  scanapp.Desktop

	// FindOCR finds Tesseract, for Settings and the profile form
	// (foundation/ocr.Find).
	FindOCR func(ctx context.Context) (ocr.Tesseract, error)
}

// New builds the handler.
func New(cfg Config) (http.Handler, error) {
	launch, err := launchapp.New(launchapp.Config{Sessions: cfg.Sessions, Render: cfg.Render, Quit: cfg.Quit})
	if err != nil {
		return nil, err
	}

	scan, err := scanapp.New(scanapp.Config{
		Render:     cfg.Render,
		Scanners:   cfg.Scanners,
		Scans:      cfg.Scans,
		Profiles:   cfg.Profiles,
		Desktop:    cfg.Desktop,
		Context:    cfg.Context,
		CloseAfter: cfg.CloseAfter,
		FindOCR:    cfg.FindOCR,
	})
	if err != nil {
		return nil, err
	}

	scanners, err := scannersapp.New(scannersapp.Config{Render: cfg.Render, Scanners: cfg.Scanners})
	if err != nil {
		return nil, err
	}

	profiles, err := profilesapp.New(profilesapp.Config{
		Render:   cfg.Render,
		Profiles: cfg.Profiles,
		Scanners: cfg.Scanners,
		ScansDir: cfg.ScansDir,
		FindOCR:  cfg.FindOCR,
	})
	if err != nil {
		return nil, err
	}

	settings, err := settingsapp.New(settingsapp.Config{
		Render:     cfg.Render,
		ConfigFile: cfg.ConfigFile,
		DataDir:    cfg.DataDir,
		ScansDir:   cfg.ScansDir,
		FindOCR:    cfg.FindOCR,
		CloseAfter: cfg.CloseAfter,
		AtLogin:    cfg.AtLogin,
		Updates:    cfg.Updates,
		Context:    cfg.Context,
	})
	if err != nil {
		return nil, err
	}

	// The routes behind the session. Every write among them is checked for
	// where it came from.
	app := http.NewServeMux()
	app.HandleFunc("GET /{$}", scan.Scan)
	app.HandleFunc("GET "+scanapp.StatusPath, scan.Status)
	app.HandleFunc("GET /scan/new", scan.NewScan)
	app.HandleFunc("POST /scans", scan.Start)
	app.HandleFunc("GET "+scanapp.ScanStatusPath, scan.ScanStatus)
	app.HandleFunc("GET /scans/{id}", scan.Scanning)
	app.HandleFunc("POST /scans/{id}/cancel", scan.Cancel)
	app.HandleFunc("POST /scans/{id}/again", scan.Again)
	app.HandleFunc("POST /scans/{id}/open", scan.Open)
	app.HandleFunc("POST /scans/{id}/show", scan.Show)
	app.HandleFunc("GET /scanners", scanners.Scanners)
	app.HandleFunc("POST /scanners", scanners.Add)
	app.HandleFunc("POST /scanners/address", scanners.AddAddress)
	app.HandleFunc("POST /scanners/{id}/rename", scanners.Rename)
	app.HandleFunc("POST /scanners/{id}/default", scanners.Default)
	app.HandleFunc("POST /scanners/{id}/remove", scanners.Remove)
	app.HandleFunc("POST /scanners/{id}/trust", scanners.Trust)
	app.HandleFunc("GET /profiles", profiles.Profiles)
	app.HandleFunc("GET /profiles/{id}", profiles.Profile)
	app.HandleFunc("POST /profiles/{id}", profiles.Save)
	app.HandleFunc("POST /profiles/{id}/copy", profiles.Copy)
	app.HandleFunc("POST /profiles/{id}/delete", profiles.Delete)
	app.HandleFunc("POST /profiles/{id}/reset", profiles.Reset)
	app.HandleFunc("POST /profiles/{id}/hide", profiles.Hide)
	app.HandleFunc("POST /profiles/{id}/show", profiles.Show)
	app.HandleFunc("POST /profiles/{id}/up", profiles.Up)
	app.HandleFunc("POST /profiles/{id}/down", profiles.Down)
	app.HandleFunc("GET /settings", settings.Settings)
	app.HandleFunc("POST /settings/update", settings.UpdateNow)
	app.HandleFunc("GET /settings/update", settings.Updating)
	app.HandleFunc("GET /settings/update/status", settings.UpdateStatus)
	app.HandleFunc("POST /settings/update/forget", settings.ForgetRefused)
	app.HandleFunc("GET "+presence.EventsPath, cfg.Presence.Events)
	app.HandleFunc("POST /quit", launch.Quit)

	// The Scan page's script asks for the status every few seconds by
	// itself, and a scan's page for its progress every second: not someone
	// using the program (app/sdk/presence).
	cfg.Presence.Ignore(scanapp.StatusPath, scanapp.ScanStatusPath)

	// The open routes.
	root := http.NewServeMux()
	root.HandleFunc("GET "+page.StaticPrefix+"{hash}/{name...}", cfg.Render.Static)
	root.HandleFunc("GET /healthz", health.Handler(cfg.Version))
	root.HandleFunc("GET /open", launch.Open)
	root.Handle("POST /launch", web.SameOriginOnly(cfg.Port)(http.HandlerFunc(launch.Launch)))
	root.Handle("/", web.Wrap(app,
		mid.Require(http.HandlerFunc(launch.Refused)),
		mid.RequireSameOrigin(cfg.Sessions, cfg.Port),
		cfg.Presence.Touches,
	))

	return web.Wrap(root,
		web.RequestID(),
		web.Logging(cfg.Log),
		web.Panics(cfg.Log),
		web.SecureHeaders(Policy),
		web.RequireLocalHost(cfg.Port),
		mid.Authenticate(cfg.Sessions),
		web.MaxBody(maxBody),
	), nil
}
