package gateway

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/web"
)

const (
	testAnalyticsID = "G-TEST123456"
	visitsTag       = `<script src="/_/visits.js" defer></script>`
)

// TestAdminAnalyticsID: admin analytics-id stores a Google Analytics Measurement ID, off removes it, and
// anything else is refused and leaves the setting as it was.
func TestAdminAnalyticsID(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	if !strings.Contains(AdminUsage, "\n  analytics-id G-XXXXXXXXXX ") || !strings.Contains(AdminUsage, "\n  analytics-id off ") {
		t.Errorf("the usage lacks analytics-id:\n%s", AdminUsage)
	}
	if out := e.mustAdmin("analytics-id", testAnalyticsID); out != "visits are counted under "+testAnalyticsID+"\n" {
		t.Errorf("analytics-id printed %q", out)
	}
	for _, bad := range [][]string{{}, {""}, {"G-"}, {"G-abc1234567"}, {"g-ABC1234567"}, {"UA-12345-1"}, {"GTM-ABCDEFG"}, {"AW-123456789"},
		{"G-ABC1234567 "}, {"G-ABC1234567\n"}, {`G-ABC"><scrip`}, {"G-ABC1234567", "off"}, {"G-ABCDEFGHIJKLMNOPQRSTU"}, {"--clear"}, {"on"}} {
		if out, err := e.admin(append([]string{"analytics-id"}, bad...)...); err == nil || out != "" || !strings.Contains(err.Error(), "G-XXXXXXXXXX") {
			t.Errorf("analytics-id %q: %v, printed %q; want a refusal that shows the form", bad, err, out)
		}
	}
	if v, _ := e.st.Setting(t.Context(), "analytics_id"); v != testAnalyticsID {
		t.Errorf("a refused analytics-id changed the setting to %q", v)
	}
	if out := e.mustAdmin("analytics-id", "off"); out != "visits are no longer counted\n" {
		t.Errorf("off printed %q", out)
	}
	if v, _ := e.st.Setting(t.Context(), "analytics_id"); v != "" {
		t.Errorf("off left %q", v)
	}
}

// visitsEnv is a gateway with the site, the messenger, one box and one live entry of a maker, and the
// address of a page of each kind that it serves, by host and path.
func visitsEnv(t *testing.T) (entryEnv, [][2]string) {
	t.Helper()
	e := newShelfEnv(t, func(g *Gateway) { g.Chat = web.Chat() })
	e.enroll("sevslaptop", testCard("sevs-mbp"), "Studio laptop")
	sent := e.send(e.maker("ada"), map[string]any{"title": "Moss", "name": "moss-garden"})
	e.decide(sent.Revision, "live", "", false)
	const host = "communitytokens.org"
	pages := [][2]string{{"sevslaptop." + host, "/"}, {host, "/hero/sevslaptop"}, {host, "/hero/nobody"},
		{host, "/showcase/" + web.Entries()[0].Name}, {host, "/showcase/moss-garden"}}
	for _, p := range web.Previews() {
		if p.Path != "" {
			pages = append(pages, [2]string{host, p.Path})
		}
	}
	return e, pages
}

func (e *gwEnv) at(host, path string) apiResp {
	e.t.Helper()
	r := httptest.NewRequestWithContext(e.t.Context(), "GET", path, nil)
	r.Host = host
	return e.serve(r)
}

// TestVisitsOnEveryPage: a gateway counts nothing until its steward gives an ID. From then on every page
// carries the script, on the site and at a box's own address, and off takes it away again. The policy of
// a page is the same either way, and allows no other site.
func TestVisitsOnEveryPage(t *testing.T) {
	t.Parallel()
	e, pages := visitsEnv(t)
	policies := map[[2]string]string{}
	look := func(when string, want int) {
		t.Helper()
		for _, p := range pages {
			got := e.at(p[0], p[1]).want(t, http.StatusOK)
			if n := strings.Count(string(got.body), visitsTag); n != want {
				t.Errorf("%s, %s%s has the script %d times, want %d", when, p[0], p[1], n, want)
			}
			policy := got.hdr.Get("Content-Security-Policy")
			if was, ok := policies[p]; ok && was != policy || policy == "" || strings.Contains(policy, "google") {
				t.Errorf("%s, %s%s: policy %q, before %q", when, p[0], p[1], policy, was)
			}
			policies[p] = policy
			frame := http.StatusNotFound
			if want == 1 {
				frame = http.StatusOK
			}
			e.at(p[0], "/_/visit").want(t, frame)
			e.at(p[0], "/_/visits.js").want(t, http.StatusOK)
		}
	}
	look("before the steward gives an ID", 0)
	e.mustAdmin("analytics-id", testAnalyticsID)
	e.clock.Advance(capTTL)
	look("with an ID", 1)
	e.mustAdmin("analytics-id", "off")
	e.clock.Advance(capTTL)
	look("off again", 0)
	// A value that the command refuses, written straight to the table, counts as none.
	if err := e.st.SetSetting(t.Context(), "analytics_id", `G-"><script>`); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(capTTL)
	look("with a value that is no ID", 0)
}

// TestVisitsOnTheAlias: a page asked for at the gateway's second address or at a name that no box has
// leads to no count of its own.
func TestVisitsOnTheAlias(t *testing.T) {
	t.Parallel()
	e := siteEnv(t, func(g *Gateway) {
		g.Chat = web.Chat()
		if err := g.SetAlias("vancouver.communitytokens.org"); err != nil {
			t.Fatal(err)
		}
	})
	e.mustAdmin("analytics-id", testAnalyticsID)
	if got := e.at("vancouver.communitytokens.org", "/badges").want(t, http.StatusTemporaryRedirect); got.hdr.Get("Location") != testSite+"/badges" {
		t.Errorf("the alias leads to %q", got.hdr.Get("Location"))
	}
	if page := string(e.at("www.communitytokens.org", "/badges").want(t, http.StatusOK).body); !strings.Contains(page, visitsTag) || metaOf(t, page, "og:url") != testSite+"/badges" {
		t.Error("www counts nothing, or under another address than the site's")
	}
	e.at("nobody.communitytokens.org", "/_/visit").want(t, http.StatusNotFound)
	e.at("gateway.communitytokens.org", "/_/visit").want(t, http.StatusNotFound)
}

// TestVisitFrame: the document that holds Google's script has an origin of its own, so it reaches neither
// the page nor its storage. It runs our one script and Google's, and speaks with the hosts of Google
// Analytics alone.
func TestVisitFrame(t *testing.T) {
	t.Parallel()
	e, _ := visitsEnv(t)
	e.mustAdmin("analytics-id", testAnalyticsID)
	for _, host := range []string{"communitytokens.org", "sevslaptop.communitytokens.org"} {
		got := e.at(host, "/_/visit").want(t, http.StatusOK)
		page := string(got.body)
		scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(page, -1)
		if len(scripts) != 1 || strings.Count(page, "<script") != 1 {
			t.Fatalf("%s: the frame has %d scripts", host, strings.Count(page, "<script"))
		}
		sum := sha256.Sum256([]byte(scripts[0][1]))
		want := "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "' https://www.googletagmanager.com; " +
			"connect-src https://www.googletagmanager.com https://*.google-analytics.com https://analytics.google.com https://*.analytics.google.com; " +
			"img-src https://www.googletagmanager.com https://*.google-analytics.com; " +
			"frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
		if policy := got.hdr.Get("Content-Security-Policy"); policy != want {
			t.Errorf("%s: policy\n%q, want\n%q", host, policy, want)
		}
		for name, value := range map[string]string{"Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-cache",
			"Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "",
			"Cross-Origin-Embedder-Policy": "credentialless"} {
			if v := got.hdr.Get(name); v != value {
				t.Errorf("%s: %s is %q, want %q", host, name, v, value)
			}
		}
		if !strings.Contains(page, `data-id="`+testAnalyticsID+`"`) {
			t.Errorf("%s: the frame names another ID: %.200s", host, page)
		}
	}
}

// TestHeroOfNobodyKeepsItsName: an address with a name that no box has counts as the page of every
// profile, so what somebody typed there goes nowhere.
func TestHeroOfNobodyKeepsItsName(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	e.enroll("sevslaptop", testCard("sevs-mbp"), "Studio laptop")
	for path, want := range map[string]string{"/hero/sevslaptop": "/hero/sevslaptop", "/hero/my-own-secret": "/hero", "/hero": "/hero"} {
		page := string(e.do("GET", path, nil).want(t, http.StatusOK).body)
		if got := metaOf(t, page, "og:url"); got != testSite+want {
			t.Errorf("%s counts as %q, want %q", path, got, testSite+want)
		}
	}
}

// TestPagesGoOutOneWay: only the pages that members publish, which run no script, and the steward's desk,
// which one person uses, leave the gateway by a way that adds no count. A new way to write a page fails here.
func TestPagesGoOutOneWay(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]int{"showcase_entry.go": 1, "showcase.go": 2, "visits.go": 1, "lost.go": 1, "desk.go": 1}[f.Name()]
		if n := strings.Count(string(b), `"text/html`); n != want {
			t.Errorf("%s writes a page in %d places, want %d: a page of ours goes out through serveWritten, g.site or notFound, which count it", f.Name(), n, want)
		}
	}
}
