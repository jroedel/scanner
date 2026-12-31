package muxer_test

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jroedel/scanner/app/sdk/mid"
	"github.com/jroedel/scanner/app/sdk/muxer"
	"github.com/jroedel/scanner/app/sdk/page"
	"github.com/jroedel/scanner/app/sdk/presence"
	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/profile/stores/profilefile"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/business/domain/scanner/stores/scannerfile"
	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
	"github.com/jroedel/scanner/foundation/mdns"
	"github.com/jroedel/scanner/foundation/ocr"
)

const host = "127.0.0.1:7470"

// noOCR is a computer without Tesseract: what the tests get doesn't depend
// on the one they run on.
func noOCR(context.Context) (ocr.Tesseract, error) { return ocr.Tesseract{}, ocr.ErrNotInstalled }

type fixture struct {
	h        http.Handler
	sessions *mid.Sessions
	keys     mid.Keys
	quit     chan struct{}
	network  *network
	config   string // the fixture's own config.toml, where scanners are kept
	scans    string // its scans folder
	desktop  *desktop
}

// desktop records what would have been opened, and opens nothing.
type desktop struct {
	mu     sync.Mutex
	opened []string
	shown  [][]string
}

func (d *desktop) Open(path string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.opened = append(d.opened, path)

	return nil
}

func (d *desktop) Show(paths ...string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.shown = append(d.shown, paths)

	return nil
}

// network is a fake mDNS: what it is told is announced.
type network struct {
	mu       sync.Mutex
	services []mdns.Service
}

func (n *network) Browse(_ context.Context, service string) ([]mdns.Service, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	var out []mdns.Service
	for _, s := range n.services {
		if s.Type == service {
			out = append(out, s)
		}
	}

	return out, nil
}

func (n *network) announce(services ...mdns.Service) {
	n.mu.Lock()
	n.services = append(n.services, services...)
	n.mu.Unlock()
}

// setup is the whole program's pages, in temporary folders of the test's
// own. Every test here runs in parallel because nothing in a fixture is
// shared: a test that needs something global leaves out t.Parallel and says
// why.
func setup(t *testing.T) *fixture {
	t.Helper()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	keys := mid.NewKeys()
	sessions := mid.New(keys)

	render, err := page.New(log, sessions, "v0.0.0-test")
	if err != nil {
		t.Fatal(err)
	}

	quit := make(chan struct{}, 1)

	n := &network{}
	config := filepath.Join(t.TempDir(), "config.toml")
	profiles := profilebus.New(profilebus.Config{Store: profilefile.New(config)})
	scanners := scannerbus.New(scannerbus.Config{Store: scannerfile.New(config), Finder: n, ESCL: &escl.Client{}, OnRemove: profiles.ForgetScanner})

	folder := filepath.Join(t.TempDir(), "scans")
	d := &desktop{}
	scans := scanbus.New(scanbus.Config{
		Scanners: scanners,
		// 30 tries of 50ms is a second and a half for a page "not ready
		// yet": the window TestCancelFromTheScanPage presses Cancel in. No
		// other test asks it to wait.
		ESCL:   &escl.Client{Wait: 50 * time.Millisecond},
		Folder: folder,
		Wake:   time.Millisecond,
		OCR:    noOCR,
	})

	h, err := muxer.New(muxer.Config{
		Log:        log,
		Version:    "v0.0.0-test",
		Port:       func() string { return "7470" },
		Sessions:   sessions,
		Render:     render,
		Presence:   presence.New(time.Hour, "v0.0.0-test"),
		Quit:       func() { quit <- struct{}{} },
		ConfigFile: "/invented/config.toml",
		DataDir:    "/invented/data",
		CloseAfter: 2 * time.Hour,
		Updates:    updatebus.New(updatebus.Config{Version: "v0.0.0-test", Data: t.TempDir()}),
		Context:    t.Context(),
		Scanners:   scanners,
		Scans:      scans,
		Profiles:   profiles,
		Desktop:    d,
		FindOCR:    noOCR,
		ScansDir:   folder,
	})
	if err != nil {
		t.Fatal(err)
	}

	return &fixture{h: h, sessions: sessions, keys: keys, quit: quit, network: n, config: config, scans: folder, desktop: d}
}

type req struct {
	method, path string
	host         string
	session      bool
	site, origin string
	form         url.Values
}

func (f *fixture) do(r req) *httptest.ResponseRecorder {
	var body io.Reader
	if r.form != nil {
		body = strings.NewReader(r.form.Encode())
	}

	q := httptest.NewRequest(r.method, r.path, body)
	q.Host = host
	if r.host != "" {
		q.Host = r.host
	}
	if r.form != nil {
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if r.session {
		q.AddCookie(f.sessions.Cookie())
	}
	if r.site != "" {
		q.Header.Set("Sec-Fetch-Site", r.site)
	}
	if r.origin != "" {
		q.Header.Set("Origin", r.origin)
	}

	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, q)

	return w
}

func (f *fixture) token() url.Values {
	return url.Values{mid.FormField: {f.sessions.FormToken()}}
}

// post is a write from one of this server's own pages.
func (f *fixture) post(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	for k, v := range f.token() {
		form[k] = v
	}

	return f.do(req{method: "POST", path: path, session: true, site: "same-origin", origin: "http://" + host, form: form})
}

func (f *fixture) get(t *testing.T, path string) string {
	t.Helper()

	w := f.do(req{method: "GET", path: path, session: true})
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", path, w.Code, w.Body)
	}

	return w.Body.String()
}

// Each route, reached the wrong way, is refused by the gate that should
// refuse it -- and reached the right way, is answered.
func TestTheGates(t *testing.T) {
	t.Parallel()

	f := setup(t)

	cases := []struct {
		name string
		r    req
		want int
	}{
		{"home with the session", req{method: "GET", path: "/", session: true}, http.StatusOK},
		{"home without it", req{method: "GET", path: "/"}, http.StatusUnauthorized},
		{"home, rebound name", req{method: "GET", path: "/", host: "evil.example:7470", session: true}, http.StatusMisdirectedRequest},
		{"settings with the session", req{method: "GET", path: "/settings", session: true}, http.StatusOK},
		{"an unknown page with the session", req{method: "GET", path: "/nowhere", session: true}, http.StatusNotFound},
		{"an unknown page without it", req{method: "GET", path: "/nowhere"}, http.StatusUnauthorized},
		{"healthz, no session needed", req{method: "GET", path: "/healthz"}, http.StatusOK},
		{"healthz, rebound name", req{method: "GET", path: "/healthz", host: "evil.example:7470"}, http.StatusMisdirectedRequest},
		{"quit from another website", req{method: "POST", path: "/quit", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"quit without the form token", req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"quit with a stale form token", req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{mid.FormField: {"stale"}}}, http.StatusForbidden},
		{"quit without the session", req{method: "POST", path: "/quit", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"launch with no key", req{method: "POST", path: "/launch", form: url.Values{}}, http.StatusForbidden},
		{"launch with the wrong key", req{method: "POST", path: "/launch", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString([]byte("wrong"))}}}, http.StatusForbidden},
		{"launch from another website, even with the key", req{method: "POST", path: "/launch", site: "cross-site", origin: "https://evil.example", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString(f.keys.Launch)}}}, http.StatusForbidden},
		{"open with a token never made", req{method: "GET", path: "/open?k=nonsense"}, http.StatusForbidden},
		{"update now from another website", req{method: "POST", path: "/settings/update", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"update now with no session", req{method: "POST", path: "/settings/update", site: "same-origin", origin: "http://" + host}, http.StatusUnauthorized},
		{"forgetting refused versions from another website", req{method: "POST", path: "/settings/update/forget", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"the update status without the session", req{method: "GET", path: "/settings/update/status"}, http.StatusUnauthorized},
		{"scanners with the session", req{method: "GET", path: "/scanners", session: true}, http.StatusOK},
		{"scanners without it", req{method: "GET", path: "/scanners"}, http.StatusUnauthorized},
		{"scanners, rebound name", req{method: "GET", path: "/scanners", host: "evil.example:7470", session: true}, http.StatusMisdirectedRequest},
		{"adding a scanner from another website", req{method: "POST", path: "/scanners", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"adding a scanner without the session", req{method: "POST", path: "/scanners", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"adding by address from another website", req{method: "POST", path: "/scanners/address", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"removing a scanner from another website", req{method: "POST", path: "/scanners/x/remove", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"removing a scanner without the form token", req{method: "POST", path: "/scanners/x/remove", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"trusting a certificate from another website", req{method: "POST", path: "/scanners/x/trust", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"the scanners' status with the session", req{method: "GET", path: "/scan/status", session: true}, http.StatusOK},
		{"the scanners' status without it", req{method: "GET", path: "/scan/status"}, http.StatusUnauthorized},
		{"scanning from another website", req{method: "POST", path: "/scans", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"scanning without the form token", req{method: "POST", path: "/scans", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"scanning without the session", req{method: "POST", path: "/scans", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"scanning, rebound name", req{method: "POST", path: "/scans", host: "evil.example:7470", session: true, site: "same-origin", form: f.token()}, http.StatusMisdirectedRequest},
		{"the scan form with the session", req{method: "GET", path: "/scan/new?profile=document", session: true}, http.StatusOK},
		{"the scan form without it", req{method: "GET", path: "/scan/new"}, http.StatusUnauthorized},
		{"the scan form, rebound name", req{method: "GET", path: "/scan/new", host: "evil.example:7470", session: true}, http.StatusMisdirectedRequest},
		{"the scan form for a profile that isn't there", req{method: "GET", path: "/scan/new?profile=nowhere", session: true}, http.StatusNotFound},
		{"a scan's page without the session", req{method: "GET", path: "/scans/x"}, http.StatusUnauthorized},
		{"a scan never made", req{method: "GET", path: "/scans/x", session: true}, http.StatusNotFound},
		{"a scan's progress without the session", req{method: "GET", path: "/scans/status?id=x"}, http.StatusUnauthorized},
		{"cancelling a scan from another website", req{method: "POST", path: "/scans/x/cancel", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"repeating a scan from another website", req{method: "POST", path: "/scans/x/again", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"repeating a scan without the form token", req{method: "POST", path: "/scans/x/again", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"repeating a scan without the session", req{method: "POST", path: "/scans/x/again", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"repeating a scan never made", req{method: "POST", path: "/scans/x/again", session: true, site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusNotFound},
		{"opening a scan from another website", req{method: "POST", path: "/scans/x/open", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"showing a scan from another website", req{method: "POST", path: "/scans/x/show", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"opening a scan without the session", req{method: "POST", path: "/scans/x/open", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"profiles with the session", req{method: "GET", path: "/profiles", session: true}, http.StatusOK},
		{"profiles without it", req{method: "GET", path: "/profiles"}, http.StatusUnauthorized},
		{"profiles, rebound name", req{method: "GET", path: "/profiles", host: "evil.example:7470", session: true}, http.StatusMisdirectedRequest},
		{"a profile's form", req{method: "GET", path: "/profiles/document", session: true}, http.StatusOK},
		{"a profile that isn't there", req{method: "GET", path: "/profiles/nowhere", session: true}, http.StatusNotFound},
		{"saving a profile from another website", req{method: "POST", path: "/profiles/document", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"saving a profile without the form token", req{method: "POST", path: "/profiles/document", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"saving a profile without the session", req{method: "POST", path: "/profiles/document", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"copying a profile from another website", req{method: "POST", path: "/profiles/document/copy", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"deleting a profile from another website", req{method: "POST", path: "/profiles/x/delete", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"hiding a profile from another website", req{method: "POST", path: "/profiles/image/hide", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"moving a profile from another website", req{method: "POST", path: "/profiles/image/up", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"resetting a profile from another website", req{method: "POST", path: "/profiles/image/reset", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"deleting a profile that isn't there", req{method: "POST", path: "/profiles/nowhere/delete", session: true, site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusNotFound},
		{"removing a scanner that isn't there", req{method: "POST", path: "/scanners/nowhere/remove", session: true, site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusNotFound},
	}

	for _, c := range cases {
		if got := f.do(c.r).Code; got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestQuitFromOurOwnPageCloses(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: f.token()})
	if w.Code != http.StatusOK {
		t.Fatalf("quit: %d %s", w.Code, w.Body)
	}

	select {
	case <-f.quit:
	default:
		t.Error("quit answered but did not close the program")
	}
}

// A second start: the launch key buys a fresh token, the token buys the
// session cookie once, and only once.
func TestASecondStartGetsInWithTheLaunchKey(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "POST", path: "/launch", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString(f.keys.Launch)}}})
	if w.Code != http.StatusOK {
		t.Fatalf("launch: %d %s", w.Code, w.Body)
	}

	path := w.Body.String()
	if !strings.HasPrefix(path, "/open?k=") {
		t.Fatalf("launch answered %q", path)
	}

	first := f.do(req{method: "GET", path: path})
	if first.Code != http.StatusSeeOther {
		t.Fatalf("open: %d", first.Code)
	}

	var cookie *http.Cookie
	for _, c := range first.Result().Cookies() {
		if c.Name == mid.CookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v; want HttpOnly and SameSite=Strict", cookie)
	}

	if again := f.do(req{method: "GET", path: path}); again.Code != http.StatusForbidden {
		t.Errorf("the same token twice: %d, want 403", again.Code)
	}

	if to := first.Header().Get("Location"); to != "/" {
		t.Errorf("open went to %q, want home", to)
	}
}

// Nothing in the query but to=settings can send the browser anywhere but
// home.
func TestOpenGoesOnlyHomeOrToSettings(t *testing.T) {
	t.Parallel()

	f := setup(t)

	for to, want := range map[string]string{"settings": "/settings", "https://evil.example": "/", "/scans": "/"} {
		w := f.do(req{method: "GET", path: "/open?k=" + url.QueryEscape(f.sessions.Mint()) + "&to=" + url.QueryEscape(to)})
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != want {
			t.Errorf("to=%s: %d to %q, want %q", to, w.Code, got, want)
		}
	}
}

func TestEveryAnswerCarriesThePolicy(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "GET", path: "/", session: true})

	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

// The page links its own files, and each is served under its hash, for ever.
func TestTheEmbeddedFilesAreServedUnderTheirHash(t *testing.T) {
	t.Parallel()

	f := setup(t)

	page := f.do(req{method: "GET", path: "/", session: true}).Body.String()

	for _, name := range []string{"app.css", "app.mjs", "img/icon.svg"} {
		link := find(page, name)
		if link == "" {
			t.Errorf("the page does not link %s", name)
			continue
		}

		w := f.do(req{method: "GET", path: link})
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d", link, w.Code)
		}
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Errorf("%s: Cache-Control = %q", link, cc)
		}
	}

	if ct := f.do(req{method: "GET", path: find(page, "app.mjs")}).Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("the script is served as %q; a module script must be JavaScript", ct)
	}
}

// find returns the /static/ link in page that ends in name.
func find(page, name string) string {
	for part := range strings.SplitSeq(page, `"`) {
		if strings.HasPrefix(part, "/static/") && strings.HasSuffix(part, "/"+name) {
			return part
		}
	}

	return ""
}

// Settings says when the program closes, whether this copy updates itself,
// and where it keeps things; a copy that can't update refuses Update now,
// saying why rather than pretending to look.
func TestSettingsSaysWhenItClosesAndWhetherItUpdates(t *testing.T) {
	t.Parallel()

	f := setup(t)

	page := f.get(t, "/settings")
	for _, want := range []string{"after 2 hours", "<h2>Updates</h2>", "development build", "/invented/config.toml", "/invented/data"} {
		if !strings.Contains(page, want) {
			t.Errorf("Settings does not say %q:\n%s", want, page)
		}
	}

	w := f.post(t, "/settings/update", url.Values{})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "development build") {
		t.Errorf("Update now on a development build: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/settings/update/status"); !strings.Contains(page, `"state":"idle"`) || !strings.Contains(page, "development build") {
		t.Errorf("the status for the script: %s", page)
	}
}

// announce is how fake scanner srv announces itself on the fake network.
func announce(t *testing.T, srv *escltest.Server, service, instance string) mdns.Service {
	t.Helper()

	u, err := url.Parse(srv.Server.URL)
	if err != nil {
		t.Fatal(err)
	}

	port, _ := strconv.Atoi(u.Port())

	return mdns.Service{
		Instance: instance, Type: service, Host: "scanner-a.local", Port: port,
		Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
		TXT:   map[string]string{"rs": "eSCL", "ty": escltest.Model, "uuid": escltest.UUID},
	}
}

// A scanner found on the network is added from the page, shows on the Scan
// page, is renamed and removed -- all through the pages, as a person would.
func TestAddingAScannerFoundOnTheNetwork(t *testing.T) {
	t.Parallel()

	f := setup(t)

	srv := escltest.NewTLS()
	defer srv.Close()

	f.network.announce(announce(t, srv, scannerbus.ServiceHTTPS, "Scanner A [00E5C1]"))

	page := f.get(t, "/scanners")
	if !strings.Contains(page, "No scanner added yet") || !strings.Contains(page, "Scanner A [00E5C1]") || !strings.Contains(page, "secure connection") {
		t.Fatalf("the page before adding:\n%s", page)
	}

	if home := f.get(t, "/"); !strings.Contains(home, `href="/scanners">Add a scanner`) {
		t.Errorf("the Scan page with no scanner doesn't send the person to add one:\n%s", home)
	}

	w := f.post(t, "/scanners", url.Values{"url": {srv.URL}, "uuid": {escltest.UUID}, "found": {"Scanner A [00E5C1]"}, "name": {"Front office"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/scanners?saved=added" {
		t.Fatalf("adding: %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	page = f.get(t, "/scanners?saved=added")
	for _, want := range []string{"The scanner was added.", "Front office", "Default", escltest.Model} {
		if !strings.Contains(page, want) {
			t.Errorf("after adding, the page doesn't say %q", want)
		}
	}

	if strings.Contains(page, `name="found" value="Scanner A [00E5C1]"`) {
		t.Error("the scanner just added is still offered for adding")
	}

	if home := f.get(t, "/"); !strings.Contains(home, "Front office") {
		t.Errorf("the Scan page doesn't list the scanner added:\n%s", home)
	}

	if w := f.post(t, "/scanners/"+escltest.UUID+"/rename", url.Values{"name": {""}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Give the scanner a name.") {
		t.Errorf("renaming to nothing: %d", w.Code)
	}

	if w := f.post(t, "/scanners/"+escltest.UUID+"/rename", url.Values{"name": {"Back office"}}); w.Code != http.StatusSeeOther {
		t.Errorf("renaming: %d\n%s", w.Code, w.Body)
	}

	if w := f.post(t, "/scanners/"+escltest.UUID+"/remove", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("removing: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/scanners"); !strings.Contains(page, "No scanner added yet") {
		t.Error("the scanner is still there after Remove")
	}

	for _, r := range srv.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("the scanner was sent %s", r)
		}
	}
}

// By address: HTTPS is tried first, and a scanner that offers only HTTP is
// added over HTTP and says so. Nothing at the address is said plainly, and
// the address is kept for typing again.
func TestAddingAScannerByAddress(t *testing.T) {
	t.Parallel()

	f := setup(t)

	plain := escltest.New()
	defer plain.Close()

	address := strings.TrimPrefix(plain.Server.URL, "http://")

	if w := f.post(t, "/scanners/address", url.Values{"address": {address}}); w.Code != http.StatusSeeOther {
		t.Fatalf("adding by address: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/scanners"); !strings.Contains(page, escltest.Model) || !strings.Contains(page, "offers no secure connection") {
		t.Errorf("an HTTP-only scanner doesn't say so:\n%s", page)
	}

	gone := escltest.New()
	gone.Close()

	gonePlace := strings.TrimPrefix(gone.Server.URL, "http://")

	w := f.post(t, "/scanners/address", url.Values{"address": {gonePlace}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "can&#39;t be reached") || !strings.Contains(w.Body.String(), `value="`+gonePlace+`"`) {
		t.Errorf("nothing at the address: %d\n%s", w.Code, w.Body)
	}
}

// A scanner whose certificate changed is shown with both fingerprints, and
// accepted only when the button is pressed.
func TestAChangedCertificateIsShownAndAccepted(t *testing.T) {
	t.Parallel()

	f := setup(t)

	srv := escltest.NewTLS()
	defer srv.Close()

	f.network.announce(announce(t, srv, scannerbus.ServiceHTTPS, "Scanner A"))

	if w := f.post(t, "/scanners", url.Values{"url": {srv.URL}, "uuid": {escltest.UUID}, "found": {"Scanner A"}, "name": {"Scanner A"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("adding: %d\n%s", w.Code, w.Body)
	}

	// As if the scanner had been reset since it was added.
	cfg, _ := os.ReadFile(f.config)
	pin := regexp.MustCompile(`pin = "([0-9a-f]{64})"`).FindSubmatch(cfg)
	if pin == nil {
		t.Fatalf("no pin in the config:\n%s", cfg)
	}
	os.WriteFile(f.config, []byte(strings.Replace(string(cfg), string(pin[1]), strings.Repeat("0", 64), 1)), 0o600)

	page := f.get(t, "/scanners")
	if !strings.Contains(page, "This scanner's identity changed") || !strings.Contains(page, "0000 0000 0000 … 0000 0000 0000") ||
		!strings.Contains(page, "Accept the new identity") {
		t.Fatalf("the changed certificate isn't shown:\n%s", page)
	}

	if w := f.post(t, "/scanners/"+escltest.UUID+"/trust", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("accepting: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/scanners?saved=trusted"); strings.Contains(page, "identity changed") || !strings.Contains(page, "new identity was accepted") {
		t.Errorf("after accepting:\n%s", page)
	}
}

// The Scan page says whether each scanner is ready and what is in its
// feeder, and its script's JSON says the same.
func TestTheScanPageSaysWhetherEachScannerIsReady(t *testing.T) {
	t.Parallel()

	f := setup(t)

	srv := escltest.NewTLS()
	defer srv.Close()
	srv.SetADF("ScannerAdfLoaded")

	if w := f.post(t, "/scanners", url.Values{"url": {srv.URL}, "uuid": {escltest.UUID}, "found": {"Scanner A"}, "name": {"Front office"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("adding: %d\n%s", w.Code, w.Body)
	}

	home := f.get(t, "/")
	for _, want := range []string{`data-readiness="ready"`, "Ready.", "Paper is in the feeder.", "status.mjs"} {
		if !strings.Contains(home, want) {
			t.Errorf("the Scan page doesn't have %q:\n%s", want, home)
		}
	}

	srv.Sleep(true)

	status := f.get(t, "/scan/status")
	if !strings.Contains(status, `"readiness":"asleep"`) || !strings.Contains(status, `"id":"`+escltest.UUID+`"`) {
		t.Errorf("the status for the script, with the scanner asleep: %s", status)
	}
}

// addFake adds a fake scanner over plain HTTP, by its address, and returns
// it: the default, as the first added.
func addFake(t *testing.T, f *fixture) *escltest.Server {
	t.Helper()

	srv := escltest.New()
	t.Cleanup(srv.Close)

	if w := f.post(t, "/scanners/address", url.Values{"address": {strings.TrimPrefix(srv.Server.URL, "http://")}}); w.Code != http.StatusSeeOther {
		t.Fatalf("adding the fake scanner: %d\n%s", w.Code, w.Body)
	}

	return srv
}

// waitScan asks a scan's progress, as its page's script does, until it is
// over.
func waitScan(t *testing.T, f *fixture, id string) string {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		body := f.get(t, "/scans/status?id="+id)
		if !strings.Contains(body, `"state":"scanning"`) {
			return body
		}
	}

	t.Fatal("the scan never finished")

	return ""
}

// The whole of a scan, through the pages, from the fake scanner: the button,
// its page and its progress, the files in the scans folder, Open and Show in
// folder, and the Scan page's last scans.
func TestAScanFromTheButtonToTheFolder(t *testing.T) {
	t.Parallel()

	f := setup(t)

	if home := f.get(t, "/"); strings.Contains(home, `action="/scans"`) {
		t.Fatal("the Scan page offers to scan with no scanner added")
	}

	srv := addFake(t, f)
	srv.LoadFeeder(2)

	home := f.get(t, "/")
	for _, want := range []string{`name="profile" value="document"`, `name="profile" value="image"`, "Manual scan",
		"Both sides of every sheet in the feeder, in grey, at 300 dpi, as a searchable PDF.", "into " + f.scans + "."} {
		if !strings.Contains(home, want) {
			t.Errorf("the Scan page lacks %q", want)
		}
	}

	w := f.post(t, "/scans", scanForm("document"))
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/scans/") {
		t.Fatalf("pressing Document: %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	id := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")

	if status := waitScan(t, f, id); !strings.Contains(status, `"state":"done"`) || !strings.Contains(status, `"pages":4`) {
		t.Fatalf("progress: %s", status)
	}

	page := f.get(t, "/scans/"+id)
	for _, want := range []string{"Done: 4 pages, saved in " + f.scans, "2026", "Document.pdf", "Show in folder", "Scan again",
		"Tesseract isn&#39;t installed, so the PDF has no text to search."} {
		if !strings.Contains(page, want) {
			t.Errorf("the scan's page lacks %q:\n%s", want, page)
		}
	}

	if strings.Contains(page, "/cancel") {
		t.Error("a finished scan still offers Cancel")
	}

	// Document is one PDF of the four pages, and nothing else.
	if entries, _ := os.ReadDir(f.scans); len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), " Document.pdf") {
		t.Fatalf("the scans folder holds %v", entries)
	}

	if w := f.post(t, "/scans/"+id+"/open", url.Values{"file": {"0"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/scans/"+id {
		t.Fatalf("Open: %d %s", w.Code, w.Header().Get("Location"))
	}

	if w := f.post(t, "/scans/"+id+"/show", url.Values{"from": {"home"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("Show in folder: %d %s", w.Code, w.Header().Get("Location"))
	}

	f.desktop.mu.Lock()
	opened, shown := f.desktop.opened, f.desktop.shown
	f.desktop.mu.Unlock()

	if len(opened) != 1 || !strings.HasSuffix(opened[0], "Document.pdf") || filepath.Dir(opened[0]) != f.scans {
		t.Errorf("opened %q", opened)
	}

	if len(shown) != 1 || len(shown[0]) != 1 {
		t.Errorf("shown %q", shown)
	}

	// Only what the scan made: a number past its files opens nothing.
	if w := f.post(t, "/scans/"+id+"/open", url.Values{"file": {"1"}}); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "isn&#39;t one this scan made") {
		t.Errorf("opening a file the scan didn't make: %d", w.Code)
	}

	if home := f.get(t, "/"); !strings.Contains(home, "Last scans") || !strings.Contains(home, "/scans/"+id) {
		t.Error("the Scan page doesn't list the scan")
	}
}

// scanForm is the scan form as the page sends it for a preset that came with
// Scanner, its settings as they are shipped (docs/06).
func scanForm(preset string) url.Values {
	if preset == "image" {
		return url.Values{"profile": {"image"}, "source": {"glass"}, "color": {"colour"}, "resolution": {"600"}, "makes": {"pictures"}}
	}

	return url.Values{"profile": {"document"}, "source": {"feeder-both-sides"}, "color": {"grey"}, "resolution": {"300"}, "makes": {"searchable-pdf"}, "languages": {"eng"}}
}

// A preset opens the scan form with its settings filled in, and Manual scan
// opens it with the default's; the Scan button is the form's last control.
func TestTheScanFormIsFilledInFromAPreset(t *testing.T) {
	t.Parallel()

	f := setup(t)
	addFake(t, f)

	doc := f.get(t, "/scan/new?profile=document")
	for _, want := range []string{
		"<h1>Document</h1>",
		`name="source" value="feeder-both-sides" checked`,
		`name="color" value="grey" checked`,
		`<option value="300" selected>`,
		`name="makes" value="searchable-pdf" checked`,
		`name="paper" value="letter-or-longer" checked`,
		`name="profile" value="document"`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the Document form lacks %q", want)
		}
	}

	if i := strings.Index(doc, `<button type="submit">Scan</button>`); i < strings.LastIndex(doc, "<label") {
		t.Error("the Scan button is not after every field")
	}

	img := f.get(t, "/scan/new?profile=image")
	for _, want := range []string{`name="source" value="glass" checked`, `<option value="600" selected>`, `name="makes" value="pictures" checked`} {
		if !strings.Contains(img, want) {
			t.Errorf("the Image form lacks %q", want)
		}
	}

	manual := f.get(t, "/scan/new")
	for _, want := range []string{"<h1>Manual</h1>", `name="profile" value=""`, `name="source" value="feeder-both-sides" checked`} {
		if !strings.Contains(manual, want) {
			t.Errorf("the manual form lacks %q", want)
		}
	}
}

// What is changed on the form is for that scan: the saved profile is as it
// was, and the scan is made as the form said.
func TestAChangeOnTheScanFormIsForThatScanOnly(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(2)

	form := scanForm("document")
	form.Set("source", "feeder")
	form.Set("makes", "pictures")
	form.Set("paper", "a4")

	w := f.post(t, "/scans", form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("scanning from the form: %d\n%s", w.Code, w.Body)
	}

	waitScan(t, f, strings.TrimPrefix(w.Header().Get("Location"), "/scans/"))

	if entries, _ := os.ReadDir(f.scans); len(entries) != 2 || !strings.HasSuffix(entries[0].Name(), ".jpg") {
		t.Errorf("a one-sided scan of two sheets as pictures made %v", entries)
	}

	if again := f.get(t, "/scan/new?profile=document"); !strings.Contains(again, `name="paper" value="letter-or-longer" checked`) || !strings.Contains(again, `name="source" value="feeder-both-sides" checked`) || !strings.Contains(again, `name="makes" value="searchable-pdf" checked`) {
		t.Error("the change was kept in the profile")
	}
}

// pressAgain presses Scan again on a finished scan's page. A scan is over a
// moment before its scanner is free, which a person never sees and a test
// does, so a press refused as "already scanning" is made again.
func pressAgain(t *testing.T, f *fixture, id string) *httptest.ResponseRecorder {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		w := f.post(t, "/scans/"+id+"/again", url.Values{})
		if to := w.Header().Get("Location"); !strings.HasSuffix(to, "?refused=1") || !strings.Contains(f.get(t, to), "is already scanning") {
			return w
		}
	}

	t.Fatal("the scanner was never free again")

	return nil
}

// Scan again on a finished scan's page repeats it as the form had it, not as
// the profile has it, into a file of its own.
func TestScanAgainRepeatsTheScan(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)

	form := scanForm("image")
	form.Set("color", "grey")
	form.Set("resolution", "200")

	w := f.post(t, "/scans", form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("scanning from the form: %d\n%s", w.Code, w.Body)
	}

	first := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")
	waitScan(t, f, first)

	page := f.get(t, "/scans/"+first)
	for _, want := range []string{`action="/scans/` + first + `/again"`, "Put the next page on the glass first.", "From the glass, in grey, at 200 dpi"} {
		if !strings.Contains(page, want) {
			t.Errorf("the scan's page lacks %q:\n%s", want, page)
		}
	}

	w = pressAgain(t, f, first)

	second := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")
	if w.Code != http.StatusSeeOther || second == first {
		t.Fatalf("Scan again: %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	if status := waitScan(t, f, second); !strings.Contains(status, `"state":"done"`) {
		t.Fatalf("the repeat: %s", status)
	}

	if sent := srv.Settings(); len(sent) != 2 || sent[0] != sent[1] {
		t.Errorf("the scanner was asked for something else:\n%s", strings.Join(sent, "\n"))
	}

	if entries, _ := os.ReadDir(f.scans); len(entries) != 2 {
		t.Errorf("two scans made %v", entries)
	}
}

// Scan again with nothing in the feeder says so on the same page, where the
// button still is.
func TestScanAgainRefusedKeepsTheButton(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(1)

	w := f.post(t, "/scans", scanForm("document"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("pressing Document: %d\n%s", w.Code, w.Body)
	}

	id := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")
	waitScan(t, f, id)
	srv.LoadFeeder(0)

	// Sent to the scan's own page, so that a reload is only a reload.
	w = pressAgain(t, f, id)
	if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || to != "/scans/"+id+"?refused=1" {
		t.Fatalf("an empty feeder: %d %s\n%s", w.Code, to, w.Body)
	}

	page := f.get(t, "/scans/"+id+"?refused=1")
	if !strings.Contains(page, "The feeder is empty.") || !strings.Contains(page, "then press Scan again.") || !strings.Contains(page, "/scans/"+id+"/again") {
		t.Errorf("the page after a refusal:\n%s", page)
	}

	if page := f.get(t, "/scans/"+id); strings.Contains(page, "The feeder is empty.") {
		t.Error("a later visit to the scan still says the feeder is empty")
	}
}

// Where loading the feeder starts a profile by itself, a feeder scan's page
// says so instead of asking for the paper.
func TestScanAgainSaysWhenTheFeederIsWatched(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(1)

	w := f.post(t, "/scans", scanForm("document"))
	id := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")
	waitScan(t, f, id)

	const load, watched = "Put the next pages in the feeder first.", "Putting paper in this feeder starts Document by itself"

	if page := f.get(t, "/scans/"+id); !strings.Contains(page, load) || strings.Contains(page, watched) {
		t.Errorf("a feeder nobody watches:\n%s", page)
	}

	if w := f.post(t, "/profiles/document", url.Values{"name": {"Document"}, "source": {"feeder-both-sides"}, "color": {"grey"}, "resolution": {"300"},
		"makes": {"pictures"}, "start_when_loaded": {"on"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/scans/"+id); strings.Contains(page, load) || !strings.Contains(page, watched) {
		t.Errorf("a watched feeder:\n%s", page)
	}
}

// A form that can't be scanned from comes back as typed, with what is wrong,
// so that nothing has to be chosen again.
func TestARefusedScanFormKeepsWhatWasTyped(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(1)

	form := scanForm("image")
	form.Set("resolution", "10")
	form.Set("color", "grey")

	w := f.post(t, "/scans", form)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Choose a resolution") ||
		!strings.Contains(w.Body.String(), `name="color" value="grey" checked`) {
		t.Fatalf("a resolution that can't be: %d\n%s", w.Code, w.Body)
	}

	// A scanner that says no, with the choices kept as well.
	srv.LoadFeeder(0)

	form = scanForm("document")
	form.Set("source", "feeder")

	w = f.post(t, "/scans", form)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "The feeder is empty.") ||
		!strings.Contains(w.Body.String(), `name="source" value="feeder" checked`) {
		t.Fatalf("an empty feeder: %d\n%s", w.Code, w.Body)
	}
}

// A scanner that refuses says why on the Scan page, in words a person can
// act on, and nothing is started.
func TestAnEmptyFeederIsSaidOnTheScanPage(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(0)

	w := f.post(t, "/scans", scanForm("document"))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "The feeder is empty.") {
		t.Fatalf("an empty feeder: %d\n%s", w.Code, w.Body)
	}

	if w := f.post(t, "/scans", url.Values{"profile": {"everything"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a form with no settings: %d", w.Code)
	}

	if entries, _ := os.ReadDir(f.scans); len(entries) != 0 {
		t.Errorf("a refused scan left %d files", len(entries))
	}
}

// Cancel from a scan's page keeps nothing, and the page says so.
func TestCancelFromTheScanPage(t *testing.T) {
	t.Parallel()

	f := setup(t)
	srv := addFake(t, f)
	srv.LoadFeeder(3)
	srv.NotReady(1000) // every page "not ready yet", for longer than it takes to press Cancel

	w := f.post(t, "/scans", scanForm("document"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("pressing Document: %d\n%s", w.Code, w.Body)
	}

	id := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")

	if page := f.get(t, "/scans/"+id); !strings.Contains(page, "/scans/"+id+"/cancel") || !strings.Contains(page, `http-equiv="refresh"`) {
		t.Fatalf("a running scan's page offers no Cancel, or doesn't refresh without its script:\n%s", page)
	}

	if w := f.post(t, "/scans/"+id+"/cancel", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("Cancel: %d", w.Code)
	}

	if status := waitScan(t, f, id); !strings.Contains(status, "Cancelled. Nothing was kept.") {
		t.Fatalf("progress: %s", status)
	}

	if entries, _ := os.ReadDir(f.scans); len(entries) != 0 {
		t.Errorf("a cancelled scan left %d files", len(entries))
	}

	if len(srv.Cancelled()) != 1 {
		t.Error("the job was not cancelled on the scanner")
	}
}

// The Profiles page changes the Scan page's buttons: a profile saved, a new
// one from a copy, hidden, moved, deleted, and Document reset.
func TestProfilesChangeTheScanPage(t *testing.T) {
	t.Parallel()

	f := setup(t)
	addFake(t, f)

	list := f.get(t, "/profiles")
	for _, want := range []string{"Document", "Image", "Both sides of every sheet in the feeder, in grey, at 300 dpi, as a searchable PDF.", "Reset to defaults", "Default"} {
		if !strings.Contains(list, want) {
			t.Errorf("the Profiles page lacks %q", want)
		}
	}

	// Refused: the form again, as typed, with the field marked.
	w := f.post(t, "/profiles/document", url.Values{"name": {"Image"}, "source": {"feeder"}, "color": {"grey"}, "resolution": {"300"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Another profile is called Image.") || !strings.Contains(w.Body.String(), `aria-invalid="true" autofocus`) {
		t.Fatalf("a taken name: %d\n%s", w.Code, w.Body)
	}

	w = f.post(t, "/profiles/document", url.Values{"name": {"Letters"}, "source": {"feeder"}, "color": {"black-and-white"}, "resolution": {"200"},
		"makes": {"pictures"}, "folder": {"/srv/letters"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d\n%s", w.Code, w.Body)
	}

	home := f.get(t, "/")
	if !strings.Contains(home, "Letters") || !strings.Contains(home, "Every sheet in the feeder, in black and white, at 200 dpi, as a picture a page.") || !strings.Contains(home, "into /srv/letters.") {
		t.Fatal("the Scan page doesn't show the profile as saved")
	}

	// New from this: a copy, opened to be changed.
	w = f.post(t, "/profiles/image/copy", url.Values{})
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/profiles/") || !strings.HasSuffix(loc, "?saved=copied") {
		t.Fatalf("copying: %d %s", w.Code, loc)
	}

	copied := strings.TrimSuffix(strings.TrimPrefix(loc, "/profiles/"), "?saved=copied")
	if page := f.get(t, loc); !strings.Contains(page, `value="Copy of Image"`) || !strings.Contains(page, "This is a new profile") {
		t.Fatalf("the copy's form:\n%s", page)
	}

	// Hide Image; move the copy to the top, where it is the default.
	f.post(t, "/profiles/image/hide", url.Values{})
	f.post(t, "/profiles/"+copied+"/up", url.Values{})
	f.post(t, "/profiles/"+copied+"/up", url.Values{})

	home = f.get(t, "/")
	if strings.Contains(home, `name="profile" value="image"`) {
		t.Error("a hidden profile is still a button")
	}

	if i, j := strings.Index(home, "Copy of Image"), strings.Index(home, "Letters"); i < 0 || j < 0 || i > j {
		t.Error("the copy moved up isn't the first button")
	}

	// Image can't be deleted; the copy can.
	if w := f.post(t, "/profiles/image/delete", url.Values{}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "can&#39;t be deleted") {
		t.Errorf("deleting Image: %d", w.Code)
	}

	if w := f.post(t, "/profiles/"+copied+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("deleting the copy: %d", w.Code)
	}

	// Reset: Document as it came.
	f.post(t, "/profiles/document/reset", url.Values{})

	if home = f.get(t, "/"); !strings.Contains(home, "Both sides of every sheet in the feeder, in grey, at 300 dpi, as a searchable PDF.") || strings.Contains(home, "Copy of Image") {
		t.Error("after Reset and Delete, the Scan page isn't as it should be")
	}

	cfg, _ := os.ReadFile(f.config)
	if !strings.Contains(string(cfg), "[[profile]]") || !strings.Contains(string(cfg), "[[scanner]]") {
		t.Errorf("the config file:\n%s", cfg)
	}
}

// Without Tesseract, Settings says so and gives the line that installs it
// with the default languages.
func TestSettingsSaysHowToInstallTesseract(t *testing.T) {
	t.Parallel()

	f := setup(t)

	page := f.get(t, "/settings")
	for _, want := range []string{"Tesseract isn't installed", "sudo apt install tesseract-ocr tesseract-ocr-spa tesseract-ocr-deu", "without restarting"} {
		if !strings.Contains(page, want) {
			t.Errorf("Settings lacks %q", want)
		}
	}
}

// A profile's form saves what it makes and the languages it is read in.
func TestAProfileSavesWhatItMakes(t *testing.T) {
	t.Parallel()

	f := setup(t)

	form := f.get(t, "/profiles/image")
	for _, want := range []string{`value="searchable-pdf"`, `value="pictures" checked`, `name="languages" value="eng"`, "German"} {
		if !strings.Contains(form, want) {
			t.Errorf("the form lacks %q", want)
		}
	}

	w := f.post(t, "/profiles/image", url.Values{"name": {"Image"}, "source": {"glass"}, "color": {"colour"}, "resolution": {"600"},
		"makes": {"searchable-pdf"}, "languages": {"deu", "eng"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d\n%s", w.Code, w.Body)
	}

	cfg, _ := os.ReadFile(f.config)
	for _, want := range []string{`output = "pdf"`, "ocr = true", `languages = ["deu", "eng"]`} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("the config lacks %s:\n%s", want, cfg)
		}
	}

	// A searchable PDF with no language is refused, on the languages.
	w = f.post(t, "/profiles/image", url.Values{"name": {"Image"}, "source": {"glass"}, "color": {"colour"}, "resolution": {"600"},
		"makes": {"searchable-pdf"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "at least one language") {
		t.Errorf("no language: %d", w.Code)
	}
}

// A profile's form saves leaving out blank pages, and the Scan page says
// it under the button.
func TestAProfileSavesLeavingOutBlankPages(t *testing.T) {
	t.Parallel()

	f := setup(t)
	addFake(t, f)

	if form := f.get(t, "/profiles/document"); !strings.Contains(form, `name="leave_out_blank">`) {
		t.Errorf("the form lacks the box, unticked:\n%s", form)
	}

	w := f.post(t, "/profiles/document", url.Values{"name": {"Document"}, "source": {"feeder-both-sides"}, "color": {"grey"}, "resolution": {"300"},
		"makes": {"searchable-pdf"}, "languages": {"eng"}, "leave_out_blank": {"on"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d\n%s", w.Code, w.Body)
	}

	if cfg, _ := os.ReadFile(f.config); !strings.Contains(string(cfg), "leave_out_blank = true") {
		t.Errorf("the config lacks leave_out_blank:\n%s", cfg)
	}

	if form := f.get(t, "/profiles/document"); !strings.Contains(form, `name="leave_out_blank" checked>`) {
		t.Errorf("the form doesn't show the box ticked")
	}

	if home := f.get(t, "/"); !strings.Contains(home, "Blank pages are left out.") {
		t.Errorf("the Scan page doesn't say so")
	}
}

// A profile set to start when paper is put in says so on the Scan page,
// with when Scanner would close and stop watching; the status report names
// the newest scan, for the page to show one the watch started.
func TestAProfileThatStartsByItselfSaysSo(t *testing.T) {
	t.Parallel()

	f := setup(t)
	addFake(t, f)

	w := f.post(t, "/profiles/document", url.Values{"name": {"Document"}, "source": {"feeder-both-sides"}, "color": {"grey"}, "resolution": {"300"},
		"makes": {"pictures"}, "start_when_loaded": {"on"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("saving: %d\n%s", w.Code, w.Body)
	}

	w = f.post(t, "/profiles/image", url.Values{"name": {"Image"}, "source": {"glass"}, "color": {"colour"}, "resolution": {"600"},
		"makes": {"pictures"}, "start_when_loaded": {"on"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Only a profile that scans from the feeder") {
		t.Fatalf("a glass profile watching: %d", w.Code)
	}

	home := f.get(t, "/")
	for _, want := range []string{"Starts by itself when paper is put in the feeder.", "Scanner closes after 2 hours with nothing done", `data-latest=""`} {
		if !strings.Contains(home, want) {
			t.Errorf("the Scan page lacks %q", want)
		}
	}

	if status := f.get(t, "/scan/status"); !strings.Contains(status, `"latest":""`) {
		t.Errorf("status: %s", status)
	}

	w = f.post(t, "/scans", scanForm("image"))
	id := strings.TrimPrefix(w.Header().Get("Location"), "/scans/")
	waitScan(t, f, id)

	if status := f.get(t, "/scan/status"); !strings.Contains(status, `"latest":"`+id+`"`) {
		t.Errorf("status after a scan: %s", status)
	}
}
