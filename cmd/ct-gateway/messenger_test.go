package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// TestMessengerPage: serve wires the Public AI Messenger: a box host's address and the site's
// /messenger give the same page, its files load from /_/ on both, and the box host's page has
// its own policy, which reaches only the box host.
func TestMessengerPage(t *testing.T) {
	cfg, err := parseServe(nil)
	if err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertBox(t.Context(), store.Box{Name: "sevslaptop", TokenHash: "x", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	hub, nodes, gw, err := newSite(t.Context(), st, cfg, testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	t.Cleanup(nodes.Close)
	get := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		r.Host = host
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, r)
		return rec
	}
	box, site := get("sevslaptop.communitytokens.org", "/"), get("communitytokens.org", "/messenger")
	for name, r := range map[string]*httptest.ResponseRecorder{"box host": box, "site": site} {
		if r.Code != 200 || r.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
			!strings.Contains(r.Body.String(), "<title>Public AI Messenger</title>") || r.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %q %.120s", name, r.Code, r.Header().Get("Content-Type"), r.Body)
		}
	}
	// The frame around the two differs: a box's page takes its files from /_/ and links to the site (ADR 0082).
	// The messenger inside is one, apart from the same addresses.
	inside := func(r *httptest.ResponseRecorder) string {
		main := regexp.MustCompile(`(?s)<main.*</main>`).FindString(r.Body.String())
		main = regexp.MustCompile(`href="https?://communitytokens\.org/`).ReplaceAllString(main, `href="/`)
		return strings.ReplaceAll(main, `"/_/`, `"/`)
	}
	if got := inside(box); got == "" || got != inside(site) {
		t.Error("the box host and the site serve different messengers")
	}
	if !strings.Contains(box.Body.String(), `<meta property="og:title" content="Ask sevslaptop a question">`) {
		t.Error("the box host's page does not name the box in its preview")
	}
	if csp := box.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self';") || strings.Contains(csp, "*.") {
		t.Errorf("box host CSP %q", csp)
	}
	for _, host := range []string{"sevslaptop.communitytokens.org", "communitytokens.org"} {
		for _, path := range []string{"/_/messenger.js", "/_/window-buttons.js", "/_/messenger.css", "/_/img/bunny-128.png", "/_/frame.css", "/_/fonts/PixelifyCT.ttf"} {
			if r := get(host, path); r.Code != 200 {
				t.Errorf("%s%s: %d", host, path, r.Code)
			}
		}
		// The window script, shared with the site's pages, goes out with the messenger script's headers.
		own, shared := get(host, "/_/messenger.js").Header(), get(host, "/_/window-buttons.js").Header()
		for _, h := range []string{"Content-Type", "Cache-Control", "Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if own.Get(h) != shared.Get(h) {
				t.Errorf("%s/_/window-buttons.js: %s %q, the messenger's script has %q", host, h, shared.Get(h), own.Get(h))
			}
		}
	}
	if r := get("communitytokens.org", "/window-buttons.js"); r.Code != 200 || r.Body.String() != get("communitytokens.org", "/_/window-buttons.js").Body.String() {
		t.Errorf("/window-buttons.js: %d, or not the file the messenger loads", r.Code)
	}
	if r := get("sevslaptop.communitytokens.org", "/_/status"); r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"offline"`) {
		t.Errorf("status: %d %s", r.Code, r.Body)
	}
	if r := get("communitytokens.org", "/"); !strings.Contains(r.Body.String(), "<title>Community Tokens</title>") {
		t.Errorf("the landing page moved: %d %.120s", r.Code, r.Body)
	}
}
