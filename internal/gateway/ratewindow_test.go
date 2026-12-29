package gateway

import (
	"slices"
	"testing"
	"time"
)

func TestRateWindow(t *testing.T) {
	t.Parallel()
	t0 := time.Unix(1_800_000_000, 0).UTC()
	type hit struct {
		id   string
		at   time.Duration // after t0
		want bool
	}
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name              string
		keep              time.Duration
		perMinute, perDay int
		hits              []hit
		held              []string // the ids the window remembers after the last hit
	}{
		{name: "per-minute cap", keep: time.Minute, perMinute: 2,
			hits: []hit{{"a", 0, true}, {"a", 0, true}, {"a", 59 * time.Second, false}, {"a", time.Minute, true}},
			held: []string{"a"}},
		{name: "ids count apart", keep: time.Minute, perMinute: 1,
			hits: []hit{{"a", 0, true}, {"b", 0, true}, {"a", time.Second, false}, {"b", time.Second, false}},
			held: []string{"a", "b"}},
		{name: "a refused hit does not count", keep: time.Minute, perMinute: 1,
			hits: []hit{{"a", 0, true}, {"a", 30 * time.Second, false}, {"a", time.Minute, true}},
			held: []string{"a"}},
		{name: "per-day cap", keep: day, perMinute: 10, perDay: 3,
			hits: []hit{{"a", 0, true}, {"a", time.Minute, true}, {"a", 2 * time.Minute, true}, {"a", 3 * time.Minute, false},
				{"a", day - time.Second, false}, {"a", day, true}, {"a", day, false}},
			held: []string{"a"}},
		{name: "per-minute cap under a day window", keep: day, perMinute: 2, perDay: 100,
			hits: []hit{{"a", 0, true}, {"a", time.Second, true}, {"a", 2 * time.Second, false}, {"a", time.Minute, true}},
			held: []string{"a"}},
		{name: "minute window forgets an idle id", keep: time.Minute, perMinute: 2,
			hits: []hit{{"a", 0, true}, {"a", 0, true}, {"a", 0, false}, {"b", 61 * time.Second, true}},
			held: []string{"b"}},
		{name: "day window keeps an id for its day", keep: day, perMinute: 2, perDay: 5,
			hits: []hit{{"a", 0, true}, {"b", 2 * time.Minute, true}},
			held: []string{"a", "b"}},
		{name: "day window forgets an id after its day", keep: day, perMinute: 2, perDay: 5,
			hits: []hit{{"a", 0, true}, {"b", 2 * time.Minute, true}, {"b", day + time.Minute, true}},
			held: []string{"b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRateWindow(tc.keep)
			for i, h := range tc.hits {
				if got := w.allow(h.id, t0.Add(h.at), tc.perMinute, tc.perDay); got != h.want {
					t.Fatalf("hit %d (%s at +%v) allowed = %v, want %v", i+1, h.id, h.at, got, h.want)
				}
			}
			var held []string
			for id := range w.hits {
				held = append(held, id)
			}
			slices.Sort(held)
			if !slices.Equal(held, tc.held) {
				t.Fatalf("window remembers %v, want %v", held, tc.held)
			}
		})
	}
}

// TestRateWindowWait: a refused hit hears when the window has room again, by the cap that lasts longer.
func TestRateWindowWait(t *testing.T) {
	t.Parallel()
	t0 := time.Unix(1_800_000_000, 0).UTC()
	w := newRateWindow(24 * time.Hour)
	for i, h := range []struct{ at, want time.Duration }{
		{0, 0},
		{10 * time.Second, 0},
		{20 * time.Second, 40 * time.Second}, // two a minute: the first is a minute old then
		{time.Minute, 0},
		{time.Minute, 24*time.Hour - time.Minute}, // three a day
		{24 * time.Hour, 0},
	} {
		if got := w.wait("a", t0.Add(h.at), 2, 3); got != h.want {
			t.Errorf("hit %d: wait %v, want %v", i+1, got, h.want)
		}
	}
}
