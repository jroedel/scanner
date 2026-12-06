package scannerbus_test

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/business/domain/scanner/stores/scannerfile"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
	"github.com/jroedel/scanner/foundation/mdns"
	"github.com/jroedel/scanner/foundation/tlspin"
)

// network is a fake mDNS: the services it is told are announced.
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

func (n *network) set(services ...mdns.Service) { n.mu.Lock(); n.services = services; n.mu.Unlock() }

// announce is how fake scanner s would announce itself, under service.
func announce(t *testing.T, s *escltest.Server, service, instance, uuid string) mdns.Service {
	t.Helper()

	u, err := url.Parse(s.Server.URL)
	if err != nil {
		t.Fatal(err)
	}

	port, _ := strconv.Atoi(u.Port())
	txt := map[string]string{"rs": "eSCL", "ty": escltest.Model}
	if uuid != "" {
		txt["uuid"] = strings.ToUpper(uuid) // as some scanners send it
	}

	return mdns.Service{
		Instance: instance, Type: service, Host: "scanner-a.local", Port: port,
		Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}, TXT: txt,
	}
}

type setup struct {
	bus    *scannerbus.Business
	net    *network
	config string
}

func newSetup(t *testing.T) *setup {
	t.Helper()

	config := filepath.Join(t.TempDir(), "config.toml")

	// What the person set, which adding scanners must keep.
	if err := os.WriteFile(config, []byte("close_after = \"0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	n := &network{}

	return &setup{
		bus:    scannerbus.New(scannerbus.Config{Store: scannerfile.New(config), Finder: n, ESCL: &escl.Client{}}),
		net:    n,
		config: config,
	}
}

func isInvalid(err error, field string) bool {
	inv, ok := errors.AsType[scannerbus.Invalid](err)
	return ok && inv.Field == field
}

// One scanner that announces both HTTPS and HTTP is found once, over HTTPS.
func TestFoundPrefersHTTPS(t *testing.T) {
	s := newSetup(t)

	secure := escltest.NewTLS()
	defer secure.Close()
	plain := escltest.New()
	defer plain.Close()
	other := escltest.New()
	defer other.Close()

	o := announce(t, other, scannerbus.ServiceHTTP, "Scanner B", "")
	o.Host = "scanner-b.local"

	s.net.set(
		announce(t, plain, scannerbus.ServiceHTTP, "Scanner A [00E5C1]", escltest.UUID),
		announce(t, secure, scannerbus.ServiceHTTPS, "Scanner A [00E5C1]", escltest.UUID),
		o,
	)

	got, err := s.bus.Found(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 {
		t.Fatalf("found %+v; want scanner A once and scanner B", got)
	}

	a, b := got[0], got[1]
	if a.Name != "Scanner A [00E5C1]" || !a.Secure || a.URL != secure.URL || a.UUID != escltest.UUID {
		t.Errorf("scanner A: %+v, want it over HTTPS at %s", a, secure.URL)
	}

	if b.Name != "Scanner B" || b.Secure || b.URL != other.URL {
		t.Errorf("scanner B, HTTP only: %+v", b)
	}
}

// Added over HTTPS, its certificate is remembered; over HTTP there is none.
// The first is the default. What the person set is kept.
func TestAddingRemembersTheCertificateAndKeepsTheConfig(t *testing.T) {
	s := newSetup(t)

	secure := escltest.NewTLS()
	defer secure.Close()
	plain := escltest.New()
	defer plain.Close()
	plain.NoUUID()

	a, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "Scanner A", URL: secure.URL}, "")
	if err != nil {
		t.Fatal(err)
	}

	if a.Pin != tlspin.Fingerprint(secure.Certificate().Raw) || a.UUID != escltest.UUID || a.ID != escltest.UUID || !a.Default || a.Model != escltest.Model {
		t.Errorf("added over HTTPS: %+v", a)
	}

	b, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "Scanner B", URL: plain.URL}, "Back office")
	if err != nil {
		t.Fatal(err)
	}

	if b.Pin != "" || b.UUID != "" || b.ID == "" || b.Default || b.Name != "Back office" {
		t.Errorf("added over HTTP, with no UUID: %+v", b)
	}

	list, err := s.bus.Scanners()
	if err != nil || len(list) != 2 {
		t.Fatalf("scanners: %+v, %v", list, err)
	}

	cfg, _ := os.ReadFile(s.config)
	if !strings.Contains(string(cfg), `close_after = "0"`) {
		t.Errorf("adding a scanner lost the person's setting:\n%s", cfg)
	}

	for _, r := range append(secure.Requests(), plain.Requests()...) {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("a scanner was sent %s", r)
		}
	}
}

func TestTheSameScannerIsNotAddedTwice(t *testing.T) {
	s := newSetup(t)

	secure := escltest.NewTLS()
	defer secure.Close()
	plain := escltest.New()
	defer plain.Close()

	if _, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "Scanner A", URL: secure.URL}, ""); err != nil {
		t.Fatal(err)
	}

	// The same UUID at another address, as its HTTP side.
	_, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "Scanner A again", URL: plain.URL}, "")
	if !isInvalid(err, "scanner") || !strings.Contains(err.Error(), "already added, as Scanner A") {
		t.Errorf("err = %v", err)
	}
}

func TestANameIsNeededAndUnique(t *testing.T) {
	s := newSetup(t)

	a := escltest.New()
	defer a.Close()
	b := escltest.New()
	defer b.Close()
	b.NoUUID()

	sa, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "Office", URL: a.URL}, "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.bus.Add(t.Context(), scannerbus.Found{URL: b.URL}, "office"); !isInvalid(err, "name") {
		t.Errorf("a second Office: %v", err)
	}

	if err := s.bus.Rename(sa.ID, "   "); !isInvalid(err, "name") {
		t.Errorf("an empty name: %v", err)
	}

	if err := s.bus.Rename(sa.ID, "  Front   desk "); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.bus.Scanner(sa.ID); got.Name != "Front desk" {
		t.Errorf("renamed to %q", got.Name)
	}

	if err := s.bus.Rename("nowhere", "X"); !errors.Is(err, scannerbus.ErrNotFound) {
		t.Errorf("renaming no scanner: %v", err)
	}
}

// The default can be chosen, and removing it gives the role to another.
func TestTheDefault(t *testing.T) {
	s := newSetup(t)

	a := escltest.New()
	defer a.Close()
	b := escltest.New()
	defer b.Close()
	b.NoUUID()

	sa, _ := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: a.URL}, "")
	sb, _ := s.bus.Add(t.Context(), scannerbus.Found{Name: "B", URL: b.URL}, "")

	if err := s.bus.SetDefault(sb.ID); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.bus.Scanner(sa.ID); got.Default {
		t.Error("two defaults")
	}

	if err := s.bus.Remove(sb.ID); err != nil {
		t.Fatal(err)
	}

	list, _ := s.bus.Scanners()
	if len(list) != 1 || list[0].ID != sa.ID || !list[0].Default {
		t.Errorf("after removing the default: %+v", list)
	}
}

// Removing a scanner tells OnRemove which, once it is gone, and not when
// there was nothing to remove.
func TestRemovingAScannerSaysWhich(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.toml")

	var told []string
	bus := scannerbus.New(scannerbus.Config{
		Store: scannerfile.New(config), Finder: &network{}, ESCL: &escl.Client{},
		OnRemove: func(id string) error { told = append(told, id); return nil },
	})

	a := escltest.New()
	defer a.Close()

	sa, err := bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: a.URL}, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := bus.Remove("nowhere"); !errors.Is(err, scannerbus.ErrNotFound) {
		t.Fatalf("removing no scanner: %v", err)
	}

	if err := bus.Remove(sa.ID); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(told, []string{sa.ID}) {
		t.Fatalf("OnRemove was told %q", told)
	}
}

// Typed in, HTTPS is tried first, and HTTP only when HTTPS doesn't answer.
func TestProbeTriesHTTPSFirst(t *testing.T) {
	s := newSetup(t)

	secure := escltest.NewTLS()
	defer secure.Close()
	plain := escltest.New()
	defer plain.Close()

	for srv, want := range map[*escltest.Server]string{secure: secure.URL, plain: plain.URL} {
		f, err := s.bus.Probe(t.Context(), strings.TrimPrefix(strings.TrimPrefix(srv.Server.URL, "https://"), "http://"))
		if err != nil {
			t.Fatalf("probing %s: %v", srv.Server.URL, err)
		}

		if f.URL != want || f.Secure != strings.HasPrefix(want, "https://") || f.Model != escltest.Model {
			t.Errorf("probing %s: %+v, want %s", srv.Server.URL, f, want)
		}
	}

	if _, err := s.bus.Probe(t.Context(), "not an address"); !isInvalid(err, "address") {
		t.Errorf("not an address: %v", err)
	}

	gone := escltest.New()
	gone.Close()

	if _, err := s.bus.Probe(t.Context(), strings.TrimPrefix(gone.Server.URL, "http://")); !isInvalid(err, "address") || !strings.Contains(err.Error(), "can't be reached") {
		t.Errorf("nothing there: %v", err)
	}
}

// A scanner whose address moved is found again by its UUID, in the scheme
// it was added with, and never moved from HTTPS to HTTP.
func TestLocateFollowsTheUUIDButNeverDownToHTTP(t *testing.T) {
	s := newSetup(t)

	first := escltest.NewTLS()
	defer first.Close()
	moved := escltest.NewTLS() // httptest's one certificate: the pin still fits
	defer moved.Close()
	plain := escltest.New()
	defer plain.Close()

	a, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: first.URL, UUID: escltest.UUID}, "")
	if err != nil {
		t.Fatal(err)
	}

	// It now answers only over HTTP, elsewhere: not taken.
	s.net.set(announce(t, plain, scannerbus.ServiceHTTP, "A", escltest.UUID))

	got, err := s.bus.Locate(t.Context(), a.ID)
	if err != nil || got.URL != first.URL {
		t.Errorf("after HTTPS went quiet: %+v, %v; want it left at %s", got, err, first.URL)
	}

	// Over HTTPS at a new address: followed, the pin kept.
	s.net.set(announce(t, moved, scannerbus.ServiceHTTPS, "A", escltest.UUID))

	got, err = s.bus.Locate(t.Context(), a.ID)
	if err != nil || got.URL != moved.URL || got.Pin != a.Pin {
		t.Errorf("after it moved: %+v, %v; want %s with the same pin", got, err, moved.URL)
	}
}

// Accepting a new certificate keeps the one presented now.
func TestTrustTakesTheCertificateNow(t *testing.T) {
	s := newSetup(t)

	srv := escltest.NewTLS()
	defer srv.Close()

	a, _ := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: srv.URL}, "")

	// As if it had been reset since: the remembered pin no longer fits.
	cfg, _ := os.ReadFile(s.config)
	os.WriteFile(s.config, []byte(strings.Replace(string(cfg), a.Pin, strings.Repeat("0", 64), 1)), 0o600)

	stale, _ := s.bus.Scanner(a.ID)
	if _, err := (&escl.Client{}).Status(t.Context(), stale.ESCL()); !isA[escl.PinChanged](err) {
		t.Fatalf("with the old pin: %v", err)
	}

	if err := s.bus.Trust(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}

	now, _ := s.bus.Scanner(a.ID)
	if _, err := (&escl.Client{}).Status(t.Context(), now.ESCL()); err != nil {
		t.Errorf("after accepting: %v", err)
	}
}

func isA[T error](err error) bool { _, ok := errors.AsType[T](err); return ok }

// Found says which of what it found is already added.
func TestFoundSaysWhatIsAlreadyAdded(t *testing.T) {
	s := newSetup(t)

	srv := escltest.NewTLS()
	defer srv.Close()

	a, _ := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: srv.URL}, "")

	s.net.set(announce(t, srv, scannerbus.ServiceHTTPS, "Scanner A [00E5C1]", escltest.UUID))

	got, err := s.bus.Found(t.Context())
	if err != nil || len(got) != 1 || got[0].Added != a.ID {
		t.Errorf("found %+v, %v; want it marked as %s", got, err, a.ID)
	}
}

// What the Scan page shows, for each state a scanner can be in.
func TestStatusInEachState(t *testing.T) {
	s := newSetup(t)

	srv := escltest.NewTLS()
	defer srv.Close()

	a, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: srv.URL}, "")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		state, adf string
		asleep     bool
		want       scannerbus.Readiness
		feeder     scannerbus.Feeder
	}{
		{"Idle", "ScannerAdfLoaded", false, scannerbus.Ready, scannerbus.FeederLoaded},
		{"Idle", "ScannerAdfEmpty", false, scannerbus.Ready, scannerbus.FeederEmpty},
		{"Processing", "", false, scannerbus.Busy, scannerbus.FeederUnknown},
		{"Stopped", "ScannerAdfJam", false, scannerbus.Stopped, scannerbus.FeederJam},
		{"Idle", "", true, scannerbus.Asleep, scannerbus.FeederUnknown},
	}

	for _, c := range cases {
		srv.SetState(c.state)
		srv.SetADF(c.adf)
		srv.Sleep(c.asleep)

		got := s.bus.Status(t.Context(), a)
		if got.Readiness != c.want || got.Feeder != c.feeder || got.Words == "" {
			t.Errorf("%s / %q / asleep %v: %+v, want %s and feeder %q", c.state, c.adf, c.asleep, got, c.want, c.feeder)
		}
	}

	if got := s.bus.Status(t.Context(), scannerbus.Scanner{URL: a.URL, Pin: strings.Repeat("0", 64)}); got.Readiness != scannerbus.Changed {
		t.Errorf("with another certificate: %+v", got)
	}
}

// A scanner gone from its address is looked for by its UUID and asked
// where it is now, at most once a minute; one that is nowhere is said to be
// unreachable.
func TestStatusFollowsAScannerThatMoved(t *testing.T) {
	s := newSetup(t)

	now := time.Unix(1_700_000_000, 0)
	s.bus = scannerbus.New(scannerbus.Config{
		Store: scannerfile.New(s.config), Finder: s.net, ESCL: &escl.Client{},
		Now: func() time.Time { return now },
	})

	first := escltest.NewTLS()
	moved := escltest.NewTLS()
	defer moved.Close()

	a, err := s.bus.Add(t.Context(), scannerbus.Found{Name: "A", URL: first.URL, UUID: escltest.UUID}, "")
	if err != nil {
		t.Fatal(err)
	}

	first.Close()

	if got := s.bus.Status(t.Context(), a); got.Readiness != scannerbus.Unreachable {
		t.Errorf("gone, and announced nowhere: %+v", got)
	}

	s.net.set(announce(t, moved, scannerbus.ServiceHTTPS, "A", escltest.UUID))

	// Ten seconds later, as the Scan page asks: not looked for again yet.
	now = now.Add(10 * time.Second)
	if got := s.bus.Status(t.Context(), a); got.Readiness != scannerbus.Unreachable {
		t.Errorf("looked for again within the minute: %+v", got)
	}

	now = now.Add(time.Minute)
	if got := s.bus.Status(t.Context(), a); got.Readiness != scannerbus.Ready {
		t.Errorf("gone, and announced elsewhere, a minute on: %+v", got)
	}

	if now, _ := s.bus.Scanner(a.ID); now.URL != moved.URL {
		t.Errorf("its new address wasn't kept: %s", now.URL)
	}
}
