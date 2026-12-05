// Package escltest is a fake eSCL scanner on loopback, for tests: what
// stands in for a real scanner everywhere a test or a development run would
// otherwise reach one (CLAUDE.md, section 6, "Agents never start a scan on a
// real scanner").
//
// It answers ScannerCapabilities and ScannerStatus, and can be told to be
// busy, asleep, jammed, empty or not a scanner at all. It has no scan jobs
// yet (docs/05 brings them); a POST is answered 405 and recorded, so a test
// can show that nothing tried to start one.
//
// Everything it says is invented: the model, the UUID and the serial number
// belong to no real scanner (CLAUDE.md, "This repository is public"). Its
// shape follows reconcile-checks' ipptest (v0.1.7).
package escltest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"text/template"
)

// UUID is the fake scanner's UUID, invented.
const UUID = "00000000-0000-4000-8000-00000000e5c1"

// Model is the fake scanner's make and model, invented.
const Model = "Example Scanner ES-1"

// Server is one fake scanner.
type Server struct {
	*httptest.Server

	// URL is its eSCL root, as a Scanner's URL is written:
	// https://127.0.0.1:port/eSCL.
	URL string

	mu       sync.Mutex
	state    string
	adf      string
	asleep   bool
	notESCL  bool
	noUUID   bool
	simplex  bool
	requests []string
}

// New is a fake scanner over plain HTTP.
func New() *Server { return start(httptest.NewServer) }

// NewTLS is a fake scanner over HTTPS, with httptest's own self-signed
// certificate: as a real scanner's, signed by nobody.
func NewTLS() *Server { return start(httptest.NewTLSServer) }

func start(serve func(http.Handler) *httptest.Server) *Server {
	s := &Server{state: "Idle", adf: "ScannerAdfEmpty"}
	s.Server = serve(http.HandlerFunc(s.serve))
	s.URL = s.Server.URL + "/eSCL"

	return s
}

// SetState sets what ScannerStatus says: Idle, Processing, Stopped, Down.
func (s *Server) SetState(state string) { s.mu.Lock(); s.state = state; s.mu.Unlock() }

// SetADF sets the feeder's state: ScannerAdfLoaded, ScannerAdfEmpty,
// ScannerAdfJam; "" says nothing about it.
func (s *Server) SetADF(adf string) { s.mu.Lock(); s.adf = adf; s.mu.Unlock() }

// Sleep makes it answer 503 to everything, as a scanner waking does; false
// wakes it.
func (s *Server) Sleep(asleep bool) { s.mu.Lock(); s.asleep = asleep; s.mu.Unlock() }

// NotESCL makes it answer with a web page, as another device at the
// address would.
func (s *Server) NotESCL() { s.mu.Lock(); s.notESCL = true; s.mu.Unlock() }

// NoUUID leaves the UUID out of its capabilities, as many real scanners
// do; its mDNS announcement is then the only place it is given.
func (s *Server) NoUUID() { s.mu.Lock(); s.noUUID = true; s.mu.Unlock() }

// SimplexOnly makes its feeder scan one side only.
func (s *Server) SimplexOnly() { s.mu.Lock(); s.simplex = true; s.mu.Unlock() }

// Requests is every request it was sent, as "GET /eSCL/ScannerStatus".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	state, adf, asleep, notESCL := s.state, s.adf, s.asleep, s.notESCL
	uuid, duplex := UUID, !s.simplex
	if s.noUUID {
		uuid = ""
	}
	s.mu.Unlock()

	switch {
	case asleep:
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	case notESCL:
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!doctype html><title>Router</title><p>Welcome"))
		return
	case r.Method != http.MethodGet:
		http.Error(w, "this fake scanner takes no scan jobs", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/xml")

	switch r.URL.Path {
	case "/eSCL/ScannerCapabilities":
		capabilities.Execute(w, struct {
			Model, UUID string
			Duplex      bool
		}{Model, uuid, duplex})
	case "/eSCL/ScannerStatus":
		status.Execute(w, struct{ State, ADF string }{state, adf})
	default:
		http.NotFound(w, r)
	}
}

// The documents, in the shape real scanners send (checked against a
// Brother's in sane-project/backends#510 and sane-airscan's parser), with
// invented values. The prefixes are the usual ones; escl's own tests try
// others.

var capabilities = template.Must(template.New("caps").Parse(strings.TrimSpace(`
<?xml version="1.0" encoding="UTF-8"?>
<scan:ScannerCapabilities xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm">
<pwg:Version>2.63</pwg:Version>
<pwg:MakeAndModel>{{.Model}}</pwg:MakeAndModel>
<pwg:SerialNumber>EXAMPLE0001</pwg:SerialNumber>
<scan:Manufacturer>Example</scan:Manufacturer>
{{if .UUID}}<scan:UUID>{{.UUID}}</scan:UUID>{{end}}
<scan:AdminURI>http://127.0.0.1/</scan:AdminURI>
<scan:Platen><scan:PlatenInputCaps>
<scan:MinWidth>16</scan:MinWidth><scan:MaxWidth>2550</scan:MaxWidth>
<scan:MinHeight>16</scan:MinHeight><scan:MaxHeight>3508</scan:MaxHeight>
{{template "profile" 1200}}
</scan:PlatenInputCaps></scan:Platen>
<scan:Adf>
<scan:AdfSimplexInputCaps>
<scan:MaxWidth>2550</scan:MaxWidth><scan:MaxHeight>4200</scan:MaxHeight>
{{template "profile" 600}}
</scan:AdfSimplexInputCaps>
{{if .Duplex}}<scan:AdfDuplexInputCaps>
<scan:MaxWidth>2550</scan:MaxWidth><scan:MaxHeight>4200</scan:MaxHeight>
{{template "profile" 600}}
</scan:AdfDuplexInputCaps>{{end}}
<scan:FeederCapacity>50</scan:FeederCapacity>
</scan:Adf>
</scan:ScannerCapabilities>
{{define "profile"}}<scan:SettingProfiles><scan:SettingProfile>
<scan:ColorModes><scan:ColorMode>BlackAndWhite1</scan:ColorMode><scan:ColorMode>Grayscale8</scan:ColorMode><scan:ColorMode>RGB24</scan:ColorMode></scan:ColorModes>
<scan:DocumentFormats><pwg:DocumentFormat>image/jpeg</pwg:DocumentFormat><pwg:DocumentFormat>application/pdf</pwg:DocumentFormat><scan:DocumentFormatExt>image/jpeg</scan:DocumentFormatExt></scan:DocumentFormats>
<scan:SupportedResolutions><scan:DiscreteResolutions>
<scan:DiscreteResolution><scan:XResolution>100</scan:XResolution><scan:YResolution>100</scan:YResolution></scan:DiscreteResolution>
<scan:DiscreteResolution><scan:XResolution>200</scan:XResolution><scan:YResolution>200</scan:YResolution></scan:DiscreteResolution>
<scan:DiscreteResolution><scan:XResolution>300</scan:XResolution><scan:YResolution>300</scan:YResolution></scan:DiscreteResolution>
<scan:DiscreteResolution><scan:XResolution>{{.}}</scan:XResolution><scan:YResolution>{{.}}</scan:YResolution></scan:DiscreteResolution>
</scan:DiscreteResolutions></scan:SupportedResolutions>
</scan:SettingProfile></scan:SettingProfiles>{{end}}
`)))

var status = template.Must(template.New("status").Parse(strings.TrimSpace(`
<?xml version="1.0" encoding="UTF-8"?>
<scan:ScannerStatus xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm">
<pwg:Version>2.63</pwg:Version>
<pwg:State>{{.State}}</pwg:State>
{{if .ADF}}<scan:AdfState>{{.ADF}}</scan:AdfState>{{end}}
</scan:ScannerStatus>
`)))
