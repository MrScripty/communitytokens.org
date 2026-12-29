package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTrustedProxiesClientIP (#512): when trusted proxy CIDRs are configured, clientIP peels
// trusted proxy addresses off X-Forwarded-For from right to left while refusing spoofed addresses
// from untrusted peers.
func TestTrustedProxiesClientIP(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	if err := e.gw.SetTrustedProxies([]string{"172.31.0.0/16", "2001:db8:1::/48", "198.51.100.20"}); err != nil {
		t.Fatalf("SetTrustedProxies: %v", err)
	}
	for _, tc := range []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{
			name:   "alb hop behind caddy",
			remote: "127.0.0.1:5555",
			xff:    []string{"203.0.113.5, 172.31.12.34"},
			want:   "203.0.113.5",
		},
		{
			name:   "spoofed left entry ignored",
			remote: "127.0.0.1:5555",
			xff:    []string{"1.2.3.4, 203.0.113.5, 172.31.12.34"},
			want:   "203.0.113.5",
		},
		{
			name:   "direct attacker forging trusted vpc ip cannot spoof",
			remote: "127.0.0.1:5555",
			xff:    []string{"1.2.3.4, 172.31.12.34, 198.51.100.9"},
			want:   "198.51.100.9",
		},
		{
			name:   "multiple trusted hops peeled right to left",
			remote: "127.0.0.1:5555",
			xff:    []string{"1.2.3.4, 203.0.113.8, 198.51.100.20, 172.31.0.10"},
			want:   "203.0.113.8",
		},
		{
			name:   "multiple X-Forwarded-For headers joined in order",
			remote: "127.0.0.1:5555",
			xff:    []string{"1.2.3.4", "203.0.113.11, 172.31.2.3"},
			want:   "203.0.113.11",
		},
		{
			name:   "ipv6 trusted proxy peeled",
			remote: "[::1]:5555",
			xff:    []string{"2001:db8:2::9, 2001:db8:1::5"},
			want:   "2001:db8:2::9",
		},
		{
			name:   "all entries trusted returns leftmost trusted hop",
			remote: "127.0.0.1:5555",
			xff:    []string{"172.31.12.34"},
			want:   "172.31.12.34",
		},
		{
			name:   "direct trusted peer without caddy",
			remote: "172.31.12.34:44321",
			xff:    []string{"1.2.3.4, 203.0.113.42"},
			want:   "203.0.113.42",
		},
		{
			name:   "untrusted direct peer ignores X-Forwarded-For",
			remote: "198.51.100.7:4444",
			xff:    []string{"203.0.113.5, 172.31.12.34"},
			want:   "198.51.100.7",
		},
		{
			name:   "invalid entry stops walk safely",
			remote: "127.0.0.1:5555",
			xff:    []string{"203.0.113.5, not-an-ip, 172.31.12.34"},
			want:   "172.31.12.34",
		},
		{
			name:   "invalid rightmost entry falls back to peer",
			remote: "127.0.0.1:5555",
			xff:    []string{"203.0.113.5, bogus"},
			want:   "127.0.0.1",
		},
	} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/site", nil)
		r.RemoteAddr = tc.remote
		for _, v := range tc.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := e.gw.clientIP(r); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	for _, bad := range []string{"not-a-cidr", "172.31.0.0/33", "203.0.113.1/abc"} {
		if err := e.gw.SetTrustedProxies([]string{bad}); err == nil {
			t.Errorf("SetTrustedProxies(%q) succeeded, want error", bad)
		}
	}

	// End-to-end key minting: two real clients behind the same ALB IP have separate limits, while
	// one client routed across rotating ALB IPs shares one limit.
	for i := 0; i < 5; i++ {
		albIP := fmt.Sprintf("172.31.0.%d", i+10)
		e.do("POST", "/api/keys", map[string]any{"accept": true},
			"X-Forwarded-For", "203.0.113.50, "+albIP).want(t, http.StatusOK)
	}
	e.do("POST", "/api/keys", map[string]any{"accept": true},
		"X-Forwarded-For", "203.0.113.50, 172.31.9.9").want(t, http.StatusTooManyRequests)
	e.do("POST", "/api/keys", map[string]any{"accept": true},
		"X-Forwarded-For", "203.0.113.51, 172.31.0.10").want(t, http.StatusOK)
}

// TestFloodLimiterBoundedMemory (#512): the per-IP token bucket enforces burst and sustained rates,
// returns positive Retry-After durations, refills over time, and caps memory to maxEntries under
// high-cardinality address floods.
func TestFloodLimiterBoundedMemory(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	l := newIPFloodLimiter(64)

	// Burst of 5 at 60/min (1/s): 5 succeed, 6th waits 1s.
	for i := 0; i < 5; i++ {
		if wait := l.allow("203.0.113.1", t0, 60, 5); wait != 0 {
			t.Fatalf("hit %d: got wait %v, want 0", i+1, wait)
		}
	}
	if wait := l.allow("203.0.113.1", t0, 60, 5); wait <= 0 || wait > time.Second {
		t.Fatalf("6th hit: got wait %v, want (0, 1s]", wait)
	}
	// After 1 second, one token has refilled.
	if wait := l.allow("203.0.113.1", t0.Add(time.Second), 60, 5); wait != 0 {
		t.Fatalf("after 1s refill: got wait %v, want 0", wait)
	}
	if wait := l.allow("203.0.113.1", t0.Add(time.Second), 60, 5); wait <= 0 {
		t.Fatalf("immediate repeat after refill: got wait %v, want > 0", wait)
	}

	// Distributed flood of 500 distinct IPs must never exceed maxEntries (64).
	for i := 0; i < 500; i++ {
		ip := fmt.Sprintf("198.51.%d.%d", i/250, i%250)
		_ = l.allow(ip, t0.Add(2*time.Second), 60, 5)
		if n := l.size(); n > 64 {
			t.Fatalf("after %d unique IPs: size = %d, exceeds maxEntries 64", i+1, n)
		}
	}
}

// TestPublicFloodLimits (#512): unauthenticated reads, binary downloads and WebSocket handshakes
// enforce per-IP flood limits with 429 and Retry-After while leaving other clients and the internal
// TLS-ask listener unaffected.
func TestPublicFloodLimits(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	fc := newFakeClock()
	fc.set(t0)
	dlDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dlDir, "install.sh"), []byte("#!/bin/sh\necho ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "ct-agent-linux-arm64"), []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}

	e := newGatewayEnv(t, fc, func(g *Gateway) {
		g.DLDir = dlDir
	})

	// admin ip-rate lowers the general per-IP limit live; out-of-range values are refused.
	for _, bad := range [][]string{{"ip-rate"}, {"ip-rate", "5"}, {"ip-rate", "60001"}, {"ip-rate", "abc"}} {
		if _, err := e.admin(bad...); err == nil {
			t.Errorf("admin %v succeeded, want error", bad)
		}
	}
	out := e.mustAdmin("ip-rate", "12")
	if !strings.Contains(out, "12") {
		t.Errorf("admin ip-rate 12 output = %q", out)
	}

	// With ip-rate 12: 12 public reads succeed for one IP, the 13th returns 429 with
	// Retry-After and JSON error.
	for i := 0; i < 12; i++ {
		e.do("GET", "/api/boxes", nil, "X-Forwarded-For", "203.0.113.10").want(t, http.StatusOK)
	}
	limited := e.do("GET", "/api/boxes", nil, "X-Forwarded-For", "203.0.113.10")
	limited.wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	if ra, err := strconv.Atoi(limited.hdr.Get("Retry-After")); err != nil || ra < 1 {
		t.Errorf("Retry-After = %q (%v), want positive integer seconds", limited.hdr.Get("Retry-After"), err)
	}
	// Another IP is unaffected.
	e.do("GET", "/api/boxes", nil, "X-Forwarded-For", "203.0.113.11").want(t, http.StatusOK)
	// Internal TLS-ask listener is unaffected.
	req, err := http.NewRequestWithContext(t.Context(), "GET", e.internal.URL+"/internal/tls-ask?domain=communitytokens.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	doReq(t, req).want(t, http.StatusOK)

	// Advancing clock past one token interval restores 200.
	fc.set(t0.Add(6 * time.Second))
	e.do("GET", "/api/boxes", nil, "X-Forwarded-For", "203.0.113.10").want(t, http.StatusOK)

	// Clearing ip-rate restores the 600/min default.
	clearOut := e.mustAdmin("ip-rate", "--clear")
	if !strings.Contains(clearOut, "600") {
		t.Errorf("admin ip-rate --clear output = %q", clearOut)
	}
	fc.set(t0.Add(10 * time.Second)) // past capTTL so cached ip-rate refreshes

	// Download route (/dl/) enforces its tighter per-IP limit (60/min) and returns 429.
	for i := 0; i < 60; i++ {
		e.do("GET", "/dl/ct-agent-linux-arm64", nil, "X-Forwarded-For", "203.0.113.20").want(t, http.StatusOK)
	}
	dlLimited := e.do("GET", "/dl/ct-agent-linux-arm64", nil, "X-Forwarded-For", "203.0.113.20")
	dlLimited.want(t, http.StatusTooManyRequests)
	if ra, err := strconv.Atoi(dlLimited.hdr.Get("Retry-After")); err != nil || ra < 1 {
		t.Errorf("download Retry-After = %q, want positive integer", dlLimited.hdr.Get("Retry-After"))
	}
	e.do("GET", "/dl/ct-agent-linux-arm64", nil, "X-Forwarded-For", "203.0.113.21").want(t, http.StatusOK)

	// Agent and execution-node handshake routes enforce their tighter per-IP burst (20) before
	// hitting SQLite/upgrade logic.
	for i := 0; i < 20; i++ {
		e.do("GET", "/agent/connect", nil, "X-Forwarded-For", "203.0.113.30").want(t, http.StatusUnauthorized)
	}
	wsLimited := e.do("GET", "/agent/connect", nil, "X-Forwarded-For", "203.0.113.30")
	wsLimited.wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	if ra, err := strconv.Atoi(wsLimited.hdr.Get("Retry-After")); err != nil || ra < 1 {
		t.Errorf("connect Retry-After = %q, want positive integer", wsLimited.hdr.Get("Retry-After"))
	}
	e.do("GET", "/agent/connect", nil, "X-Forwarded-For", "203.0.113.31").want(t, http.StatusUnauthorized)
}
