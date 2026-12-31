package browser

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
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

// misses names the boxes a press meets at each corner of every box's space, inside the drawing, and at
// the middle of its name, when that is another box or none.
const misses = `(() => {
	const d = document.querySelector("#net-svg").getBoundingClientRect(), out = [];
	for (const g of document.querySelectorAll("#net-svg .node")) {
		const h = g.querySelector(".hit").getBoundingClientRect(), t = g.querySelector("text").getBoundingClientRect();
		const at = [[h.left + 1, h.top + 1], [h.right - 1, h.top + 1], [h.left + 1, h.bottom - 1], [h.right - 1, h.bottom - 1]];
		const pc = g.querySelector(".pc").getBoundingClientRect();
		at.push([pc.left + 1, pc.top + 1], [pc.right - 1, pc.top + 1]);
		if (g.querySelector("text").textContent) at.push([(t.left + t.right) / 2, t.top + t.height / 4]);
		for (const [x, y] of at) {
			if (x < d.left || x > d.right || y < d.top || y > d.bottom || y < 0 || y > innerHeight) continue;
			const el = document.elementFromPoint(x, y), of = el && el.closest(".node");
			if (of !== g) out.push(g.dataset.box + " meets " + (of ? of.dataset.box : el ? el.tagName : "nothing"));
		}
	}
	return out;
})()`

// touch sends one touch event with a finger at each pair of coordinates.
func (p *tab) touch(kind input.DispatchTouchEventType, points ...float64) {
	p.t.Helper()
	at := []*input.TouchPoint{}
	for i := 0; i+1 < len(points); i += 2 {
		id := float64(i)
		at = append(at, &input.TouchPoint{X: points[i], Y: points[i+1], ID: &id})
	}
	p.do("touch", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: kind, TouchPoints: at})
		return err
	}))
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
			if vp.mobile {
				p.touch(input.DispatchTouchEventTypeTouchStart, x, y)
				p.touch(input.DispatchTouchEventTypeTouchEnd)
			} else {
				p.do("press treeislandai", chromedp.MouseClickXY(x, y))
			}
			p.wait("its Hero Profile", `(`+atHero+`) === "/hero/treeislandai"`, 5*time.Second)

			openHome(p, f)
			if small := eval[[]string](p, "the space to press", `[...document.querySelectorAll("#net-svg .node .hit, .net-list summary")]
				.filter((el) => { const r = el.getBoundingClientRect(); return r.width < 24 || r.height < 24; }).map((el) => el.parentElement.dataset.box || el.textContent)`); len(small) > 0 {
				t.Errorf("under 24 px to press: %q", small)
			}
			if wrong := eval[[]string](p, "what a press meets", misses); len(wrong) > 0 {
				t.Errorf("presses that miss their box: %q", wrong)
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

			// A refresh that changes a status keeps the rows of an open list, and the focus on its box.
			p.do("mark the rows", chromedp.Evaluate[chromedp.Void](`void document.querySelectorAll("#net-boxes li").forEach((li, i) => { li.dataset.was = i; })`))
			p.do("Tab to the first two boxes", chromedp.KeyEvent(kb.Tab), chromedp.KeyEvent(kb.Tab))
			f.mu.Lock()
			f.offline = 7
			f.mu.Unlock()
			p.wait("the new status", `[...document.querySelectorAll("#net-boxes li")].filter((li) => li.textContent.endsWith("offline")).length === 7`, 15*time.Second)
			if got := eval[bool](p, "the rows", `[...document.querySelectorAll("#net-boxes li")].every((li, i) => li.dataset.was === String(i))`); !got {
				t.Error("the rows of the open list were moved or made again")
			}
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

	// The press left the focus on the map, so its keys work.
	p.do("the right arrow", chromedp.KeyEvent(kb.ArrowRight))
	pause(t.Context(), 700*time.Millisecond)
	if after, _ := p.boxAt(box); after > x+20 {
		t.Errorf("after a drag by a box the right arrow leaves it at %.0f", after)
	}

	// Zoomed out as far as boxes are drawn, with the most the map draws.
	crowd := make([]standIn, 16)
	for i := range crowd {
		crowd[i] = standIn{name: fmt.Sprintf("crowd-box-%02d", i)}
	}
	f.set(crowd, nil)
	p.click("#net-home")
	p.wait("the crowd", mapView+` === "gateway" && document.querySelectorAll('#net-svg .node[data-box^="crowd"]').length === 16`, 15*time.Second)
	for range 5 {
		p.do("a small step out", chromedp.Evaluate[chromedp.Void](`(() => { const s = document.querySelector("#net-svg"), r = s.getBoundingClientRect();
			s.dispatchEvent(new WheelEvent("wheel", { deltaY: 14, ctrlKey: true, clientX: (r.left + r.right) / 2, clientY: (r.top + r.bottom) / 2, bubbles: true, cancelable: true })); })()`))
		pause(t.Context(), 60*time.Millisecond)
	}
	k := eval[float64](p, "the zoom", fmt.Sprintf(clusterOf, "self")+`.transform.baseVal.consolidate().matrix.a`)
	if view := eval[string](p, "the view", mapView); view != "gateway" || k > 0.75 {
		t.Fatalf("the view is %q at %.2f, want the gateway under 0.75", view, k)
	}
	if small := eval[float64](p, "the least space to press", `Math.min(...[...document.querySelectorAll("#net-svg .node .hit")].map((r) => r.getBoundingClientRect().width))`); small < 24 {
		t.Errorf("at %.2f a box has %.1f px to press", k, small)
	}
	if wrong := eval[[]string](p, "what a press meets", misses); len(wrong) > 0 {
		t.Errorf("at %.2f, presses that miss their box: %q", k, wrong)
	}
	f.set(typical[:5], callEvents(typical[:5]))

	p.goTo("frankfurt")
	cluster := fmt.Sprintf(clusterOf, "frankfurt")
	p.wait("Frankfurt's boxes", cluster+`.querySelectorAll(".node").length === 3`, 8*time.Second)
	for _, l := range eval[[]string](p, "a peer's links", `[...`+cluster+`.querySelectorAll(".node")].map((a) => [a.getAttribute("href") === "`+peer.origin+`/hero/" + a.dataset.box, a.getAttribute("target"), a.getAttribute("rel")].join(" "))`) {
		if l != "true _blank noopener noreferrer" {
			t.Errorf("a peer's box links as %q", l)
		}
	}

	p.do("Tab back from the map", chromedp.Evaluate[chromedp.Void](`document.querySelector("#net").focus()`),
		chromedp.KeyEvent(kb.Tab, chromedp.KeyModifiers(chromedp.ModifierShift)))
	if got := eval[string](p, "the way past the map", `(() => {
		const a = document.activeElement, r = a.getBoundingClientRect(), d = document.querySelector("#net").getBoundingClientRect();
		return a.className + " " + (r.width > 100 && r.height > 20 && r.left >= d.left && r.right <= d.right && r.top >= d.top && r.bottom <= d.bottom &&
			document.elementFromPoint((r.left + r.right) / 2, (r.top + r.bottom) / 2) === a);
	})()`); got != "skip net-skip true" {
		t.Errorf("the link past the map: %s", got)
	}
	p.snap("skip", "#network-window")
	p.do("follow it", chromedp.KeyEvent(kb.Enter))
	p.wait("the cards", `location.hash === "#compute-you-can-use"`, 3*time.Second)
	p.click("#net-home")
	p.wait("home", mapView+` === "gateway" && document.querySelector("#net-go").value === "self"`, 8*time.Second)
	p.do("show the map", chromedp.Evaluate[chromedp.Void](`document.querySelector("#network-window").scrollIntoView({ block: "center", behavior: "instant" })`))
	p.wait("its boxes", `document.querySelectorAll('#net-svg .cluster[data-gateway="self"] .node').length === 5`, 8*time.Second)
	pause(t.Context(), 300*time.Millisecond)
	x, y = p.boxAt(box)
	p.do("press the box", chromedp.MouseClickXY(x, y))
	p.wait("its Hero Profile", `(`+atHero+`) === "/hero/`+box+`"`, 5*time.Second)
}

// TestBoxLinksUnderFingersAndDoubleClicks: on a phone's dashboard two fingers that start on a box zoom the map
// and open nothing. With reduced motion, the second click of a double-click on a gateway's mark lands
// where a box may stand by then, and opens nothing.
func TestBoxLinksUnderFingersAndDoubleClicks(t *testing.T) {
	skipWithoutBrowser(t)
	f := startMapAPI(t)
	f.set(typical[:5], callEvents(typical[:5]))
	peer := startMapPeer(t, "frankfurt", frankfurtBoxes)
	f.setGateways(vancouver(), gatewayEntry("frankfurt", "Frankfurt Community Gateway", "Frankfurt, Germany", peer.origin, 50.11, 8.68, 2, 3))
	at := `location.pathname + " " + (document.querySelector("#net-svg") ? document.querySelector("#net-svg").dataset.view : "")`

	phone := newTab(t, viewport{name: "links-pinch", width: 390, height: 844, scale: 2, mobile: true})
	openMap(t, phone, f, 5, 2)
	x, y := phone.boxAt(typical[0].name)
	phone.touch(input.DispatchTouchEventTypeTouchStart, x, y, x+40, y)
	for i := 1.0; i <= 4; i++ {
		phone.touch(input.DispatchTouchEventTypeTouchMove, x-4*i, y, x+40+4*i, y)
	}
	phone.touch(input.DispatchTouchEventTypeTouchEnd)
	pause(t.Context(), 500*time.Millisecond)
	if got := eval[string](phone, "the page", at); got != "/dashboard gateway" {
		t.Errorf("after a pinch on a box: %s", got)
	}

	p := newTab(t, viewport{name: "links-double", width: 1512, height: 860, scale: 1})
	openMap(t, p, f, 5, 2)
	p.goTo("world")
	p.wait("the world", mapView+` === "world"`, 5*time.Second)
	// Two clicks as one hand gives them, the second on a box: the page is asked, since where the mark
	// and a box stand differs from one screen to the next.
	if got := eval[bool](p, "the second click is stopped", `(() => {
		const click = (el) => el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 }));
		click(`+fmt.Sprintf(markOf, "self")+`.querySelector("image"));
		const box = document.querySelector('#net-svg .cluster[data-gateway="self"] .node .hit');
		return !click(box);
	})()`); !got {
		t.Error("the second click of a double-click on a gateway opens a box")
	}
	pause(t.Context(), 300*time.Millisecond)
	if got := eval[string](p, "the page", at); got != "/dashboard gateway" {
		t.Errorf("after the double-click: %s", got)
	}
}
