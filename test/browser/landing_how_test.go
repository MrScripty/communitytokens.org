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

// TestLandingHowItWorks: under the ticker come the headline with the map, the sign and its shelf, How it
// works with its three steps and the ledger, the two doors, and the hall, each under the one before. The
// doors stand side by side on a laptop and one over the other below that.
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
			p.wait("images", `[...document.images].every(i => i.complete || i.loading === "lazy")`, 10*time.Second)

			if got := eval[string](p, "order", `(() => {
				const sel = [".ticker", "h1", "#games-title", "#community-showcase", "#how-it-works", "#share-your-computer", "#get-an-api-key", "#join-the-community", "footer"];
				const els = sel.map(s => document.querySelector(s));
				const missing = sel.filter((s, i) => !els[i]);
				if (missing.length) return "missing " + missing.join(",");
				for (let i = 1; i < els.length; i++) {
					if (!(els[i - 1].compareDocumentPosition(els[i]) & Node.DOCUMENT_POSITION_FOLLOWING)) return sel[i] + " does not follow " + sel[i - 1];
					const a = els[i - 1].getBoundingClientRect(), b = els[i].getBoundingClientRect();
					if (sel[i] === "#get-an-api-key" && innerWidth > 1140) {
						if (Math.abs(a.top - b.top) > 1 || b.left < a.right || Math.abs(a.width - b.width) > 1) return "the doors do not stand side by side";
						if (Math.abs((a.left + b.right) / 2 - innerWidth / 2) > 2) return "the doors are off centre";
					} else if (b.top < a.bottom - 1) return sel[i] + " begins at " + b.top + ", over the end of " + sel[i - 1] + " at " + a.bottom;
				}
				return "ok";
			})()`); got != "ok" {
				t.Errorf("section order at %s: %s", vp.name, got)
			}

			if got := eval[string](p, "how it works", `(() => {
				const w = document.querySelector("#how-it-works");
				w.scrollIntoView({ block: "center", behavior: "instant" });
				return [w.querySelector("h2").textContent, ...[...w.querySelectorAll("ol > li")].map((l) => l.querySelector("h3").textContent + "=" + l.querySelector("img").getAttribute("src").split("/").pop()),
					w.querySelector(".slip h3").textContent + "=" + w.querySelector(".slip a").getAttribute("href")].join("|");
			})()`); got != "How it works|You ask=step-key.png|The gateway passes it on=logo.png|A shared computer answers=step-share.png|A public ledger counts every answered call=/dashboard#usage-ledger" {
				t.Errorf("how it works at %s: %s", vp.name, got)
			}
			p.wait("its pictures", `[...document.querySelectorAll("#how-it-works img")].every((i) => i.complete && i.naturalWidth > 0)`, 10*time.Second)

			if got := eval[string](p, "doors", `[...document.querySelectorAll(".door")].map((d) => {
				const b = d.querySelector("[data-open]"), r = b.getBoundingClientRect(), w = d.querySelector(".win").getBoundingClientRect();
				return d.querySelector(".bar p").textContent + "=" + b.textContent + (r.width > 0 && r.left >= w.left && r.right <= w.right && b.scrollWidth <= b.clientWidth ? "" : " does not fit");
			}).join("|")`); got != "Join with your computer=Begin, 4 steps|For your own code=Begin, 2 steps" {
				t.Errorf("the doors at %s: %s", vp.name, got)
			}

			if n := eval[float64](p, "journey windows", `document.querySelectorAll("#provider-journey, #user-journey, .journeys").length`); n != 0 {
				t.Errorf("the journey windows are still on the page at %s", vp.name)
			}

			if got := eval[string](p, "nav", `[...document.querySelectorAll(".menubar a")].slice(0, 3).map(a => a.textContent + "=" + a.getAttribute("href")).join("|")`); got !=
				"How it works=#how-it-works|Share your computer=#share-your-computer|API key=#get-an-api-key" {
				t.Errorf("nav at %s: %s", vp.name, got)
			}
		})
	}
}

// TestHeadFitsAtEveryWidth: from 320 to 3440 px, and on a dense screen, the parts of the landing page's head
// stand clear of each other, the site's name is on one line, and nothing in the head scrolls sideways. The
// Donate button leaves the narrowest phones, where the Start menu and the hall lead to it.
func TestHeadFitsAtEveryWidth(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	type width struct {
		w     int64
		scale float64
	}
	for _, c := range []width{{320, 1}, {360, 1}, {375, 1}, {390, 1}, {600, 1}, {700, 1}, {701, 1}, {768, 1}, {900, 1}, {1024, 1}, {1140, 1}, {1141, 1}, {1280, 1}, {1360, 1}, {1440, 1}, {1920, 1}, {1920, 2}, {2560, 1}, {3440, 1}} {
		vp := viewport{name: "fit-" + strconv.FormatInt(c.w, 10) + "x" + strconv.FormatFloat(c.scale, 'f', 0, 64), width: c.w, height: 900, scale: c.scale, mobile: c.w <= 480}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open the page", chromedp.Navigate(s.origin+"/"))
			p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
			p.wait("images", `[...document.images].every(i => i.complete || i.loading === "lazy")`, 10*time.Second)
			if got := eval[string](p, "head", `(() => {
				const out = [], parts = ["header .logo", "header .wordmark", "header .tagline", "header .donate-head", "#menu-toggle", "#menubar"].map((s) => document.querySelector(s));
				const boxes = parts.filter((e) => e.checkVisibility()).map((e) => {
					const r = document.createRange(); // the text itself, which could spill out of its column
					r.selectNodeContents(e);
					const own = e.getBoundingClientRect(), text = [...r.getClientRects()];
					return { e: e, left: Math.min(own.left, ...text.map((q) => q.left)), right: Math.max(own.right, ...text.map((q) => q.right)), top: own.top, bottom: own.bottom };
				});
				const name = (e) => e.id || e.className;
				boxes.forEach((a, i) => boxes.slice(i + 1).forEach((b) => {
					if (a.left < b.right - 0.5 && a.right > b.left + 0.5 && a.top < b.bottom - 0.5 && a.bottom > b.top + 0.5) out.push(name(a.e) + " meets " + name(b.e));
				}));
				for (const b of boxes) if (b.left < 0 || b.right > innerWidth + 0.5) out.push(name(b.e) + " runs past the screen");
				const w = parts[1], lh = parseFloat(getComputedStyle(w).lineHeight);
				if (w.textContent !== "CommunityTokens.org" || Math.round(w.getBoundingClientRect().height / lh) !== 1) out.push("the site's name takes more than one line");
				if (parts[3].checkVisibility() !== innerWidth > 374) out.push("Donate shows: " + parts[3].checkVisibility());
				for (const e of document.querySelectorAll("header, header :not(nav)")) { // the menu, measured above, is a little wider than its frame
					if (e.scrollWidth > e.clientWidth + 1 && e.clientWidth > 0) out.push(e.tagName.toLowerCase() + "." + e.className + " scrolls " + e.scrollWidth + ">" + e.clientWidth);
				}
				return out.join("|");
			})()`); got != "" {
				t.Errorf("head at %d (scale %v): %s", c.w, c.scale, got)
			}
		})
	}
}

// TestNothingPastTheRightEdge: at phone and tablet widths no element outside the boxes that scroll or draw
// past their own edge by design has its right edge past the viewport, so no overflow-x: hidden ancestor is
// hiding a wide layout, and the head's links and the first buttons sit fully inside. The same holds for the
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
			// The ledger's table, the shelf and the aisle of the arcade scroll inside their own box. The city, the hall and the lights are pictures that their frame cuts.
			if (e.closest(".table-wrap, .ticker, .store .shop, .aisle, .sky, .hall, .bulbs, .ground, .scene, .glow, .lintel, .mascot-row")) continue;
			const r = e.getBoundingClientRect();
			if (r.width > 0 && r.right > W + 1) out.push(name(e) + " right=" + Math.round(r.right));
		}
		const must = ["header a.donate-head", "header .tagline", ".menubar a, header #menu a", ".begin a.btn", ".door [data-open]"];
		for (const sel of must) for (const e of document.querySelectorAll(sel)) {
			if (document.querySelector(".headbar, nav.task") && e.matches("header a.donate-head, header .tagline, .menubar a") && !e.checkVisibility()) continue; // a phone has them in the Start menu and the foot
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
				p.wait("images", `[...document.images].every(i => i.complete || i.loading === "lazy")`, 10*time.Second)
				if path == "/" {
					p.click("#menu-toggle") // the menu opens at its button here
				}
				if got := eval[string](p, "edge", js); got != "" {
					t.Errorf("%s at %d: %s", path, w, got)
				}
			})
		}
	}
}
