package browser

// The landing page's headline scrolls on one line from right to left, in headless Chrome at
// 1920x1080 and 390x844. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run TestTicker ./test/browser/
//
// With CT_HOVER_SHOTS=<dir> it also saves the headline, scrolling and static, into <dir>.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestTicker(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []viewport{
		{name: "ticker-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "ticker-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) { tickerWalk(t, vp) })
	}
}

func motion(p *tab, value string) {
	p.t.Helper()
	p.do("motion "+value, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error { return setMotion(ctx, tg, value) }))
	pause(p.t.Context(), 100*time.Millisecond)
}

// tickerX is the left edge of the first sentence now.
func tickerX(p *tab) float64 {
	return eval[float64](p, "ticker position", `document.querySelector("h1 .line").getBoundingClientRect().left`)
}

// drift is how far the headline moves in 500 ms, in px; a seam in the loop gets a second try.
func drift(p *tab) float64 {
	p.t.Helper()
	for i := 0; i < 3; i++ {
		a := tickerX(p)
		pause(p.t.Context(), 500*time.Millisecond)
		if d := tickerX(p) - a; d > -200 && d < 1 {
			return d
		}
	}
	return 1000
}

func tickerWalk(t *testing.T, vp viewport) {
	s := startSite(t)
	p := newTab(t, vp)
	finePointer(p)
	p.do("open the landing page", chromedp.Navigate(s.origin+"/"))
	p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)

	sentences := []string{"1999: The People Shared Music.", "2026: The People Share Compute.", "The Next Frontier: Community-Powered Intelligence."}
	overflow := `document.documentElement.scrollWidth - window.innerWidth`

	// Motion allowed: one line high, animated, moving leftwards at a readable speed.
	motion(p, "no-preference")
	got := eval[map[string]any](p, "headline", `(() => { const h = document.querySelector("h1"), s = getComputedStyle(h);
		const t = getComputedStyle(h.querySelector(".ticker-track")), r = h.getBoundingClientRect();
		const l = h.querySelector(".line"), lh = l.getBoundingClientRect();
		return { height: r.height, font: parseFloat(s.fontSize), anim: t.animationName, state: t.animationPlayState,
			lineHeight: lh.height, copyShown: h.querySelector("[aria-hidden=true]").getClientRects().length > 0 }; })()`)
	if h := num(got, "height"); h > 2*num(got, "font") {
		t.Errorf("the headline is %.0f px high at a font size of %.0f px, want one line: %v", h, got["font"], got)
	}
	if got["anim"] == "none" || got["state"] != "running" || got["copyShown"] != true {
		t.Errorf("the headline is not animated: %v", got)
	}
	if o := eval[float64](p, "overflow", overflow); o > 0 {
		t.Errorf("the page scrolls sideways by %.0f px while the headline moves", o)
	}
	d := drift(p)
	if d >= 0 {
		t.Errorf("the headline moved %.1f px in 500 ms, want leftwards", d)
	}
	t.Logf("speed %.0f px a second", -d*2)
	if speed := -d * 2; speed < 50 || speed > 90 {
		t.Errorf("the headline moves at %.0f px a second, want 60 to 80", speed)
	}
	hoverShot(p, vp, "tagline", "animated", "h1")

	// The three sentences read once to a screen reader: the copy is aria-hidden.
	text := eval[string](p, "accessible text", `(() => { const c = document.querySelector("h1").cloneNode(true);
		c.querySelectorAll("[aria-hidden=true]").forEach((e) => e.remove()); return c.textContent.replace(/\s+/g, " "); })()`)
	for _, w := range sentences {
		if n := strings.Count(text, w); n != 1 {
			t.Errorf("%q is in the accessible headline %d times: %q", w, n, text)
		}
	}

	// Pauses on hover, and while it holds the keyboard focus.
	pointer(p, "h1.ticker")
	pause(p.t.Context(), 250*time.Millisecond)
	if st := eval[string](p, "paused", `getComputedStyle(document.querySelector("h1 .ticker-track")).animationPlayState`); st != "paused" {
		t.Errorf("hovered, the headline is %s, want paused", st)
	}
	if d := drift(p); d != 0 {
		t.Errorf("hovered, the headline moved %.1f px", d)
	}
	pointerAway(p)
	if st := eval[string](p, "running", `getComputedStyle(document.querySelector("h1 .ticker-track")).animationPlayState`); st != "running" {
		t.Errorf("after the pointer left, the headline is %s, want running", st)
	}
	if !tabTo(p, "h1.ticker") {
		t.Error("Tab never reached the headline")
	}
	if st := eval[string](p, "focus paused", `getComputedStyle(document.querySelector("h1 .ticker-track")).animationPlayState`); st != "paused" {
		t.Errorf("with the focus, the headline is %s, want paused", st)
	}
	pause(p.t.Context(), 250*time.Millisecond)
	if d := drift(p); d != 0 {
		t.Errorf("with the focus, the headline moved %.1f px", d)
	}
	eval[bool](p, "blur", `(() => { document.activeElement.blur(); return true; })()`)

	// Reduced motion: static text that wraps, shown once.
	motion(p, "reduce")
	got = eval[map[string]any](p, "static headline", `(() => { const h = document.querySelector("h1"), r = h.getBoundingClientRect();
		return { anim: getComputedStyle(h.querySelector(".ticker-track")).animationName, copyShown: h.querySelector("[aria-hidden=true]").getClientRects().length > 0,
			wide: h.scrollWidth > h.clientWidth, height: r.height, font: parseFloat(getComputedStyle(h).fontSize) }; })()`)
	if got["anim"] != "none" || got["copyShown"] != false || got["wide"] != false {
		t.Errorf("under reduced motion the headline is not static text: %v", got)
	}
	if h := num(got, "height"); h < 2.5*num(got, "font") {
		t.Errorf("under reduced motion the headline is %.0f px high, want the three sentences stacked or wrapped: %v", h, got)
	}
	if d := drift(p); d != 0 {
		t.Errorf("under reduced motion the headline moved %.1f px", d)
	}
	if o := eval[float64](p, "overflow", overflow); o > 0 {
		t.Errorf("under reduced motion the page scrolls sideways by %.0f px", o)
	}
	hoverShot(p, vp, "tagline", "static", "h1")
}

// num reads a number out of a map that came back from the page.
func num(m map[string]any, k string) float64 {
	v, _ := m[k].(float64)
	return v
}
