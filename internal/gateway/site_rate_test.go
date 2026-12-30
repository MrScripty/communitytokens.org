package gateway

import (
	"testing"
	"time"
)

// TestSiteRateLimits: /api/site reports the per-key limits the proxy enforces: the defaults until
// admin rate-limit sets others, read at most once in 2 seconds, and the defaults again once
// cleared. The landing page shows these numbers.
func TestSiteRateLimits(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	type limits struct {
		PerMinute int `json:"rate_per_minute"`
		PerDay    int `json:"rate_per_day"`
	}
	site := func() limits {
		t.Helper()
		var v limits
		e.do("GET", "/api/site", nil).want(t, 200).decode(t, &v)
		return v
	}
	if got := site(); got != (limits{DefaultPerMinute, DefaultPerDay}) {
		t.Fatalf("unset: /api/site gave %+v, want %d and %d", got, DefaultPerMinute, DefaultPerDay)
	}
	e.mustAdmin("rate-limit", "30", "300")
	fc.Advance(2 * time.Second)
	if got := site(); got != (limits{30, 300}) {
		t.Errorf("set: /api/site gave %+v, want 30 and 300", got)
	}
	e.mustAdmin("rate-limit", "--clear")
	fc.Advance(2 * time.Second)
	if got := site(); got != (limits{DefaultPerMinute, DefaultPerDay}) {
		t.Errorf("cleared: /api/site gave %+v, want %d and %d", got, DefaultPerMinute, DefaultPerDay)
	}
}
