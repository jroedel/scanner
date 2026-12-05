package updatebus_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jroedel/scanner/business/domain/update/updatebus"
	"github.com/jroedel/scanner/foundation/selfupdate"
)

// fake is a selfupdate.Updater that answers as told.
type fake struct {
	mu       sync.Mutex
	release  selfupdate.Release
	newer    bool
	err      error
	writable error
	refused  []string
	applied  int
	gate     chan struct{} // when set, Apply waits for it
}

func (f *fake) Apply(context.Context) (selfupdate.Release, bool, error) {
	if f.gate != nil {
		<-f.gate
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.applied++

	return f.release, f.newer, f.err
}

func (f *fake) Writable() error   { return f.writable }
func (f *fake) Refused() []string { return f.refused }
func (f *fake) Forget() error     { f.refused = nil; return nil }
func (f *fake) times() int        { f.mu.Lock(); defer f.mu.Unlock(); return f.applied }

type setup struct {
	bus       *updatebus.Business
	updater   *fake
	busy      atomic.Bool
	restarted chan string
	data      string
}

func newSetup(t *testing.T, version string, u *fake) *setup {
	t.Helper()

	s := &setup{updater: u, restarted: make(chan string, 1), data: t.TempDir()}

	var asUpdater updatebus.Updater
	if u != nil {
		asUpdater = u
	}

	s.bus = updatebus.New(updatebus.Config{
		Updater: asUpdater,
		Version: version,
		HasKey:  true,
		Data:    s.data,
		Busy:    s.busy.Load,
		Restart: func(v string) { s.restarted <- v },
	})

	return s
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()

	for range 200 {
		if ok() {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("never: %s", what)
}

// waits records each wait Run asks for and lets it pass, n times; then it
// ends Run, as the program closing would.
type waits struct {
	mu  sync.Mutex
	got []time.Duration
	n   int
}

func (w *waits) wait(_ context.Context, d time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.got = append(w.got, d)

	return len(w.got) < w.n
}

// runFor runs the checks with n waits between them, and returns the waits.
func runFor(t *testing.T, s *setup, n int) []time.Duration {
	t.Helper()

	w := &waits{n: n}
	s.bus = updatebus.New(updatebus.Config{
		Updater: s.updater,
		Version: "v1.2.3",
		HasKey:  true,
		Data:    s.data,
		Busy:    s.busy.Load,
		Restart: func(v string) { s.restarted <- v },
		Wait:    w.wait,
	})

	s.bus.Run(t.Context())

	return w.got
}

// It checks at once, and then every five minutes (docs/08, "Updating
// itself").
func TestItChecksAtStartAndEveryFiveMinutes(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{})

	got := runFor(t, s, 3)

	if n := s.updater.times(); n != 3 {
		t.Errorf("asked %d times for three rounds", n)
	}

	for i, d := range got {
		if d != 5*time.Minute {
			t.Errorf("wait %d was %s, want 5m", i, d)
		}
	}

	st := s.bus.Status()
	if st.Checked.IsZero() || !st.Latest || st.State != updatebus.Idle {
		t.Errorf("status after finding nothing newer: %+v", st)
	}
}

// A check answered a minute ago, by the copy that restarted into this one,
// is not asked again at start: the first check waits out the rest of the
// five minutes.
func TestARecentCheckIsNotAskedAgainAtStart(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{})

	checked := filepath.Join(s.data, "update-checked")
	if err := os.WriteFile(checked, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	minuteAgo := time.Now().Add(-time.Minute)
	if err := os.Chtimes(checked, minuteAgo, minuteAgo); err != nil {
		t.Fatal(err)
	}

	got := runFor(t, s, 2)

	if len(got) == 0 || got[0] < 3*time.Minute || got[0] > 4*time.Minute {
		t.Errorf("the first wait was %v, want the rest of five minutes (about 4m)", got)
	}

	if n := s.updater.times(); n != 1 {
		t.Errorf("asked %d times; the first round should have waited instead", n)
	}
}

// GitHub refusing, or not there, makes it wait longer each time, up to an
// hour: sixty requests an hour per address are shared by every computer
// behind one router.
func TestFailedChecksBackOffToAnHour(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{err: errors.New("GitHub answered 403 Forbidden")})

	got := runFor(t, s, 6)

	want := []time.Duration{10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour, time.Hour}
	if !slices.Equal(got, want) {
		t.Errorf("waits %v, want %v", got, want)
	}
}

// One answer after failures puts it back to five minutes.
func TestAnAnswerEndsTheBackOff(t *testing.T) {
	f := &fake{err: errors.New("couldn't reach GitHub")}
	s := newSetup(t, "v1.2.3", f)

	w := &waits{n: 3}
	s.bus = updatebus.New(updatebus.Config{
		Updater: f, Version: "v1.2.3", HasKey: true, Data: s.data,
		Wait: func(ctx context.Context, d time.Duration) bool {
			f.mu.Lock()
			f.err = nil
			f.mu.Unlock()

			return w.wait(ctx, d)
		},
	})

	s.bus.Run(t.Context())

	if want := []time.Duration{10 * time.Minute, 5 * time.Minute, 5 * time.Minute}; !slices.Equal(w.got, want) {
		t.Errorf("waits %v, want %v", w.got, want)
	}
}

// A check that failed isn't recorded as one; the page says why.
func TestAFailedCheckIsSaid(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{err: errors.New("couldn't reach GitHub to check for an update")})

	runFor(t, s, 1)

	st := s.bus.Status()
	if !st.Checked.IsZero() {
		t.Error("a failed check was recorded as a check")
	}

	if st.Problem != "Couldn't reach GitHub to check for an update." {
		t.Errorf("the problem: %q", st.Problem)
	}
}

// Installed, it waits until no scan is under way, then asks for the restart.
func TestARestartWaitsForTheScanToFinish(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{release: selfupdate.Release{Version: "v1.2.4"}, newer: true})
	s.busy.Store(true)

	if err := s.bus.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "waiting for the scan", func() bool { return s.bus.Status().State == updatebus.Waiting })

	if st := s.bus.Status(); st.Installed != "v1.2.4" {
		t.Errorf("status while waiting: %+v", st)
	}

	select {
	case v := <-s.restarted:
		t.Fatalf("restarted into %s during a scan", v)
	case <-time.After(100 * time.Millisecond):
	}

	s.busy.Store(false)

	select {
	case v := <-s.restarted:
		if v != "v1.2.4" {
			t.Errorf("restarted into %q", v)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no restart once the scan finished")
	}

	if st := s.bus.Status(); st.State != updatebus.Restarting {
		t.Errorf("state %q after asking for the restart", st.State)
	}
}

// Update now pressed twice is one check.
func TestUpdateNowTwiceIsOneCheck(t *testing.T) {
	gate := make(chan struct{})
	s := newSetup(t, "v1.2.3", &fake{gate: gate})

	if err := s.bus.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := s.bus.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}

	if st := s.bus.Status(); st.State != updatebus.Checking {
		t.Errorf("state %q while checking", st.State)
	}

	close(gate)
	waitFor(t, "the check to end", func() bool { return s.bus.Status().State == updatebus.Idle })

	if n := s.updater.times(); n != 1 {
		t.Errorf("%d checks for two presses", n)
	}
}

func TestACopyThatCantUpdateSaysWhy(t *testing.T) {
	cases := map[string]struct {
		version string
		u       *fake
		want    string
	}{
		"a development build":     {"dev", &fake{}, "development build"},
		"no key":                  {"v1.2.3", nil, "without the key"},
		"a folder it can't write": {"v1.2.3", &fake{writable: selfupdate.ErrNotWritable}, "can't write to its own folder"},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t, c.version, c.u)

			if why := s.bus.Status().CantUpdate; !strings.Contains(why, c.want) {
				t.Errorf("CantUpdate %q, want it to say %q", why, c.want)
			}

			if err := s.bus.CheckNow(t.Context()); err == nil {
				t.Error("Update now was taken")
			}

			s.bus.Run(t.Context())

			if c.u != nil && c.u.times() != 0 {
				t.Error("it checked anyway")
			}
		})
	}
}

func TestRefusedVersionsAreShownAndForgotten(t *testing.T) {
	s := newSetup(t, "v1.2.3", &fake{refused: []string{"v1.2.4"}})

	if got := s.bus.Status().Refused; len(got) != 1 || got[0] != "v1.2.4" {
		t.Errorf("refused %q", got)
	}

	if err := s.bus.Forget(); err != nil {
		t.Fatal(err)
	}

	if got := s.bus.Status().Refused; len(got) != 0 {
		t.Errorf("refused after forgetting: %q", got)
	}
}
