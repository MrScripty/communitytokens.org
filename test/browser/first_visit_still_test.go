package browser

// The first screen keeps its place while a first visit brings its figures, its fonts and its scripts. Only with
// CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -count=1 -run 'TestFirstVisitStands|TestFirstVisitStreet' ./test/browser/

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/chromedp"
)

// siteWith is the whole site, in front of which hold says what an address waits for, or nil.
func siteWith(t *testing.T, hold func(path string) <-chan struct{}) *httptest.Server {
	t.Helper()
	to, err := url.Parse(startWholeSite(t).origin())
	if err != nil {
		t.Fatal(err)
	}
	site := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(to); r.Out.Host = to.Host },
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gate := hold(r.URL.Path); gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		site.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestFirstVisitStandsStill: the parts of the first screen keep their places when the figures come, and again when
// the two pixel fonts do. Until those are there, a font of the visitor's own stands in for each.
func TestFirstVisitStandsStill(t *testing.T) {
	skipWithoutBrowser(t)
	const scripted = `document.documentElement.classList.contains("js")`
	for _, pg := range []struct {
		name, path   string
		width        int64
		ready, shown string
		parts        []string
	}{
		{"home", "/", 390, scripted, `document.querySelectorAll("#net-svg .node").length > 0`, []string{".night h1", "#network-window", ".net-base", ".ways"}},
		{"home", "/", 1440, scripted, `document.querySelectorAll("#net-svg .node").length > 0`, []string{".night h1", "#network-window", ".net-base", ".ways"}},
		{"dashboard", "/dashboard", 390, scripted, `/\d/.test(document.querySelector("[data-stat=tokens_all]").textContent)`, []string{"#stats-window"}},
		{"dashboard", "/dashboard", 1440, scripted, `/\d/.test(document.querySelector("[data-stat=tokens_all]").textContent)`, []string{"#stats-window", ".consoles"}},
		{"messenger", "/messenger", 390, `!document.querySelector("#group-contact-item").hidden`, `document.querySelector("#status").textContent.startsWith("Connected to ")`, []string{"#chat", ".transcript"}},
		{"messenger", "/messenger", 1440, `!document.querySelector("#group-contact-item").hidden`, `document.querySelector("#status").textContent.startsWith("Connected to ")`, []string{"#chat", ".transcript"}},
	} {
		vp := viewport{name: "still-1440", width: 1440, height: 900, scale: 1}
		if pg.width == 390 {
			vp = viewport{name: "still-390", width: 390, height: 844, scale: 2, mobile: true}
		}
		t.Run(vp.name+"-"+pg.name, func(t *testing.T) {
			figures, fonts := make(chan struct{}), make(chan struct{})
			showFigures, showFonts := sync.OnceFunc(func() { close(figures) }), sync.OnceFunc(func() { close(fonts) })
			srv := siteWith(t, func(p string) <-chan struct{} {
				switch {
				case strings.HasPrefix(p, "/api/"):
					return figures
				case path.Ext(p) == ".ttf":
					return fonts
				}
				return nil
			})
			t.Cleanup(func() { showFigures(); showFonts() })

			p := newTab(t, vp)
			tops := func() []int {
				return eval[[]int](p, "where the parts stand", `["`+strings.Join(pg.parts, `", "`)+`"].map((sel) => Math.round(document.querySelector(sel).getBoundingClientRect().top))`)
			}
			p.before(`AbortSignal.timeout = null`) // no call of common.js gives up
			p.do("open "+pg.path, chromedp.Evaluate[chromedp.Void]("location.href = "+jsString(srv.URL+pg.path)))
			p.wait("the page of "+pg.path+" before its figures", `document.readyState !== "loading" && !!document.querySelector("#main") && `+pg.ready, patience)
			empty := tops()
			showFigures()
			p.wait("the figures of "+pg.path, pg.shown, patience)
			full := tops()
			showFonts()
			p.wait("the fonts", `document.fonts.status === "loaded"`, patience)
			drawn := tops()
			for i, part := range pg.parts {
				if d := full[i] - empty[i]; d < -2 || d > 2 {
					t.Errorf("%s: %s moves from %d to %d px as the figures come", pg.path, part, empty[i], full[i])
				}
				if d := drawn[i] - full[i]; d < -2 || d > 2 {
					t.Errorf("%s: %s moves from %d to %d px as the fonts come", pg.path, part, full[i], drawn[i])
				}
			}
		})
	}
}

// TestFirstVisitStreet: the shelf of the heroes comes with the script. Until then the street at the foot of the page
// waits below the first screen, so nobody sees it move away.
func TestFirstVisitStreet(t *testing.T) {
	skipWithoutBrowser(t)
	never := make(chan struct{})
	srv := siteWith(t, func(p string) <-chan struct{} {
		if path.Ext(p) == ".js" {
			return never
		}
		return nil
	})
	p := newTab(t, viewport{name: "still-1440", width: 1440, height: 900, scale: 1})
	p.do("open /hero", chromedp.Evaluate[chromedp.Void]("location.href = "+jsString(srv.URL+"/hero")))
	p.wait("the sheets", `!!document.querySelector(".ground") && document.styleSheets.length > 2`, patience)
	if top := eval[float64](p, "the street", `document.querySelector(".ground").getBoundingClientRect().top`); top < 900 {
		t.Errorf("the street stands at %.0f px of a screen 900 px high before the shelf has come", top)
	}
}
