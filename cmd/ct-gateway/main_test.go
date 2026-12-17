package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// TestServeFlags: --origin defaults to https://<domain>; a local run on the .localhost domain
// serves the page, its CSP, the boxes' CORS origin and the install command on that origin.
func TestServeFlags(t *testing.T) {
	cfg, err := parseServe(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.domain != "communitytokens.org" || cfg.origin != "https://communitytokens.org" || cfg.listen != "127.0.0.1:8080" {
		t.Errorf("defaults %+v", cfg)
	}
	cfg, err = parseServe([]string{"--domain", "communitytokens.localhost"})
	if err != nil || cfg.origin != "https://communitytokens.localhost" {
		t.Errorf("origin from domain: %+v %v", cfg, err)
	}
	if _, err := parseServe([]string{"stray"}); err == nil {
		t.Error("a stray argument was accepted")
	}

	const origin = "http://communitytokens.localhost:8080"
	cfg, err = parseServe([]string{"--domain", "communitytokens.localhost", "--origin", origin})
	if err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	hub, gw, err := newSite(t.Context(), st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	serve := func(method, host, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = host
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, r)
		return rec
	}

	page := serve("GET", "communitytokens.localhost:8080", "/", "")
	if page.Code != 200 || page.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		!strings.Contains(page.Body.String(), "<title>Community Tokens</title>") {
		t.Fatalf("page: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src 'self' http://*.communitytokens.localhost:8080;") {
		t.Errorf("CSP %q", csp)
	}
	if css := serve("GET", "communitytokens.localhost:8080", "/style.css", ""); css.Code != 200 {
		t.Errorf("style.css: %d", css.Code)
	}
	pre := serve("OPTIONS", "sevslaptop.communitytokens.localhost:8080", "/v1/chat/completions", "")
	if pre.Code != 204 || pre.Header().Get("Access-Control-Allow-Origin") != origin {
		t.Errorf("preflight %d %q", pre.Code, pre.Header().Get("Access-Control-Allow-Origin"))
	}

	var out bytes.Buffer
	if err := gateway.Admin(t.Context(), st, []string{"invite", "flag test"}, &out); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]string{"invite": strings.TrimSpace(out.String()), "box": "sevslaptop"})
	start := serve("POST", "communitytokens.localhost:8080", "/api/enroll/start", string(b))
	var st1 struct{ Command string }
	if start.Code != 200 || json.Unmarshal(start.Body.Bytes(), &st1) != nil ||
		!strings.HasPrefix(st1.Command, "curl -fsSL "+origin+"/install.sh | sh -s -- ") {
		t.Errorf("start: %d %s", start.Code, start.Body)
	}

	for _, bad := range []string{"http://localhost:8080", "ftp://communitytokens.localhost", "communitytokens.localhost:8080"} {
		cfg.origin = bad
		if h, _, err := newSite(t.Context(), openStore(t), cfg); err == nil {
			h.Close()
			t.Errorf("origin %q accepted", bad)
		}
	}
}

// TestDashboardPage: /dashboard on the apex is the dashboard page, served with the landing page's
// headers and Content-Security-Policy.
func TestDashboardPage(t *testing.T) {
	cfg, err := parseServe(nil)
	if err != nil {
		t.Fatal(err)
	}
	hub, gw, err := newSite(t.Context(), openStore(t), cfg)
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
	page, dash := get("communitytokens.org", "/"), get("communitytokens.org", "/dashboard")
	if dash.Code != 200 || !strings.Contains(dash.Body.String(), "<title>Community Compute Dashboard</title>") {
		t.Fatalf("dashboard: %d %.200s", dash.Code, dash.Body)
	}
	for _, h := range []string{"Content-Type", "Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Cache-Control"} {
		if got, want := dash.Header().Get(h), page.Header().Get(h); got != want || got == "" {
			t.Errorf("%s: dashboard %q, landing page %q", h, got, want)
		}
	}
	if r := get("www.communitytokens.org", "/dashboard"); r.Code != 200 {
		t.Errorf("www: %d", r.Code)
	}
	if r := get("sevslaptop.communitytokens.org", "/dashboard"); r.Code != 404 {
		t.Errorf("a box host serves no dashboard: %d", r.Code)
	}
}

// TestDonateFlag: --donate-url takes a Stripe payment link, which /api/site gives the page; any
// other URL stops serve before it listens.
func TestDonateFlag(t *testing.T) {
	cfg, err := parseServe(nil)
	if err != nil || cfg.donate != "" {
		t.Fatalf("default %+v %v", cfg, err)
	}
	const link = "https://buy.stripe.com/test_abc123"
	cfg, err = parseServe([]string{"--donate-url", link})
	if err != nil || cfg.donate != link {
		t.Fatalf("flag %+v %v", cfg, err)
	}
	hub, gw, err := newSite(t.Context(), openStore(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/site", nil)
	r.Host = "communitytokens.org"
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, r)
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"donate_url":"`+link+`","max_tokens":4096,"gateway_name":"Vancouver Community Gateway","rate_per_minute":120,"rate_per_day":2000}` {
		t.Fatalf("site: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"https://example.org/donate", "http://buy.stripe.com/abc"} {
		cfg.donate = bad
		if h, _, err := newSite(t.Context(), openStore(t), cfg); err == nil {
			h.Close()
			t.Errorf("donate URL %q accepted", bad)
		}
	}

	// A query string or fragment stops serve at start-up with a message that says so; main prints
	// it and exits 1.
	for _, bad := range []string{"https://buy.stripe.com/test_abc123?locale=fr-CA", "https://buy.stripe.com/test_abc123#x",
		"https://buy.stripe.com/test_abc123?"} {
		done := make(chan error, 1)
		go func() {
			done <- serve(t.Context(), []string{"--db", filepath.Join(t.TempDir(), "ct.db"), "--listen", "127.0.0.1:0",
				"--internal-listen", "127.0.0.1:0", "--donate-url", bad})
		}()
		select {
		case err := <-done:
			want := `donate URL "` + bad + `": must have no query string or fragment (nothing from ? or #)`
			if err == nil || err.Error() != want {
				t.Errorf("serve --donate-url %q: %v, want %q", bad, err, want)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("serve --donate-url %q started serving", bad)
		}
	}
}

// TestVersionLine: an unstamped build says dev; scripts/build.sh stamps the agent's version and
// the commit with -ldflags -X main.version=... -X main.revision=....
func TestVersionLine(t *testing.T) {
	if got := versionLine(); got != "ct-gateway dev (dev)" {
		t.Errorf("versionLine() = %q", got)
	}
	version, revision = "0.1.0", "1d2cb0d"
	t.Cleanup(func() { version, revision = "dev", "dev" })
	if got := versionLine(); got != "ct-gateway 0.1.0 (1d2cb0d)" {
		t.Errorf("stamped versionLine() = %q", got)
	}
}
