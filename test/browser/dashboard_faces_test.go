package browser

// The faces of the computers on the dashboard's map: those of the landing page, with the places that the API gives.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestMapFaces ./test/browser/

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestMapFaces: a computer on the dashboard smiles while its box is online, opens its mouth while it answers and
// sleeps while it is offline, and so does a peer's. The knight stands beside warden here, and beside no box of
// that name on another gateway. A press still opens the Hero Profile.
func TestMapFaces(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	peer := startMapPeer(t, "frankfurt", []standIn{{"warden", "Frankfurt"}, {"mainhattan-rig", "Frankfurt"}})
	f.setGateways(vancouver(), gatewayEntry("frankfurt", "Frankfurt Community Gateway", "Frankfurt", peer.origin, 50.11, 8.68, 1, 2))
	f.setCard("sev", map[string]any{"in_flight": 0})
	f.setCard("apr", map[string]any{"in_flight": 2})
	p := newTab(t, viewport{name: "map-faces", width: 1440, height: 900, scale: 1})
	p.openList(f, "", 15)
	const face = `((b, gw) => document.querySelector('.cluster[data-gateway="' + gw + '"] .node[data-box="' + b + '"]').dataset.face)`
	for box, want := range map[string]string{"sev": "smile", "apr": "open", "rocky": "asleep"} {
		if got := eval[string](p, box, face+`("`+box+`", "self")`); got != want {
			t.Errorf("%s has the face %q, want %q", box, got, want)
		}
	}
	const knights = `[...document.querySelectorAll("#net-svg .node .guard")].filter((g) => g.closest(".cluster").getAttribute("display") !== "none").map((g) => g.closest(".cluster").dataset.gateway + " " + g.closest(".node").dataset.box)`
	p.same("the knights", knights, "self warden")
	f.setCard("sev", map[string]any{"status": "offline", "in_flight": 0})
	p.wait("sev asleep", face+`("sev", "self") === "asleep"`, 10*time.Second)
	p.snap("faces", "#network-window")
	x, y := p.at("warden's knight", `document.querySelector("#net-svg .guard .stand")`)
	if got := eval[string](p, "what a press on the knight meets", fmt.Sprintf(`document.elementFromPoint(%f, %f)`, x, y)+`.closest("a")?.getAttribute("href") || ""`); got != "/hero/warden" {
		t.Errorf("a press on the knight meets %q, want warden's profile", got)
	}
	p.goTo("frankfurt")
	p.wait("the peer's boxes", `document.querySelectorAll('.cluster[data-gateway="frankfurt"] .node').length === 2`, 10*time.Second)
	if got := eval[string](p, "a peer's", face+`("warden", "frankfurt") + " " + `+face+`("mainhattan-rig", "frankfurt")`); got != "smile asleep" {
		t.Errorf("the peer's computers have the faces %q, want smile asleep", got)
	}
	p.same("the knights over there", knights)
	p.finishMap(f, peer)
}

// TestMapFacesNamed: with the fifteen boxes of the network each name on the map is whole, and the cells of the
// faces stand on whole pixels, on laptops, on the projector and on a phone.
func TestMapFacesNamed(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	for _, vp := range []viewport{
		{name: "map-named-1024", width: 1024, height: 768, scale: 1},
		{name: "map-named-1366", width: 1366, height: 768, scale: 1},
		{name: "map-named-1440", width: 1440, height: 900, scale: 1},
		{name: "map-named-1512", width: 1512, height: 860, scale: 2},
		{name: "map-named-1920", width: 1920, height: 1080, scale: 1},
		{name: "map-named-768", width: 768, height: 1024, scale: 2},
		{name: "map-named-390", width: 390, height: 844, scale: 3, mobile: true},
		{name: "map-named-360", width: 360, height: 740, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.openList(f, "", 15)
			checkMap(t, p, "fifteen boxes and a tab")
			p.snap("map", "#network-window")
			cut := eval[[]string](p, "the names", `[...document.querySelectorAll("#net-svg .node")].filter((g) => !g.querySelector("text").textContent.startsWith(g.dataset.box)).map((g) => g.dataset.box + " as " + JSON.stringify(g.querySelector("text").textContent))`)
			if len(cut) > 0 {
				t.Errorf("names that are cut: %q", cut)
			}
			off := eval[[]string](p, "the cells", `(() => {
				const d = document.querySelector("#net-svg").getBoundingClientRect(), dpr = devicePixelRatio, whole = (v) => Math.abs(v * dpr - Math.round(v * dpr)) < 0.03;
				return [...document.querySelectorAll("#net-svg .node .pc")].map((g) => g.getBoundingClientRect()).filter((r) => ![r.width / 18, r.height / 16, r.left - d.left, r.top - d.top].every(whole)).map((r) => [r.width, r.height, r.left - d.left, r.top - d.top].join(" "));
			})()`)
			if len(off) > 0 {
				t.Errorf("computers off the pixels of the screen: %q", off)
			}
			t.Logf("a drawing of %s, computers %.1f px wide, labels %v", eval[string](p, "its size", `((s) => s.clientWidth + "x" + s.clientHeight)(document.querySelector("#net-svg"))`), eval[float64](p, "a computer", `document.querySelector("#net-svg .node .pc").getBoundingClientRect().width`), eval[[]string](p, "the forms", `[...document.querySelectorAll("#net-svg .node")].map((g) => g.dataset.label)`))
			took := eval[float64](p, "one layout", `(() => { const s = document.querySelector("#net-svg").parentElement; s.setAttribute("hidden", ""); s.removeAttribute("hidden"); const t = performance.now(); const own = createNetworkMap({ safeGatewayURL: () => "" });
				own.setBoxes([...document.querySelectorAll("#cards-rows > li")].map((li) => ({ name: li.dataset.box, status: "online", location: "Vancouver" }))); return performance.now() - t; })()`)
			t.Logf("one layout took %.0f ms", took)
			p.finish(&site{port: f.port})
		})
	}
}

// TestMapFacesFollowTheirFrame: when the line under the map takes one more line, the drawing gets lower, and the
// computers are laid out anew at once. No window changes its size then, and the next answer of the gateway is up
// to two seconds away.
func TestMapFacesFollowTheirFrame(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	p := newTab(t, viewport{name: "map-follows-1024", width: 1024, height: 768, scale: 1})
	p.openList(f, "", 15)
	eval[bool](p, "stop the reads", `(window.fetch = () => new Promise(() => {}), true)`)
	pause(t.Context(), 300*time.Millisecond) // an answer under way
	const height = `document.querySelector("#net-svg").clientHeight`
	before := eval[float64](p, "the drawing", height)
	eval[bool](p, "more lines under the map", `(document.querySelector("#net-places").textContent = "Declared places: " + "a town with a long name, ".repeat(5), true)`)
	p.wait("a lower drawing", height+fmt.Sprintf(` < %.0f`, before), 2*time.Second)
	p.wait("the map laid out for it", `document.querySelector("#net-svg").dataset.drawn.split(" ")[1] === String(`+height+`)`, 2*time.Second)
	checkMap(t, p, "after the line under it grew")
	p.finish(&site{port: f.port})
}

// TestMapFacesNamedOnPhones: each computer has its whole name on phones of every width, too, with the boxes in the
// order and the places of the public list.
func TestMapFacesNamedOnPhones(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.asTheGatewayLists()
	f.mu.Lock()
	f.tabs = nil
	f.mu.Unlock()
	for _, vp := range []viewport{
		{name: "map-phone-320", width: 320, height: 568, scale: 2, mobile: true},
		{name: "map-phone-360", width: 360, height: 740, scale: 1, mobile: true},
		{name: "map-phone-375", width: 375, height: 667, scale: 2, mobile: true},
		{name: "map-phone-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "map-phone-412", width: 412, height: 915, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.openList(f, "", 15)
			p.same("names that are cut or missing", `[...document.querySelectorAll("#net-svg .node")].filter((g) => !g.querySelector("text").textContent.startsWith(g.dataset.box)).map((g) => g.dataset.box + " as " + JSON.stringify(g.querySelector("text").textContent))`)
			p.snap("map", "#network-window")
			p.finish(&site{port: f.port})
		})
	}
}

// TestMapFacesRest: the eyes blink and the knight breathes only for whoever takes motion, while the map is on the
// screen and the page is not paused.
func TestMapFacesRest(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	p := newTab(t, viewport{name: "map-rest", width: 1440, height: 900, scale: 1})
	p.openList(f, "", 15)
	const moves = `[...new Set([...document.querySelectorAll("#net-svg .eyes, #net-svg .guard image")].map((e) => getComputedStyle(e).animationName))].sort()`
	p.same("with less motion", moves, "none")
	motion(p, "no-preference")
	p.wait("the eyes and the knight", moves+`.join() === "net-eyes,net-guard"`, 5*time.Second)
	p.do("scroll the map away", chromedp.Evaluate[chromedp.Void](`window.scrollTo({ top: document.body.scrollHeight, behavior: "instant" })`))
	p.wait("still out of sight", moves+`.join() === "none"`, 5*time.Second)
	p.do("scroll back", chromedp.Evaluate[chromedp.Void](`window.scrollTo({ top: 0, behavior: "instant" })`))
	p.wait("moving again", moves+`.length === 2`, 5*time.Second)
	p.click(".tray .calm")
	if got := eval[[]string](p, "a paused page", moves); !slices.Equal(got, []string{"none"}) {
		t.Errorf("on a paused page the map moves: %q", got)
	}
	p.finish(&site{port: f.port})
}
