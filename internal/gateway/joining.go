package gateway

import (
	"context"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
)

// Some badges tell of the day a computer joined (ADR 0098). In the manifest such a badge has a last day (year,
// month, day) and may have a first one (from_year, from_month, from_day), both in Vancouver. The days of one follow
// those of the other, so a computer holds one of them at most. The pages offer the badge of the day by this
// gateway's clock, and none once the last of them is over.

// joinRule: the box was enrolled within the days in p; since it was enrolled.
func joinRule(_ context.Context, _ *Gateway, b *ruleBox, p map[string]int, _ time.Time) (time.Time, bool, error) {
	from, until := joinDays(p)
	return b.CreatedAt, !b.CreatedAt.Before(from) && b.CreatedAt.Before(until), nil
}

// joinDays is when the first day in p begins, the zero time when p has none, and when the last one ends, as the
// gateway's embedded zone gives them.
func joinDays(p map[string]int) (from, until time.Time) {
	if p["from_year"] > 0 {
		from = time.Date(p["from_year"], time.Month(p["from_month"]), p["from_day"], 0, 0, 0, 0, vancouver)
	}
	return from, time.Date(p["year"], time.Month(p["month"]), p["day"]+1, 0, 0, 0, 0, vancouver)
}

// tellsOfJoining reports whether b is a badge for the day a computer joined.
func tellsOfJoining(b badges.Badge) bool { return b.Params["year"] > 0 }

// lastDay is the last day that ends at until, as a date.
func lastDay(until time.Time) time.Time { return until.AddDate(0, 0, -1) }

// joinBadge is the badge that a computer receives which joins at now, with its last day, and false when there is
// none.
func joinBadge(now time.Time) (b badges.Badge, last time.Time, ok bool) {
	for _, b := range badges.All() {
		if from, until := joinDays(b.Params); tellsOfJoining(b) && !now.Before(from) && now.Before(until) {
			return b, lastDay(until), true
		}
	}
	return badges.Badge{}, time.Time{}, false
}

// joiningView is that badge as the pages read it. LastDay is a date such as 2026-12-31.
type joiningView struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	LastDay string `json:"last_day"`
}

func joiningNow(now time.Time) *joiningView {
	b, last, ok := joinBadge(now)
	if !ok {
		return nil
	}
	return &joiningView{ID: b.ID, Label: b.Label, LastDay: last.Format(time.DateOnly)}
}
