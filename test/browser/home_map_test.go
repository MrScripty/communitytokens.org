package browser

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// homeBoxes is a network the size of today's: fourteen boxes, the last six of them offline.
var homeBoxes = []standIn{
	{"apr", "Vancouver"}, {"dread-pirate-roberts", "Richmond"}, {"kk-macbook", ""}, {"krugpalace", "Vancouver"}, {"sev", "Vancouver"},
	{"sev-mac-mini", "Burnaby"}, {"treeislandai", "Denman Island"}, {"warden", "yonder"}, {"astrophage", "Sol"}, {"athena-mac-mini", "Vancouver"},
	{"images", "Burnaby"}, {"kk-m2", "Vancouver"}, {"pandorasbox", "Vancouver"}, {"rocky", "Erid"},
}

func startHomeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := startMapAPI(t)
	f.set(homeBoxes, nil)
	f.offline = 6
	f.statsSet = map[string]any{"boxes_online": 8, "calls_today": 2361, "tokens_all": 144742554}
	return f
}

func (f *fakeAPI) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

const homeReady = `document.fonts.status === "loaded" && document.querySelectorAll("#net-svg .node").length >= 8 && document.querySelector("#net-status").textContent === ""`

func openHome(p *tab, f *fakeAPI) {
	p.t.Helper()
	p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
	p.wait("the live map", homeReady, 15*time.Second)
	pause(p.t.Context(), 200*time.Millisecond)
}

// TestHomeMap: the live map of the gateway's boxes, its three figures and the three paths are on the
// home page's first screen, on a laptop and a phone. The drawing is the dashboard's: each box by its
// whole name, online or offline, with nothing touching. A narrow drawing holds the online ones and
// counts the rest. The figures are the API's.
func TestHomeMap(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, vp := range []viewport{
		{name: "home-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "home-1440x900", width: 1440, height: 900, scale: 1},
		{name: "home-1440x780", width: 1440, height: 780, scale: 1}, // a laptop's window, less its toolbars
		{name: "home-1024x768", width: 1024, height: 768, scale: 1},
		{name: "home-390x844", width: 390, height: 844, scale: 2, mobile: true},
		{name: "home-360x740", width: 360, height: 740, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openHome(p, f)
			p.snap("still-headline", "")
			motion(p, "no-preference") // the headline scrolls on one line; without motion it stands on three
			pause(t.Context(), 300*time.Millisecond)
			p.snap("first-screen", "")
			for _, sel := range []string{"#net", ".net-figures", "#try-public-ai", "#join-community", "#share-compute"} {
				if got := eval[string](p, "first screen", `(() => {
					const r = document.querySelector(`+jsString(sel)+`).getBoundingClientRect();
					return r.width > 0 && r.top >= 0 && r.bottom <= innerHeight ? "" : Math.round(r.top) + " to " + Math.round(r.bottom) + " of " + innerHeight;
				})()`); got != "" {
					t.Errorf("%s is off the first screen: %s", sel, got)
				}
			}
			motion(p, "reduce")
			checkMap(t, p, "the home page")
			got := eval[map[string]string](p, "the boxes", `Object.fromEntries([...document.querySelectorAll("#net-svg .node")].map((g) => [g.dataset.box, g.getAttribute("data-status")]))`)
			narrow := eval[bool](p, "a narrow drawing", `document.querySelector("#net-svg").clientWidth < 600`)
			if narrow != (vp.width <= 1024) {
				t.Errorf("the drawing is narrow: %v", narrow)
			}
			labels := eval[map[string]string](p, "the names", `Object.fromEntries([...document.querySelectorAll("#net-svg .node")].map((g) => [g.dataset.box, g.querySelector("text").textContent]))`)
			for i, b := range homeBoxes {
				want := map[bool]string{true: "online", false: "offline"}[i < 8]
				if i >= 8 && narrow {
					want = "" // counted under the drawing
				}
				if got[b.name] != want {
					t.Errorf("%s shows as %q, want %q", b.name, got[b.name], want)
				}
				if want != "" && labels[b.name] != b.name {
					t.Errorf("%s is labelled %q", b.name, labels[b.name])
				}
			}
			left := map[bool]string{true: "And 6 more boxes."}[narrow]
			if got := eval[string](p, "the boxes left out", `document.querySelector("#net-places").textContent`); got != left {
				t.Errorf("under the drawing: %q, want %q", got, left)
			}
			if got := p.text(".net-figures"); strings.Join(strings.Fields(got), " ") != "8 boxes online 2,361 calls today 144,742,554 Community Tokens served" {
				t.Errorf("figures %q", got)
			}
			if got := p.text("#net-summary"); !strings.Contains(got, "8 boxes online.") || !strings.Contains(got, "treeislandai") || !strings.Contains(got, "Offline: ") {
				t.Errorf("a screen reader hears %q", got)
			}
			if n := eval[int](p, "controls", `document.querySelectorAll("#network-window .window-body button, #network-window select, #net[tabindex]").length`); n != 0 {
				t.Errorf("the home page's map has %d controls, want none", n)
			}
			if got := eval[string](p, "the way to the dashboard", `document.querySelector('#network-window a[href="/dashboard"]').textContent`); got != "Open the dashboard" {
				t.Errorf("the map's link reads %q", got)
			}
			checkPage(t, p)
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeMapWithoutServer: before the first answer the page claims nothing about the boxes. When the
// server stops answering, the map and the figures stay and the page says when they are from; the line
// goes when it answers again. A figure the API leaves out is a dash.
func TestHomeMapWithoutServer(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	f.setDown(true)
	p := newTab(t, viewport{name: "home-down", width: 1440, height: 900, scale: 1})
	p.expect("/api/boxes", 500)
	p.expect("/api/stats", 500)
	const line = `document.querySelector("#net-status").textContent`
	p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
	p.wait("the first failure", line+` === "Cannot reach the server. Trying again."`, 10*time.Second)
	if got := p.text(".net-figures"); strings.Join(strings.Fields(got), " ") != "– boxes online – calls today – Community Tokens served" {
		t.Errorf("figures before any answer: %q", got)
	}
	if eval[bool](p, "the empty line", `!document.querySelector("#net-empty").hidden`) {
		t.Error("the page says every box is offline before it knows")
	}
	f.setDown(false)
	p.wait("the first answer", homeReady, 15*time.Second)
	f.mu.Lock()
	f.statsSet["calls_today"] = nil
	f.mu.Unlock()
	p.wait("a dash for a figure left out", `document.querySelector('[data-net-figure="calls_today"]').textContent === "–"`, 15*time.Second)
	f.setDown(true)
	p.wait("the time of the last answer", `/^Cannot reach the server\. The map and the figures are from \d\d:\d\d:\d\d\.$/.test(`+line+`)`, 15*time.Second)
	if n := eval[int](p, "the boxes", `document.querySelectorAll("#net-svg .node").length`); n != 14 {
		t.Errorf("%d boxes stay on the map, want 14", n)
	}
	p.snap("lost", "#network-window")
}

// TestHomeMapStaysPut: the page keeps the wheel and the keys over the map, which does not move, and
// one read of the boxes and the figures every ten seconds feeds it. It reads no other gateway.
func TestHomeMapStaysPut(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	f.setGateways(map[string]any{"id": "self", "self": true, "name": "Vancouver Community Gateway", "status": "online", "public_url": f.origin(), "online_boxes": 8, "total_boxes": 14},
		map[string]any{"id": "frankfurt", "name": "Frankfurt", "status": "online", "public_url": "http://frankfurt.localhost:9", "online_boxes": 0, "total_boxes": 0})
	p := newTab(t, viewport{name: "home-still", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	before := eval[string](p, "the drawing", homeDrawing)
	if got := eval[[]bool](p, "events the page keeps", `(() => {
		const net = document.querySelector("#net");
		return [new WheelEvent("wheel", { deltaY: 200, ctrlKey: true, bubbles: true, cancelable: true }), new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true })]
			.map((e) => net.dispatchEvent(e));
	})()`); slices.Contains(got, false) {
		t.Errorf("the map takes the wheel or the keys from the page: %v", got)
	}
	boxes, stats := f.hit("/api/boxes"), f.hit("/api/stats")
	pause(t.Context(), 11*time.Second)
	if b, s := f.hit("/api/boxes")-boxes, f.hit("/api/stats")-stats; b < 1 || b > 2 || s < 1 || s > 2 {
		t.Errorf("in 11 seconds the page read the boxes %d times and the figures %d times, want 1 or 2 of each", b, s)
	}
	if after := eval[string](p, "the drawing later", homeDrawing); after != before {
		t.Error("the map moved")
	}
	p.finish(&site{port: f.port})
}

// TestHomeMenuFolds: on a phone the menu stands behind a button that says whether it is open, and a
// link in it closes it. A wider screen shows the menu and no button.
func TestHomeMenuFolds(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	const look = `(() => {
		const seen = (s) => document.querySelector(s).getClientRects().length > 0;
		return [seen("#menu-toggle") ? "button" : "no button", seen("#menubar") ? "menu" : "no menu", document.querySelector("#menu-toggle").getAttribute("aria-expanded")].join(", ");
	})()`
	p := newTab(t, viewport{name: "home-menu", width: 390, height: 844, scale: 2, mobile: true})
	openHome(p, f)
	if got := eval[string](p, "the head", look); got != "button, no menu, false" {
		t.Errorf("a phone opens with %s", got)
	}
	p.click("#menu-toggle")
	if got := eval[string](p, "the head", look); got != "button, menu, true" {
		t.Errorf("after the button: %s", got)
	}
	p.snap("open", "")
	p.click(`#menubar a[href="#how-it-works"]`)
	if got := eval[string](p, "the head", look); got != "button, no menu, false" {
		t.Errorf("after a link: %s", got)
	}
	w := newTab(t, viewport{name: "home-menu-wide", width: 1024, height: 768, scale: 1})
	openHome(w, f)
	if got := eval[string](w, "the head", look); !strings.HasPrefix(got, "no button, menu") {
		t.Errorf("a wide screen shows %s", got)
	}
}
