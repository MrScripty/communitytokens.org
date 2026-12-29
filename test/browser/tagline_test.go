package browser

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestHeadTagline: from 1250 px up the landing page's head has its three aims on one line and "By the People. For
// the People." on a lit display under them, clear of the Donate button. Under that width the live map takes the
// room, and the foot of the page has the second line.
func TestHeadTagline(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	for _, w := range []int64{390, 1024, 1249, 1250, 1280, 1366, 1440, 1536, 1920} {
		vp := viewport{name: "tagline-" + strconv.FormatInt(w, 10), width: w, height: 900, scale: 1, mobile: w == 390}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			got := eval[[]string](p, "tagline", `(() => {
				const t = document.querySelector("header .tagline"), rows = new Map();
				if (!t.checkVisibility()) return [document.querySelector("footer .for-people").textContent];
				for (const s of t.querySelectorAll("span, b")) {
					if (s.getClientRects().length > 1) return ["breaks inside " + s.textContent];
					const top = Math.round(s.getBoundingClientRect().top);
					rows.set(top, (rows.has(top) ? rows.get(top) + " " : "") + s.textContent);
				}
				return [...rows.values()];
			})()`)
			want := []string{"Community Compute. Community Access. Community Empowerment.", "By the People. For the People."}
			if w < 1250 {
				want = []string{"By the People. For the People."}
			}
			if !slices.Equal(got, want) {
				t.Errorf("at %d the lines are %q, want %q", w, got, want)
			}
			if gap := eval[float64](p, "room beside Donate", `(() => {
				const t = document.querySelector("header .tagline");
				if (!t.checkVisibility()) return 99;
				const right = Math.max(...[...t.children].map((s) => s.getBoundingClientRect().right));
				return document.querySelector("header .donate-head").getBoundingClientRect().left - right;
			})()`); gap < 8 {
				t.Errorf("at %d the tagline ends %.0f px from the Donate button, want 8 or more", w, gap)
			}
		})
	}
}
