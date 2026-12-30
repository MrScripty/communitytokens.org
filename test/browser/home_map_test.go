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

// setDown makes the paths given, and no others, answer 500.
func (f *fakeAPI) setDown(paths ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = paths
}

const homeReady = `document.fonts.status === "loaded" && document.querySelectorAll("#net-svg .node").length >= 8 && document.querySelector("#net-status").textContent === ""`

func openHome(p *tab, f *fakeAPI) {
	p.t.Helper()
	p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
	p.wait("the live map", homeReady, 15*time.Second)
	pause(p.t.Context(), 200*time.Millisecond)
}

// TestHomeMap: the live map of the gateway's boxes, its three figures and the ways on are on the
// home page's first screen, above the taskbar, on a laptop and a phone. A phone has Try Public AI there and
// the ways to the two forms in the taskbar. The drawing is the dashboard's: each box by its
// whole name, online or offline, with nothing touching. A narrow drawing holds the online ones, and
// the list under it has the rest. The figures are the API's.
func TestHomeMap(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, vp := range []viewport{
		{name: "home-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "home-1440x900", width: 1440, height: 900, scale: 1},
		{name: "home-1440x780", width: 1440, height: 780, scale: 1}, // a laptop's window, less its toolbars
		{name: "home-1024x768", width: 1024, height: 768, scale: 1},
		{name: "home-820x1180", width: 820, height: 1180, scale: 1},
		{name: "home-768x1024", width: 768, height: 1024, scale: 1},
		{name: "home-390x844", width: 390, height: 844, scale: 2, mobile: true},
		{name: "home-360x740", width: 360, height: 740, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openHome(p, f)
			p.snap("still-headline", "")
			motion(p, "no-preference") // the ticker is one strip; without motion its lines stand under each other
			pause(t.Context(), 300*time.Millisecond)
			p.snap("first-screen", "")
			first := []string{"#net", ".net-figures", "#try-public-ai", "#join-community", "#share-compute", `.begin a[href="#get-an-api-key"]`}
			if vp.mobile {
				first = first[:3]
				if vp.height < 780 {
					first = first[2:] // on a low screen the ways in come before the map
				}
				first = append(slices.Clone(first), `.task a[href="#share-your-computer"]`, `.task a[href="#get-an-api-key"]`)
			}
			for _, sel := range first {
				if got := eval[string](p, "first screen", `(() => {
					const el = document.querySelector(`+jsString(sel)+`), r = el.getBoundingClientRect();
					const end = el.closest(".task") ? innerHeight : document.querySelector("nav.task").getBoundingClientRect().top;
					return r.width > 0 && r.top >= 0 && r.bottom <= end + 0.5 ? "" : Math.round(r.top) + " to " + Math.round(r.bottom) + " of " + Math.round(end);
				})()`); got != "" {
					t.Errorf("%s is off the first screen: %s", sel, got)
				}
			}
			motion(p, "reduce")
			checkMap(t, p, "the home page")
			got := eval[map[string]string](p, "the boxes", `Object.fromEntries([...document.querySelectorAll("#net-svg .node")].map((g) => [g.dataset.box, g.getAttribute("data-status")]))`)
			narrow := eval[bool](p, "a narrow drawing", `document.querySelector("#net-svg").clientWidth < 600`)
			if want := vp.width < 600 || vp.width == 1024; narrow != want { // two columns begin at 1000
				t.Errorf("the drawing is narrow: %v, want %v", narrow, want)
			}
			if key := eval[bool](p, "the key", `document.querySelector("#net-key").getClientRects().length > 0`); key == narrow {
				t.Errorf("the key to online and offline shows: %v, with offline boxes drawn: %v", key, !narrow)
			}
			labels := eval[map[string]string](p, "the names", `Object.fromEntries([...document.querySelectorAll("#net-svg .node")].map((g) => [g.dataset.box, g.querySelector("text").textContent]))`)
			for i, b := range homeBoxes {
				want := map[bool]string{true: "online", false: "offline"}[i < 8]
				if i >= 8 && narrow {
					want = "" // on the list under the drawing
				}
				if got[b.name] != want {
					t.Errorf("%s shows as %q, want %q", b.name, got[b.name], want)
				}
				if want != "" && labels[b.name] != b.name {
					t.Errorf("%s is labelled %q", b.name, labels[b.name])
				}
			}
			// Two names on one line stand well apart, each beside its own computer.
			for _, close := range eval[[]string](p, "names that meet", `(() => {
				const at = [...document.querySelectorAll("#net-svg .node text")].filter((e) => e.textContent).map((e) => [e.textContent, e.getBoundingClientRect()]);
				return innerWidth < 1200 ? [] : at.flatMap(([n, a]) => at.filter(([o, b]) => o !== n && b.top < a.bottom && b.bottom > a.top && b.left > a.left && b.left - a.right < 20).map(([o, b]) => n + " and " + o + " are " + Math.round(b.left - a.right) + " px apart"));
			})()`) {
				t.Error(close)
			}
			if got := p.text("#net-list summary"); got != "List all 14 boxes" {
				t.Errorf("under the drawing: %q", got)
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

// TestHomeMapWithoutServer: before the first answer the page claims nothing about the boxes, to the eye
// or to a screen reader. When reads fail, what came before stays, no call looks under way, and a line
// says which part is old and when it is from. The gateway's name comes once the settings do. A figure
// the API leaves out is a dash.
func TestHomeMapWithoutServer(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	const line = `document.querySelector("#net-status").textContent`
	const boxes, stats, settings = "/api/boxes", "/api/stats", "/api/site"
	open := func(name string) *tab {
		p := newTab(t, viewport{name: name, width: 1440, height: 900, scale: 1})
		for _, path := range []string{boxes, stats, settings} {
			p.expect(path, 500)
		}
		p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
		return p
	}

	f.setDown(boxes, stats, settings)
	p := open("home-down")
	p.wait("the first failure", line+` === "Cannot reach the server. Trying again."`, 10*time.Second)
	if got := p.text(".net-figures"); strings.Join(strings.Fields(got), " ") != "– boxes online – calls today – Community Tokens served" {
		t.Errorf("figures before any answer: %q", got)
	}
	if eval[bool](p, "the empty line", `!document.querySelector("#net-empty").hidden`) {
		t.Error("the page says every box is offline before it knows")
	}
	if got := eval[string](p, "the summary", `document.querySelector("#net-summary").textContent`); got != "Waiting for the first figures." {
		t.Errorf("before any answer a screen reader hears %q", got)
	}
	f.setDown()
	p.wait("the first answer", homeReady, 15*time.Second)
	p.wait("the gateway's name", `document.querySelector("#net-svg .gateway text").textContent.startsWith("Vancouver")`, 5*time.Second)
	if n := eval[int](p, "calls under way", `document.querySelectorAll("#net-svg .serving").length`); n == 0 {
		t.Error("no call shows under way while the API gives some")
	}
	f.setDown(boxes, stats)
	p.wait("the time of the last answer", `/^Cannot reach the server\. The map and the figures are from \d\d:\d\d:\d\d\.$/.test(`+line+`)`, 15*time.Second)
	if got := eval[[]int](p, "the boxes, and the calls under way", `[".node", ".serving"].map((s) => document.querySelectorAll("#net-svg " + s).length)`); !slices.Equal(got, []int{14, 0}) {
		t.Errorf("boxes on the map and calls under way: %v, want 14 and none", got)
	}
	p.snap("lost", "#network-window")
	p.finish(&site{port: f.port})
}

// TestHomeMapHalfRead: when one of the two reads fails, the line names that part alone.
func TestHomeMapHalfRead(t *testing.T) {
	skipWithoutBrowser(t)
	for _, c := range []struct{ name, path, line string }{
		{"boxes", "/api/boxes", "The map"}, {"stats", "/api/stats", "The figures"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := startHomeAPI(t)
			f.setDown(c.path)
			p := newTab(t, viewport{name: "home-half-" + c.name, width: 1440, height: 900, scale: 1})
			p.expect(c.path, 500)
			const line = `document.querySelector("#net-status").textContent`
			p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
			p.wait("the part that failed", line+` === "`+c.line+` did not load. Trying again."`, 10*time.Second)
			f.setDown()
			f.mu.Lock()
			f.statsSet["calls_today"] = nil
			f.mu.Unlock()
			p.wait("both", homeReady+` && document.querySelector('[data-net-figure="calls_today"]').textContent === "–"`, 15*time.Second)
			f.setDown(c.path)
			p.wait("its time", `/^`+c.line+` did not load\. What you see is from \d\d:\d\d:\d\d\.$/.test(`+line+`)`, 15*time.Second)
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeMapStaysPut: the page keeps the wheel and the keys over the map, which does not move, and
// one read of the boxes, the figures and the activity every ten seconds feeds the page. It reads no other gateway.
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
	if got := eval[string](p, "the fingers the page keeps", `getComputedStyle(document.querySelector("#net")).touchAction`); got != "auto" {
		t.Errorf("the map's touch-action is %q, want auto: a pinch on it zooms the page", got)
	}
	boxes, stats, activity := f.hit("/api/boxes"), f.hit("/api/stats"), f.hit("/api/activity")
	pause(t.Context(), 11*time.Second)
	if b, s, a := f.hit("/api/boxes")-boxes, f.hit("/api/stats")-stats, f.hit("/api/activity")-activity; b < 1 || b > 2 || s < 1 || s > 2 || a < 1 || a > 2 {
		t.Errorf("in 11 seconds the page read the boxes %d times, the figures %d times and the activity %d times, want 1 or 2 of each", b, s, a)
	}
	if after := eval[string](p, "the drawing later", homeDrawing); after != before {
		t.Error("the map moved")
	}
	p.finish(&site{port: f.port})
}

// TestHomeMenuFolds: on a phone the menu stands behind a button that says whether it is open, and a
// link in it closes it. A laptop shows the menu and no button.
func TestHomeMenuFolds(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	const look = `(() => {
		const seen = (s) => document.querySelector(s).getClientRects().length > 0;
		return [seen("#menu-toggle") ? "button" : "no button", seen("#menubar") ? "row of links" : "no links", document.querySelector("#menu").matches(":popover-open") ? "the Start menu" : "closed"].join(", ");
	})()`
	p := newTab(t, viewport{name: "home-menu", width: 390, height: 844, scale: 2, mobile: true})
	openHome(p, f)
	if got := eval[string](p, "the head", look); got != "button, no links, closed" {
		t.Errorf("a phone opens with %s", got)
	}
	p.click("#menu-toggle")
	if got := eval[string](p, "the head", look); got != "button, no links, the Start menu" {
		t.Errorf("after the button: %s", got)
	}
	p.snap("open", "")
	p.click(`#menu a[href="#how-it-works"]`)
	if got := eval[string](p, "the head", look); got != "button, no links, closed" {
		t.Errorf("after a link: %s", got)
	}
	w := newTab(t, viewport{name: "home-menu-wide", width: 1280, height: 800, scale: 1})
	openHome(w, f)
	if got := eval[string](w, "the head", look); !strings.HasPrefix(got, "no button, row of links") {
		t.Errorf("a wide screen shows %s", got)
	}
	p.finish(&site{port: f.port})
	w.finish(&site{port: f.port})
}

// TestPhoneTitles: on a phone every page under the shared head shows its one main heading. The home
// page's is its headline, under the ticker.
func TestPhoneTitles(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	p := newTab(t, viewport{name: "phone-titles", width: 390, height: 844, scale: 2, mobile: true})
	for path, want := range map[string]string{"/": "AI that runs on computers people share", "/badges": "", "/leaderboard": "", "/faq": "", "/security": "", "/showcase": "", "/hero": "", "/donate": "", "/browser-node": ""} {
		p.do("open "+path, chromedp.Navigate(f.origin()+path))
		p.wait("the page", `document.readyState === "complete"`, 10*time.Second)
		got := eval[[]string](p, "headings", `[...document.querySelectorAll("h1")].filter((h) => h.getBoundingClientRect().height > 0).map((h) => h.textContent)`)
		if len(got) != 1 || !strings.Contains(got[0], want) || strings.TrimSpace(got[0]) == "" {
			t.Errorf("%s shows the headings %q at 390 px", path, got)
		}
	}
}
