package main

import (
	"net/http/httptest"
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
	hub, gw, err := newSite(t.Context(), st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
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
	if box.Body.String() != site.Body.String() {
		t.Error("the box host and the site serve different pages")
	}
	if csp := box.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self';") || strings.Contains(csp, "*.") {
		t.Errorf("box host CSP %q", csp)
	}
	for _, host := range []string{"sevslaptop.communitytokens.org", "communitytokens.org"} {
		for _, path := range []string{"/_/messenger.js", "/_/messenger.css", "/_/img/bunny-128.png", "/_/fonts/PixelifySans.ttf"} {
			if r := get(host, path); r.Code != 200 {
				t.Errorf("%s%s: %d", host, path, r.Code)
			}
		}
	}
	if r := get("sevslaptop.communitytokens.org", "/_/status"); r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"offline"`) {
		t.Errorf("status: %d %s", r.Code, r.Body)
	}
	if r := get("communitytokens.org", "/"); !strings.Contains(r.Body.String(), "<title>Community Tokens</title>") {
		t.Errorf("the landing page moved: %d %.120s", r.Code, r.Body)
	}
}
