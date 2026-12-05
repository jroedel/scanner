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
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/business/domain/scanner/stores/scannerfile"
	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
	"github.com/jroedel/scanner/foundation/mdns"
)

const host = "127.0.0.1:7470"

type fixture struct {
	h        http.Handler
	sessions *mid.Sessions
	keys     mid.Keys
	quit     chan struct{}
	network  *network
	config   string // the fixture's own config.toml, where scanners are kept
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
	scanners := scannerbus.New(scannerbus.Config{Store: scannerfile.New(config), Finder: n, ESCL: &escl.Client{}})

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
	})
	if err != nil {
		t.Fatal(err)
	}

	return &fixture{h: h, sessions: sessions, keys: keys, quit: quit, network: n, config: config}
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
