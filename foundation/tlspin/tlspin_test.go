package tlspin_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jroedel/scanner/foundation/tlspin"
)

// get makes one request to srv with the pin, on a fresh transport, and
// returns the fingerprint seen.
func get(t *testing.T, srv *httptest.Server, pin string) (string, error) {
	t.Helper()

	var seen string

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   tlspin.Config(pin, &seen),
		DisableKeepAlives: true,
	}}

	resp, err := client.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
	}

	return seen, err
}

func TestTheFirstContactAcceptsAndSaysWhatItSaw(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	seen, err := get(t, srv, "")
	if err != nil {
		t.Fatalf("first contact: %v", err)
	}

	if want := tlspin.Fingerprint(srv.Certificate().Raw); seen != want || len(seen) != 64 {
		t.Errorf("seen %q, want %q", seen, want)
	}
}

func TestThePinnedCertificateIsAcceptedInAnyCase(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	pin := strings.ToUpper(tlspin.Fingerprint(srv.Certificate().Raw))

	if _, err := get(t, srv, pin); err != nil {
		t.Errorf("the pinned certificate, in upper case: %v", err)
	}
}

// Another certificate fails the handshake, so no request reaches the server.
func TestAnotherCertificateIsRefusedBeforeAnyRequest(t *testing.T) {
	asked := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()

	want := strings.Repeat("0", 64)

	seen, err := get(t, srv, want)

	pc, ok := errors.AsType[tlspin.PinChanged](err)
	if !ok {
		t.Fatalf("err = %v, want PinChanged", err)
	}

	if got := tlspin.Fingerprint(srv.Certificate().Raw); pc.Want != want || pc.Got != got || seen != got {
		t.Errorf("PinChanged %+v (seen %q), want Want %q and Got %q", pc, seen, want, got)
	}

	if asked {
		t.Error("the request reached a server with the wrong certificate")
	}
}
