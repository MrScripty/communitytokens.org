package browser

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const atHero = `location.pathname.startsWith("/hero/") ? location.pathname : ""`

// boxAt is the middle of a box's computer on the map, in the viewport.
func (p *tab) boxAt(name string) (x, y float64) {
	p.t.Helper()
	return p.at(name, `document.querySelector('#net-svg .node[data-box="`+name+`"] .pc')`)
}

// TestHomeBoxOpensItsHero: pressing a box on the home page's map opens its Hero Profile, and so does
// its link in the list, which names every box with its status. Tab passes the map and stops at the list.
func TestHomeBoxOpensItsHero(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, vp := range []viewport{
		{name: "links-1440x900", width: 1440, height: 900, scale: 1},
		{name: "links-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openHome(p, f)
			x, y := p.boxAt("treeislandai")
			p.do("press treeislandai", chromedp.MouseClickXY(x, y))
			p.wait("its Hero Profile", `(`+atHero+`) === "/hero/treeislandai"`, 5*time.Second)

			openHome(p, f)
			if small := eval[[]string](p, "the space to press", `[...document.querySelectorAll("#net-svg .node .hit, .net-list summary")]
				.filter((el) => { const r = el.getBoundingClientRect(); return r.width < 24 || r.height < 24; }).map((el) => el.parentElement.dataset.box || el.textContent)`); len(small) > 0 {
				t.Errorf("under 24 px to press: %q", small)
			}
			if n := eval[int](p, "Tab stops on the map", `[...document.querySelectorAll("#net-svg [tabindex], #net-svg a")].filter((el) => el.tabIndex >= 0).length`); n != 0 {
				t.Errorf("the map holds %d Tab stops, want none", n)
			}
			p.do("focus the list", chromedp.Evaluate[chromedp.Void](`document.querySelector("#net-list summary").focus()`), chromedp.KeyEvent(kb.Enter))
			p.wait("the open list", `document.querySelector("#net-list").open`, 3*time.Second)
			p.snap("list", "#network-window")
			var want []string
			for i, b := range homeBoxes {
				want = append(want, "/hero/"+b.name+" "+b.name+" "+map[bool]string{true: "online", false: "offline"}[i < 8])
			}
			got := eval[[]string](p, "the list", `[...document.querySelectorAll("#net-boxes li")].map((li) => li.querySelector("a").getAttribute("href") + " " + li.textContent)`)
			if !slices.Equal(got, want) {
				t.Errorf("the list holds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			checkPage(t, p)

			// A refresh that changes a status keeps the focus on the box it was on.
			p.do("Tab to the first two boxes", chromedp.KeyEvent(kb.Tab), chromedp.KeyEvent(kb.Tab))
			f.mu.Lock()
			f.offline = 7
			f.mu.Unlock()
			p.wait("the new status", `[...document.querySelectorAll("#net-boxes li")].filter((li) => li.textContent.endsWith("offline")).length === 7`, 15*time.Second)
			f.mu.Lock()
			f.offline = 6
			f.mu.Unlock()
			if got := eval[string](p, "the focus", `document.activeElement.textContent`); got != homeBoxes[1].name {
				t.Errorf("the focus is on %q, want %s", got, homeBoxes[1].name)
			}
			p.do("Enter", chromedp.KeyEvent(kb.Enter))
			p.wait("its Hero Profile, by keyboard", `(`+atHero+`) === "/hero/`+homeBoxes[1].name+`"`, 5*time.Second)
		})
	}
}

// TestDashboardBoxOpensItsHero: on the dashboard's map a press on a box opens its profile, and a drag
// that starts on one moves the map and opens nothing. A peer's box leads to the peer, in a tab of its
// own. Zoomed out, a box keeps 24 px to press. The link past the map leads to the cards.
func TestDashboardBoxOpensItsHero(t *testing.T) {
	skipWithoutBrowser(t)
	f := startMapAPI(t)
	f.set(typical[:5], callEvents(typical[:5]))
	peer := startMapPeer(t, "frankfurt", frankfurtBoxes)
	f.setGateways(vancouver(), gatewayEntry("frankfurt", "Frankfurt Community Gateway", "Frankfurt, Germany", peer.origin, 50.11, 8.68, 2, 3))
	p := newTab(t, viewport{name: "links-dash", width: 1512, height: 860, scale: 1})
	openMap(t, p, f, 5, 2)
	box := typical[0].name

	x, y := p.boxAt(box)
	left := chromedp.ButtonType(input.MouseButtonLeft)
	held := func(e *input.DispatchMouseEventParams) { e.Buttons = 1 }
	p.do("drag the map by a box", chromedp.MouseEvent(input.DispatchMouseEventTypeMouseMoved, x, y),
		chromedp.MouseEvent(input.DispatchMouseEventTypeMousePressed, x, y, left, chromedp.ClickCount(1)),
		chromedp.MouseEvent(input.DispatchMouseEventTypeMouseMoved, x+20, y+10, left, held),
		chromedp.MouseEvent(input.DispatchMouseEventTypeMouseMoved, x+60, y+30, left, held),
		chromedp.MouseEvent(input.DispatchMouseEventTypeMouseReleased, x+60, y+30, left, chromedp.ClickCount(1)))
	pause(t.Context(), 500*time.Millisecond)
	if got := eval[string](p, "the page", `location.pathname`); got != "/dashboard" {
		t.Fatalf("a drag that began on a box opened %s", got)
	}
	if nx, ny := p.boxAt(box); nx < x+40 || ny < y+15 {
		t.Errorf("the map moved by %.0f, %.0f, want about 60, 30", nx-x, ny-y)
	}

	p.click("#net-out")
	pause(t.Context(), 700*time.Millisecond)
	if eval[string](p, "the view", mapView) == "gateway" {
		if small := eval[float64](p, "the least space to press", `Math.min(...[...document.querySelectorAll("#net-svg .node .hit")].map((r) => r.getBoundingClientRect().width))`); small < 24 {
			t.Errorf("zoomed out a box has %.1f px to press", small)
		}
	}

	p.goTo("frankfurt")
	cluster := fmt.Sprintf(clusterOf, "frankfurt")
	p.wait("Frankfurt's boxes", cluster+`.querySelectorAll(".node").length === 3`, 8*time.Second)
	for _, l := range eval[[]string](p, "a peer's links", `[...`+cluster+`.querySelectorAll(".node")].map((a) => [a.getAttribute("href") === "`+peer.origin+`/hero/" + a.dataset.box, a.getAttribute("target"), a.getAttribute("rel")].join(" "))`) {
		if l != "true _blank noopener noreferrer" {
			t.Errorf("a peer's box links as %q", l)
		}
	}

	if got := eval[string](p, "the way past the map", `(() => { const a = document.querySelector(".net-skip"); a.focus(); const r = a.getBoundingClientRect(), d = document.querySelector("#net").getBoundingClientRect(); return a.getAttribute("href") + " " + (r.width > 100 && r.height > 20 && r.left >= d.left && r.right <= d.right && r.top >= d.top && r.bottom <= d.bottom && document.elementFromPoint((r.left + r.right) / 2, (r.top + r.bottom) / 2) === a) + " " + !!document.querySelector(a.getAttribute("href")); })()`); got != "#compute-you-can-use true true" {
		t.Errorf("the link past the map: %s", got)
	}
	p.snap("skip", "#network-window")
	p.click("#net-home")
	p.wait("home", mapView+` === "gateway" && document.querySelector("#net-go").value === "self"`, 8*time.Second)
	x, y = p.boxAt(box)
	p.do("press the box", chromedp.MouseClickXY(x, y))
	p.wait("its Hero Profile", `(`+atHero+`) === "/hero/`+box+`"`, 5*time.Second)
}
