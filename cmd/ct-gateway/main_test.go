package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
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
	hub, gw, err := newSite(st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	serve := func(method, host, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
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
	if err := gateway.Admin(st, []string{"invite", "flag test"}, &out); err != nil {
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
		if h, _, err := newSite(openStore(t), cfg); err == nil {
			h.Close()
			t.Errorf("origin %q accepted", bad)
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
