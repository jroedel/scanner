package escl_test

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
	"github.com/jroedel/scanner/foundation/tlspin"
)

// pinOf is the fake scanner's certificate fingerprint.
func pinOf(s *escltest.Server) string { return tlspin.Fingerprint(s.Certificate().Raw) }

// No test here sends anything but GET, which is all a real scanner may be
// sent by anything but a person (CLAUDE.md, section 6).
func onlyAsked(t *testing.T, s *escltest.Server) {
	t.Helper()

	for _, r := range s.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("the scanner was sent %s", r)
		}
	}
}

func TestCapabilitiesOverHTTPSAcceptsAndReportsTheCertificate(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}

	if caps.Certificate != pinOf(s) {
		t.Errorf("certificate %q, want %q", caps.Certificate, pinOf(s))
	}

	if caps.MakeAndModel != escltest.Model || caps.UUID != escltest.UUID || caps.Manufacturer != "Example" {
		t.Errorf("identity: %+v", caps)
	}

	if caps.Platen == nil || caps.ADFSimplex == nil || caps.ADFDuplex == nil {
		t.Fatalf("ways in: platen %v, simplex %v, duplex %v", caps.Platen != nil, caps.ADFSimplex != nil, caps.ADFDuplex != nil)
	}

	if want := []int{100, 200, 300, 1200}; !slices.Equal(caps.Platen.Resolutions, want) {
		t.Errorf("platen resolutions %v, want %v", caps.Platen.Resolutions, want)
	}

	if want := []string{"BlackAndWhite1", "Grayscale8", "RGB24"}; !slices.Equal(caps.ADFDuplex.ColorModes, want) {
		t.Errorf("colour modes %v", caps.ADFDuplex.ColorModes)
	}

	// DocumentFormat and DocumentFormatExt are one list, without repeats.
	if want := []string{"image/jpeg", "application/pdf"}; !slices.Equal(caps.Platen.Formats, want) {
		t.Errorf("formats %v, want %v", caps.Platen.Formats, want)
	}

	if caps.Platen.MaxWidth != 2550 || caps.ADFSimplex.MaxHeight != 4200 {
		t.Errorf("areas: platen width %d, feeder height %d", caps.Platen.MaxWidth, caps.ADFSimplex.MaxHeight)
	}

	onlyAsked(t, s)
}

func TestTheRememberedCertificateIsAccepted(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	if _, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL, Pin: strings.ToUpper(pinOf(s))}); err != nil {
		t.Errorf("Capabilities with the pin, in upper case: %v", err)
	}

	st, err := c.Status(t.Context(), escl.Scanner{URL: s.URL, Pin: pinOf(s)})
	if err != nil || st.State != escl.Idle {
		t.Errorf("Status with the pin: %+v, %v", st, err)
	}
}

// Another certificate is refused before anything is asked, and says what
// it saw, so that a person can be shown both.
func TestAnotherCertificateIsRefusedBeforeAnythingIsAsked(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	want := strings.Repeat("ab", 32)

	for name, ask := range map[string]func() error{
		"capabilities": func() error { _, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL, Pin: want}); return err },
		"status":       func() error { _, err := c.Status(t.Context(), escl.Scanner{URL: s.URL, Pin: want}); return err },
	} {
		pc, ok := errors.AsType[escl.PinChanged](ask())
		if !ok || pc.Want != want || pc.Got != pinOf(s) {
			t.Errorf("%s: %+v (ok %v), want PinChanged from %s to %s", name, pc, ok, want, pinOf(s))
		}
	}

	if r := s.Requests(); len(r) != 0 {
		t.Errorf("a scanner with the wrong certificate was asked %v", r)
	}
}

// Status, which only follows adding, needs the pin over HTTPS.
func TestStatusOverHTTPSNeedsThePin(t *testing.T) {
	s := escltest.NewTLS()
	defer s.Close()

	var c escl.Client

	if _, err := c.Status(t.Context(), escl.Scanner{URL: s.URL}); !errors.Is(err, escl.ErrNotPinned) {
		t.Errorf("err = %v, want ErrNotPinned", err)
	}

	if r := s.Requests(); len(r) != 0 {
		t.Errorf("asked %v without a pin", r)
	}
}

func TestPlainHTTPHasNoCertificate(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL})
	if err != nil || caps.Certificate != "" || caps.MakeAndModel != escltest.Model {
		t.Errorf("over HTTP: %+v, %v", caps, err)
	}

	if _, err := c.Status(t.Context(), escl.Scanner{URL: s.URL}); err != nil {
		t.Errorf("Status over HTTP, no pin: %v", err)
	}
}

func TestTheFeederAndTheState(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	var c escl.Client

	for _, want := range []escl.Status{
		{State: escl.Idle, ADF: escl.ADFLoaded},
		{State: escl.Processing, ADF: escl.ADFEmpty},
		{State: escl.Stopped, ADF: escl.ADFJam},
		{State: escl.Idle, ADF: ""},
	} {
		s.SetState(string(want.State))
		s.SetADF(string(want.ADF))

		got, err := c.Status(t.Context(), escl.Scanner{URL: s.URL})
		if err != nil || got != want {
			t.Errorf("status %+v, %v; want %+v", got, err, want)
		}
	}
}

func TestAScannerThatHasNoUUIDOrDuplexSaysSo(t *testing.T) {
	s := escltest.New()
	defer s.Close()

	s.NoUUID()
	s.SimplexOnly()

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL})
	if err != nil {
		t.Fatal(err)
	}

	if caps.UUID != "" || caps.ADFSimplex == nil || caps.ADFDuplex != nil {
		t.Errorf("uuid %q, simplex %v, duplex %v", caps.UUID, caps.ADFSimplex != nil, caps.ADFDuplex != nil)
	}
}

func TestWhatGoesWrongIsSaidPlainly(t *testing.T) {
	var c escl.Client

	asleep := escltest.New()
	defer asleep.Close()
	asleep.Sleep(true)

	page := escltest.New()
	defer page.Close()
	page.NotESCL()

	gone := escltest.New()
	gone.Close()

	if _, err := c.Status(t.Context(), escl.Scanner{URL: asleep.URL}); !isA[escl.Busy](err) || !strings.Contains(err.Error(), "try again in a moment") {
		t.Errorf("asleep: %v", err)
	}

	if _, err := c.Capabilities(t.Context(), escl.Scanner{URL: page.URL}); !isA[escl.NotESCL](err) || !strings.Contains(err.Error(), "check the address") {
		t.Errorf("not a scanner: %v", err)
	}

	if _, err := c.Capabilities(t.Context(), escl.Scanner{URL: gone.URL}); !isA[escl.Unreachable](err) || !strings.Contains(err.Error(), "Check that it is on") {
		t.Errorf("gone: %v", err)
	}

	if _, err := c.Capabilities(t.Context(), escl.Scanner{URL: "ftp://192.0.2.10/eSCL"}); err == nil || !strings.Contains(err.Error(), "should look like") {
		t.Errorf("not an address: %v", err)
	}
}

func isA[T error](err error) bool { _, ok := errors.AsType[T](err); return ok }

// A redirect is refused rather than followed, so that a pinned scanner is
// never left for another address.
func TestARedirectIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://192.0.2.99/eSCL/ScannerCapabilities", http.StatusFound)
	}))
	defer srv.Close()

	var c escl.Client

	if _, err := c.Capabilities(t.Context(), escl.Scanner{URL: srv.URL + "/eSCL"}); !isA[escl.Refused](err) {
		t.Errorf("err = %v, want Refused", err)
	}
}

// Elements are matched by name whatever their prefix, and a scanner that
// gives a range of resolutions rather than a list is read too.
func TestOtherPrefixesAndARangeOfResolutions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<?xml version="1.0"?>
<e:ScannerCapabilities xmlns:e="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:p="http://www.pwg.org/schemas/2010/12/sm">
<p:MakeAndModel> Another Example </p:MakeAndModel>
<e:Platen><e:PlatenInputCaps><e:MaxWidth>2550</e:MaxWidth><e:MaxHeight>3507</e:MaxHeight>
<e:SettingProfiles><e:SettingProfile>
<e:ColorModes><e:ColorMode>RGB24</e:ColorMode></e:ColorModes>
<e:DocumentFormats><p:DocumentFormat>image/jpeg</p:DocumentFormat></e:DocumentFormats>
<e:SupportedResolutions><e:ResolutionRange>
<e:XResolution><e:Min>75</e:Min><e:Max>600</e:Max><e:Step>1</e:Step></e:XResolution>
<e:YResolution><e:Min>75</e:Min><e:Max>600</e:Max><e:Step>1</e:Step></e:YResolution>
</e:ResolutionRange></e:SupportedResolutions>
</e:SettingProfile></e:SettingProfiles>
</e:PlatenInputCaps></e:Platen>
</e:ScannerCapabilities>`))
	}))
	defer srv.Close()

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: srv.URL + "/eSCL"})
	if err != nil {
		t.Fatal(err)
	}

	if caps.MakeAndModel != "Another Example" || caps.Platen == nil || caps.ADFSimplex != nil {
		t.Fatalf("caps %+v", caps)
	}

	if p := caps.Platen; p.MinResolution != 75 || p.MaxResolution != 600 || len(p.Resolutions) != 0 {
		t.Errorf("range %d–%d, list %v", p.MinResolution, p.MaxResolution, p.Resolutions)
	}
}

// A scanner that speaks only TLS 1.2 with RSA key exchange, as HP's
// OfficeJet Pro 9010 does, refuses Go's usual handshake. It is asked again
// with RSA key exchange, once; the client then remembers it, so the next
// request is one handshake, not a refusal and another. The pin is checked
// either way.
func TestAScannerThatOnlySpeaksRSAKeyExchangeIsReached(t *testing.T) {
	s := escltest.NewRSAOnly()
	defer s.Close()

	var c escl.Client

	caps, err := c.Capabilities(t.Context(), escl.Scanner{URL: s.URL})
	if err != nil {
		t.Fatal(err)
	}

	if caps.Certificate == "" || caps.MakeAndModel != escltest.Model {
		t.Fatalf("capabilities: %+v", caps)
	}

	if got := s.Hellos(); got != 2 {
		t.Fatalf("%d handshakes for the first request, want 2: refused, then RSA", got)
	}

	if _, err := c.Status(t.Context(), escl.Scanner{URL: s.URL, Pin: caps.Certificate}); err != nil {
		t.Fatal(err)
	}

	if got := s.Hellos(); got != 3 {
		t.Fatalf("%d handshakes after the second request, want 3: remembered", got)
	}

	// Another certificate is still refused, over RSA as over anything.
	other := strings.Repeat("0", 64)
	if _, err := c.Status(t.Context(), escl.Scanner{URL: s.URL, Pin: other}); !isA[escl.PinChanged](err) {
		t.Fatalf("a wrong pin over RSA: %v", err)
	}
}

// A scanner that refuses even RSA key exchange answered: it is said so,
// not that it can't be reached.
func TestAScannerRefusingEveryHandshakeIsNotUnreachable(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS() // its certificate is RSA, so no suite can be agreed
	defer srv.Close()

	var c escl.Client

	_, err := c.Capabilities(t.Context(), escl.Scanner{URL: srv.URL + "/eSCL"})
	if !isA[escl.TLSRefused](err) || isA[escl.Unreachable](err) || !strings.Contains(err.Error(), "answered, but refused") {
		t.Fatalf("got %T %v", err, err)
	}
}
