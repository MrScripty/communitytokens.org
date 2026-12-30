package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestBanterLiveAndAuth verifies GET/POST /api/banter: public reads return empty/bunny when idle
// or stale past banterTTL; only active box owner keys can post (consumer/invalid keys rejected);
// valid speakers (bunny, bear, critter, wizard) update the live ephemeral bubble, rate-limit rapid
// posts, sanitize newlines/bidi/length, and never write to SQLite.
func TestBanterLiveAndAuth(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	apr := e.enroll("apr", testCard("apr-host"), "April Rig")
	e.addKey("key_consumer", "ctk_consumer", "", false)

	get := func() apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/banter", nil)
		r.Host = "communitytokens.org"
		return e.serve(r)
	}
	post := func(bearer, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/banter", strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return e.serve(r)
	}

	// Idle state returns bunny with empty text and Cache-Control: no-store.
	r0 := get().want(t, http.StatusOK)
	if cc := r0.hdr.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var got banterEntry
	r0.decode(t, &got)
	if got.Speaker != "bunny" || got.Text != "" {
		t.Fatalf("idle banter = %+v, want empty bunny", got)
	}

	// Unauthenticated and consumer-key posts are rejected.
	post("", `{"speaker":"wizard","text":"hi"}`).wantError(t, http.StatusUnauthorized, "invalid key")
	post("ctk_consumer", `{"speaker":"wizard","text":"hi"}`).wantError(t, http.StatusForbidden, "owner key")

	// Bad speaker, empty text and unknown box are rejected.
	post(apr.ownerKey, `{"speaker":"dragon","text":"hi"}`).wantError(t, http.StatusBadRequest, "speaker")
	post(apr.ownerKey, `{"speaker":"wizard","text":"   \n\t "}`).wantError(t, http.StatusBadRequest, "text")
	post(apr.ownerKey, `{"speaker":"wizard","text":"hi","box":"nobody"}`).wantError(t, http.StatusBadRequest, "unknown box")

	// Valid owner post updates the live bubble for all viewers, cleaning newlines and bidi controls.
	res := post(apr.ownerKey, `{"speaker":"wizard","text":"Keep your VRAM warm,\n\u202e friends!","model":"qwen4:35b-a3b"}`).want(t, http.StatusOK)
	got = banterEntry{}
	res.decode(t, &got)
	if got.Speaker != "wizard" || got.Text != "Keep your VRAM warm, friends!" || got.Box != "apr" || got.Model != "qwen4:35b-a3b" || got.Turn != 1 {
		t.Fatalf("posted banter = %+v", got)
	}

	// Public GET sees the exact live turn.
	got = banterEntry{}
	get().want(t, http.StatusOK).decode(t, &got)
	if got.Speaker != "wizard" || got.Text != "Keep your VRAM warm, friends!" || got.Turn != 1 {
		t.Fatalf("public GET banter = %+v", got)
	}

	// Posting again within 2 seconds is rate limited; after 2 seconds succeeds and increments turn.
	post(apr.ownerKey, `{"speaker":"bunny","text":"Too fast!"}`).want(t, http.StatusTooManyRequests)
	fc.Advance(banterMinGap)
	longText := strings.Repeat("a", 200)
	res = post(apr.ownerKey, `{"speaker":"bunny","text":"`+longText+`"}`).want(t, http.StatusOK)
	got = banterEntry{}
	res.decode(t, &got)
	if got.Speaker != "bunny" || len([]rune(got.Text)) != maxBanterRunes || got.Turn != 2 {
		t.Fatalf("clamped banter = speaker=%q len=%d turn=%d", got.Speaker, len([]rune(got.Text)), got.Turn)
	}

	// After banterTTL without updates, GET smoothly returns empty so the UI falls back to default copy.
	fc.Advance(banterTTL + time.Second)
	got = banterEntry{}
	get().want(t, http.StatusOK).decode(t, &got)
	if got.Text != "" || got.Speaker != "bunny" {
		t.Fatalf("expired banter = %+v, want empty bunny", got)
	}
}
