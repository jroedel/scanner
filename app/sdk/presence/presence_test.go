package presence

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// clock is a time the test moves by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func tracker(idle time.Duration) (*Tracker, *clock) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	t := New(idle, "v0.0.0-test")
	t.now = c.now
	t.last = c.t

	return t, c
}

func TestIdleOnlyAfterTheIdleTime(t *testing.T) {
	tr, c := tracker(2 * time.Hour)

	if tr.Idle() {
		t.Fatal("idle at once; the idle time runs from the start")
	}

	c.t = c.t.Add(2*time.Hour - time.Second)
	if tr.Idle() {
		t.Fatal("idle a second before the idle time")
	}

	c.t = c.t.Add(time.Second)
	if !tr.Idle() {
		t.Fatal("not idle after the idle time with no request")
	}
}

func TestARequestStartsTheIdleTimeAgain(t *testing.T) {
	tr, c := tracker(2 * time.Hour)

	c.t = c.t.Add(time.Hour)
	tr.Touch()

	c.t = c.t.Add(time.Hour)
	if tr.Idle() {
		t.Fatal("idle an hour after a request, with two hours to wait")
	}

	c.t = c.t.Add(time.Hour)
	if !tr.Idle() {
		t.Fatal("not idle two hours after the last request")
	}
}

func TestKeepItOpenIsNeverIdle(t *testing.T) {
	tr, c := tracker(0)

	c.t = c.t.Add(30 * 24 * time.Hour)
	if tr.Idle() {
		t.Fatal("idle with keep it open chosen")
	}
}

func TestAHoldKeepsItOpenAndTheIdleTimeStartsAfterIt(t *testing.T) {
	tr, c := tracker(2 * time.Hour)

	release := tr.Hold()
	c.t = c.t.Add(5 * time.Hour)
	if tr.Idle() || !tr.Busy() {
		t.Fatal("idle while something is in flight")
	}

	release()
	release() // twice is harmless
	if tr.Busy() {
		t.Fatal("still busy after the hold was released")
	}

	if tr.Idle() {
		t.Fatal("idle the moment a long scan ended; the idle time starts from its end")
	}

	c.t = c.t.Add(2 * time.Hour)
	if !tr.Idle() {
		t.Fatal("not idle two hours after the hold was released")
	}
}

func TestTouchesCountsEveryRequestButThePagesConnection(t *testing.T) {
	tr, c := tracker(2 * time.Hour)
	h := tr.Touches(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	c.t = c.t.Add(3 * time.Hour)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, EventsPath, nil))
	if !tr.Idle() {
		t.Fatal("the page's open connection counted as a request")
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/settings", nil))
	if tr.Idle() {
		t.Fatal("a page's request did not count")
	}
}

// A path a page asks on a timer, such as the Scan page's status, doesn't
// keep the program open either.
func TestIgnoredPathsDontCount(t *testing.T) {
	tr, c := tracker(2 * time.Hour)
	tr.Ignore("/scan/status")
	h := tr.Touches(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	c.t = c.t.Add(3 * time.Hour)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/scan/status", nil))
	if !tr.Idle() {
		t.Fatal("the page's status poll counted as a request")
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if tr.Idle() {
		t.Fatal("a page's request did not count")
	}
}

func TestWaitReturnsWhenContextEnds(t *testing.T) {
	tr, _ := tracker(0)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	done := make(chan struct{})
	go func() { tr.Wait(ctx); close(done) }()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return after the context ended")
	}
}

func TestEventsSaysTheVersionFirst(t *testing.T) {
	tr := New(time.Hour, "v1.2.3")

	srv := httptest.NewServer(http.HandlerFunc(tr.Events))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if got := string(buf[:n]); !strings.Contains(got, "event: hello\ndata: v1.2.3") {
		t.Errorf("first event = %q", got)
	}
}
