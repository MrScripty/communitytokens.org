package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeroProfileRoutesAndEmbeds(t *testing.T) {
	h := Handler()

	for _, p := range []string{"/hero", "/hero/kk-macbook", "/hero/sev"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, p, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("GET %s: %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		if !strings.Contains(rec.Body.String(), "HeroProfile.exe") || !strings.Contains(rec.Body.String(), "CommunityBadges.exe") {
			t.Errorf("GET %s did not serve hero profile page", p)
		}
	}

	for _, bad := range []string{"/hero/", "/hero/ab", "/hero/KK-MACBOOK", "/hero/-bad", "/hero/bad-", "/hero/a/b", "/hero/.."} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, bad, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", bad, rec.Code)
		}
	}

	badgesJS := read(t, "badges.js")
	if !strings.Contains(badgesJS, `"/hero/" + (box || PLACEHOLDER)`) {
		t.Error("badges.js embedCode should link embedded badges to /hero/<box>")
	}
	if !strings.Contains(badgesJS, `"/hero/" + encodeURIComponent(box)`) {
		t.Error("badges.js should link ?box=<name> directly to /hero/<box>")
	}

	lbJS := read(t, "leaderboard.js")
	if !strings.Contains(lbJS, `"/hero/" + encodeURIComponent(r.box)`) {
		t.Error("leaderboard.js should link players to their /hero/<box> profile")
	}

	// Regression: /api/boxes/<name> returns usage.requests_served (not usage.requests),
	// so HeroProfile.exe must read requests_served for the Calls served tile.
	heroJS := read(t, "hero.js")
	if !strings.Contains(heroJS, `u.requests_served`) {
		t.Error("hero.js must read u.requests_served for the Calls served tile")
	}
}
