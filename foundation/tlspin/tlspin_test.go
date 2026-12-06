package tlspin_test

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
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

// RSA key exchange is offered only by the configuration made for it, which
// leaves the original as it was.
func TestRSAKeyExchangeIsOnlyOfferedWhenAskedFor(t *testing.T) {
	base := tlspin.Config("", nil)
	if base.CipherSuites != nil {
		t.Fatalf("the usual configuration lists suites: %v", base.CipherSuites)
	}

	rsa := tlspin.RSAKeyExchange(base)
	if base.CipherSuites != nil {
		t.Fatal("RSAKeyExchange changed the configuration it was given")
	}

	if !slices.Contains(rsa.CipherSuites, tls.TLS_RSA_WITH_AES_256_GCM_SHA384) || !slices.Contains(rsa.CipherSuites, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256) {
		t.Fatalf("suites %v: want RSA as well as the usual", rsa.CipherSuites)
	}

	for _, id := range rsa.CipherSuites {
		if name := tls.CipherSuiteName(id); strings.Contains(name, "RC4") || strings.Contains(name, "3DES") {
			t.Errorf("offers %s", name)
		}
	}

	if rsa.VerifyConnection == nil || !rsa.InsecureSkipVerify {
		t.Fatal("the pin check was lost")
	}
}

// Only a device's "handshake failure" alert is a refusal worth asking again
// with RSA: not a closed port, not another alert.
func TestRefusedHandshakeIsThatAlertOnly(t *testing.T) {
	// The real thing, from a server that speaks only RSA key exchange.
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_GCM_SHA256}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	_, err := tls.Dial("tcp", srv.Listener.Addr().String(), tlspin.Config("", nil))
	if !tlspin.RefusedHandshake(err) {
		t.Fatalf("a refused handshake: %T %v", err, err)
	}

	for _, other := range []error{
		nil,
		errors.New("tls: handshake failure"),
		&net.OpError{Op: "dial", Err: errors.New("connection refused")},
		&net.OpError{Op: "remote error", Err: errors.New("tls: protocol version not supported")},
	} {
		if tlspin.RefusedHandshake(other) {
			t.Errorf("%v taken for a refused handshake", other)
		}
	}
}
