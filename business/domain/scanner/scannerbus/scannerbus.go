// Package scannerbus is the scanners this computer scans from
// (docs/04-scanners.md): finding them on the network, adding one, knowing it
// again when its address has moved, renaming, choosing the default,
// removing, and accepting a new certificate.
//
// # HTTPS first, HTTP only when there is nothing else
//
// Decided by Jeff, 5 Dec 2026 (docs/04, Open questions 1). A scanner that
// announces eSCL over HTTPS (_uscans._tcp) is added over HTTPS, its
// certificate pinned when it is added (foundation/tlspin), even when it
// announces plain HTTP as well. Added by address, HTTPS is tried first and
// HTTP only if HTTPS doesn't answer. The choice is made once, when the
// scanner is added, and kept: a scanner added over HTTPS is never moved to
// HTTP later because HTTPS stopped answering, which is exactly what someone
// else on the network answering in its place would arrange.
//
// # Knowing one again
//
// By its UUID, not its address: DHCP moves addresses (docs/04). The UUID
// comes from its mDNS announcement, or from its capabilities; many scanners
// give it in only one of the two, and one added by address on another
// subnet may give neither. Each scanner therefore has an ID of its own, the
// UUID when there is one, which the pages use, and its UUID, when known, is
// what Locate looks for. A scanner with no UUID is reached at the address it
// was added with.
//
// The store is config.toml's [[scanner]] tables (stores/scannerfile).
package scannerbus

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/mdns"
)

// The two service types scanners announce eSCL under (docs/04, "Finding
// them").
const (
	ServiceHTTPS = "_uscans._tcp"
	ServiceHTTP  = "_uscan._tcp"
)

// Scanner is one scanner added on this computer.
type Scanner struct {
	ID      string // this computer's name for it in addresses: the UUID, or one made when it was added
	Name    string // what the pages call it
	UUID    string // its own, lower case, when known
	Model   string // its make and model, as it says them
	URL     string // its eSCL root: https://192.0.2.10/eSCL
	Pin     string // the fingerprint of its certificate, over HTTPS
	Default bool   // the one a profile uses unless it names another
}

// Secure reports whether it is reached over HTTPS.
func (s Scanner) Secure() bool { return strings.HasPrefix(s.URL, "https://") }

// ESCL is where escl finds it.
func (s Scanner) ESCL() escl.Scanner { return escl.Scanner{URL: s.URL, Pin: s.Pin} }

// Found is a scanner seen on the network, or answering at an address typed
// in, that could be added.
type Found struct {
	Name   string // its announced name: "Scanner A [00E5C1]"
	Model  string
	UUID   string
	URL    string
	Secure bool

	// Added is the ID of the added scanner it is, "" when it isn't one.
	Added string
}

// Storer keeps the scanners.
type Storer interface {
	Load() ([]Scanner, error)
	Save([]Scanner) error
}

// Finder lists the services announced on the network (foundation/mdns).
type Finder interface {
	Browse(ctx context.Context, service string) ([]mdns.Service, error)
}

// Asker asks a scanner what it can do and how it is (foundation/escl).
type Asker interface {
	Capabilities(ctx context.Context, s escl.Scanner) (escl.Capabilities, error)
	Status(ctx context.Context, s escl.Scanner) (escl.Status, error)
}

// Config is what the rules need.
type Config struct {
	Store  Storer
	Finder Finder
	ESCL   Asker
	Log    *slog.Logger
	Now    func() time.Time // nil is time.Now; the tests move it by hand

	// OnRemove is told the ID of a scanner removed, once it is: the
	// profiles that named it go to the default scanner (profilebus,
	// ForgetScanner), so that no button names a scanner that isn't there.
	// Nil tells nobody.
	OnRemove func(id string) error
}

// Invalid is a request refused, with the field it is about and a sentence
// for the person.
type Invalid struct {
	Field    string
	Sentence string
}

func (e Invalid) Error() string { return e.Sentence }

// ErrNotFound is an ID that names no added scanner.
var ErrNotFound = errors.New("there is no such scanner in Scanners")

// Business is the rules.
type Business struct {
	cfg Config

	// mu is held around every read-modify-save of the store, so that two
	// pages saving at once can't lose either change. configfile's own lock
	// keeps the file whole; this keeps the list right.
	mu sync.Mutex

	// looked is when Status last looked for each scanner on the network,
	// by ID (relocateEvery).
	lookedMu sync.Mutex
	looked   map[string]time.Time
}

// New makes one.
func New(cfg Config) *Business {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}

	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &Business{cfg: cfg, looked: map[string]time.Time{}}
}

// Scanners lists the scanners added, in the order they were added, with
// exactly one the default when there are any.
func (b *Business) Scanners() ([]Scanner, error) {
	list, err := b.cfg.Store.Load()
	if err != nil {
		return nil, err
	}

	return withDefault(list), nil
}

// Scanner is one added scanner, by ID.
func (b *Business) Scanner(id string) (Scanner, error) {
	list, err := b.Scanners()
	if err != nil {
		return Scanner{}, err
	}

	i := slices.IndexFunc(list, func(s Scanner) bool { return s.ID == id })
	if i < 0 {
		return Scanner{}, ErrNotFound
	}

	return list[i], nil
}

// withDefault makes the first scanner the default when none is: a file
// edited by hand, or the default removed by an older version.
func withDefault(list []Scanner) []Scanner {
	if len(list) > 0 && !slices.ContainsFunc(list, func(s Scanner) bool { return s.Default }) {
		list[0].Default = true
	}

	return list
}

// --- finding ------------------------------------------------------------------

// Found lists the scanners announcing eSCL on the network, one entry per
// scanner: one that announces both HTTPS and HTTP is listed once, over
// HTTPS. Those already added say which they are.
//
// It returns what answered before ctx ended. An error only when nothing was
// found and asking failed.
func (b *Business) Found(ctx context.Context) ([]Found, error) {
	services, err := b.browse(ctx)
	if len(services) == 0 && err != nil {
		return nil, err
	}

	added, _ := b.Scanners()

	byKey := map[string]Found{}
	for _, svc := range services {
		f := found(svc)
		key := cmp.Or(f.UUID, strings.ToLower(svc.Host))

		// HTTPS wins over HTTP for the same scanner (the package comment).
		if have, ok := byKey[key]; ok && have.Secure && !f.Secure {
			continue
		}

		byKey[key] = f
	}

	out := make([]Found, 0, len(byKey))
	for _, f := range byKey {
		f.Added = addedAs(added, f)
		out = append(out, f)
	}

	slices.SortFunc(out, func(a, b Found) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.URL, b.URL))
	})

	return out, nil
}

// browse asks for both service types at once, HTTPS first in the result.
func (b *Business) browse(ctx context.Context) ([]mdns.Service, error) {
	var (
		wg               sync.WaitGroup
		secure, plain    []mdns.Service
		errSec, errPlain error
	)

	wg.Go(func() { secure, errSec = b.cfg.Finder.Browse(ctx, ServiceHTTPS) })
	wg.Go(func() { plain, errPlain = b.cfg.Finder.Browse(ctx, ServiceHTTP) })
	wg.Wait()

	return slices.Concat(secure, plain), errors.Join(errSec, errPlain)
}

// found is what an announcement says about a scanner. Its address is the
// IPv4 address it announced, when it did, rather than its .local name: one
// lookup fewer on every request, and Locate puts it right when it moves.
func found(svc mdns.Service) Found {
	secure := svc.Type == ServiceHTTPS
	scheme := "http"
	if secure {
		scheme = "https"
	}

	host := svc.Host
	if len(svc.Addrs) > 0 {
		host = svc.Addrs[0].String()
	}

	root := strings.Trim(cmp.Or(svc.TXT["rs"], "eSCL"), "/")

	return Found{
		Name:   cmp.Or(strings.TrimSpace(svc.Instance), svc.TXT["ty"], host),
		Model:  strings.TrimSpace(svc.TXT["ty"]),
		UUID:   normalUUID(svc.TXT["uuid"]),
		URL:    scheme + "://" + net.JoinHostPort(host, strconv.Itoa(svc.Port)) + "/" + root,
		Secure: secure,
	}
}

// addedAs is the ID of the added scanner f is: the same UUID, or, for one
// without, the same address.
func addedAs(added []Scanner, f Found) string {
	for _, s := range added {
		if (f.UUID != "" && s.UUID == f.UUID) || sameRoot(s.URL, f.URL) {
			return s.ID
		}
	}

	return ""
}

// normalUUID is a UUID as kept: lower case, without "urn:uuid:" or braces.
func normalUUID(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	u = strings.TrimPrefix(u, "urn:uuid:")

	return strings.Trim(u, "{}")
}

// Probe asks what answers at an address typed in, for adding a scanner that
// the network doesn't announce (another subnet). An address is a host, with
// a port if it isn't the usual one, or a whole eSCL address. Without a
// scheme, HTTPS is tried first and HTTP only if HTTPS doesn't answer.
func (b *Business) Probe(ctx context.Context, address string) (Found, error) {
	candidates, err := candidates(address)
	if err != nil {
		return Found{}, err
	}

	var last error

	for _, u := range candidates {
		caps, err := b.cfg.ESCL.Capabilities(ctx, escl.Scanner{URL: u})
		if err != nil {
			last = err
			continue
		}

		f := Found{
			Name:   cmp.Or(caps.MakeAndModel, host(u)),
			Model:  caps.MakeAndModel,
			UUID:   normalUUID(caps.UUID),
			URL:    u,
			Secure: strings.HasPrefix(u, "https://"),
		}

		added, _ := b.Scanners()
		f.Added = addedAs(added, f)

		return f, nil
	}

	return Found{}, Invalid{Field: "address", Sentence: sentence(last)}
}

// candidates are the eSCL addresses to try for what a person typed, HTTPS
// first.
func candidates(address string) ([]string, error) {
	a := strings.TrimSpace(address)
	refuse := Invalid{Field: "address", Sentence: "Type the scanner's address, such as 192.0.2.10, or the address of its eSCL page."}

	if a == "" || strings.ContainsFunc(a, unicode.IsSpace) {
		return nil, refuse
	}

	if strings.Contains(a, "://") {
		u, err := url.Parse(a)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, refuse
		}

		u.Path = "/" + cmp.Or(strings.Trim(u.Path, "/"), "eSCL")
		u.RawQuery, u.Fragment = "", ""

		return []string{u.String()}, nil
	}

	h := strings.TrimSuffix(a, "/")
	if strings.ContainsAny(h, "/?#@") {
		return nil, refuse
	}

	return []string{"https://" + h + "/eSCL", "http://" + h + "/eSCL"}, nil
}

// --- adding and changing ------------------------------------------------------

// Add adds a scanner found or probed, under name (its announced name when
// empty). It asks the scanner first and keeps nothing it can't reach: over
// HTTPS, the certificate it presents now is the one remembered. The first
// scanner added is the default.
func (b *Business) Add(ctx context.Context, f Found, name string) (Scanner, error) {
	name, err := validName(cmp.Or(strings.TrimSpace(name), f.Name, f.Model))
	if err != nil {
		return Scanner{}, err
	}

	caps, err := b.cfg.ESCL.Capabilities(ctx, escl.Scanner{URL: f.URL})
	if err != nil {
		return Scanner{}, Invalid{Field: "scanner", Sentence: sentence(err)}
	}

	s := Scanner{
		Name:  name,
		UUID:  cmp.Or(f.UUID, normalUUID(caps.UUID)),
		Model: cmp.Or(caps.MakeAndModel, f.Model),
		URL:   f.URL,
		Pin:   caps.Certificate,
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	list, err := b.Scanners()
	if err != nil {
		return Scanner{}, err
	}

	for _, have := range list {
		if (s.UUID != "" && have.UUID == s.UUID) || sameRoot(have.URL, s.URL) {
			return Scanner{}, Invalid{Field: "scanner", Sentence: "This scanner is already added, as " + have.Name + "."}
		}

		if strings.EqualFold(have.Name, s.Name) {
			return Scanner{}, Invalid{Field: "name", Sentence: "Another scanner is already called " + have.Name + ". Choose another name."}
		}
	}

	s.ID = s.UUID
	if s.ID == "" {
		s.ID = strings.ToLower(rand.Text()[:12])
	}

	s.Default = len(list) == 0

	if err := b.cfg.Store.Save(append(list, s)); err != nil {
		return Scanner{}, err
	}

	b.cfg.Log.Info("added a scanner", "name", s.Name, "url", s.URL, "secure", s.Secure())

	return s, nil
}

// Rename gives an added scanner another name.
func (b *Business) Rename(id, name string) error {
	name, err := validName(name)
	if err != nil {
		return err
	}

	return b.change(id, func(list []Scanner, i int) ([]Scanner, error) {
		for j, have := range list {
			if j != i && strings.EqualFold(have.Name, name) {
				return nil, Invalid{Field: "name", Sentence: "Another scanner is already called " + have.Name + ". Choose another name."}
			}
		}

		list[i].Name = name

		return list, nil
	})
}

// SetDefault makes an added scanner the default.
func (b *Business) SetDefault(id string) error {
	return b.change(id, func(list []Scanner, i int) ([]Scanner, error) {
		for j := range list {
			list[j].Default = j == i
		}

		return list, nil
	})
}

// Remove forgets an added scanner. If it was the default, the first of the
// others becomes the default.
func (b *Business) Remove(id string) error {
	err := b.change(id, func(list []Scanner, i int) ([]Scanner, error) {
		return withDefault(slices.Delete(list, i, i+1)), nil
	})

	if err == nil && b.cfg.OnRemove != nil {
		// The scanner is gone whatever this says; a profile still naming
		// it scans on the default instead and says so (scanbus).
		if ferr := b.cfg.OnRemove(id); ferr != nil {
			b.cfg.Log.Warn("couldn't move the removed scanner's profiles to the default", "err", ferr)
		}
	}

	return err
}

// Trust accepts the certificate an added scanner presents now, after a
// person was shown that it changed (docs/04, "Its certificate").
func (b *Business) Trust(ctx context.Context, id string) error {
	s, err := b.Scanner(id)
	if err != nil {
		return err
	}

	if !s.Secure() {
		return nil
	}

	caps, err := b.cfg.ESCL.Capabilities(ctx, escl.Scanner{URL: s.URL})
	if err != nil {
		return Invalid{Field: "scanner", Sentence: sentence(err)}
	}

	err = b.change(id, func(list []Scanner, i int) ([]Scanner, error) {
		list[i].Pin = caps.Certificate
		list[i].Model = cmp.Or(caps.MakeAndModel, list[i].Model)

		return list, nil
	})
	if err == nil {
		b.cfg.Log.Warn("accepted a scanner's new certificate", "name", s.Name, "was", s.Pin, "now", caps.Certificate)
	}

	return err
}

// change loads the list, finds id in it, lets edit change it and saves it,
// all under the lock.
func (b *Business) change(id string, edit func(list []Scanner, i int) ([]Scanner, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	list, err := b.Scanners()
	if err != nil {
		return err
	}

	i := slices.IndexFunc(list, func(s Scanner) bool { return s.ID == id })
	if i < 0 {
		return ErrNotFound
	}

	list, err = edit(list, i)
	if err != nil {
		return err
	}

	return b.cfg.Store.Save(list)
}

// Check asks an added scanner, with its remembered certificate, whether it
// is still the scanner that was added. Nil when it is; escl.PinChanged when
// its certificate changed; otherwise why it couldn't be asked (asleep,
// unreachable). The Scanners page asks this of each, then and there: a
// changed certificate is shown, not silently accepted (docs/04, "Its
// certificate").
func (b *Business) Check(ctx context.Context, s Scanner) error {
	_, err := b.cfg.ESCL.Capabilities(ctx, s.ESCL())
	return err
}

// --- how one is now -------------------------------------------------------------

// Readiness is whether a scanner can scan now, in the four words docs/04
// ("Status") uses, and two more for what a person must look at.
type Readiness string

const (
	Ready       Readiness = "ready"
	Busy        Readiness = "busy"        // scanning for someone, or someone at its panel
	Asleep      Readiness = "asleep"      // answered 503: waking, or busy; asking again wakes it
	Unreachable Readiness = "unreachable" // no answer at all
	Stopped     Readiness = "stopped"     // it says it stopped: look at the scanner
	Changed     Readiness = "changed"     // its identity changed: Scanners asks about it
)

// Feeder is the state of its document feeder, when it says.
type Feeder string

const (
	FeederUnknown Feeder = ""
	FeederLoaded  Feeder = "loaded"
	FeederEmpty   Feeder = "empty"
	FeederJam     Feeder = "jam"
	FeederOpen    Feeder = "open"
)

// Status is how a scanner is now, with the words the Scan page shows.
type Status struct {
	Readiness Readiness
	Feeder    Feeder

	// Words is the readiness in a sentence; FeederWords the feeder's, ""
	// when it doesn't say.
	Words       string
	FeederWords string
}

// relocateEvery is how often Status may look for a scanner that doesn't
// answer at its address. A look is three seconds of asking the whole
// network; the Scan page asks for the status every ten seconds, and a
// scanner switched off for the night would otherwise be looked for all
// night.
const relocateEvery = time.Minute

// Status asks an added scanner how it is now. A scanner that doesn't
// answer at its address and has a UUID is looked for on the network, at
// most once a minute, and asked again where it is now (docs/04, "Knowing
// one again").
func (b *Business) Status(ctx context.Context, s Scanner) Status {
	st, err := b.cfg.ESCL.Status(ctx, s.ESCL())

	if _, ok := errors.AsType[escl.Unreachable](err); ok && s.UUID != "" && ctx.Err() == nil && b.mayLook(s.ID) {
		if moved, lerr := b.Locate(ctx, s.ID); lerr == nil && moved.URL != s.URL {
			st, err = b.cfg.ESCL.Status(ctx, moved.ESCL())
		}
	}

	return readiness(st, err)
}

// mayLook reports whether Status may look for scanner id on the network
// now, and if so, notes that it did.
func (b *Business) mayLook(id string) bool {
	b.lookedMu.Lock()
	defer b.lookedMu.Unlock()

	now := b.cfg.Now()
	if last, ok := b.looked[id]; ok && now.Sub(last) < relocateEvery {
		return false
	}

	b.looked[id] = now

	return true
}

// readiness is what a scanner's status, or the failure to get it, means
// for a person about to scan.
func readiness(st escl.Status, err error) Status {
	if err != nil {
		switch {
		case isA[escl.PinChanged](err), errors.Is(err, escl.ErrNotPinned):
			return Status{Readiness: Changed, Words: "Its identity changed since it was added: look at it in Scanners."}
		case isA[escl.Busy](err):
			return Status{Readiness: Asleep, Words: "Waking up, or busy. Scanner asks again in a moment."}
		case isA[escl.TLSRefused](err):
			// It is on and answering; a firmware update may have
			// changed what it speaks.
			return Status{Readiness: Unreachable, Words: "It answers, but refuses every secure connection Scanner can make: look at it in Scanners."}
		default:
			return Status{Readiness: Unreachable, Words: "Can't be reached. Check that it is on and on the network."}
		}
	}

	out := Status{}

	switch st.State {
	case escl.Idle:
		out.Readiness, out.Words = Ready, "Ready."
	case escl.Processing, escl.Testing:
		out.Readiness, out.Words = Busy, "Busy: scanning for someone, or someone is at its panel."
	default:
		// Stopped, Down, or a word no scanner was seen to use: the
		// scanner's own word is kept, since it is the one on its panel.
		out.Readiness, out.Words = Stopped, "It says it has stopped ("+string(st.State)+"): look at the scanner."
	}

	switch st.ADF {
	case escl.ADFLoaded:
		out.Feeder, out.FeederWords = FeederLoaded, "Paper is in the feeder."
	case escl.ADFEmpty, escl.ADFProcessing:
		out.Feeder, out.FeederWords = FeederEmpty, "The feeder is empty."
	case escl.ADFJam:
		out.Feeder, out.FeederWords = FeederJam, "Paper is jammed in the feeder."
	case escl.ADFDoorOpen:
		out.Feeder, out.FeederWords = FeederOpen, "The feeder's cover is open."
	}

	return out
}

func isA[T error](err error) bool { _, ok := errors.AsType[T](err); return ok }

// --- knowing one again --------------------------------------------------------

// locateWait bounds a Locate's browse: long enough for a scanner that is
// awake to answer all three rounds, short enough to come before a scan.
const locateWait = 4 * time.Second

// Locate finds an added scanner by its UUID on the network and, if its
// address has moved, keeps the new one, in the scheme it was added with. It
// returns the scanner as it now is: at its last address when it can't be
// found, or has no UUID to find it by (docs/04, "Knowing one again").
func (b *Business) Locate(ctx context.Context, id string) (Scanner, error) {
	s, err := b.Scanner(id)
	if err != nil || s.UUID == "" {
		return s, err
	}

	b.locate(ctx, []Scanner{s})

	return b.Scanner(id)
}

// LocateAll is Locate for every added scanner with a UUID, with one browse
// between them: at start, so that a scanner whose address moved overnight
// is right before anyone presses a button.
func (b *Business) LocateAll(ctx context.Context) {
	list, err := b.Scanners()
	if err != nil {
		b.cfg.Log.Warn("couldn't read the scanners to find them again", "err", err)
		return
	}

	list = slices.DeleteFunc(list, func(s Scanner) bool { return s.UUID == "" })
	if len(list) > 0 {
		b.locate(ctx, list)
	}
}

func (b *Business) locate(ctx context.Context, wanted []Scanner) {
	ctx, cancel := context.WithTimeout(ctx, locateWait)
	defer cancel()

	services, err := b.browse(ctx)
	if err != nil && len(services) == 0 {
		b.cfg.Log.Info("couldn't look for the scanners on the network; using their last addresses", "err", err)
		return
	}

	for _, s := range wanted {
		for _, svc := range services {
			f := found(svc)

			// Only in the scheme it was added with: never from HTTPS down
			// to HTTP (the package comment), and not up to an HTTPS whose
			// certificate nobody was asked about.
			if f.UUID != s.UUID || f.Secure != s.Secure() {
				continue
			}

			if !sameRoot(f.URL, s.URL) {
				err := b.change(s.ID, func(list []Scanner, i int) ([]Scanner, error) {
					list[i].URL = f.URL
					return list, nil
				})
				if err == nil {
					b.cfg.Log.Info("a scanner moved; keeping its new address", "name", s.Name, "was", s.URL, "now", f.URL)
				}
			}

			break
		}
	}
}

// --- small things ---------------------------------------------------------------

// maxName is the longest name a scanner may have: room for a model and a
// room, and a bound on a form field.
const maxName = 80

func validName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")

	switch {
	case name == "":
		return "", Invalid{Field: "name", Sentence: "Give the scanner a name."}
	case len([]rune(name)) > maxName:
		return "", Invalid{Field: "name", Sentence: fmt.Sprintf("Make the scanner's name shorter: %d letters at most.", maxName)}
	}

	return name, nil
}

// sameRoot reports whether two eSCL addresses are one, whatever their case
// or a trailing slash.
func sameRoot(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

// host is the host and port of an address.
func host(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}

	return raw
}

// sentence is an error as a person reads it: a capital first letter and a
// full stop.
func sentence(err error) string {
	if err == nil {
		return "Nothing answered at that address as a scanner does."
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
