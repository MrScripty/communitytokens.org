package gateway

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/web"
)

// TestPagePreviews: the gateway serves every page of the site with the tags of its preview, under the
// gateway's own address whichever of its names the visitor used, and serves the picture they name.
func TestPagePreviews(t *testing.T) {
	t.Parallel()
	regional := func(g *Gateway) {
		g.proxy.Domain = "frankfurt.communitytokens.org"
		if err := g.SetOrigin("https://frankfurt.communitytokens.org"); err != nil {
			t.Fatal(err)
		}
	}
	chat := func(g *Gateway) { g.Chat = web.Chat() }
	for host, e := range map[string]*gwEnv{"communitytokens.org": siteEnv(t, chat), "frankfurt.communitytokens.org": siteEnv(t, chat, regional)} {
		site := "https://" + host
		for _, p := range web.Previews() {
			if p.Path == "" {
				continue
			}
			for _, name := range []string{host, "www." + host} {
				r := httptest.NewRequestWithContext(t.Context(), "GET", p.Path, nil)
				r.Host = name
				got := e.serve(r).want(t, 200)
				page := string(got.body)
				for tag, want := range map[string]string{
					"og:title": p.Title, "og:description": p.Line, "og:url": site + p.Path,
					"og:image:alt": p.Alt, "twitter:card": "summary_large_image", "og:locale": "en_CA",
				} {
					if text := metaOf(t, page, tag); text != want {
						t.Errorf("%s%s: %s is %q, want %q", name, p.Path, tag, text, want)
					}
				}
				if at := metaOf(t, page, "og:image"); !strings.HasPrefix(at, site+p.Picture+"?v=") {
					t.Errorf("%s%s: the picture is at %q", name, p.Path, at)
				}
				r = httptest.NewRequestWithContext(t.Context(), "GET", p.Path, nil)
				r.Host = name
				r.Header.Set("If-None-Match", got.hdr.Get("ETag"))
				if again := e.serve(r); again.status != http.StatusNotModified || got.hdr.Get("ETag") == "" {
					t.Errorf("%s%s with its ETag %q: %d", name, p.Path, got.hdr.Get("ETag"), again.status)
				}
			}
			r := httptest.NewRequestWithContext(t.Context(), "GET", p.Picture, nil)
			r.Host = host
			pic := e.serve(r).want(t, 200)
			if size, err := png.DecodeConfig(bytes.NewReader(pic.body)); err != nil || size.Width != 1200 || size.Height != 630 {
				t.Errorf("%s%s: %d by %d, %v", host, p.Picture, size.Width, size.Height, err)
			}
		}
	}
}

// TestBoxPreview: the page at a box's own address says which computer answers there. It gives that
// address, and the picture from the site, since a box's address serves no picture.
func TestBoxPreview(t *testing.T) {
	t.Parallel()
	e := siteEnv(t, func(g *Gateway) { g.Chat = web.Chat() })
	e.enroll("sevslaptop", testCard("sevs-mbp"), `Studio "laptop"`)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Host = "SevsLaptop.communitytokens.org"
	got := e.serve(r).want(t, 200)
	page := string(got.body)
	messenger, _ := web.PreviewOf("/messenger")
	for tag, want := range map[string]string{
		"og:title": "Ask sevslaptop a question", "og:url": "https://sevslaptop.communitytokens.org/",
		"og:image:alt": messenger.Alt,
	} {
		if text := metaOf(t, page, tag); text != want {
			t.Errorf("%s is %q, want %q", tag, text, want)
		}
	}
	if at := metaOf(t, page, "og:image"); !strings.HasPrefix(at, "https://communitytokens.org"+messenger.Picture+"?v=") {
		t.Errorf("the picture is at %q", at)
	}
	if line := metaOf(t, page, "og:description"); line != "Chat with its AI model in your browser. Somebody in the community shares sevslaptop." || line == messenger.Line {
		t.Errorf("og:description is %q", line)
	}
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Host = "sevslaptop.communitytokens.org"
	r.Header.Set("If-None-Match", got.hdr.Get("ETag"))
	if again := e.serve(r); again.status != http.StatusNotModified {
		t.Errorf("with its ETag: %d", again.status)
	}
	// An address with no box behind it has no page, and so no preview.
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Host = "nobody.communitytokens.org"
	if got := e.serve(r); got.status != 404 || strings.Contains(string(got.body), "og:") {
		t.Errorf("a box that does not exist: %d %s", got.status, got.body)
	}
}
