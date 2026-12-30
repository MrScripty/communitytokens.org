package gateway

import (
	"sync"
	"time"
)

// rateWindow counts hits per id. A hit counts against the per-minute cap for a minute and, in a
// window that keeps a day, against the per-day cap for 24 hours. Refused hits do not count. The
// window remembers an id only while it has a hit inside keep.
type rateWindow struct {
	mu    sync.Mutex
	keep  time.Duration          // how long a hit is held: a minute, or a day for a per-day cap
	hits  map[string][]time.Time // each id's allowed hits inside keep, oldest first
	swept time.Time              // when every id was last pruned
}

func newRateWindow(keep time.Duration) *rateWindow {
	return &rateWindow{keep: keep, hits: map[string][]time.Time{}}
}

// allow records a hit for id at now and reports whether the window had room for it: fewer than
// perMinute hits in the last minute and, when perDay is above 0, fewer than perDay hits inside
// keep. Once a minute it forgets every id whose hits have all left keep.
func (w *rateWindow) allow(id string, now time.Time, perMinute, perDay int) bool {
	return w.wait(id, now, perMinute, perDay) == 0
}

// wait is allow, and says how long id waits until the window has room: 0 when the hit was recorded.
func (w *rateWindow) wait(id string, now time.Time, perMinute, perDay int) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.swept) >= time.Minute {
		for k := range w.hits {
			w.prune(k, now)
		}
		w.swept = now
	}
	hs := w.prune(id, now)
	var wait time.Duration
	if i := len(hs) - perMinute; i >= 0 {
		wait = time.Minute - now.Sub(hs[i])
	}
	if i := len(hs) - perDay; perDay > 0 && i >= 0 {
		wait = max(wait, w.keep-now.Sub(hs[i]))
	}
	if wait > 0 {
		return wait
	}
	w.hits[id] = append(hs, now)
	return 0
}

// prune drops id's hits that have left keep and returns the rest; an id left with none is
// forgotten.
func (w *rateWindow) prune(id string, now time.Time) []time.Time {
	h := w.hits[id]
	i := 0
	for i < len(h) && now.Sub(h[i]) >= w.keep {
		i++
	}
	if i == len(h) {
		delete(w.hits, id)
		return nil
	}
	w.hits[id] = h[i:]
	return h[i:]
}
