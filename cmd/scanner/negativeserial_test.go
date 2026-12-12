package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jroedel/scanner/foundation/tlspin"
)

// A certificate with a negative serial number, as an HP printer's is, is read
// and pinned (main.go, the go:debug line). It is made by writing a positive
// serial and then changing its one byte to 0xFF: Go will not sign a
// certificate with a negative serial, and nothing here checks a signature.
func TestAScannerCertificateWithANegativeSerialIsPinned(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "scanner.example"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  nil,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	// The serial is the first INTEGER after the version, which is 2 (v3).
	i := bytes.Index(der, []byte{0x02, 0x01, 0x01})
	if i < 0 {
		t.Fatal("the serial number isn't where it was expected in the certificate")
	}

	der[i+2] = 0xFF

	if c, err := x509.ParseCertificate(der); err != nil || c.SerialNumber.Sign() >= 0 {
		t.Fatalf("this program doesn't read a negative serial number: %v", err)
	}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	var seen string

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlspin.Config("", &seen), DisableKeepAlives: true}}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	resp.Body.Close()

	if seen != tlspin.Fingerprint(der) {
		t.Errorf("pinned %q, want %q", seen, tlspin.Fingerprint(der))
	}
}
