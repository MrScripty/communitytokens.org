package browser

import (
	"math"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// headWidths are the widths the site head is checked at, from a phone to the projector.
var headWidths = []int64{390, 768, 1024, 1280, 1440, 1512, 1700, 1800, 1920}

// headCentres reports the vertical centre and the box of the logo and of the Donate image in the
// page's head, and the page's horizontal overflow.
const headCentres = `(() => {
	const box = (sel) => { const r = document.querySelector(sel).getBoundingClientRect(); return {top: r.top, bottom: r.bottom, left: r.left, right: r.right, mid: (r.top + r.bottom) / 2, w: r.width}; };
	const op = document.querySelector("header .operator"); // the landing page has it in the foot
	return {lines: op ? Math.round(op.getBoundingClientRect().height / parseFloat(getComputedStyle(op).lineHeight)) : 0, logo: box("header .logo"), donate: box("header .donate-head img"),
		over: document.documentElement.scrollWidth - document.documentElement.clientWidth};
})()`

type headBox struct{ Top, Bottom, Left, Right, Mid, W float64 }

type headLook struct {
	Lines        int
	Logo, Donate headBox
	Over         float64
}

// TestHeadDonateRow: on the landing page and the dashboard (a page in the frame has TestFramePages), the Donate image
// shares a row with the computer logo at every width: their vertical centres are within 3 pixels,
// the logo is never pushed below the button, and the logo sits left of it. A screenshot of each
// is saved under dist/screenshots.
func TestHeadDonateRow(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	for _, w := range headWidths {
		for _, pg := range []struct{ name, path string }{{"landing", "/"}, {"dashboard", "/dashboard"}} {
			vp := viewport{name: "head-" + strconv.FormatInt(w, 10) + "-" + pg.name, width: w, height: 900, scale: 1, mobile: w == 390}
			t.Run(vp.name, func(t *testing.T) {
				p := newTab(t, vp)
				p.do("open the page", chromedp.Navigate(s.origin+pg.path))
				p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
				p.wait("Donate image", `document.querySelector("header .donate-head img").complete && document.querySelector("header .logo").complete`, 10*time.Second)
				l := eval[headLook](p, "head geometry", headCentres)
				if d := math.Abs(l.Logo.Mid - l.Donate.Mid); d > 3 {
					t.Errorf("%s at %d: logo centre %.1f, Donate centre %.1f (%.1f apart)", pg.name, w, l.Logo.Mid, l.Donate.Mid, d)
				}
				if l.Logo.Top >= l.Donate.Bottom {
					t.Errorf("%s at %d: the logo (top %.1f) is below the Donate image (bottom %.1f)", pg.name, w, l.Logo.Top, l.Donate.Bottom)
				}
				if l.Logo.Right > l.Donate.Left {
					t.Errorf("%s at %d: the logo ends at %.1f, past the Donate image's left edge %.1f", pg.name, w, l.Logo.Right, l.Donate.Left)
				}
				if pg.name == "dashboard" && w >= 1700 && l.Lines > 1 {
					t.Errorf("dashboard at %d: the operator line takes %d lines, which makes the head taller than the one-screen layout allows", w, l.Lines)
				}
				if l.Over > 0 {
					t.Errorf("%s at %d: the page is %.0f px wider than the screen", pg.name, w, l.Over)
				}
				p.snap("head", "")
			})
		}
	}
}
