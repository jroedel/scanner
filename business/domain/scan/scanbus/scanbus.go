// Package scanbus is a scan (docs/05-scanning.md): one button pressed, a
// scanner and a preset, pages coming in one by one, and the files they make
// in the scans folder.
//
// A scan is a profile (business/domain/profile) applied to the scanner it
// names, or to the default scanner, into the folder it names, or the scans
// folder.
//
// A scan is started by Start and runs in the background, so that the page
// can show its pages arriving and offer Cancel; Scan says where it is.
// Pages are written to temporary files beside their final names and given
// those names only when the scan is over: a scan cancelled keeps nothing
// (docs/05, "Progress and cancel"); one that stopped half way, at a jam,
// keeps the pages that came, and says how many.
//
// While a scan runs, the program is held open (Config.Hold): it doesn't
// close for being idle, and doesn't restart into an update, until the scan
// is over (docs/03, docs/08 step 3).
//
// Names (docs/07, "Folders and names"): the date and time and the profile,
// "2026-12-05 14.32 Document.jpg", or with "-1", "-2" for several pages;
// never over an existing file, a second scan in the same minute getting
// " (2)".
package scanbus

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	picture "image"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
	"github.com/jroedel/scanner/foundation/blank"
	"github.com/jroedel/scanner/foundation/crop"
	"github.com/jroedel/scanner/foundation/escl"
	"github.com/jroedel/scanner/foundation/ocr"
	"github.com/jroedel/scanner/foundation/pdf"
)

// Scanners is the part of scannerbus a scan uses.
type Scanners interface {
	Scanners() ([]scannerbus.Scanner, error)
	Scanner(id string) (scannerbus.Scanner, error)
	Locate(ctx context.Context, id string) (scannerbus.Scanner, error)
}

// ESCL is the part of foundation/escl a scan uses.
type ESCL interface {
	Capabilities(ctx context.Context, s escl.Scanner) (escl.Capabilities, error)
	Status(ctx context.Context, s escl.Scanner) (escl.Status, error)
	Start(ctx context.Context, s escl.Scanner, set escl.Settings) (escl.Job, error)
	NextPage(ctx context.Context, j escl.Job, w io.Writer) (string, error)
	Cancel(ctx context.Context, j escl.Job) error
}

// Config is what a scan needs.
type Config struct {
	Scanners Scanners
	ESCL     ESCL

	// Folder is where scans are saved when their profile names no folder of
	// its own: ~/Documents/Scans, or a development config's own
	// (cmd/scanner).
	Folder string

	// Hold keeps the program open while a scan runs, and returns what lets
	// it go (presence.Tracker.Hold). Nil holds nothing (tests).
	Hold func() (release func())

	Log *slog.Logger
	Now func() time.Time

	// OCR finds Tesseract (foundation/ocr), for a profile whose PDF is
	// read. Nil is ocr.Find; the tests give one that says it isn't there.
	OCR func(ctx context.Context) (ocr.Tesseract, error)

	// Wake is how long to wait before asking a scanner again that answered
	// "busy" to a new job: asleep, usually, and asking wakes it. Zero is
	// three seconds; the tests make it short.
	Wake time.Duration
}

// Invalid is a scan refused before it started, with a sentence that says
// what to do.
type Invalid struct{ Sentence string }

func (e Invalid) Error() string { return e.Sentence }

// ErrNotFound is a scan ID that names no scan this run of the program made.
var ErrNotFound = errors.New("there is no such scan")

// State is where a scan is.
type State string

const (
	Scanning  State = "scanning"
	Done      State = "done"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Step is what a scan still running is doing.
type Step string

const (
	Collecting Step = ""           // the pages coming
	Checking   Step = "checking"   // looking for blank pages to leave out
	Reading    Step = "reading"    // Tesseract making the PDF searchable
	Assembling Step = "assembling" // the pages going into a PDF
)

// Scan is one scan, as the page shows it.
type Scan struct {
	ID      string
	Profile string // its name: "Document"
	Scanner string // the scanner's name
	Folder  string // where its files go

	// Settings is what it was started with, for Again: the form's, which
	// may differ from the saved profile's, on the scanner it really used,
	// so that a default changed since doesn't send the repeat elsewhere.
	Settings profilebus.Profile

	State   State
	Step    Step     // while scanning: what it is doing
	Pages   int      // received so far
	Files   []string // the files made, once it is over
	Problem string   // why it failed, in a sentence
	Notes   []string // where it differed from the preset
	Refused string   // why the last Again didn't start, in a sentence

	Started, Finished time.Time
}

// Business is the rules.
type Business struct {
	cfg Config

	mu      sync.Mutex
	scans   map[string]*running
	recent  []string          // scan IDs, newest last
	busyFor map[string]string // scanner ID → the scan running on it
}

type running struct {
	scan   Scan
	cancel context.CancelFunc
	repeat *repeat // the last Again, nil before the first
}

// repeat is one Again. done is closed once the scanner has accepted the job
// or refused it; id and err are set by then, and not read before.
type repeat struct {
	done chan struct{}
	id   string
	err  error
}

// keep is how many scans the program remembers, for the Scan page's "last
// scans". In memory: they are files in the folder, which is the record.
const keep = 10

// New makes one.
func New(cfg Config) *Business {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}

	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	if cfg.OCR == nil {
		cfg.OCR = ocr.Find
	}

	if cfg.Wake <= 0 {
		cfg.Wake = 3 * time.Second
	}

	return &Business{cfg: cfg, scans: map[string]*running{}, busyFor: map[string]string{}}
}

// startWithin bounds everything before the first page: asking the scanner
// what it offers, whether its feeder is loaded, and starting the job,
// waking it if need be. The page that pressed the button waits for it, so
// it stays well inside the server's 30-second write timeout
// (foundation/web): a scanner that takes longer is said to be unreachable,
// rather than the page being cut off with no answer at all.
const startWithin = 20 * time.Second

// Start begins a scan with profile p, on the scanner it names, or on the
// default scanner when it names none. It returns once the scanner has
// accepted the job, or with why it didn't; the pages then come in the
// background. ctx is the program's own, not the request's: a scan outlives
// the page that started it.
func (b *Business) Start(ctx context.Context, p profilebus.Profile) (Scan, error) {
	s, err := b.scanner(p.Scanner)
	if err != nil {
		return Scan{}, err
	}

	b.mu.Lock()
	if other, busy := b.busyFor[s.ID]; busy {
		// other is "starting" while the first press is still waiting for
		// the scanner to accept its job; there is no scan to name yet.
		what := ""
		if r, ok := b.scans[other]; ok {
			what = " (" + r.scan.Profile + ")"
		}

		b.mu.Unlock()

		return Scan{}, Invalid{s.Name + " is already scanning" + what + ". Wait for it to finish, or cancel it."}
	}
	b.busyFor[s.ID] = "starting"
	b.mu.Unlock()

	release := func() {}
	if b.cfg.Hold != nil {
		release = b.cfg.Hold()
	}

	unbusy := func() {
		b.mu.Lock()
		delete(b.busyFor, s.ID)
		b.mu.Unlock()
		release()
	}

	startCtx, cancelStart := context.WithTimeout(ctx, startWithin)
	defer cancelStart()

	s, set, notes, job, err := b.begin(startCtx, s, p)
	if err != nil {
		unbusy()
		return Scan{}, err
	}

	settings := p
	settings.Scanner = s.ID
	settings.Languages = slices.Clone(p.Languages)

	runCtx, cancel := context.WithCancel(ctx)
	r := &running{
		scan: Scan{
			ID: strings.ToLower(rand.Text()[:10]), Profile: p.Name, Scanner: s.Name, Folder: cmp.Or(p.Folder, b.cfg.Folder),
			Settings: settings, State: Scanning, Notes: notes, Started: b.cfg.Now(),
		},
		cancel: cancel,
	}

	b.mu.Lock()
	b.scans[r.scan.ID] = r
	b.busyFor[s.ID] = r.scan.ID
	b.recent = append(b.recent, r.scan.ID)
	b.forget()
	snapshot := r.scan
	b.mu.Unlock()

	b.cfg.Log.Info("scanning", "scan", r.scan.ID, "profile", p.ID, "scanner", s.Name,
		"source", set.Source, "duplex", set.Duplex, "mode", set.ColorMode, "dpi", set.Resolution)

	go func() {
		defer unbusy()
		defer cancel()

		b.collect(runCtx, r, job, p, set.Resolution)
	}()

	return snapshot, nil
}

// Again starts a new scan with exactly the settings scan id was started
// with, however that one ended, and even if its profile was changed or
// deleted since: the next page on the glass, or the next pile in the feeder.
// It makes files of its own; the first scan's are left as they are.
//
// Pressed twice, it starts one scan and gives both presses that one: the
// browser shows only the second press's answer, and "already scanning" would
// hide the scan the first had started. Pressed on a scan still running (a
// page left open in another tab), it starts nothing and gives that scan.
//
// A refusal is kept on the scan (Refused), for its page to show.
func (b *Business) Again(ctx context.Context, id string) (Scan, error) {
	b.mu.Lock()

	r, ok := b.scans[id]
	if !ok {
		b.mu.Unlock()
		return Scan{}, ErrNotFound
	}

	if r.scan.State == Scanning {
		b.mu.Unlock()
		return b.Scan(id)
	}

	if rep := r.repeat; rep != nil && b.going(rep) {
		b.mu.Unlock()
		<-rep.done

		if rep.err != nil {
			return Scan{}, rep.err
		}

		return b.Scan(rep.id)
	}

	rep := &repeat{done: make(chan struct{})}
	r.repeat = rep
	r.scan.Refused = ""
	settings := r.scan.Settings
	b.mu.Unlock()

	defer close(rep.done)

	s, err := b.startAgain(ctx, settings)
	rep.id, rep.err = s.ID, err

	if err != nil {
		sentence := "Scanner couldn't start the scan: " + err.Error()
		if inv, ok := errors.AsType[Invalid](err); ok {
			sentence = inv.Sentence
		}

		b.update(r, func(s *Scan) { s.Refused = sentence })
	}

	return s, err
}

// going reports whether a repeat is starting, or its scan running. b.mu is
// held.
func (b *Business) going(rep *repeat) bool {
	select {
	case <-rep.done:
	default:
		return true
	}

	r, ok := b.scans[rep.id]

	return ok && r.scan.State == Scanning
}

// startAgain is Start for a repeat, whose scanner no profile can change: one
// removed since is said in words that help here.
func (b *Business) startAgain(ctx context.Context, p profilebus.Profile) (Scan, error) {
	if _, err := b.cfg.Scanners.Scanner(p.Scanner); errors.Is(err, scannerbus.ErrNotFound) {
		return Scan{}, Invalid{"The scanner this scan used isn't added any more. Press Scan something else, and choose another there."}
	}

	return b.Start(ctx, p)
}

// scanner is the scanner asked for, or the default.
func (b *Business) scanner(id string) (scannerbus.Scanner, error) {
	if id != "" {
		s, err := b.cfg.Scanners.Scanner(id)
		if errors.Is(err, scannerbus.ErrNotFound) {
			return s, Invalid{"The scanner this profile uses isn't added any more. Choose another for it in Profiles."}
		}

		return s, err
	}

	list, err := b.cfg.Scanners.Scanners()
	if err != nil {
		return scannerbus.Scanner{}, err
	}

	if i := slices.IndexFunc(list, func(s scannerbus.Scanner) bool { return s.Default }); i >= 0 {
		return list[i], nil
	}

	return scannerbus.Scanner{}, Invalid{"No scanner is added yet. Add one in Scanners, then press the button again."}
}

// begin asks the scanner what it offers, checks its feeder, and starts the
// job: everything a person waits for before the first page.
func (b *Business) begin(ctx context.Context, s scannerbus.Scanner, p profilebus.Profile) (scannerbus.Scanner, escl.Settings, []string, escl.Job, error) {
	caps, err := b.cfg.ESCL.Capabilities(ctx, s.ESCL())

	// Not where it was: look for it on the network by its UUID, once
	// (docs/04, "Knowing one again"), before giving up.
	if isA[escl.Unreachable](err) && s.UUID != "" {
		if moved, lerr := b.cfg.Scanners.Locate(ctx, s.ID); lerr == nil && moved.URL != s.URL {
			s = moved
			caps, err = b.cfg.ESCL.Capabilities(ctx, s.ESCL())
		}
	}

	if err != nil {
		return s, escl.Settings{}, nil, escl.Job{}, b.words(err, s)
	}

	set, notes, err := choose(caps, p)
	if err != nil {
		return s, set, nil, escl.Job{}, err
	}

	// An empty feeder is said before the job, in words a person can act on:
	// scanners refuse such a job with "busy", which says nothing useful.
	if set.Source == escl.Feeder {
		if st, err := b.cfg.ESCL.Status(ctx, s.ESCL()); err == nil {
			switch st.ADF {
			case escl.ADFEmpty, escl.ADFProcessing:
				return s, set, nil, escl.Job{}, Invalid{"The feeder is empty. Put the pages in " + s.Name + "'s feeder, then press Scan again."}
			case escl.ADFJam:
				return s, set, nil, escl.Job{}, Invalid{"Paper is jammed in " + s.Name + "'s feeder. Clear it, then press Scan again."}
			case escl.ADFDoorOpen:
				return s, set, nil, escl.Job{}, Invalid{s.Name + "'s feeder cover is open. Close it, then press Scan again."}
			}
		}
	}

	// A scanner asleep answers "busy" until asking has woken it.
	var job escl.Job

	for try := 1; ; try++ {
		job, err = b.cfg.ESCL.Start(ctx, s.ESCL(), set)
		if err == nil || !isA[escl.Busy](err) || try == 3 {
			break
		}

		select {
		case <-ctx.Done():
			return s, set, nil, escl.Job{}, b.words(ctx.Err(), s)
		case <-time.After(b.cfg.Wake):
		}
	}

	if err != nil {
		return s, set, nil, escl.Job{}, b.words(err, s)
	}

	return s, set, notes, job, nil
}

// collect takes the job's pages until there are no more, the scan is
// cancelled, or something goes wrong, then names the files.
func (b *Business) collect(ctx context.Context, r *running, job escl.Job, p profilebus.Profile, dpi int) {
	folder := r.scan.Folder

	var parts []part

	defer func() {
		// Whatever ended it, no temporary file is left behind: a page kept
		// is linked to its final name first, so removing its temporary
		// name keeps the page.
		for _, pt := range parts {
			os.Remove(pt.tmp)
		}
	}()

	if err := os.MkdirAll(folder, 0o755); err != nil {
		// The job first: a scan said to be over offers Scan again, which
		// the scanner must be free for.
		b.cancelJob(job)
		b.finish(r, Failed, nil, "Scanner couldn't make the folder "+folder+": "+err.Error()+".")
		return
	}

	for {
		pt, err := b.page(ctx, folder, job)

		switch {
		case err == nil:
			parts = append(parts, pt)
			b.update(r, func(s *Scan) { s.Pages = len(parts) })
			continue

		case errors.Is(err, escl.ErrNoMorePages):
			if len(parts) == 0 {
				b.finish(r, Failed, nil, "The scanner gave no pages. If the paper is in the feeder, press Scan again.")
				return
			}

			files, err := b.keep(ctx, r, folder, parts, p, dpi)

			switch {
			case ctx.Err() != nil:
				// Cancelled while the PDF was being made: nothing kept.
				b.finish(r, Cancelled, nil, "")
			case err != nil:
				b.finish(r, Failed, nil, "Scanner couldn't save the pages in "+folder+": "+err.Error()+".")
			default:
				b.finish(r, Done, files, "")
			}

			return

		case ctx.Err() != nil:
			b.cancelJob(job)
			b.finish(r, Cancelled, nil, "")

			return

		default:
			// Stopped half way: keep what came, and say why it stopped.
			problem := b.stopped(err, job, len(parts))
			b.cancelJob(job)

			var files []string
			if len(parts) > 0 {
				if kept, kerr := b.keep(ctx, r, folder, parts, p, dpi); kerr == nil {
					files = kept
				}
			}

			b.finish(r, Failed, files, problem)

			return
		}
	}
}

// keep makes what the profile makes from the pages, and names it: the
// pictures themselves, or one PDF of them, searchable when the profile
// reads them and Tesseract can (docs/07). What it couldn't do is said in a
// note on the scan, never a failure: a PDF that can't be searched is still
// the scan.
func (b *Business) keep(ctx context.Context, r *running, folder string, parts []part, p profilebus.Profile, dpi int) ([]string, error) {
	b.trimPages(ctx, r, parts, p, dpi)

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if p.LeaveOutBlank {
		parts = b.leaveOutBlank(ctx, r, parts, p)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	if p.Output != profilebus.PDF {
		return b.name(folder, parts, p)
	}

	tmp := filepath.Join(folder, ".scanning-"+r.scan.ID+".pdf.part")
	defer os.Remove(tmp) // linked to its name by then, or not wanted

	pages := make([]string, len(parts))
	for i, pt := range parts {
		pages[i] = pt.tmp
	}

	made := false

	if p.OCR {
		b.update(r, func(s *Scan) { s.Step = Reading })

		if tess, langs, ok := b.reader(ctx, r, p); ok {
			err := tess.PDF(ctx, pages, langs, dpi, tmp)

			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case err != nil:
				b.cfg.Log.Warn("couldn't make the PDF searchable", "scan", r.scan.ID, "err", err)
				b.note(r, "Scanner couldn't make the PDF searchable ("+err.Error()+"), so it has no text to search.")
			default:
				made = true
			}
		}
	}

	if !made {
		b.update(r, func(s *Scan) { s.Step = Assembling })

		pdfPages := make([]pdf.Page, len(pages))
		for i, pg := range pages {
			pdfPages[i] = pdf.Page{Path: pg, DPI: dpi}
		}

		if err := pdf.WriteFile(tmp, pdfPages, b.cfg.Now()); err != nil {
			return nil, err
		}
	}

	return b.name(folder, []part{{tmp: tmp, ext: ".pdf"}}, p)
}

// trimPages cuts each page to letter length when it was scanned longer for
// want of knowing the sheet, and nothing is printed below the 11th inch
// (PaperAuto, docs/05 "Paper size"). A page with anything below it keeps its
// length: a legal sheet, found by what is on it. A page that can't be looked
// at is kept as it came. A note names the pages kept long when others were
// cut, since that is a legal sheet among letter ones.
func (b *Business) trimPages(ctx context.Context, r *running, parts []part, p profilebus.Profile, dpi int) {
	if p.Paper != profilebus.PaperAuto && p.Paper != "" {
		return
	}

	letter := letterHeight * dpi / 300
	slack := max(dpi/10, 1) // a tenth of an inch: a scanner's own rounding

	var cutPages, longPages []string

	for i, pt := range parts {
		if ctx.Err() != nil {
			return
		}

		n := strconv.Itoa(i + 1)

		cut, height, err := crop.File(pt.tmp, func(img picture.Image) int {
			if img.Bounds().Dy() <= letter+slack || blank.InkBelow(img, letter) > 0 {
				return 0
			}

			return letter
		})

		switch {
		case err != nil:
			b.cfg.Log.Warn("couldn't trim a page", "scan", r.scan.ID, "page", i+1, "err", err)
		case cut:
			cutPages = append(cutPages, n)
		case height > letter+slack:
			longPages = append(longPages, n)
		}
	}

	if len(cutPages) > 0 && len(longPages) > 0 {
		b.note(r, "Longer than letter, with writing below 11 inches, so kept whole: "+plural(len(longPages), "page")+" ("+list(longPages)+").")
	}
}

// leaveOutBlank is the pages without the blank ones (foundation/blank, for
// how a page is judged), and a note saying which were left out. Their
// temporary files are removed with the rest by collect. A page that can't be
// judged is kept; so is every page when all of them look blank, since a
// scan of nothing is more likely paper in the wrong way up than a stack of
// empty sheets, and keeping them shows it.
func (b *Business) leaveOutBlank(ctx context.Context, r *running, parts []part, p profilebus.Profile) []part {
	b.update(r, func(s *Scan) { s.Step = Checking })

	var (
		kept []part
		left []string // page numbers, from 1
	)

	for i, pt := range parts {
		if ctx.Err() != nil {
			return parts
		}

		look, err := blank.File(pt.tmp)
		if err != nil {
			b.cfg.Log.Warn("couldn't look at a page for blankness", "scan", r.scan.ID, "page", i+1, "err", err)
		}

		if err == nil && look.Blank {
			left = append(left, strconv.Itoa(i+1))
			continue
		}

		kept = append(kept, pt)
	}

	switch {
	case len(left) == 0:
		return parts

	case len(kept) == 0:
		n := "Every page looked blank, so all were kept."
		if p.Source != profilebus.FeederBothSides {
			n = "Every page looked blank, so all were kept. If the paper went in the other way up, turn it over and press Scan again."
		}

		b.note(r, n)

		return parts

	case len(left) == 1:
		b.note(r, "Page "+left[0]+" was blank, and was left out.")
	default:
		b.note(r, "Pages "+list(left)+" were blank, and were left out.")
	}

	return kept
}

// reader is Tesseract and the profile's languages it has, or false when it
// can't read the pages at all; a note says what is missing, and Settings
// how to add it.
func (b *Business) reader(ctx context.Context, r *running, p profilebus.Profile) (ocr.Tesseract, []string, bool) {
	tess, err := b.cfg.OCR(ctx)
	if err != nil {
		if !errors.Is(err, ocr.ErrNotInstalled) {
			b.cfg.Log.Warn("couldn't ask Tesseract", "err", err)
		}

		b.note(r, "Tesseract isn't installed, so the PDF has no text to search. Settings says how to install it.")

		return tess, nil, false
	}

	var have, missing []string
	for _, l := range p.Languages {
		if tess.Has(l) {
			have = append(have, l)
		} else {
			missing = append(missing, ocr.Name(l))
		}
	}

	switch {
	case len(have) == 0:
		b.note(r, "Tesseract can't read "+list(missing)+" yet, so the PDF has no text to search. Settings says how to add it.")
		return tess, nil, false
	case len(missing) > 0:
		read := make([]string, len(have))
		for i, l := range have {
			read[i] = ocr.Name(l)
		}

		b.note(r, "Tesseract can't read "+list(missing)+" yet, so the PDF was read in "+list(read)+" only. Settings says how to add it.")
	}

	return tess, have, true
}

// list is names as a sentence lists them: "German", "Spanish and German",
// "English, Spanish and German".
func list(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}

	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (b *Business) note(r *running, n string) {
	b.update(r, func(s *Scan) { s.Notes = append(s.Notes, n) })
}

// part is one page received, in its temporary file.
type part struct {
	tmp string
	ext string
}

// page receives one page into a temporary file in the scans folder.
func (b *Business) page(ctx context.Context, folder string, job escl.Job) (part, error) {
	f, err := os.CreateTemp(folder, ".scanning-*.part")
	if err != nil {
		return part{}, err
	}

	mime, err := b.cfg.ESCL.NextPage(ctx, job, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		os.Remove(f.Name())
		return part{}, err
	}

	return part{tmp: f.Name(), ext: extension(mime)}, nil
}

// name gives the pages their final names: "2026-12-05 14.32 Document.jpg"
// for one, "…Document-1.jpg" and on for several; " (2)" and on when the
// minute's name is taken. Never over an existing file: each is linked to
// its name, which fails rather than replaces.
func (b *Business) name(folder string, parts []part, p profilebus.Profile) ([]string, error) {
	stem := b.cfg.Now().Format("2006-01-02 15.04") + " " + cleanName(p.Name)

	for n := 1; n < 1000; n++ {
		base := stem
		if n > 1 {
			base += " (" + strconv.Itoa(n) + ")"
		}

		names := make([]string, len(parts))
		for i, pt := range parts {
			names[i] = base + pt.ext
			if len(parts) > 1 {
				names[i] = base + "-" + strconv.Itoa(i+1) + pt.ext
			}
		}

		if taken(folder, base) {
			continue
		}

		files, err := linkAll(folder, parts, names)
		if errors.Is(err, fs.ErrExist) {
			continue // made by another program meanwhile: the next number
		}

		return files, err
	}

	return nil, errors.New("every name for this minute is taken")
}

// taken reports whether any file in folder already starts with base and a
// name's next character: "base.jpg", "base-1.jpg".
func taken(folder, base string) bool {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false
	}

	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, base) && len(n) > len(base) && (n[len(base)] == '.' || n[len(base)] == '-') {
			return true
		}
	}

	return false
}

// linkAll links each part to its name, all or none: a name already there
// undoes the ones made, and is fs.ErrExist.
func linkAll(folder string, parts []part, names []string) ([]string, error) {
	var made []string

	for i, pt := range parts {
		path := filepath.Join(folder, names[i])

		if err := os.Link(pt.tmp, path); err != nil {
			for _, m := range made {
				os.Remove(m)
			}

			return nil, err
		}

		made = append(made, path)
	}

	return made, nil
}

// cleanName keeps a preset's name usable as part of a file name.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == 0 || r == '\\' {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))

	return cmp.Or(name, "Scan")
}

// stopped is why a scan stopped half way, in words: the scanner's status
// says a jam, or the connection's error does.
func (b *Business) stopped(err error, job escl.Job, got int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	came := ""
	if got > 0 {
		came = fmt.Sprintf(" The %s that came before it %s saved.", plural(got, "page"), map[bool]string{true: "is", false: "are"}[got == 1])
	}

	if st, serr := b.cfg.ESCL.Status(ctx, job.Scanner); serr == nil && st.ADF == escl.ADFJam {
		return fmt.Sprintf("Paper jammed in the feeder after page %d. Clear it, put the rest of the pages in, and press Scan again.%s", got, came)
	}

	return "The scan stopped: " + sentence(err) + came
}

// cancelJob tells the scanner to stop, with a context of its own: the
// scan's may be the one that ended.
func (b *Business) cancelJob(job escl.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := b.cfg.ESCL.Cancel(ctx, job); err != nil {
		b.cfg.Log.Warn("couldn't cancel the job on the scanner", "err", err)
	}
}

// words is an error before the first page, as a person should read it. Like
// every sentence here that asks for another try it says "press Scan again",
// which is right on both pages it is shown on: the form's button is Scan, and
// a finished scan's is Scan again.
func (b *Business) words(err error, s scannerbus.Scanner) error {
	switch {
	case isA[escl.PinChanged](err), errors.Is(err, escl.ErrNotPinned):
		return Invalid{s.Name + "'s identity changed since it was added. Look at it in Scanners before scanning."}
	case isA[escl.Busy](err):
		return Invalid{s.Name + " is busy: someone may be using it at its panel. Press Scan again when it's free."}
	case isA[escl.Unreachable](err), errors.Is(err, context.DeadlineExceeded):
		return Invalid{s.Name + " can't be reached. Check that it is on and on the network, then press Scan again."}
	}

	return Invalid{s.Name + " didn't scan: " + sentence(err)}
}

// --- state ------------------------------------------------------------------------

func (b *Business) update(r *running, change func(*Scan)) {
	b.mu.Lock()
	defer b.mu.Unlock()

	change(&r.scan)
}

func (b *Business) finish(r *running, st State, files []string, problem string) {
	b.update(r, func(s *Scan) {
		s.State, s.Files, s.Problem, s.Finished = st, files, problem, b.cfg.Now()
	})

	b.cfg.Log.Info("scan over", "scan", r.scan.ID, "state", st, "pages", r.scan.Pages, "files", len(files))
}

// forget drops the oldest finished scans beyond keep. A scan still running
// is never dropped, however many are newer: its page is polling it, and
// Cancel must still find it.
func (b *Business) forget() {
	for i := 0; len(b.recent) > keep && i < len(b.recent); {
		id := b.recent[i]
		if b.scans[id].scan.State == Scanning {
			i++
			continue
		}

		delete(b.scans, id)
		b.recent = slices.Delete(b.recent, i, i+1)
	}
}

// Scan is where scan id is.
func (b *Business) Scan(id string) (Scan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	r, ok := b.scans[id]
	if !ok {
		return Scan{}, ErrNotFound
	}

	s := r.scan
	s.Files = slices.Clone(s.Files)
	s.Notes = slices.Clone(s.Notes)

	return s, nil
}

// Recent is the scans this run of the program made, newest first.
func (b *Business) Recent() []Scan {
	b.mu.Lock()
	ids := slices.Clone(b.recent)
	b.mu.Unlock()

	out := make([]Scan, 0, len(ids))
	for _, id := range slices.Backward(ids) {
		if s, err := b.Scan(id); err == nil {
			out = append(out, s)
		}
	}

	return out
}

// Cancel stops a scan and keeps nothing of it.
func (b *Business) Cancel(id string) error {
	b.mu.Lock()
	r, ok := b.scans[id]
	b.mu.Unlock()

	if !ok {
		return ErrNotFound
	}

	r.cancel()

	return nil
}

// Folder is where scans are saved when their profile names no folder.
func (b *Business) Folder() string { return b.cfg.Folder }

// Busy reports whether any scan is running.
func (b *Business) Busy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return len(b.busyFor) > 0
}

// --- small things ---------------------------------------------------------------

func isA[T error](err error) bool { _, ok := errors.AsType[T](err); return ok }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}

	return strconv.Itoa(n) + " " + word + "s"
}

// sentence is an error as a person reads it: a capital first letter and a
// full stop.
func sentence(err error) string {
	if err == nil {
		return ""
	}

	s := err.Error()
	if s == "" {
		return ""
	}

	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}

	return s
}
