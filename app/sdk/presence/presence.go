// Package presence decides when the program may close (docs/03-the-local-app.md,
// "When it closes"), and keeps the page's open connection to the program.
//
// Scanner closes after an idle time, two hours unless the config says
// otherwise, or never when the person chose to keep it open. Idle means no
// request from a page and nothing in flight for that long. "In flight" is
// anything that asked not to be interrupted with Hold: a scan, a PDF being
// made; an update restart respects the same holds.
//
// This is where Scanner parts from reconcile-checks, whose presence package
// this was (v0.1.7). There, the program closed two minutes after the last
// page closed, counting open pages by their /events connection. Here closing
// the page doesn't close the program (doc 03), so the connection no longer
// counts at all, and a page merely left open on the screen doesn't keep the
// program up: only a request does (doc 03, Open questions 3, is whether it
// should).
//
// The connection is still kept, for what the server has to tell the page:
// the first thing it says is the version, so a page can tell that the program
// behind it was updated, and when it drops, the page says plainly that the
// program has closed.
package presence

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// ping is how often an idle connection is written to, so that a computer that
// slept, or a proxy in between, doesn't leave a dead connection open for ever.
const ping = 20 * time.Second

// EventsPath is the page's connection, which is not a request a person made
// and so does not count as one (Touches).
const EventsPath = "/events"

// Tracker keeps the time of the last request and counts holds.
type Tracker struct {
	idle    time.Duration // 0 is "keep it open": never idle
	version string
	now     func() time.Time

	mu     sync.Mutex
	holds  int
	last   time.Time       // the last request, or the end of the last hold, or the start
	ignore map[string]bool // paths a page asks by itself, which are no one doing anything
}

// New starts a tracker. idle is how long without a request before the
// program may close; 0 keeps it open until Quit. The idle time runs from now,
// so a program whose browser never connects (--no-browser, or a browser that
// failed to open) still closes.
func New(idle time.Duration, version string) *Tracker {
	return &Tracker{idle: idle, version: version, now: time.Now, last: time.Now(), ignore: map[string]bool{EventsPath: true}}
}

// Ignore names paths that a page asks of its own accord, on a timer, and
// that so are not a person doing something: the Scan page's status, asked
// every few seconds while it is open. Counted, they would keep the program
// open for as long as any page was left on a screen, which docs/03 (Open
// questions 3, as recorded) says they must not. The page's open connection
// is always ignored. Call before serving.
func (t *Tracker) Ignore(paths ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for _, p := range paths {
		t.ignore[p] = true
	}
}

// Touch records a request from a page.
func (t *Tracker) Touch() {
	t.mu.Lock()
	t.last = t.now()
	t.mu.Unlock()
}

// Touches is middleware that records every request it passes, except those
// to the paths ignored (Ignore).
func (t *Tracker) Touches(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.mu.Lock()
		ignored := t.ignore[r.URL.Path]
		t.mu.Unlock()

		if !ignored {
			t.Touch()
		}

		next.ServeHTTP(w, r)
	})
}

// Hold marks something in flight, and returns the function that ends it.
// Calling that function more than once is harmless. The idle time starts
// again when the last hold ends: two hours after a scan, not two hours after
// the button was pressed.
func (t *Tracker) Hold() (release func()) {
	t.mu.Lock()
	t.holds++
	t.mu.Unlock()

	var once sync.Once

	return func() {
		once.Do(func() {
			t.mu.Lock()
			t.holds--
			if t.holds == 0 {
				t.last = t.now()
			}
			t.mu.Unlock()
		})
	}
}

// Busy reports whether anything is in flight.
func (t *Tracker) Busy() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.holds > 0
}

// Idle reports whether the program may close now.
func (t *Tracker) Idle() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.idle > 0 && t.holds == 0 && t.now().Sub(t.last) >= t.idle
}

// Wait returns when the program may close, or when ctx is done. With "keep
// it open" that is only when ctx is done.
func (t *Tracker) Wait(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	for {
		if t.Idle() {
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Events is the page's open connection.
func (t *Tracker) Events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")

	send := func(format string, args ...any) error {
		// The server's write timeout would end the connection after thirty
		// seconds; each event moves the deadline on instead.
		if err := rc.SetWriteDeadline(time.Now().Add(ping + 10*time.Second)); err != nil {
			return err
		}

		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return err
		}

		return rc.Flush()
	}

	if err := send("event: hello\ndata: %s\n\n", t.version); err != nil {
		return
	}

	tick := time.NewTicker(ping)
	defer tick.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if err := send(": ping\n\n"); err != nil {
				return
			}
		}
	}
}
