// Package tlspin trusts a device's certificate on first use and checks it
// on every connection after: a pin, rather than a chain of authorities.
//
// A scanner's certificate is one it made itself. No authority signed it and
// its name is rarely the one dialled, so ordinary verification would refuse
// every device. Turning verification off instead would let anyone on the
// network answer at the address. So the certificate presented the first time
// is remembered (its fingerprint, the pin), and any other is refused until a
// person accepts it: the stronger check for a device that should never
// change (docs/04-scanners.md, "Its certificate").
//
// The pin is the SHA-256 of the leaf certificate's DER, as lower-case hex. Of
// the whole certificate rather than its public key: a device that renews its
// certificate with the same key is still asked about, which is the cautious
// side to be wrong on, and is what reconcile-checks has pinned printers with
// since v0.1.0. Lifted from its foundation/ipp (v0.1.7), where it was inline.
//
// Some devices speak only TLS 1.2 with RSA key exchange: HP's OfficeJet Pro
// 9010 offers DHE, which Go has never implemented, and RSA, which Go stopped
// offering by default in 1.22 and lists among its insecure suites since,
// and no ECDHE at all. Go then fails the handshake ("remote error: tls:
// handshake failure"). RSAKeyExchange is the configuration that offers RSA
// as well, for a caller to retry with when RefusedHandshake says that is
// what happened; never the first offer, so that every device that can do
// better still does. What it gives up is forward secrecy: someone who
// recorded the traffic and later took the device's private key could read
// it. The pin still proves which device answered, and the traffic is still
// encrypted, which the device's other offer, plain HTTP, is not.
//
// This is a foundation leaf: it knows certificates, not what is on the other
// end. The callers word the errors for a person.
package tlspin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"strings"
)

// ErrNotPinned is a secure connection asked for with no pin to check it
// against, by a caller that requires one.
var ErrNotPinned = errors.New("no certificate was remembered for this device")

// PinChanged is a certificate other than the one remembered.
type PinChanged struct{ Want, Got string }

func (e PinChanged) Error() string {
	return "the device presented a certificate other than the one remembered"
}

// ErrNoCertificate is a TLS server that presented none, which no device
// worth talking to does.
var ErrNoCertificate = errors.New("the device presented no certificate")

// Fingerprint is a certificate's pin: the SHA-256 of its DER, lower-case hex.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// Equal reports whether two pins are the same, whatever their case.
func Equal(a, b string) bool { return strings.EqualFold(a, b) }

// Config is a client TLS configuration that accepts the certificate whose
// fingerprint is pin, and any certificate when pin is empty (the first
// contact). Either way the fingerprint presented is written to seen, so that
// the first contact can remember it and a refusal can say what changed.
//
// A certificate that doesn't match fails the handshake with PinChanged,
// before any request is sent: nothing reaches a device that isn't the one
// remembered. The caller recovers it from the transport's error with
// errors.AsType.
//
// Use it with a fresh transport per request, keep-alives off, so that every
// request is a handshake and so a check (reconcile-checks' ipp does the
// same).
func Config(pin string, seen *string) *tls.Config {
	return &tls.Config{
		// Verification by authority is replaced by the pin below; see the
		// package comment.
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return ErrNoCertificate
			}

			got := Fingerprint(cs.PeerCertificates[0].Raw)
			if seen != nil {
				*seen = got
			}

			if pin != "" && !Equal(got, pin) {
				return PinChanged{Want: pin, Got: got}
			}

			return nil
		},
	}
}

// rsaSuites are the RSA key exchange suites offered as well by
// RSAKeyExchange: AES only, GCM first, and none of RC4 or 3DES, which Go
// keeps for compatibility and nothing here needs.
var rsaSuites = []uint16{
	tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_RSA_WITH_AES_128_CBC_SHA,
	tls.TLS_RSA_WITH_AES_256_CBC_SHA,
}

// RSAKeyExchange is cfg offering Go's default suites and RSA key exchange
// as well (the package comment). TLS 1.3, which has no RSA key exchange, is
// offered as before.
func RSAKeyExchange(cfg *tls.Config) *tls.Config {
	cfg = cfg.Clone()

	cfg.CipherSuites = nil
	for _, s := range tls.CipherSuites() {
		cfg.CipherSuites = append(cfg.CipherSuites, s.ID)
	}

	cfg.CipherSuites = append(cfg.CipherSuites, rsaSuites...)

	return cfg
}

// RefusedHandshake reports whether err is the device refusing every suite
// offered: its "handshake failure" alert. Go reports a device's alert as a
// *net.OpError whose Op is "remote error", wrapping a type of its own that
// isn't exported (tls.AlertError is QUIC's), so the alert is known by the
// words Go gives it, which are the TLS specification's name for it.
func RefusedHandshake(err error) bool {
	oe, ok := errors.AsType[*net.OpError](err)

	return ok && oe.Op == "remote error" && oe.Err != nil && oe.Err.Error() == "tls: handshake failure"
}
