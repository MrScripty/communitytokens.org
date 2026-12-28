package gateway

import (
	"bytes"
	"html"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/web"
)

// entryEnv is a gateway that serves the site's own pages.
func entryEnv(t *testing.T, tune ...func(*Gateway)) *gwEnv {
	t.Helper()
	return newGatewayEnv(t, nil, append([]func(*Gateway){func(g *Gateway) { g.Site = web.Handler() }}, tune...)...)
}

// metaOf is the content of the page's one <meta> with that property or name.
func metaOf(t *testing.T, page, name string) string {
	t.Helper()
	found := regexp.MustCompile(`<meta (?:property|name)="`+regexp.QuoteMeta(name)+`" content="([^"]*)">`).FindAllStringSubmatch(page, -1)
	if len(found) != 1 {
		t.Errorf("the page has %d of <meta %s>, want one", len(found), name)
		return ""
	}
	return html.UnescapeString(found[0][1])
}

// TestShowcaseEntryPages: each entry has a page whose head, written by the gateway, carries what a
// shared link shows: the title, the line, the page's address and a picture that this gateway serves.
// The way into the game is in the HTML, so it needs no script.
func TestShowcaseEntryPages(t *testing.T) {
	t.Parallel()
	e := entryEnv(t)
	entries := web.Entries()
	if len(entries) == 0 {
		t.Fatal("the showcase has no entries")
	}
	for _, en := range entries {
		path := "/showcase/" + en.Name
		got := e.do("GET", path, nil).want(t, 200)
		if ct := got.hdr.Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("%s: content type %q", path, ct)
		}
		page := string(got.body)
		if want := "<title>" + html.EscapeString(en.Title) + " · Community Tokens Showcase</title>"; !strings.Contains(page, want) {
			t.Errorf("%s lacks %q", path, want)
		}
		for name, want := range map[string]string{
			"description": en.Line, "og:title": en.Title, "og:description": en.Line,
			"og:url": "https://communitytokens.org" + path, "og:type": "website", "twitter:card": "summary_large_image",
		} {
			if meta := metaOf(t, page, name); meta != want {
				t.Errorf("%s: %s is %q, want %q", path, name, meta, want)
			}
		}
		file, ours := strings.CutPrefix(metaOf(t, page, "og:image"), "https://communitytokens.org/img/")
		if !ours {
			t.Errorf("%s: og:image is outside this gateway's pictures", path)
			continue
		}
		pic := e.do("GET", "/img/"+file, nil).want(t, 200)
		if ct := pic.hdr.Get("Content-Type"); ct != "image/png" && ct != "image/jpeg" {
			t.Errorf("%s: og:image has type %q, want a PNG or a JPEG", path, ct)
		}
		size, _, err := image.DecodeConfig(bytes.NewReader(pic.body))
		if err != nil {
			t.Errorf("%s: og:image: %v", path, err)
		}
		if w, h := metaOf(t, page, "og:image:width"), metaOf(t, page, "og:image:height"); w != strconv.Itoa(size.Width) || h != strconv.Itoa(size.Height) {
			t.Errorf("%s: og:image is given as %s by %s, and is %d by %d", path, w, h, size.Width, size.Height)
		}
		play := regexp.MustCompile(`<a class="btn go big" href="` + regexp.QuoteMeta(en.Address) + `" target="_blank" rel="noopener noreferrer"><img [^>]*>` + en.Verb + `<span class="visually-hidden"> <bdi>` + regexp.QuoteMeta(html.EscapeString(en.Title)) + `</bdi>, opens in a new tab</span>`)
		if !play.MatchString(page) {
			t.Errorf("%s has no link that opens %s in a tab of its own", path, en.Address)
		}
		if !strings.Contains(page, " by <bdi>"+html.EscapeString(en.By)+"</bdi>") {
			t.Errorf("%s does not credit %s", path, en.By)
		}
	}
}

// TestShowcaseEntryUnknown: a name the showcase lacks, the bare folder and what lies under an entry
// are not found, as is every entry on a gateway that serves no site.
func TestShowcaseEntryUnknown(t *testing.T) {
	t.Parallel()
	e := entryEnv(t)
	for _, path := range []string{"/showcase/", "/showcase/nope", "/showcase/Box-Fighters", "/showcase/box-fighters/", "/showcase/box-fighters/x",
		"/showcase/%2e%2e%2fdashboard", "/showcase/box-fighters.html"} {
		e.do("GET", path, nil).want(t, 404)
	}
	bare := newGatewayEnv(t, nil)
	bare.do("GET", "/showcase/box-fighters", nil).want(t, 404)
}

// TestShowcaseEntryPolicy: an entry's page runs under the policy of /showcase, so Box Fighters may
// play in it and any other address may not (ADR 0066).
func TestShowcaseEntryPolicy(t *testing.T) {
	t.Parallel()
	e := entryEnv(t)
	want := wantCSP("https://*.communitytokens.org") + wantLiveAppFrame
	for _, path := range []string{"/showcase", "/showcase/box-fighters"} {
		got := e.do("GET", path, nil).want(t, 200)
		if csp := got.hdr.Get("Content-Security-Policy"); csp != want {
			t.Errorf("%s: policy %q, want %q", path, csp, want)
		}
		if rp, ns := got.hdr.Get("Referrer-Policy"), got.hdr.Get("X-Content-Type-Options"); rp != "no-referrer" || ns != "nosniff" {
			t.Errorf("%s: Referrer-Policy %q, X-Content-Type-Options %q", path, rp, ns)
		}
	}
	for _, path := range []string{"/showcases/box-fighters", "/api/showcase"} {
		if csp := e.do("GET", path, nil).hdr.Get("Content-Security-Policy"); csp == "" || strings.Contains(csp, "frame-src") {
			t.Errorf("%s: policy %q, want one without a frame-src", path, csp)
		}
	}
}

// TestShowcaseEntryCaching: HEAD gives the headers of GET and no body, and a browser that kept the
// page checks it with its ETag, as with every other page of the site.
func TestShowcaseEntryCaching(t *testing.T) {
	t.Parallel()
	e := entryEnv(t)
	got := e.do("GET", "/showcase/box-fighters", nil).want(t, 200)
	head := e.do("HEAD", "/showcase/box-fighters", nil).want(t, 200)
	if len(head.body) != 0 || head.hdr.Get("Content-Length") != strconv.Itoa(len(got.body)) || head.hdr.Get("Content-Type") != got.hdr.Get("Content-Type") {
		t.Errorf("HEAD: %d bytes, headers %v; GET sent %d", len(head.body), head.hdr, len(got.body))
	}
	etag := got.hdr.Get("ETag")
	if etag == "" || etag != head.hdr.Get("ETag") || got.hdr.Get("Cache-Control") != "no-cache" {
		t.Errorf("ETag %q for GET, %q for HEAD, Cache-Control %q", etag, head.hdr.Get("ETag"), got.hdr.Get("Cache-Control"))
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/showcase/box-fighters", nil)
	r.Host = "communitytokens.org"
	r.Header.Set("If-None-Match", etag)
	if again := e.serve(r); again.status != http.StatusNotModified || len(again.body) != 0 {
		t.Errorf("with its ETag: %d, %d bytes", again.status, len(again.body))
	}
	if other := e.do("GET", "/showcase/battlehorn", nil).want(t, 200).hdr.Get("ETag"); other == etag {
		t.Error("two entries share an ETag")
	}
}

// TestShowcaseEntryOnAnotherGateway: every gateway serves these pages (ADR 0062), so the head gives
// the address of the one that wrote it, whichever of its names the visitor used.
func TestShowcaseEntryOnAnotherGateway(t *testing.T) {
	t.Parallel()
	e := entryEnv(t, func(g *Gateway) {
		g.proxy.Domain = "communitytokens.localhost"
		if err := g.SetOrigin(localOrigin); err != nil {
			t.Fatal(err)
		}
	})
	for _, host := range []string{"communitytokens.localhost:8080", "www.communitytokens.localhost:8080", "127.0.0.1:8080"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/showcase/box-fighters", nil)
		r.Host = host
		got := e.serve(r)
		if got.status != 200 {
			t.Fatalf("%s: %d", host, got.status)
		}
		if u := metaOf(t, string(got.body), "og:url"); u != localOrigin+"/showcase/box-fighters" {
			t.Errorf("%s: og:url %q", host, u)
		}
		if u := metaOf(t, string(got.body), "og:image"); !strings.HasPrefix(u, localOrigin+"/img/") {
			t.Errorf("%s: og:image %q", host, u)
		}
	}
}
