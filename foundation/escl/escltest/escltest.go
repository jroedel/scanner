// Package escltest is a fake eSCL scanner on loopback, for tests: what
// stands in for a real scanner everywhere a test or a development run would
// otherwise reach one (CLAUDE.md, section 6, "Agents never start a scan on a
// real scanner").
//
// It answers ScannerCapabilities and ScannerStatus, and can be told to be
// busy, asleep, jammed, empty or not a scanner at all. It takes scan jobs
// (docs/05): one page from the glass, or one per sheet loaded in its feeder
// (two with duplex), each an invented JPEG; it can refuse an empty feeder,
// jam part way, make each page wait, and records the settings it was sent
// and the jobs cancelled. Every request is recorded, so a test of something
// read-only can show that nothing started a job.
//
// Everything it says is invented: the model, the UUID and the serial number
// belong to no real scanner (CLAUDE.md, "This repository is public"). Its
// shape follows reconcile-checks' ipptest (v0.1.7).
package escltest

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	caps     []byte // a capabilities document to serve instead of the invented one
	requests []string

	sheets    int          // sheets in the feeder
	jamAfter  int          // pages, from the start of a job, before the feeder jams; 0 never
	notReady  int          // 503s before each page
	blanks    map[int]bool // pages, numbered in each job from 1, given blank; nil, none marked
	tallW     int          // the pixels a page is wide and tall, as a scanner asked for more than the sheet gives; 0, the small default
	tallH     int
	lowInk    map[int]bool // pages given ink near their bottom, in what is below a letter sheet
	settings  []string
	cancelled []string
	jobs      map[string]*job
	nextJob   int
	hellos    int
}

// job is one scan job: the pages still to give.
type job struct {
	pages  int // still to give
	given  int
	waits  int // 503s still to give before the next page
	feeder bool
	duplex bool
}

// New is a fake scanner over plain HTTP.
func New() *Server { return start(httptest.NewServer) }

// NewTLS is a fake scanner over HTTPS, with httptest's own self-signed
// certificate: as a real scanner's, signed by nobody.
func NewTLS() *Server { return start(httptest.NewTLSServer) }

// NewRSAOnly is a fake scanner over HTTPS that speaks only TLS 1.2 with
// RSA key exchange, as HP's OfficeJet Pro 9010 does: Go's usual handshake
// is refused with "handshake failure". Hellos counts the handshakes it was
// offered, refused or not.
func NewRSAOnly() *Server {
	var s *Server

	s = start(func(h http.Handler) *httptest.Server {
		srv := httptest.NewUnstartedServer(h)
		srv.TLS = &tls.Config{
			MaxVersion:   tls.VersionTLS12,
			CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_256_GCM_SHA384},
			GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
				s.mu.Lock()
				s.hellos++
				s.mu.Unlock()

				return nil, nil
			},
		}

		// The refused handshakes are the point; not worth a log line each.
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()

		return srv
	})

	return s
}

// Hellos is how many TLS handshakes it was offered (NewRSAOnly).
func (s *Server) Hellos() int { s.mu.Lock(); defer s.mu.Unlock(); return s.hellos }

func start(serve func(http.Handler) *httptest.Server) *Server {
	s := &Server{state: "Idle", adf: "ScannerAdfEmpty", jobs: map[string]*job{}}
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

// LoadFeeder puts sheets in the feeder: ScannerStatus says it is loaded,
// and a job from the feeder gives one page per sheet, two with duplex.
func (s *Server) LoadFeeder(sheets int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sheets = sheets
	s.adf = "ScannerAdfEmpty"
	if sheets > 0 {
		s.adf = "ScannerAdfLoaded"
	}
}

// JamAfter makes the feeder jam after giving pages pages of a job: the next
// page is answered 500, and ScannerStatus says Stopped and ScannerAdfJam.
func (s *Server) JamAfter(pages int) { s.mu.Lock(); s.jamAfter = pages; s.mu.Unlock() }

// Blanks makes the pages numbered (from 1, in each job) plain paper, and
// marks every other page with a dark bar, as a line of writing: for a test
// of leaving out blank pages. Without it a page is a plain shade.
func (s *Server) Blanks(pages ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.blanks = map[int]bool{}
	for _, n := range pages {
		s.blanks[n] = true
	}
}

// Tall makes its pages width by height pixels, as a scanner asked for a legal
// area gives for a letter sheet (an HP Color LaserJet Pro MFP M479fdw gives
// 612 × 1008 points: white below the sheet's end), with a bar in the middle
// of each page and, on the pages numbered in lowInk, a second near the
// bottom, where a legal sheet's last lines are.
func (s *Server) Tall(width, height int, lowInk ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.tallW, s.tallH, s.lowInk = width, height, map[int]bool{}
	for _, n := range lowInk {
		s.lowInk[n] = true
	}
}

// NotReady makes each page answer 503, "not ready yet", times times before
// it comes, as a feeder pulling the next sheet does.
func (s *Server) NotReady(times int) { s.mu.Lock(); s.notReady = times; s.mu.Unlock() }

// UseCapabilities makes the fake answer ScannerCapabilities with doc, a
// document captured from a real scanner (invented values put in place of its
// address, UUID and serial number first: the repository is public), so that
// what Scanner does with a real scanner's offer is tested and not only with
// the fake's own. What it then scans is still the fake's invented pages.
func (s *Server) UseCapabilities(doc []byte) { s.mu.Lock(); s.caps = doc; s.mu.Unlock() }

// Settings is every ScanSettings document it was sent, as sent.
func (s *Server) Settings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.settings...)
}

// Cancelled is the path of every job cancelled.
func (s *Server) Cancelled() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.cancelled...)
}

// Requests is every request it was sent, as "GET /eSCL/ScannerStatus".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	state, adf, asleep, notESCL, doc := s.state, s.adf, s.asleep, s.notESCL, s.caps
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
	case r.Method == http.MethodPost && r.URL.Path == "/eSCL/ScanJobs":
		s.startJob(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/eSCL/ScanJobs/"):
		s.serveJob(w, r)
		return
	case r.Method != http.MethodGet:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/xml")

	switch r.URL.Path {
	case "/eSCL/ScannerCapabilities":
		if doc != nil {
			w.Write(doc)
			return
		}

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

// startJob takes a job, as a scanner does: 201 and where to collect it, or
// 409 for a feeder with nothing in it.
func (s *Server) startJob(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	settings := string(body)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings = append(s.settings, settings)

	j := &job{feeder: strings.Contains(settings, "<pwg:InputSource>Feeder</pwg:InputSource>")}
	j.duplex = j.feeder && strings.Contains(settings, "<scan:Duplex>true</scan:Duplex>")

	switch {
	case j.feeder && s.sheets == 0:
		http.Error(w, "Conflict", http.StatusConflict)
		return
	case j.feeder && j.duplex:
		j.pages = 2 * s.sheets
	case j.feeder:
		j.pages = s.sheets
	default:
		j.pages = 1
	}

	j.waits = s.notReady
	s.nextJob++
	id := "job-" + strconv.Itoa(s.nextJob)
	s.jobs[id] = j

	// Some scanners name themselves "localhost" in the Location; a client
	// must keep talking to the scanner it reached, so this one does too.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}

	w.Header().Set("Location", scheme+"://localhost/eSCL/ScanJobs/"+id)
	w.WriteHeader(http.StatusCreated)
}

// serveJob answers a job's NextDocument and its cancelling.
func (s *Server) serveJob(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/eSCL/ScanJobs/")
	id, next, _ := strings.Cut(rest, "/")

	s.mu.Lock()
	defer s.mu.Unlock()

	j, ok := s.jobs[id]
	if !ok {
		http.NotFound(w, r)
		return
	}

	switch {
	case r.Method == http.MethodDelete && next == "":
		s.cancelled = append(s.cancelled, r.URL.Path)
		delete(s.jobs, id)
		w.WriteHeader(http.StatusOK)

	case r.Method == http.MethodGet && next == "NextDocument":
		switch {
		case j.waits > 0:
			j.waits--
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		case j.feeder && s.jamAfter > 0 && j.given >= s.jamAfter && j.pages > 0:
			s.state, s.adf = "Stopped", "ScannerAdfJam"
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		case j.pages == 0:
			http.NotFound(w, r)
		default:
			j.pages--
			j.given++
			j.waits = s.notReady

			if j.feeder && (!j.duplex || j.given%2 == 0) {
				s.sheets--
				if s.sheets == 0 {
					s.adf = "ScannerAdfEmpty"
				}
			}

			w.Header().Set("Content-Type", "image/jpeg")
			switch {
			case s.tallW > 0:
				w.Write(sheetOf(s.tallW, s.tallH, uint8(250-10*(j.given%20)), true, s.lowInk[j.given]))
			case s.blanks == nil:
				w.Write(page(j.given, false))
			case s.blanks[j.given]:
				w.Write(blankPage())
			default:
				w.Write(page(j.given, true))
			}
		}

	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// page is an invented page: a small grey sheet, a shade darker for each
// page number, so a test can tell the pages apart and see their order, and,
// marked, a dark bar across its middle. No document, real or made to look
// real, is ever in it.
func page(n int, marked bool) []byte {
	return sheet(uint8(250-10*(n%20)), marked)
}

// blankPage is plain paper.
func blankPage() []byte { return sheet(245, false) }

func sheet(shade uint8, marked bool) []byte { return sheetOf(85, 110, shade, marked, false) }

// sheetOf is a sheet w by h pixels. Marked, it has a dark bar across its
// middle; low, another across its last tenth.
func sheetOf(w, h int, shade uint8, marked, low bool) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))

	bar := func(x, y, centre int) bool {
		return y >= centre-3 && y < centre+3 && x >= w*20/85 && x < w*65/85
	}

	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: shade})
			if (marked && bar(x, y, h/2)) || (low && bar(x, y, h*93/100)) {
				img.SetGray(x, y, color.Gray{Y: 30})
			}
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		panic(fmt.Sprintf("escltest: encoding a page: %v", err))
	}

	return buf.Bytes()
}
