package browser

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestHeadTagline: the landing page's head tagline is one line high from 1024 px up, and on a
// phone it wraps only between its three phrases, never inside one.
func TestHeadTagline(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	for _, w := range []int64{390, 1024, 1280, 1440, 1920} {
		vp := viewport{name: "tagline-" + strconv.FormatInt(w, 10), width: w, height: 900, scale: 1, mobile: w == 390}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			got := eval[map[string]any](p, "tagline", `(() => {
				const t = document.querySelector("header .tagline"), lh = parseFloat(getComputedStyle(t).lineHeight);
				const phrases = [...t.querySelectorAll("span")].map(s => Math.round(s.getBoundingClientRect().height / lh));
				const r = t.getBoundingClientRect();
				return { lines: Math.round(r.height / lh), phrases: phrases, text: t.textContent,
					over: document.documentElement.scrollWidth - document.documentElement.clientWidth };
			})()`)
			if got["text"] != "Community Compute. Community Access. Community Empowerment." {
				t.Errorf("tagline text %q", got["text"])
			}
			if n, _ := got["lines"].(float64); w >= 1024 && n != 1 {
				t.Errorf("at %d the tagline is %v lines high, want 1", w, got["lines"])
			}
			phrases, _ := got["phrases"].([]any)
			if len(phrases) != 3 {
				t.Fatalf("tagline has %d phrase elements, want 3", len(phrases))
			}
			for i, n := range phrases {
				if n != 1.0 {
					t.Errorf("at %d phrase %d breaks inside itself (%v lines)", w, i+1, n)
				}
			}
		})
	}
}
