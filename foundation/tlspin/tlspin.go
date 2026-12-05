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
// This is a foundation leaf: it knows certificates, not what is on the other
// end. The callers word the errors for a person.
package tlspin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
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
