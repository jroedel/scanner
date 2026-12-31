package scanbus_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/escl/escltest"
	"github.com/jroedel/scanner/foundation/ocr"
)

// Every test scans from escltest, the fake scanner on loopback, and never
// from a real one (CLAUDE.md, section 6).

// The two preloaded profiles, as they came: on the default scanner. Most
// tests keep Document's pages as pictures, so that each page can be looked
// at; the PDF has tests of its own (pdfDocument).
var (
	document = func() profilebus.Profile {
		p, _ := profilebus.Default(profilebus.DocumentID)
		p.Output, p.OCR = profilebus.Pictures, false
		return p
	}()
	pdfDocument, _ = profilebus.Default(profilebus.DocumentID)
	image, _       = profilebus.Default(profilebus.ImageID)
)

// on is p on the scanner id.
func on(p profilebus.Profile, id string) profilebus.Profile {
	p.Scanner = id
	return p
}

// at is the minute every test scans in, so that file names are known.
var at = time.Date(2026, 12, 5, 14, 32, 0, 0, time.Local)

// scanners is the added scanners: one, "Office", the fake.
type scanners struct {
	list    []scannerbus.Scanner
	located *scannerbus.Scanner // where Locate finds it; nil, nowhere
}

func (f *scanners) Scanners() ([]scannerbus.Scanner, error) { return f.list, nil }

func (f *scanners) Scanner(id string) (scannerbus.Scanner, error) {
	if i := slices.IndexFunc(f.list, func(s scannerbus.Scanner) bool { return s.ID == id }); i >= 0 {
		return f.list[i], nil
	}

	return scannerbus.Scanner{}, scannerbus.ErrNotFound
}

func (f *scanners) Locate(_ context.Context, id string) (scannerbus.Scanner, error) {
	if f.located == nil {
		return scannerbus.Scanner{}, scannerbus.ErrNotFound
	}

	return *f.located, nil
}

func office(url string) scannerbus.Scanner {
	return scannerbus.Scanner{ID: "office", Name: "Office", UUID: escltest.UUID, URL: url, Default: true}
}

// gated holds each page until the test lets it through, so that a test can
// act while a scan is running.
type gated struct {
	scanbus.ESCL
	gate chan struct{}
}

func (g gated) NextPage(ctx context.Context, j escl.Job, w io.Writer) (string, error) {
	select {
	case <-g.gate:
	case <-ctx.Done():
		return "", ctx.Err()
	}

	return g.ESCL.NextPage(ctx, j, w)
}

// refusing answers "busy" to the first refusals jobs, as a scanner asleep
// does until asking has woken it.
type refusing struct {
	scanbus.ESCL
	refusals atomic.Int32
	tries    atomic.Int32
}

func (r *refusing) Start(ctx context.Context, s escl.Scanner, set escl.Settings) (escl.Job, error) {
	if r.tries.Add(1) <= r.refusals.Load() {
		return escl.Job{}, escl.Busy{URL: s.URL}
	}

	return r.ESCL.Start(ctx, s, set)
}

type harness struct {
	fake   *escltest.Server
	bus    *scanbus.Business
	folder string
	held   *atomic.Int32
	list   *scanners
}

// setup is a scanbus on the fake scanner; wrap, when given, stands between
// them.
func setup(t *testing.T, wrap func(scanbus.ESCL) scanbus.ESCL) harness {
	t.Helper()

	return setupOCR(t, wrap, func(context.Context) (ocr.Tesseract, error) { return ocr.Tesseract{}, ocr.ErrNotInstalled })
}

// setupOCR is setup with find as the way to Tesseract.
func setupOCR(t *testing.T, wrap func(scanbus.ESCL) scanbus.ESCL, find func(context.Context) (ocr.Tesseract, error)) harness {
	t.Helper()

	fake := escltest.New()
	t.Cleanup(fake.Close)

	var e scanbus.ESCL = &escl.Client{Wait: time.Millisecond}
	if wrap != nil {
		e = wrap(e)
	}

	h := harness{fake: fake, folder: t.TempDir(), held: new(atomic.Int32)}
	h.list = &scanners{list: []scannerbus.Scanner{office(fake.URL)}}

	h.bus = scanbus.New(scanbus.Config{
		Scanners: h.list,
		ESCL:     e,
		Folder:   h.folder,
		Hold: func() func() {
			h.held.Add(1)

			var once sync.Once
			return func() { once.Do(func() { h.held.Add(-1) }) }
		},
		Now:  func() time.Time { return at },
		Wake: time.Millisecond,

		// No Tesseract unless a test asks for one (setupOCR): what each
		// test gets doesn't depend on the computer it runs on.
		OCR: find,
	})

	return h
}

// wait is the scan once it is over and everything it held is let go.
func (h harness) wait(t *testing.T, id string) scanbus.Scan {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := h.bus.Scan(id)
		if err != nil {
			t.Fatal(err)
		}

		if s.State != scanbus.Scanning && !h.bus.Busy() && h.held.Load() == 0 {
			return s
		}

		if time.Now().After(deadline) {
			t.Fatalf("the scan is still %s with %d pages", s.State, s.Pages)
		}

		time.Sleep(time.Millisecond)
	}
}

// files is every name in the folder, temporary ones included.
func (h harness) files(t *testing.T) []string {
	t.Helper()

	entries, err := os.ReadDir(h.folder)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}

	return names
}

func bases(paths []string) []string {
	var out []string
	for _, p := range paths {
		out = append(out, filepath.Base(p))
	}

	return out
}

func invalid(t *testing.T, err error, want string) {
	t.Helper()

	inv, ok := errors.AsType[scanbus.Invalid](err)
	if !ok {
		t.Fatalf("got %v, want a sentence containing %q", err, want)
	}

	if !strings.Contains(inv.Sentence, want) {
		t.Fatalf("got %q, want it to contain %q", inv.Sentence, want)
	}
}

func TestImageScansOnePageFromTheGlass(t *testing.T) {
	h := setup(t, nil)

	started, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	if started.State != scanbus.Scanning || started.Scanner != "Office" || started.Profile != "Image" {
		t.Fatalf("started: %+v", started)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Pages != 1 || s.Problem != "" {
		t.Fatalf("over: %+v", s)
	}

	// The fake's glass offers 100, 200, 300 and 1200 dpi: 300 is the
	// nearest to Image's 600, and the scan says so.
	if want := []string{"Scanned at 300 dpi: this scanner offers no 600."}; !slices.Equal(s.Notes, want) {
		t.Fatalf("notes %q, want %q", s.Notes, want)
	}

	if got, want := bases(s.Files), []string{"2026-12-05 14.32 Image.jpg"}; !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}

	if got := h.files(t); len(got) != 1 {
		t.Fatalf("the folder holds %q: a temporary file was left", got)
	}

	set := h.fake.Settings()[0]
	for _, want := range []string{"<pwg:InputSource>Platen</pwg:InputSource>", "<scan:ColorMode>RGB24</scan:ColorMode>",
		"<scan:XResolution>300</scan:XResolution>", "<scan:Intent>Photo</scan:Intent>"} {
		if !strings.Contains(set, want) {
			t.Errorf("the job's settings lack %s:\n%s", want, set)
		}
	}
}

func TestDocumentScansBothSidesOfEverySheetInOrder(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(2)

	started, err := h.bus.Start(t.Context(), on(document, "office"))
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Pages != 4 {
		t.Fatalf("over: %+v", s)
	}

	want := []string{
		"2026-12-05 14.32 Document-1.jpg", "2026-12-05 14.32 Document-2.jpg",
		"2026-12-05 14.32 Document-3.jpg", "2026-12-05 14.32 Document-4.jpg",
	}
	if got := bases(s.Files); !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}

	// The fake's pages are a shade darker each, so files in the wrong order
	// would not be four different pages in a row.
	var seen []string
	for _, f := range s.Files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}

		if slices.Contains(seen, string(b)) {
			t.Fatalf("%s is the same page as one before it", filepath.Base(f))
		}

		seen = append(seen, string(b))
	}

	set := h.fake.Settings()[0]
	for _, want := range []string{"<pwg:InputSource>Feeder</pwg:InputSource>", "<scan:Duplex>true</scan:Duplex>",
		"<scan:ColorMode>Grayscale8</scan:ColorMode>", "<scan:XResolution>300</scan:XResolution>"} {
		if !strings.Contains(set, want) {
			t.Errorf("the job's settings lack %s:\n%s", want, set)
		}
	}
}

func TestAOneSidedFeederScansTheFrontsAndSaysSo(t *testing.T) {
	h := setup(t, nil)
	h.fake.SimplexOnly()
	h.fake.LoadFeeder(2)

	started, err := h.bus.Start(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 2 {
		t.Fatalf("over: %+v", s)
	}

	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "one side only") {
		t.Fatalf("notes %q", s.Notes)
	}
}

func TestAnEmptyFeederIsSaidBeforeAnyJob(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(0)

	_, err := h.bus.Start(t.Context(), document)
	invalid(t, err, "The feeder is empty. Put the pages in Office's feeder, then press Scan again.")

	if slices.Contains(h.fake.Requests(), "POST /eSCL/ScanJobs") {
		t.Fatal("a job was sent to a scanner with nothing in its feeder")
	}

	if h.bus.Busy() || h.held.Load() != 0 {
		t.Fatal("a refused scan still holds the scanner or the program")
	}

	if len(h.bus.Recent()) != 0 {
		t.Fatal("a refused scan is listed as a scan")
	}
}

func TestAScannerAsleepIsAskedAgainUntilItWakes(t *testing.T) {
	var r *refusing
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { r = &refusing{ESCL: e}; return r })

	r.refusals.Store(2)

	started, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	if s := h.wait(t, started.ID); s.State != scanbus.Done {
		t.Fatalf("over: %+v", s)
	}

	if got := r.tries.Load(); got != 3 {
		t.Fatalf("asked %d times, want 3", got)
	}
}

func TestAScannerThatStaysBusyIsSaidToBe(t *testing.T) {
	var r *refusing
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { r = &refusing{ESCL: e}; return r })

	r.refusals.Store(100)

	_, err := h.bus.Start(t.Context(), image)
	invalid(t, err, "Office is busy: someone may be using it at its panel. Press Scan again when it's free.")

	if got := r.tries.Load(); got != 3 {
		t.Fatalf("asked %d times, want 3", got)
	}

	if h.bus.Busy() || h.held.Load() != 0 {
		t.Fatal("a refused scan still holds the scanner or the program")
	}
}

func TestAJamKeepsThePagesThatCameAndSaysWhere(t *testing.T) {
	h := setup(t, nil)
	h.fake.SimplexOnly()
	h.fake.LoadFeeder(5)
	h.fake.JamAfter(2)

	started, err := h.bus.Start(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Failed || s.Pages != 2 {
		t.Fatalf("over: %+v", s)
	}

	want := "Paper jammed in the feeder after page 2. Clear it, put the rest of the pages in, and press Scan again. The 2 pages that came before it are saved."
	if s.Problem != want {
		t.Fatalf("problem %q, want %q", s.Problem, want)
	}

	if got := bases(s.Files); !slices.Equal(got, []string{"2026-12-05 14.32 Document-1.jpg", "2026-12-05 14.32 Document-2.jpg"}) {
		t.Fatalf("files %q", got)
	}

	if got := h.files(t); len(got) != 2 {
		t.Fatalf("the folder holds %q", got)
	}

	if len(h.fake.Cancelled()) != 1 {
		t.Fatal("the stopped job was not cancelled on the scanner")
	}
}

func TestCancelKeepsNothingAndStopsTheScanner(t *testing.T) {
	var g gated
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { g = gated{ESCL: e, gate: make(chan struct{})}; return g })
	h.fake.LoadFeeder(3)

	started, err := h.bus.Start(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}

	g.gate <- struct{}{} // one page comes

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if s, _ := h.bus.Scan(started.ID); s.Pages == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the first page never came")
		}
	}

	if !h.bus.Busy() || h.held.Load() != 1 {
		t.Fatal("a running scan doesn't hold the scanner and the program")
	}

	if err := h.bus.Cancel(started.ID); err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Cancelled || len(s.Files) != 0 || s.Problem != "" {
		t.Fatalf("over: %+v", s)
	}

	if got := h.files(t); len(got) != 0 {
		t.Fatalf("a cancelled scan left %q", got)
	}

	if got := h.fake.Cancelled(); len(got) != 1 {
		t.Fatalf("cancelled on the scanner: %q", got)
	}
}

func TestOneScanAtATimeOnAScanner(t *testing.T) {
	var g gated
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { g = gated{ESCL: e, gate: make(chan struct{})}; return g })
	h.fake.LoadFeeder(1)

	first, err := h.bus.Start(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}

	_, err = h.bus.Start(t.Context(), image)
	invalid(t, err, "Office is already scanning (Document). Wait for it to finish, or cancel it.")

	h.bus.Cancel(first.ID)
	h.wait(t, first.ID)

	// Over, the scanner is free again.
	second, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	close(g.gate) // the page, and the asking after it that finds no more
	if s := h.wait(t, second.ID); s.State != scanbus.Done {
		t.Fatalf("over: %+v", s)
	}
}

// Again is on the scanner the first scan used, whatever is the default now,
// and on a scan still running it starts nothing.
func TestAgainKeepsTheScannerAndNeverDoubles(t *testing.T) {
	var g gated
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { g = gated{ESCL: e, gate: make(chan struct{})}; return g })

	first, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	if same, err := h.bus.Again(t.Context(), first.ID); err != nil || same.ID != first.ID {
		t.Fatalf("again while it runs: %+v, %v", same, err)
	}

	close(g.gate)
	h.wait(t, first.ID)

	// Another scanner is the default now.
	h.list.list[0].Default = false
	h.list.list = append(h.list.list, scannerbus.Scanner{ID: "hall", Name: "Hall", URL: "http://192.0.2.1", Default: true})

	second, err := h.bus.Again(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}

	if second.ID == first.ID || second.Scanner != "Office" || second.Profile != "Image" {
		t.Fatalf("again: %+v", second)
	}

	if s := h.wait(t, second.ID); s.State != scanbus.Done {
		t.Fatalf("over: %+v", s)
	}

	if _, err := h.bus.Again(t.Context(), "nowhere"); !errors.Is(err, scanbus.ErrNotFound) {
		t.Fatalf("a scan never made: %v", err)
	}
}

// Two presses of Scan again are one scan, and both are given it.
func TestAgainPressedTwiceStartsOneScan(t *testing.T) {
	var g gated
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { g = gated{ESCL: e, gate: make(chan struct{})}; return g })

	first, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	g.gate <- struct{}{} // the page
	g.gate <- struct{}{} // and that there are no more
	h.wait(t, first.ID)

	var (
		wg  sync.WaitGroup
		got [2]scanbus.Scan
		bad [2]error
	)
	for i := range got {
		wg.Go(func() { got[i], bad[i] = h.bus.Again(t.Context(), first.ID) })
	}
	wg.Wait()

	if bad[0] != nil || bad[1] != nil || got[0].ID != got[1].ID || got[0].ID == first.ID {
		t.Fatalf("two presses: %+v, %v", got, bad)
	}

	close(g.gate)
	h.wait(t, got[0].ID)

	// That one over, the next press is a new scan.
	third, err := h.bus.Again(t.Context(), first.ID)
	if err != nil || third.ID == got[0].ID {
		t.Fatalf("a later press: %+v, %v", third, err)
	}

	h.wait(t, third.ID)
}

// A scanner removed since is said in words that help on a scan's page, and
// kept for it until the next press.
func TestAgainOnAScannerRemoved(t *testing.T) {
	h := setup(t, nil)

	first, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	h.wait(t, first.ID)

	added := h.list.list
	h.list.list = nil

	const want = "The scanner this scan used isn't added any more. Press Scan something else, and choose another there."

	_, err = h.bus.Again(t.Context(), first.ID)
	invalid(t, err, want)

	if s, _ := h.bus.Scan(first.ID); s.Refused != want {
		t.Fatalf("kept %q", s.Refused)
	}

	h.list.list = added

	second, err := h.bus.Again(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}

	h.wait(t, second.ID)

	if s, _ := h.bus.Scan(first.ID); s.Refused != "" {
		t.Fatalf("still kept %q", s.Refused)
	}
}

// cancelling tells a test when a job is cancelled on the scanner.
type cancelling struct {
	scanbus.ESCL
	cancelled func()
}

func (c cancelling) Cancel(ctx context.Context, j escl.Job) error {
	c.cancelled()
	return c.ESCL.Cancel(ctx, j)
}

// A scan whose folder can't be made isn't said to be over, which offers Scan
// again, while its job is still being cancelled on the scanner.
func TestAFolderThatCannotBeMadeIsSaidOnceTheScannerIsFree(t *testing.T) {
	var h harness

	states := make(chan scanbus.State, 1)
	h = setup(t, func(e scanbus.ESCL) scanbus.ESCL {
		return cancelling{ESCL: e, cancelled: func() { states <- h.bus.Recent()[0].State }}
	})

	file := filepath.Join(h.folder, "a file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	p := image
	p.Folder = filepath.Join(file, "scans")

	started, err := h.bus.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}

	if s := h.wait(t, started.ID); s.State != scanbus.Failed {
		t.Fatalf("over: %+v", s)
	}

	if st := <-states; st != scanbus.Scanning {
		t.Errorf("the scan was %s before its job was cancelled", st)
	}
}

func TestASecondScanInTheSameMinuteDoesNotReplaceTheFirst(t *testing.T) {
	h := setup(t, nil)

	var got []string
	for range 3 {
		started, err := h.bus.Start(t.Context(), image)
		if err != nil {
			t.Fatal(err)
		}

		got = append(got, bases(h.wait(t, started.ID).Files)...)
	}

	want := []string{"2026-12-05 14.32 Image.jpg", "2026-12-05 14.32 Image (2).jpg", "2026-12-05 14.32 Image (3).jpg"}
	if !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}

	// Newest first.
	recent := h.bus.Recent()
	if len(recent) != 3 || bases(recent[0].Files)[0] != want[2] {
		t.Fatalf("recent: %+v", recent)
	}
}

func TestAFileAlreadyThereIsNotWrittenOver(t *testing.T) {
	h := setup(t, nil)

	// Someone's own file, with the name the scan would take.
	mine := filepath.Join(h.folder, "2026-12-05 14.32 Image.jpg")
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	started, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	if got := bases(h.wait(t, started.ID).Files); !slices.Equal(got, []string{"2026-12-05 14.32 Image (2).jpg"}) {
		t.Fatalf("files %q", got)
	}

	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Fatal("the file already there was changed")
	}
}

func TestAScannerThatMovedIsLookedForByItsUUID(t *testing.T) {
	h := setup(t, nil)

	moved := office(h.fake.URL)
	h.list.list[0].URL = "http://127.0.0.1:1/eSCL" // where it was: nothing answers
	h.list.located = &moved

	started, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	if s := h.wait(t, started.ID); s.State != scanbus.Done {
		t.Fatalf("over: %+v", s)
	}
}

func TestAScannerNowhereIsSaidToBeUnreachable(t *testing.T) {
	h := setup(t, nil)
	h.list.list[0].URL = "http://127.0.0.1:1/eSCL"

	_, err := h.bus.Start(t.Context(), image)
	invalid(t, err, "Office can't be reached. Check that it is on and on the network, then press Scan again.")
}

func TestNoScannerAddedSaysWhereToAddOne(t *testing.T) {
	h := setup(t, nil)
	h.list.list = nil

	_, err := h.bus.Start(t.Context(), image)
	invalid(t, err, "No scanner is added yet. Add one in Scanners")

	_, err = h.bus.Start(t.Context(), on(image, "office"))
	invalid(t, err, "The scanner this profile uses isn't added any more.")
}

func TestAnUnknownScanIsNotFound(t *testing.T) {
	h := setup(t, nil)

	if _, err := h.bus.Scan("nope"); !errors.Is(err, scanbus.ErrNotFound) {
		t.Fatalf("Scan: %v", err)
	}

	if err := h.bus.Cancel("nope"); !errors.Is(err, scanbus.ErrNotFound) {
		t.Fatalf("Cancel: %v", err)
	}
}

// A profile that names a folder scans into it, and one that names a scanner
// scans on it rather than on the default.
func TestAProfileChoosesItsScannerAndItsFolder(t *testing.T) {
	h := setup(t, nil)

	other := escltest.New()
	t.Cleanup(other.Close)

	h.list.list = append(h.list.list, scannerbus.Scanner{ID: "flatbed", Name: "Flatbed", UUID: escltest.UUID, URL: other.URL})

	p := on(image, "flatbed")
	p.Folder = filepath.Join(t.TempDir(), "Pictures", "Scans")

	started, err := h.bus.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Scanner != "Flatbed" || s.Folder != p.Folder {
		t.Fatalf("over: %+v", s)
	}

	if len(s.Files) != 1 || filepath.Dir(s.Files[0]) != p.Folder {
		t.Fatalf("files %q, want them in %s", s.Files, p.Folder)
	}

	if len(other.Settings()) != 1 || len(h.fake.Settings()) != 0 {
		t.Fatal("the scan went to the default scanner, not the one the profile names")
	}

	if got := h.files(t); len(got) != 0 {
		t.Fatalf("the scans folder got %q", got)
	}
}

// --- the PDF ----------------------------------------------------------------------

// fakeTesseract is a script standing in for Tesseract that runs body, with
// English and Spanish installed.
func fakeTesseract(t *testing.T, body string) func(context.Context) (ocr.Tesseract, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "tesseract")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	return func(context.Context) (ocr.Tesseract, error) {
		return ocr.Tesseract{Path: path, Version: "5.5.0", Languages: []string{"eng", "spa"}}, nil
	}
}

// pdfPages is how many pages the PDF at path has.
func pdfPages(t *testing.T, path string) int {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(b), "%PDF-") {
		t.Fatalf("%s isn't a PDF: %v", filepath.Base(path), err)
	}

	m := regexp.MustCompile(`/Count (\d+)`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("%s has no page count", filepath.Base(path))
	}

	n, _ := strconv.Atoi(m[1])

	return n
}

// Without Tesseract, Document still makes one PDF of every page, says why
// it can't be searched, and keeps no pictures.
func TestDocumentMakesOnePDFEvenWithoutTesseract(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(2)

	started, err := h.bus.Start(t.Context(), pdfDocument)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || s.Pages != 4 {
		t.Fatalf("over: %+v", s)
	}

	if got := bases(s.Files); !slices.Equal(got, []string{"2026-12-05 14.32 Document.pdf"}) {
		t.Fatalf("files %q", got)
	}

	if n := pdfPages(t, s.Files[0]); n != 4 {
		t.Fatalf("the PDF has %d pages, want 4", n)
	}

	if !slices.ContainsFunc(s.Notes, func(n string) bool { return strings.HasPrefix(n, "Tesseract isn't installed") }) {
		t.Errorf("notes %q", s.Notes)
	}

	if got := h.files(t); len(got) != 1 {
		t.Fatalf("the folder holds %q: pictures or temporary files were left", got)
	}
}

// With Tesseract, the PDF is Tesseract's, read in the profile's languages it
// has; the missing one is said.
func TestDocumentIsReadInTheLanguagesTesseractHas(t *testing.T) {
	// The fake writes a PDF where it is told to and records what it was
	// asked: the list of pages, and the languages and resolution.
	log := filepath.Join(t.TempDir(), "asked")
	h := setupOCR(t, nil, fakeTesseract(t, `echo "$@" > `+log+`; printf '%%PDF-1.5 fake /Count 2' > "$2.pdf"`))
	h.fake.SimplexOnly()
	h.fake.LoadFeeder(2)

	started, err := h.bus.Start(t.Context(), pdfDocument)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 1 || pdfPages(t, s.Files[0]) != 2 {
		t.Fatalf("over: %+v", s)
	}

	asked, _ := os.ReadFile(log)
	if !strings.Contains(string(asked), "-l eng+spa --dpi 300 pdf") {
		t.Errorf("Tesseract was asked %q", asked)
	}

	want := "Tesseract can't read German yet, so the PDF was read in English and Spanish only. Settings says how to add it."
	if !slices.Contains(s.Notes, want) {
		t.Errorf("notes %q, want %q", s.Notes, want)
	}

	if got := h.files(t); len(got) != 1 {
		t.Fatalf("the folder holds %q", got)
	}
}

// Tesseract failing still leaves a PDF, without text, and says why.
func TestATesseractThatFailsStillLeavesAPDF(t *testing.T) {
	h := setupOCR(t, nil, fakeTesseract(t, `echo "Error opening data file" >&2; exit 1`))
	h.fake.LoadFeeder(1)

	started, err := h.bus.Start(t.Context(), pdfDocument)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 1 || pdfPages(t, s.Files[0]) != 2 {
		t.Fatalf("over: %+v", s)
	}

	if !slices.ContainsFunc(s.Notes, func(n string) bool {
		return strings.Contains(n, "couldn't make the PDF searchable") && strings.Contains(n, "Error opening data file")
	}) {
		t.Errorf("notes %q", s.Notes)
	}
}

// Cancel while the PDF is being read stops Tesseract and keeps nothing.
func TestCancelWhileReadingKeepsNothing(t *testing.T) {
	h := setupOCR(t, nil, fakeTesseract(t, `exec sleep 30`))
	h.fake.LoadFeeder(1)

	started, err := h.bus.Start(t.Context(), pdfDocument)
	if err != nil {
		t.Fatal(err)
	}

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if s, _ := h.bus.Scan(started.ID); s.Step == scanbus.Reading {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the scan never got to reading")
		}
	}

	time.Sleep(50 * time.Millisecond) // Tesseract started
	h.bus.Cancel(started.ID)

	s := h.wait(t, started.ID)
	if s.State != scanbus.Cancelled || len(s.Files) != 0 {
		t.Fatalf("over: %+v", s)
	}

	if got := h.files(t); len(got) != 0 {
		t.Fatalf("a cancelled scan left %q", got)
	}
}

// A jam keeps the pages that came as the profile makes them: a PDF.
func TestAJamKeepsThePagesThatCameAsAPDF(t *testing.T) {
	h := setup(t, nil)
	h.fake.SimplexOnly()
	h.fake.LoadFeeder(5)
	h.fake.JamAfter(2)

	started, err := h.bus.Start(t.Context(), pdfDocument)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Failed || len(s.Files) != 1 || pdfPages(t, s.Files[0]) != 2 || !strings.Contains(s.Problem, "after page 2") {
		t.Fatalf("over: %+v", s)
	}
}

// The real Tesseract, where it is installed with English (CI installs it).
func TestTheRealTesseractMakesTheScanAPDF(t *testing.T) {
	tess, err := ocr.Find(t.Context())
	if err != nil || !tess.Has("eng") {
		t.Skip("Tesseract with English isn't installed here:", err)
	}

	h := setupOCR(t, nil, ocr.Find)
	h.fake.SimplexOnly()
	h.fake.LoadFeeder(2)

	p := pdfDocument
	p.Languages = []string{"eng"}

	started, err := h.bus.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}

	s := h.wait(t, started.ID)
	if s.State != scanbus.Done || len(s.Files) != 1 || pdfPages(t, s.Files[0]) != 2 || len(s.Notes) > 1 {
		t.Fatalf("over: %+v", s)
	}
}
