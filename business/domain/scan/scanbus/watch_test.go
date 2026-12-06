package scanbus_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scan/scanbus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
)

// shown is the profiles on the Scan page.
type shown []profilebus.Profile

func (s shown) Shown() ([]profilebus.Profile, error) { return s, nil }

// feeder says what is in the feeder, from a script: each ask the next
// state, the last one repeated.
type feeder struct {
	mu     sync.Mutex
	script []scannerbus.Feeder
	asked  int
}

func (f *feeder) Status(context.Context, scannerbus.Scanner) scannerbus.Status {
	f.mu.Lock()
	defer f.mu.Unlock()

	st := f.script[min(f.asked, len(f.script)-1)]
	f.asked++

	return scannerbus.Status{Feeder: st}
}

func (f *feeder) done() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.asked > len(f.script)+3
}

// watching is Document set to start by itself, its pages kept as pictures.
func watching() profilebus.Profile {
	p := document
	p.StartWhenLoaded = true

	return p
}

const (
	empty  = scannerbus.FeederEmpty
	loaded = scannerbus.FeederLoaded
	asleep = scannerbus.Feeder("")
)

// watch runs the watch over the script until it has played out, and
// returns the scans it started.
func watch(t *testing.T, h harness, profiles shown, script ...scannerbus.Feeder) []scanbus.Scan {
	t.Helper()

	f := &feeder{script: script}

	ctx, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup
	wg.Go(func() { h.bus.Watch(ctx, profiles, f, 2*time.Millisecond) })

	// Played out, and any scan it started over: the watch's context is the
	// scans' too, as the program's is, and ending it would cancel one.
	for deadline := time.Now().Add(10 * time.Second); !f.done() || h.bus.Busy(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the watch never asked enough, or its scan never ended")
		}
	}

	cancel()
	wg.Wait()

	var out []scanbus.Scan
	for _, s := range h.bus.Recent() {
		out = append(out, h.wait(t, s.ID))
	}

	return out
}

// Paper put in, the feeder seen empty then loaded, starts the profile's
// scan, once, however long the paper stays.
func TestPaperPutInStartsTheScanOnce(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(1)

	scans := watch(t, h, shown{image, watching()}, empty, empty, loaded, loaded, loaded)
	if len(scans) != 1 || scans[0].Profile != "Document" || scans[0].State != scanbus.Done {
		t.Fatalf("scans %+v", scans)
	}
}

// Paper already in the feeder when the watch first looks isn't scanned:
// nobody put it in for this.
func TestPaperAlreadyThereIsNotScanned(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(1)

	if scans := watch(t, h, shown{watching()}, loaded, loaded, loaded); len(scans) != 0 {
		t.Fatalf("scans %+v", scans)
	}
}

// A scanner asleep says nothing about its feeder: waking with paper in
// after being seen empty is paper put in; nothing is learnt meanwhile.
func TestAsleepTeachesNothing(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(1)

	if scans := watch(t, h, shown{watching()}, asleep, asleep, empty, asleep, loaded); len(scans) != 1 {
		t.Fatalf("scans %+v", scans)
	}
}

// A profile that doesn't watch, or scans from the glass, starts nothing:
// its scanner's feeder isn't even asked about.
func TestOnlyAFeederProfileThatWatchesIsWatched(t *testing.T) {
	h := setup(t, nil)
	h.fake.LoadFeeder(1)

	glass := image
	glass.StartWhenLoaded = true // written in the file by hand: still the glass

	f := &feeder{script: []scannerbus.Feeder{empty, loaded}}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	h.bus.Watch(ctx, shown{document, glass}, f, 2*time.Millisecond)

	if f.asked != 0 || len(h.bus.Recent()) != 0 {
		t.Fatalf("asked %d times, %d scans", f.asked, len(h.bus.Recent()))
	}
}

// Paper a person pressed a button for, the scan running, is not started a
// second time by the watch.
func TestPaperAPersonIsScanningIsLeftAlone(t *testing.T) {
	var g gated
	h := setup(t, func(e scanbus.ESCL) scanbus.ESCL { g = gated{ESCL: e, gate: make(chan struct{})}; return g })
	h.fake.LoadFeeder(1)

	pressed, err := h.bus.Start(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}

	f := &feeder{script: []scannerbus.Feeder{empty, loaded, loaded}}

	ctx, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup
	wg.Go(func() { h.bus.Watch(ctx, shown{watching()}, f, 2*time.Millisecond) })

	for !f.done() {
		time.Sleep(time.Millisecond)
	}

	cancel()
	wg.Wait()

	close(g.gate)
	h.wait(t, pressed.ID)

	if got := h.bus.Recent(); len(got) != 1 || got[0].ID != pressed.ID {
		t.Fatalf("scans %+v: the watch started one of its own", got)
	}
}
