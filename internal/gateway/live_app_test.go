package gateway

import (
	"net/http"
	"strings"
	"testing"
)

// TestLiveAppFrame: the showcase may show Box Fighters at its one address in a frame, and the pages
// outside it keep the site's own policy (ADR 0066). TestShowcaseEntryPolicy covers the page of each entry.
func TestLiveAppFrame(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.Site = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("page")) })
	})
	want := wantCSP("https://*.communitytokens.org") + wantLiveAppFrame
	if got := e.do("GET", "/showcase", nil).want(t, 200).hdr.Get("Content-Security-Policy"); got != want {
		t.Errorf("/showcase: policy %q, want %q", got, want)
	}
	for _, path := range []string{"/", "/messenger", "/dashboard", "/security", "/hero", "/api/boxes", "/browser-node"} {
		if got := e.do("GET", path, nil).hdr.Get("Content-Security-Policy"); got == "" || strings.Contains(got, "frame-src") {
			t.Errorf("%s: policy %q, want one without a frame-src", path, got)
		}
	}
}
