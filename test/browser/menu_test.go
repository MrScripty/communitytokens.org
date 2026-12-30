package browser

import (
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestMenuOnOneLine: every page's menu links to the hero profiles, right after the leaderboard, and its pages
// stay on one line on screens from a small laptop's 1200 px to a 1920 px projector. "Support Public AI" and
// "Message the Sysop" stand one above the other at the end of that line, or on a line of their own where a page
// has the longest menu. The dashboard's toolbar has two rows of five buttons, beside a heading of one line.
func TestMenuOnOneLine(t *testing.T) {
	skipWithoutBrowser(t)
	origin := fakeSite(t)
	p := newTab(t, badgeViewports[0])
	const nav = `document.querySelector('nav a[href="/leaderboard"]').closest("nav")`
	for _, page := range menuPages {
		p.do("open "+page, chromedp.Navigate(origin+page))
		p.wait("the menu of "+page, `document.fonts.status === "loaded" && !!document.querySelector('nav a[href="/leaderboard"]')`, 10*time.Second)
		links := eval[[]string](p, "the links", `[...`+nav+`.querySelectorAll("a")].map((a) => a.getAttribute("href"))`)
		if i := slices.Index(links, "/leaderboard"); page != "/hero" && (i+1 >= len(links) || links[i+1] != "/hero") { // the head leaves out the page one is on
			t.Errorf("%s: the menu reads %q, want /hero after /leaderboard", page, links)
		}
		if n := len(links); n < 2 || links[n-2] != "/donate" || links[n-1] != "/sysop" {
			t.Errorf("%s: the menu reads %q, want /donate and /sysop at its end", page, links)
		}
		rows, tall := 1, 130.0
		if page == "/dashboard" {
			rows, tall = 2, 85
		}
		for _, width := range []int64{1200, 1280, 1366, 1440, 1536, 1920} {
			p.do("resize", chromedp.EmulateViewport(width, 900))
			if got := eval[int](p, "the lines", `new Set([...`+nav+`.querySelectorAll("a")].filter((a) => a.checkVisibility() && (!a.closest(".aid") || a.classList.contains("button"))).map((a) => Math.round(a.getBoundingClientRect().top))).size`); got > rows {
				t.Errorf("%s: the menu takes %d lines at %d px, want %d", page, got, width, rows)
			}
			if got := eval[float64](p, "the height", nav+`.getBoundingClientRect().height`); got > tall {
				t.Errorf("%s: the menu is %.0f px high at %d px, want %.0f at most", page, got, width, tall)
			}
		}
	}
	p.do("open /hero", chromedp.Navigate(origin+"/hero"))
	if got := eval[string](p, "this page", `(document.querySelector('nav a[aria-current="page"]') || {textContent: ""}).textContent`); got != "Heroes" {
		t.Errorf("the hero page's menu marks %q as this page, want Heroes", got)
	}
}
