package browser

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// landingViewports are the sizes the landing page's order and head are checked at.
var landingViewports = []viewport{
	{name: "1920x1080", width: 1920, height: 1080, scale: 1},
	{name: "1440x900", width: 1440, height: 900, scale: 1},
	{name: "1024x768", width: 1024, height: 768, scale: 1},
	{name: "768x1024", width: 768, height: 1024, scale: 1},
	{name: "390x844", width: 390, height: 844, scale: 2, mobile: true},
	{name: "360x740", width: 360, height: 740, scale: 2, mobile: true},
}

// TestLandingHowItWorks: under the ticker come the hero, How it works with its four step images,
// the two role buttons, then the two forms; the journey windows are gone; the head's tagline
// clears the Donate button, the wordmark stays on one line from 768 px, and nothing scrolls sideways.
func TestLandingHowItWorks(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	for _, vp := range landingViewports {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			p.wait("images", `[...document.images].every(i => i.complete)`, 10*time.Second)

			if got := eval[string](p, "order", `(() => {
				const sel = ["h1.ticker", ".hero-map", "#how-it-works", ".roles", "#share-your-computer", "#get-an-api-key", "#compute-community-centre"];
				const els = sel.map(s => document.querySelector(s));
				const missing = sel.filter((s, i) => !els[i]);
				if (missing.length) return "missing " + missing.join(",");
				for (let i = 1; i < els.length; i++) {
					if (!(els[i - 1].compareDocumentPosition(els[i]) & Node.DOCUMENT_POSITION_FOLLOWING)) return sel[i] + " does not follow " + sel[i - 1];
				}
				const hero = document.querySelector("section.hero").getBoundingClientRect(), how = els[2].getBoundingClientRect(), roles = els[3].getBoundingClientRect(), share = els[4].getBoundingClientRect();
				if (how.top < hero.bottom - 1) return "How it works starts inside the hero";
				if (roles.top < how.bottom - 1 || share.top < roles.bottom - 1) return "the role row overlaps its neighbours";
				return "ok";
			})()`); got != "ok" {
				t.Errorf("section order at %s: %s", vp.name, got)
			}

			if got := eval[string](p, "how it works", `(() => {
				const w = document.querySelector("#how-it-works");
				if (!w) return "missing";
				const imgs = [...w.querySelectorAll("ol img")].map(i => i.getAttribute("src").split("/").pop() + (i.complete && i.naturalWidth > 0 ? "" : "!"));
				return [w.querySelector("h2").textContent, w.querySelectorAll("ol > li").length, imgs.join(",")].join("|");
			})()`); got != "How it works|4|step-share.png,step-key.png,step-relay.png,step-ledger.png" {
				t.Errorf("how it works at %s: %s", vp.name, got)
			}

			if got := eval[string](p, "roles", `(() => {
				const rows = [...document.querySelectorAll(".roles .role")];
				if (rows.length !== 2) return rows.length + " roles";
				const out = rows.map(r => {
					const l = r.querySelector(".role-label"), a = r.querySelector("a.button.go");
					return (l ? l.textContent : "no label") + "=" + (a ? a.textContent.trim() + "@" + a.getAttribute("href") : "no button");
				});
				const [a, b] = rows.map(r => r.querySelector("a.button").getBoundingClientRect());
				if (Math.abs(a.width - b.width) > 1) out.push("unequal widths " + a.width + " " + b.width);
				if (a.width === 0) out.push("hidden");
				const stacked = b.top >= a.bottom - 1, side = Math.abs(a.top - b.top) < 4 && b.left > a.right - 1;
				if (window.innerWidth <= 600 ? !stacked : !side) out.push("wrong arrangement stacked=" + stacked + " side=" + side);
				const mid = (a.left + b.right) / 2;
				if (window.innerWidth > 600 && Math.abs(mid - window.innerWidth / 2) > 24) out.push("off centre " + mid);
				return out.join("|");
			})()`); got != "Compute provider=Share your computer@#share-your-computer|AI user=Get an API key@#get-an-api-key" {
				t.Errorf("role buttons at %s: %s", vp.name, got)
			}

			if n := eval[float64](p, "journey windows", `document.querySelectorAll("#provider-journey, #user-journey, .journeys").length`); n != 0 {
				t.Errorf("the journey windows are still on the page at %s", vp.name)
			}

			if got := eval[string](p, "nav", `[...document.querySelectorAll(".menubar a")].slice(0, 3).map(a => a.textContent + "=" + a.getAttribute("href")).join("|")`); got !=
				"How it works=#how-it-works|Compute provider=#share-your-computer|AI user=#get-an-api-key" {
				t.Errorf("nav at %s: %s", vp.name, got)
			}
		})
	}
}

// TestHeadFitsAtEveryWidth: from 320 to 1920 px the head never overflows, its tagline never meets
// the Donate button, and the site's name is one line: the wordmark's, or a phone's title bar's. TestNothingPastTheRightEdge checks
// the sideways fit element by element.
func TestHeadFitsAtEveryWidth(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	for _, w := range []int64{320, 360, 390, 600, 768, 900, 1023, 1024, 1280, 1440, 1920} {
		vp := viewport{name: "fit-" + strconv.FormatInt(w, 10), width: w, height: 900, scale: 1, mobile: w <= 480}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			p.wait("images", `[...document.images].every(i => i.complete)`, 10*time.Second)
			if got := eval[string](p, "head", `(() => {
				const t = document.querySelector("header .tagline").getBoundingClientRect(), d = document.querySelector("header a.donate-head").getBoundingClientRect();
				const out = [];
				if (t.left < d.right && t.right > d.left && t.top < d.bottom && t.bottom > d.top) out.push("tagline overlaps Donate");
				const w = document.querySelector("header .wordmark"), lh = parseFloat(getComputedStyle(w).lineHeight);
				const phone = innerWidth < 600; // its title bar holds the name, and the live map takes the room
				if (Math.round(w.getBoundingClientRect().height / lh) !== (phone ? 0 : 1)) out.push(phone ? "wordmark shows on a phone" : "wordmark takes more than one line");
				const n = document.querySelector("header .titlebar .title"), r = n.getBoundingClientRect();
				if (n.textContent !== "CommunityTokens.org" || r.width === 0 || r.height > 1.8 * parseFloat(getComputedStyle(n).fontSize)) out.push("the title bar's name takes more than one line");
				return out.join("|");
			})()`); got != "" {
				t.Errorf("head at %d: %s", w, got)
			}
		})
	}
}

// TestHeadTaglineFitsItsColumn: on wide screens the tagline's text (measured with a Range over its
// text nodes, since the element's own box stays inside its column while the text spills out) stays
// inside the column, clear of the Donate link, and no element in the head scrolls sideways.
func TestHeadTaglineFitsItsColumn(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	type wide struct {
		w     int64
		scale float64
	}
	for _, c := range []wide{{1024, 1}, {1280, 1}, {1440, 1}, {1680, 1}, {1920, 1}, {2560, 1}, {3440, 1}, {1920, 2}} {
		vp := viewport{name: "tagline-" + strconv.FormatInt(c.w, 10) + "x" + strconv.FormatFloat(c.scale, 'f', 0, 64), width: c.w, height: 1080, scale: c.scale}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			p.wait("images", `[...document.images].every(i => i.complete)`, 10*time.Second)
			if got := eval[string](p, "tagline", `(() => {
				const out = [], tg = document.querySelector("header .tagline");
				const col = tg.parentElement.getBoundingClientRect(), d = document.querySelector("header a.donate-head").getBoundingClientRect();
				const r = document.createRange();
				r.selectNodeContents(tg);
				for (const q of r.getClientRects()) {
					if (q.right > col.right + 0.5) out.push("text right " + Math.round(q.right) + " past column " + Math.round(col.right));
					if (q.left < d.right && q.right > d.left && q.top < d.bottom && q.bottom > d.top) out.push("text meets Donate");
				}
				for (const e of document.querySelectorAll("header, header *")) {
					if (e.scrollWidth > e.clientWidth + 1 && e.clientWidth > 0) out.push(e.tagName.toLowerCase() + "." + e.className + " scrolls " + e.scrollWidth + ">" + e.clientWidth);
				}
				for (const sp of tg.querySelectorAll("span")) {
					if (sp.getClientRects().length > 1) out.push("a phrase breaks inside: " + sp.textContent);
				}
				return out.join("|");
			})()`); got != "" {
				t.Errorf("tagline at %d (scale %v): %s", c.w, c.scale, got)
			}
		})
	}
}

// TestNothingPastTheRightEdge: at phone and tablet widths no element outside the ticker track and the ledger's scrolling table box has
// its right edge past the viewport, so no overflow-x: hidden ancestor is hiding a wide layout, and
// Donate, the tagline, the nav links and the hero buttons sit fully inside. The same holds for the
// head on every page that shares it.
func TestNothingPastTheRightEdge(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	const js = `(() => {
		const out = [], W = window.innerWidth;
		const name = (e) => e.tagName.toLowerCase() + (e.id ? "#" + e.id : "") + (typeof e.className === "string" && e.className.trim() ? "." + e.className.trim().split(/\s+/).join(".") : "");
		if (document.documentElement.scrollWidth > W) out.push("scrollWidth " + document.documentElement.scrollWidth);
		for (const e of document.querySelectorAll("body *")) {
			if (e.closest(".ticker-track, .table-wrap")) continue; // each scrolls inside its own clipped box by design
			const r = e.getBoundingClientRect();
			if (r.width > 0 && r.right > W + 1) out.push(name(e) + " right=" + Math.round(r.right));
		}
		const must = ["header a.donate-head", "header .tagline", ".menubar a", ".hero-side a.button", ".roles a.button"];
		for (const sel of must) for (const e of document.querySelectorAll(sel)) {
			const r = e.getBoundingClientRect();
			if (r.width === 0 || r.left < -1 || r.right > W + 1) out.push(sel + " not inside: " + Math.round(r.left) + ".." + Math.round(r.right));
		}
		return out.slice(0, 12).join("|");
	})()`
	for _, w := range []int64{320, 360, 390, 768} {
		vp := viewport{name: "edge-" + strconv.FormatInt(w, 10), width: w, height: 844, scale: 2, mobile: w < 600}
		for _, path := range []string{"/", "/badges", "/dashboard", "/donate", "/leaderboard"} {
			t.Run(vp.name+path, func(t *testing.T) {
				p := newTab(t, vp)
				p.do("open the page", chromedp.Navigate(s.origin+path))
				p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
				p.wait("images", `[...document.images].every(i => i.complete)`, 10*time.Second)
				if path == "/" && w < 600 {
					p.click("#menu-toggle") // a phone's menu opens at its button
				}
				if got := eval[string](p, "edge", js); got != "" {
					t.Errorf("%s at %d: %s", path, w, got)
				}
			})
		}
	}
}
