package scanbus

import (
	"context"
	"time"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/scanner/scannerbus"
)

// The feeder watch (docs/05, "Start when paper is loaded"; Jeff, 5 Dec
// 2026): a profile that chose to starts by itself when paper is put in its
// scanner's feeder.
//
// It starts on paper being put in, not on paper being there: the feeder
// seen empty, then loaded. So paper already in the feeder when the program
// starts isn't scanned by surprise; nor is what is left after a jam, nor
// paper a person put in and pressed a button for themselves (that scan
// empties the feeder, and the next paper is the next start). A scanner
// asleep or out of reach says nothing about its feeder, and what was last
// seen stands.

// Watched is the profiles, for the feeder watch (profilebus).
type Watched interface {
	Shown() ([]profilebus.Profile, error)
}

// Feeders says what is in a scanner's feeder (scannerbus.Status).
type Feeders interface {
	Status(ctx context.Context, s scannerbus.Scanner) scannerbus.Status
}

// WatchEvery is how often the feeders are asked: every 10 seconds (Jeff, 5
// Dec 2026), one small read-only request each, gentle on the scanner.
const WatchEvery = 10 * time.Second

// Watch asks, every every, whether paper was put in the feeder of a scanner
// a shown profile watches, and starts that profile's scan when it was.
// It returns when ctx ends.
func (b *Business) Watch(ctx context.Context, profiles Watched, feeders Feeders, every time.Duration) {
	w := watcher{b: b, profiles: profiles, feeders: feeders, every: every, seen: map[string]scannerbus.Feeder{}}

	tick := time.NewTicker(every)
	defer tick.Stop()

	for {
		w.round(ctx)

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

type watcher struct {
	b        *Business
	profiles Watched
	feeders  Feeders
	every    time.Duration

	// seen is each watched scanner's feeder as last seen, by scanner ID:
	// what a change is measured from.
	seen map[string]scannerbus.Feeder
}

// round is one look at every watched feeder.
func (w *watcher) round(ctx context.Context) {
	list, err := w.profiles.Shown()
	if err != nil {
		w.b.cfg.Log.Warn("the feeder watch couldn't read the profiles", "err", err)
		return
	}

	watched := map[string]bool{}

	for _, p := range list {
		if !watches(p) {
			continue
		}

		s, err := w.b.scanner(p.Scanner)
		if err != nil || watched[s.ID] {
			continue // no such scanner; or watched already, by a profile before this one
		}

		watched[s.ID] = true

		// Bounded under a round's length, so that a scanner that doesn't
		// answer doesn't hold up the next look.
		ask, cancel := context.WithTimeout(ctx, w.every*8/10)
		st := w.feeders.Status(ask, s)
		cancel()

		if st.Feeder == "" {
			continue // asleep, out of reach, or no feeder to speak of: nothing learnt
		}

		before, known := w.seen[s.ID]
		w.seen[s.ID] = st.Feeder

		if !known || before == scannerbus.FeederLoaded || st.Feeder != scannerbus.FeederLoaded {
			continue
		}

		if w.b.scanning(s.ID) {
			continue // a person pressed a button for this paper already
		}

		started, err := w.b.Start(ctx, p)
		if err != nil {
			w.b.cfg.Log.Info("paper was put in the feeder, but the scan didn't start", "profile", p.ID, "scanner", s.Name, "err", err)
			continue
		}

		w.b.cfg.Log.Info("paper was put in the feeder: scanning", "profile", p.ID, "scanner", s.Name, "scan", started.ID)
	}

	// A scanner no longer watched is forgotten, so that watching it again
	// starts from what is seen then.
	for id := range w.seen {
		if !watched[id] {
			delete(w.seen, id)
		}
	}
}

// watches reports whether p starts by itself. The glass never does, whatever
// a config file written by hand says.
func watches(p profilebus.Profile) bool {
	return p.StartWhenLoaded && p.Source != profilebus.Glass
}

// WatchedBy is which of the profiles shown starts when paper is put in the
// feeder of scanner id: the first, as the watch takes them.
func (b *Business) WatchedBy(shown []profilebus.Profile, id string) (profilebus.Profile, bool) {
	for _, p := range shown {
		if !watches(p) {
			continue
		}

		if s, err := b.scanner(p.Scanner); err == nil && s.ID == id {
			return p, true
		}
	}

	return profilebus.Profile{}, false
}

// scanning reports whether a scan is running, or starting, on scanner id.
func (b *Business) scanning(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	_, busy := b.busyFor[id]

	return busy
}
