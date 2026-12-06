// Package escl talks to a network scanner in eSCL ("AirScan", Mopria scan):
// HTTP or HTTPS, and XML (docs/02-architecture.md, "Talking to scanners").
//
// It asks what the scanner can do (ScannerCapabilities) and how it is now
// (ScannerStatus), which are read-only; and it runs a scan job (scan.go),
// which is not: that scans whatever lies on the glass or in the feeder, and
// so is only ever started by a person's own click (CLAUDE.md, section 6).
//
// Elements are matched by their local name, not their namespace prefix.
// Scanners agree on the names (pwg:MakeAndModel, scan:Platen) far more
// reliably than on the prefixes, and sane-airscan, which matches the literal
// "scan:"/"pwg:" spelling, has a long list of devices it had to special-case;
// asking less of the XML is the cheaper way to be tolerant.
//
// HTTPS is pinned with foundation/tlspin: the first contact (Capabilities,
// when adding a scanner) accepts the scanner's own certificate and reports
// its fingerprint; every later request checks it. Each request is a fresh
// connection, so each is a check.
//
// This package knows scanners and eSCL, and nothing about profiles, folders
// or what a scan is for (CLAUDE.md, section 5). Nothing here knows one make
// of scanner either (docs/04).
package escl

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jroedel/scanner/foundation/tlspin"
)

// Scanner is where a scanner is: its eSCL root, such as
// https://192.0.2.10/eSCL, and for HTTPS the fingerprint of the certificate
// remembered when it was added.
type Scanner struct {
	URL string
	Pin string
}

// Client asks scanners. The zero value is ready to use.
type Client struct {
	// Dial connects; nil is an ordinary dialer. Main gives one that resolves
	// .local names by mDNS, which a pure-Go build otherwise can't.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)

	// Wait is how long NextPage waits before asking again when a page
	// isn't ready; zero is a second. The tests make it short.
	Wait time.Duration

	// rsa is the scanners' hosts that refused Go's usual handshake and
	// took one with RSA key exchange (tlspin.RSAKeyExchange): asked that
	// way straight away for as long as the program runs, rather than
	// refused once more on every request. Not kept: after a firmware
	// update the scanner gets the better offer again.
	rsa sync.Map // host → true
}

// maxResponse bounds an answer. A capabilities document is a few
// kilobytes; a megabyte is room for any scanner and still a bound.
const maxResponse = 1 << 20

// Source is one way paper goes in: the glass, or the feeder one side or
// both, and what the scanner offers through it.
type Source struct {
	// ColorModes as the scanner names them: BlackAndWhite1, Grayscale8,
	// RGB24 are the ones every scanner seen so far offers.
	ColorModes []string

	// Formats are the MIME types it can send pages as.
	Formats []string

	// FormatExt is whether it lists them as DocumentFormatExt as well as
	// DocumentFormat: a scan job then names its format in both, and only
	// then, as sane-airscan does.
	FormatExt bool

	// Resolutions are the ones it offers with equal X and Y, ascending. A
	// scanner that gives a range instead has MinResolution and
	// MaxResolution, and Resolutions empty.
	Resolutions                  []int
	MinResolution, MaxResolution int

	// MaxWidth and MaxHeight are the largest area it scans, in 300ths of
	// an inch (eSCL's unit): 2550 × 3300 is US Letter.
	MaxWidth, MaxHeight int
}

// Capabilities is what a scanner says it can do.
type Capabilities struct {
	MakeAndModel string
	Manufacturer string

	// UUID is the scanner's own, when its capabilities give one; many do
	// not, and its mDNS announcement is the other place to find it.
	UUID string

	// AdminURI is its own web page, when it gives one.
	AdminURI string

	// Platen is the glass; ADFSimplex and ADFDuplex the feeder, one side
	// and both. Nil when the scanner hasn't that way in. A feeder that
	// scans both sides is one that describes AdfDuplexInputCaps: that is
	// the whole of how eSCL says so.
	Platen, ADFSimplex, ADFDuplex *Source

	// Certificate is the fingerprint of the certificate it presented, over
	// HTTPS; "" over HTTP.
	Certificate string
}

// State is the scanner's own word for its state: Idle, Processing,
// Testing, Stopped or Down.
type State string

const (
	Idle       State = "Idle"
	Processing State = "Processing"
	Testing    State = "Testing"
	Stopped    State = "Stopped"
	Down       State = "Down"
)

// ADFState is the scanner's own word for its feeder, such as
// ScannerAdfLoaded or ScannerAdfEmpty. Scanners without a feeder, and some
// with one, don't say.
type ADFState string

const (
	ADFLoaded   ADFState = "ScannerAdfLoaded"
	ADFEmpty    ADFState = "ScannerAdfEmpty"
	ADFJam      ADFState = "ScannerAdfJam"
	ADFDoorOpen ADFState = "ScannerAdfDoorOpen"

	// ADFProcessing is what some scanners (Kyocera's, by sane-airscan's
	// notes) say for an empty feeder.
	ADFProcessing ADFState = "ScannerAdfProcessing"
)

// Status is how a scanner is now.
type Status struct {
	State State
	ADF   ADFState // "" when it doesn't say
}

// Errors a person may see, each saying what to do, in words that don't name
// this package. The scanner's own words, where there are any, are kept as
// it wrote them.

// ErrNotPinned is HTTPS with no remembered certificate, for a request that
// needs one: anything after adding.
var ErrNotPinned = errors.New("this scanner's certificate was never remembered; remove it and add it again in Scanners")

// PinChanged is a certificate other than the one remembered: after a reset
// or a firmware update, usually, and otherwise another device answering at
// the scanner's address.
type PinChanged struct{ Want, Got string }

func (e PinChanged) Error() string {
	return "this scanner's identity changed since it was added. If it was replaced or reset, accept the new one in Scanners; " +
		"otherwise, check that the address is still the scanner's"
}

// Unreachable is a scanner that couldn't be reached at all.
type Unreachable struct {
	URL string
	Err error
}

func (e Unreachable) Error() string {
	return fmt.Sprintf("the scanner at %s can't be reached (%v). Check that it is on and on the network", host(e.URL), e.Err)
}

func (e Unreachable) Unwrap() error { return e.Err }

// TLSRefused is a scanner that answered over HTTPS but refused every
// handshake Scanner offers, RSA key exchange included (tlspin): it is
// there, so "can't be reached, check that it is on" would send a person
// to look at the wrong thing.
type TLSRefused struct{ URL string }

func (e TLSRefused) Error() string {
	return fmt.Sprintf("the scanner at %s answered, but refused every kind of secure connection Scanner can make. "+
		"If it can also be reached without one, add it by its address", host(e.URL))
}

// Busy is a scanner that answered 503: busy with someone at its panel, or
// waking from sleep. Asking again in a few seconds usually works, and
// asking is what wakes it.
type Busy struct{ URL string }

func (e Busy) Error() string {
	return fmt.Sprintf("the scanner at %s is busy or waking up; try again in a moment", host(e.URL))
}

// Refused is any other answer that isn't the document asked for.
type Refused struct {
	URL    string
	Status string // "404 Not Found"
}

func (e Refused) Error() string {
	return fmt.Sprintf("the scanner at %s answered %s; check that the address is its eSCL address", host(e.URL), e.Status)
}

// NotESCL is an answer that is not eSCL's XML: a web page, or another
// device at the address.
type NotESCL struct {
	URL    string
	Reason string
}

func (e NotESCL) Error() string {
	return fmt.Sprintf("%s answered, but not as a scanner does (%s); check the address", host(e.URL), e.Reason)
}

// host is the part of an address a person recognises.
func host(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}

	return raw
}

// Capabilities asks what the scanner can do. Over HTTPS it accepts any
// certificate when s.Pin is empty (adding the scanner) and reports the one
// it saw; with a pin, only that one.
func (c *Client) Capabilities(ctx context.Context, s Scanner) (Capabilities, error) {
	var x xmlCapabilities

	seen, err := c.get(ctx, s, "ScannerCapabilities", false, &x)
	if err != nil {
		return Capabilities{}, err
	}

	caps := Capabilities{
		MakeAndModel: strings.TrimSpace(x.MakeAndModel),
		Manufacturer: strings.TrimSpace(x.Manufacturer),
		UUID:         strings.TrimSpace(x.UUID),
		AdminURI:     strings.TrimSpace(x.AdminURI),
		Certificate:  seen,
	}

	if x.Platen != nil {
		caps.Platen = x.Platen.Caps.source()
	}

	if x.ADF != nil {
		caps.ADFSimplex = x.ADF.Simplex.source()
		caps.ADFDuplex = x.ADF.Duplex.source()
	}

	if caps.Platen == nil && caps.ADFSimplex == nil && caps.ADFDuplex == nil {
		return Capabilities{}, NotESCL{URL: s.URL, Reason: "it describes neither a glass nor a feeder"}
	}

	return caps, nil
}

// Status asks how the scanner is now. Over HTTPS it needs the pin.
func (c *Client) Status(ctx context.Context, s Scanner) (Status, error) {
	var x xmlStatus

	if _, err := c.get(ctx, s, "ScannerStatus", true, &x); err != nil {
		return Status{}, err
	}

	state := State(strings.TrimSpace(x.State))
	if state == "" {
		return Status{}, NotESCL{URL: s.URL, Reason: "its status has no state"}
	}

	return Status{State: state, ADF: ADFState(strings.TrimSpace(x.ADF))}, nil
}

// get asks for one document under the scanner's eSCL root and decodes it
// into out, returning the certificate fingerprint seen over HTTPS.
func (c *Client) get(ctx context.Context, s Scanner, name string, needPin bool, out any) (string, error) {
	resp, seen, err := c.send(ctx, s, http.MethodGet, name, nil, needPin)
	if err != nil {
		return seen, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusServiceUnavailable:
		return seen, Busy{URL: s.URL}
	case resp.StatusCode != http.StatusOK:
		return seen, Refused{URL: s.URL, Status: resp.Status}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return seen, Unreachable{URL: s.URL, Err: err}
	}

	if len(body) > maxResponse {
		return seen, NotESCL{URL: s.URL, Reason: "its answer is far larger than a scanner's"}
	}

	if err := xml.Unmarshal(body, out); err != nil {
		return seen, NotESCL{URL: s.URL, Reason: "its answer is not eSCL's " + name}
	}

	return seen, nil
}

// send makes one request to the scanner and returns its answer, whatever
// the status, for the caller to read and close; and the certificate
// fingerprint seen over HTTPS. path is a name under the scanner's eSCL root
// ("ScannerStatus"), or an absolute path on the scanner ("/eSCL/ScanJobs/7"),
// as a job's Location gives one: the host is always the scanner's own, so a
// Location naming another host, or "localhost" as some scanners do, still
// reaches the scanner pinned.
//
// The errors are the ones a connection can fail with: the address isn't a
// scanner's, ErrNotPinned, PinChanged, Unreachable.
func (c *Client) send(ctx context.Context, s Scanner, method, path string, body []byte, needPin bool) (*http.Response, string, error) {
	root, err := url.Parse(strings.TrimRight(s.URL, "/"))
	if err != nil || root.Host == "" || (root.Scheme != "http" && root.Scheme != "https") {
		return nil, "", fmt.Errorf("%q is not a scanner's address; it should look like https://192.0.2.10/eSCL", s.URL)
	}

	secure := root.Scheme == "https"
	if secure && needPin && s.Pin == "" {
		return nil, "", ErrNotPinned
	}

	target := root.String() + "/" + path
	if strings.HasPrefix(path, "/") {
		target = root.Scheme + "://" + root.Host + path
	}

	_, rsa := c.rsa.Load(root.Host)

	resp, seen, err := c.do(ctx, s, method, target, body, secure, rsa)

	// A scanner that refuses every suite Go offers by default may take RSA
	// key exchange (tlspin, the package comment): asked again once that
	// way, and remembered if it does. A refusal is before any request is
	// sent, so asking again sends nothing twice.
	if secure && !rsa && tlspin.RefusedHandshake(err) {
		if resp, seen, err = c.do(ctx, s, method, target, body, secure, true); err == nil {
			c.rsa.Store(root.Host, true)
		}
	}

	if secure && tlspin.RefusedHandshake(err) {
		return nil, seen, TLSRefused{URL: s.URL}
	}

	if err != nil {
		if pc, ok := errors.AsType[tlspin.PinChanged](err); ok {
			return nil, seen, PinChanged{Want: pc.Want, Got: pc.Got}
		}

		return nil, seen, Unreachable{URL: s.URL, Err: unwrapURL(err)}
	}

	return resp, seen, nil
}

// do is one request, over a transport of its own.
func (c *Client) do(ctx context.Context, s Scanner, method, target string, body []byte, secure, rsa bool) (*http.Response, string, error) {
	var seen string

	transport := &http.Transport{
		DialContext:         c.Dial,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}

	if secure {
		transport.TLSClientConfig = tlspin.Config(s.Pin, &seen)
		if rsa {
			transport.TLSClientConfig = tlspin.RSAKeyExchange(transport.TLSClientConfig)
		}
	}

	client := &http.Client{
		Transport: transport,

		// A scanner that redirects is refused rather than followed: a
		// redirect from HTTP to HTTPS would land on a certificate nobody
		// pinned, and one from HTTPS anywhere else would leave the pin
		// behind. Its address is taken as given, and fixed by a person.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, "", err
	}

	if body != nil {
		req.Header.Set("Content-Type", "text/xml")
	}

	req.Header.Set("Accept", "text/xml, application/xml, image/*, application/pdf")

	resp, err := client.Do(req)

	return resp, seen, err
}

// unwrapURL drops net/http's "Get "https://…": " prefix, which repeats the
// address the sentence around it already gives.
func unwrapURL(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}

	return err
}

// --- the documents ------------------------------------------------------------
//
// Tags name elements without their namespace, so that any prefix matches
// (see the package comment). Unknown elements are ignored, as encoding/xml
// does.

type xmlCapabilities struct {
	XMLName      xml.Name `xml:"ScannerCapabilities"`
	MakeAndModel string   `xml:"MakeAndModel"`
	Manufacturer string   `xml:"Manufacturer"`
	UUID         string   `xml:"UUID"`
	AdminURI     string   `xml:"AdminURI"`

	Platen *struct {
		Caps *xmlInputCaps `xml:"PlatenInputCaps"`
	} `xml:"Platen"`

	ADF *struct {
		Simplex *xmlInputCaps `xml:"AdfSimplexInputCaps"`
		Duplex  *xmlInputCaps `xml:"AdfDuplexInputCaps"`
	} `xml:"Adf"`
}

type xmlInputCaps struct {
	MaxWidth  int          `xml:"MaxWidth"`
	MaxHeight int          `xml:"MaxHeight"`
	Profiles  []xmlProfile `xml:"SettingProfiles>SettingProfile"`
}

type xmlProfile struct {
	ColorModes []string `xml:"ColorModes>ColorMode"`
	Formats    []string `xml:"DocumentFormats>DocumentFormat"`
	FormatsExt []string `xml:"DocumentFormats>DocumentFormatExt"`

	Discrete []struct {
		X int `xml:"XResolution"`
		Y int `xml:"YResolution"`
	} `xml:"SupportedResolutions>DiscreteResolutions>DiscreteResolution"`

	Range *struct {
		X struct {
			Min int `xml:"Min"`
			Max int `xml:"Max"`
		} `xml:"XResolution"`
	} `xml:"SupportedResolutions>ResolutionRange"`
}

type xmlStatus struct {
	XMLName xml.Name `xml:"ScannerStatus"`
	State   string   `xml:"State"`
	ADF     string   `xml:"AdfState"`
}

// source is the union of a way in's setting profiles: most scanners have
// one, and one that has several offers what any of them offers. Nil for a
// way in the scanner doesn't describe, or describes with nothing in it.
func (x *xmlInputCaps) source() *Source {
	if x == nil {
		return nil
	}

	s := &Source{MaxWidth: x.MaxWidth, MaxHeight: x.MaxHeight}

	for _, p := range x.Profiles {
		s.ColorModes = appendNew(s.ColorModes, p.ColorModes...)
		s.Formats = appendNew(s.Formats, p.Formats...)
		s.Formats = appendNew(s.Formats, p.FormatsExt...)
		s.FormatExt = s.FormatExt || len(p.FormatsExt) > 0

		for _, r := range p.Discrete {
			// Only square resolutions: nothing here asks for 300 × 600.
			if r.X > 0 && r.X == r.Y && !slices.Contains(s.Resolutions, r.X) {
				s.Resolutions = append(s.Resolutions, r.X)
			}
		}

		if p.Range != nil && p.Range.X.Max > 0 {
			if s.MinResolution == 0 || p.Range.X.Min < s.MinResolution {
				s.MinResolution = p.Range.X.Min
			}

			s.MaxResolution = max(s.MaxResolution, p.Range.X.Max)
		}
	}

	slices.Sort(s.Resolutions)

	if len(s.ColorModes) == 0 && len(s.Formats) == 0 && len(s.Resolutions) == 0 && s.MaxResolution == 0 {
		return nil
	}

	return s
}

// appendNew appends the values not already in list, trimmed, keeping order.
func appendNew(list []string, values ...string) []string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(list, v) {
			list = append(list, v)
		}
	}

	return list
}
