package browser

// The landing page where it is easy to get wrong: an older browser, a box named like a part of the page, what
// happens behind a closed door, forced colours, closed windows, the narrowest taskbars and the largest screens.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestHome(Older|Fragments|Behind|Forced|Closed|Labels|Tab|Sign|LayOut|Hall|Big|Boxes)' ./test/browser/

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// before runs a script in every page that the tab opens from here on, ahead of the page's own.
func (p *tab) before(src string) {
	p.t.Helper()
	p.do("a script ahead of the page's", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: src})
		return err
	}))
}

// TestHomeOlderBrowser: in a browser without checkVisibility, such as Safari 16, a computer can be enrolled
// up to its confirmation code, and the focus goes along.
func TestHomeOlderBrowser(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "older-browser", width: 1440, height: 900, scale: 1})
	p.before(`delete Element.prototype.checkVisibility;`)
	openSteps(p, s, "/#share-your-computer")
	invite := invited(t, s)
	p.click(".door.open [data-next]")
	p.fill("#invite", invite)
	p.click(".door.open [data-next]")
	p.fill("#box", "studio")
	p.click("#start-button")
	p.wait("the command", `document.querySelector("#command .cmd-code") !== null && document.activeElement.id === "command-title"`, 10*time.Second)
	p.runs(s)
	p.wait("the confirmation code", `document.activeElement.id === "confirm-code"`, 10*time.Second)
	p.finish(s)
}

// TestHomeFragments: ct-agent prints the site's address with #<box>, which leads to the box on the dashboard
// whatever ids the page has. A fragment that a link of the page names stays on the page.
func TestHomeFragments(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "fragments", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/")
	const stem = `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	ids := eval[[]string](p, "ids that a box may have for a name", `[...document.querySelectorAll("[id]")].map((e) => e.id).filter((id) => /`+stem+`/.test(id) && !id.includes("-") && id !== "main")`)
	if len(ids) < 5 {
		t.Fatalf("the page has the ids %q, too few for this test", ids)
	}
	for _, name := range append(ids, "cedar") {
		p.do("elsewhere", chromedp.Navigate("about:blank"))
		p.do("open", chromedp.Navigate(s.origin+"/#"+name))
		p.wait("the box "+name, `location.pathname + location.hash === "/dashboard#`+name+`"`, 5*time.Second)
	}
	openSteps(p, s, "/")
	parts := eval[[]string](p, "the parts that links name", `[...new Set([...document.querySelectorAll('a[href^="#"], a[href^="/#"]')].map((a) => a.hash))]`)
	if !slices.Contains(parts, "#how-it-works") || !slices.Contains(parts, "#main") {
		t.Fatalf("the links of the page lead to %q", parts)
	}
	for _, part := range append(parts, "#compute-community-centre", "#community-showcase", "#update-agent") {
		p.do("elsewhere", chromedp.Navigate("about:blank"))
		openSteps(p, s, "/"+part)
		if got := eval[string](p, "where", `location.pathname + location.hash + " " + !!document.getElementById(location.hash.slice(1))`); got != "/"+part+" true" {
			t.Errorf("/%s leads to %q", part, got)
		}
	}
	p.finish(s)
}

// TestHomeBehindDoor: what happens to an enrollment while its door is closed shows on the door and on its
// button in the taskbar, also with the other door open, until somebody opens it.
func TestHomeBehindDoor(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	for i, vp := range []viewport{
		{name: "behind-1440", width: 1440, height: 900, scale: 1},
		{name: "behind-320", width: 320, height: 568, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.before(`{ const f = window.fetch; window.fetch = async (u, o) => { // an answer waits for the test while hold names it
				if (window.hold && String(u).includes(window.hold)) await new Promise((r) => { window.go = r; });
				return f(u, o); }; }`)
			const news = `(() => { const n = document.querySelector("#share-news"), a = document.querySelector('.task a[href="#share-your-computer"]');
				return [n.checkVisibility() ? n.textContent : "", getComputedStyle(a).backgroundColor, a.title].join("|"); })()`
			const plain, lime = "|rgb(192, 192, 192)|", "rgb(57, 255, 20)"
			openSteps(p, s, "/#share-your-computer")
			p.toCommand(invited(t, s), "studio-"+strconv.Itoa(i))
			p.click(`.task a[href="#get-an-api-key"]`)
			p.wait("the other door", `document.querySelector(".door.open").dataset.door === "key"`, 5*time.Second)
			if got := eval[string](p, "the news", news); got != plain {
				t.Errorf("before any news the door and the taskbar say %q", got)
			}
			code := p.runs(s)
			const ran = "Your computer ran the command. Continue here to confirm it."
			p.wait("the news that the computer ran it", news+` === "`+ran+`|`+lime+`|`+ran+`"`, 10*time.Second)
			for _, bad := range eval[[]string](p, "the page with the news", pageFaults) {
				t.Error(bad)
			}
			p.snap("ran", "")
			p.click(`.task a[href="#share-your-computer"]`)
			p.wait("the door open and the news gone", `document.querySelector(".door.open").dataset.door === "share" && document.querySelector("#share-news").hidden && !document.querySelector(".task .calls")`, 5*time.Second)

			p.stands("share 4; Step 4 of 4; This computer ran the command") // the focus comes there after the click
			p.fill("#confirm-code", code)
			p.do("hold the answer", chromedp.Evaluate[chromedp.Void](`void (window.hold = "/confirm")`))
			p.click("#confirm-button")
			p.wait("the answer held", `!!window.go`, 5*time.Second)
			p.click(".door.open [data-shut]")
			p.do("let it through", chromedp.Evaluate[chromedp.Void](`void (window.hold = "", window.go())`))
			const live = "Your computer has joined. Continue here to save its owner key: the page shows it once."
			p.wait("the news that the box is live", news+` === "`+live+`|`+lime+`|`+live+`" && document.querySelector("#announce").textContent === "`+live+`"`, 10*time.Second)
			p.click(`[data-open="share"]`)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			p.finish(s)
		})
	}
}

// TestHomeForcedColours: where the visitor's own colours replace the page's, the signs of the title buttons
// and of the pause stand out from their faces, and the key tells online from offline.
func TestHomeForcedColours(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, scheme := range []string{"dark", "light"} {
		t.Run(scheme, func(t *testing.T) {
			p := newTab(t, viewport{name: "forced-" + scheme, width: 1440, height: 900, scale: 1})
			p.do("the visitor's own colours", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, err := cdp.Call(ctx, tg, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
					{Name: "prefers-reduced-motion", Value: "reduce"}, {Name: "forced-colors", Value: "active"}, {Name: "prefers-color-scheme", Value: scheme}}})
				return err
			}))
			openHome(p, f)
			if !eval[bool](p, "forced colours", `matchMedia("(forced-colors: active)").matches`) {
				t.Fatal("the browser forces no colours")
			}
			dots := eval[[]string](p, "the key", `[...document.querySelectorAll("#net-key .key-dot")].map((d) => getComputedStyle(d).backgroundColor)`)
			if len(dots) != 2 || dots[0] != "rgb(57, 255, 20)" || dots[1] == dots[0] {
				t.Errorf("the key to online and offline has the colours %q", dots)
			}
			// Each sign is drawn in black, or turned to white, on its own face.
			for _, bad := range eval[[]string](p, "the signs", `[...document.querySelectorAll(".title-buttons button, .calm")].filter((b) => b.checkVisibility()).flatMap((b) => {
				let el = b;
				while (getComputedStyle(el).backgroundColor === "rgba(0, 0, 0, 0)") el = el.parentElement;
				const light = getComputedStyle(el).backgroundColor.match(/\d+/g).slice(0, 3).reduce((a, v) => a + Number(v), 0) / 3;
				const img = b.querySelector("img"), white = !!img && getComputedStyle(img).filter.includes("invert");
				return (white ? light < 80 : light > 160) ? [] : [(b.getAttribute("aria-label") || b.textContent.trim()) + ": a " + (white ? "white" : "black") + " sign on " + getComputedStyle(el).backgroundColor];
			})`) {
				t.Error(bad)
			}
			p.snap("top", "")
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeClosedWindows: a window that somebody closes comes back from the page's own taskbar, and a second
// one never appears. A rolled-up window stands on the page and needs no more. Recent Activity has a small
// button while it is closed, and on a phone it comes back with Network.
func TestHomeClosedWindows(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, vp := range []viewport{
		{name: "closed-1440", width: 1440, height: 900, scale: 1},
		{name: "closed-1920", width: 1920, height: 1080, scale: 1},
		{name: "closed-1000", width: 1000, height: 700, scale: 1},
		{name: "closed-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "closed-320", width: 320, height: 568, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openHome(p, f)
			second := func(when string) {
				t.Helper()
				if eval[bool](p, "a second taskbar", `document.querySelector(".taskbar") !== null`) {
					t.Errorf("%s: a second taskbar stands over the first", when)
				}
			}
			const tile = `.task [data-window="home-activity"]`
			small := tile
			if vp.mobile {
				small = `.task a[href="#network-window"]`
			}
			for _, w := range []struct{ id, from string }{
				{"home-activity", small}, {"network-window", `.task a[href="#network-window"]`}, {"how-it-works", `.task a[href="#how-it-works"]`},
			} {
				p.click("#" + w.id + " .tb-min")
				second("with " + w.id + " rolled up")
				if eval[bool](p, "a button for it", `document.querySelector('`+tile+`').checkVisibility()`) {
					t.Errorf("rolled up, %s has a button too", w.id)
				}
				p.click("#" + w.id + " .tb-min")
				p.click("#" + w.id + " .tb-close")
				second("with " + w.id + " closed")
				p.wait("the focus on its place in the taskbar", `document.getElementById("`+w.id+`").hidden && document.activeElement.matches('`+w.from+`')`, 5*time.Second)
				if cut := eval[[]string](p, "what the taskbar cuts", taskCuts); len(cut) > 0 {
					t.Errorf("with %s closed the taskbar cuts %q", w.id, cut)
				}
				if w.id == "home-activity" {
					p.snap("activity", "")
					for _, width := range []int64{701, 768, 834, 901, 999, 1000, 1040, 1141, 1240, 1241, 1366, 1500, 1600, 1800, 2000} {
						if vp.width != 1000 {
							break // once is enough
						}
						p.do("another screen", chromedp.EmulateViewport(width, vp.height))
						if cut := eval[[]string](p, "what the taskbar cuts", taskCuts); len(cut) > 0 {
							t.Errorf("at %d px with Recent Activity closed the taskbar cuts %q", width, cut)
						}
					}
					p.do("back", chromedp.EmulateViewport(vp.width, vp.height, chromedp.EmulateScale(vp.scale)))
				}
				p.press("bring it back", kb.Enter)
				if w.id == "home-activity" && vp.mobile { // it stands under the map, to which Network leads
					p.wait("the activity back", `!document.getElementById("home-activity").hidden && `+overTask+`(document.querySelector("#network-title")) === ""`, 5*time.Second)
					continue
				}
				p.wait(w.id+" back, with the focus on its title", `!document.getElementById("`+w.id+`").hidden && document.activeElement === document.querySelector("#`+w.id+` .titlebar h2") && `+overTask+`(document.activeElement) === ""`, 5*time.Second)
			}
			if eval[bool](p, "its button", `document.querySelector('`+tile+`').checkVisibility()`) {
				t.Error("the button of Recent Activity stays while its window is open")
			}
			p.finish(&site{port: f.port})
		})
	}
}

// taskCuts are the labels of the taskbar whose letters are wider than their place or run out of their button.
const taskCuts = `(() => {
	const clock = document.querySelector("#clock"); // two digits for the hour, whatever the time of this run
	if (clock.textContent) clock.textContent = "10:58 p.m.";
	return [...document.querySelectorAll(".task .btn > span:not(.visually-hidden)")].filter((s) => s.checkVisibility()).filter((s) => {
	const r = document.createRange(), b = s.closest(".btn").getBoundingClientRect(), c = s.getBoundingClientRect();
	r.selectNodeContents(s);
	const t = r.getBoundingClientRect();
	return t.width > c.width + 0.1 || t.left < b.left + 1.5 || t.right > b.right - 1.5 || parseFloat(getComputedStyle(s).letterSpacing) < 0 || b.right > innerWidth;
}).map((s) => s.innerText + " of " + s.getBoundingClientRect().width.toFixed(1) + " px");
})()`

// TestHomeLabels: on the narrowest phones each button of the taskbar has room for its whole word.
func TestHomeLabels(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	for _, w := range []int64{320, 330, 344, 360, 375, 390, 430} {
		p := newTab(t, viewport{name: "labels-" + strconv.FormatInt(w, 10), width: w, height: 640, scale: 2, mobile: true})
		openHome(p, f)
		if cut := eval[[]string](p, "labels", taskCuts); len(cut) > 0 {
			t.Errorf("at %d px the taskbar cuts %q", w, cut)
		}
		if small := eval[[]string](p, "sizes", `[...document.querySelectorAll(".task .btn")].filter((b) => b.checkVisibility()).filter((b) => { const r = b.getBoundingClientRect(); return r.width < 36 || r.height < 40; }).map((b) => b.innerText)`); len(small) > 0 {
			t.Errorf("at %d px %q are small to press", w, small)
		}
		p.finish(&site{port: f.port})
	}
}

// TestHomeTabOrder: the Tab key goes down the page through the two doors, whichever is open.
func TestHomeTabOrder(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	p := newTab(t, viewport{name: "tab-order", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	for _, door := range []string{"key", "share"} {
		behindDoor(p, door)
		if got := eval[string](p, "the first door", `document.querySelector("#doors > .door").dataset.door`); got != door {
			t.Errorf("with %s open the first door on the page is %q", door, got)
		}
		if back := eval[[]string](p, "stops that go back up", `(() => {
			const stops = [...document.querySelectorAll("#doors :is(a[href], button, input, summary):not(:disabled)")].filter((el) => el.checkVisibility());
			return stops.filter((el, i) => i > 0 && el.getBoundingClientRect().bottom < stops[i - 1].getBoundingClientRect().top - 60).map((el) => el.id || el.textContent.trim());
		})()`); len(back) > 0 {
			t.Errorf("with the door %s open Tab goes back up the page to %q", door, back)
		}
	}
	p.click(".door.open [data-shut]")
	if got := eval[[]string](p, "the doors", `[...document.querySelectorAll("#doors > .door")].map((d) => d.dataset.door)`); !slices.Equal(got, []string{"share", "key"}) {
		t.Errorf("with both closed the doors stand as %q", got)
	}
	p.finish(&site{port: f.port})
}

// TestHomeSign: the sign over the games lights up at once where the first screen has it, and where it waits
// further down it lights up as it comes into sight.
func TestHomeSign(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	const strike = `(() => { const a = document.querySelector("#games-title").getAnimations().find((a) => a.animationName === "strike"); return a ? a.playState + " " + a.effect.getTiming().delay : "over"; })()`
	p := newTab(t, viewport{name: "sign-low", width: 1280, height: 600, scale: 1})
	motion(p, "no-preference")
	openHome(p, f)
	pause(t.Context(), 1500*time.Millisecond)
	if got := eval[string](p, "the sign out of sight", strike); got != "paused 200" {
		t.Errorf("below the screen the sign is %q, want it to wait", got)
	}
	p.do("scroll to it", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#games-title").scrollIntoView({ block: "center", behavior: "instant" })`))
	p.wait("the sign lit", `["over", "finished 200"].includes(`+strike+`) && getComputedStyle(document.querySelector("#games-title")).color === "rgb(255, 255, 255)"`, 5*time.Second)
	p.finish(&site{port: f.port})
}

// TestHomeLayOut: a resize that leaves the drawing its size, as when a phone's address bar goes, lays nothing
// out again, and one that changes it lays the map out once.
func TestHomeLayOut(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	p := newTab(t, viewport{name: "lay-out", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	// The poll of the boxes tells of the map too, every ten seconds, so the least of three counts.
	const settled = `new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(done))))`
	p.do("count the layouts", chromedp.Evaluate[chromedp.Void](`void (window.laid = 0, window.addEventListener("ct-map", () => window.laid++))`))
	least := func(do func(int)) int {
		n := 99
		for i := range 3 {
			p.do("from none", chromedp.Evaluate[chromedp.Void](`void (window.laid = 0)`))
			do(i)
			p.do("let it settle", chromedp.Evaluate[chromedp.Void](settled, chromedp.EvalAwaitPromise))
			n = min(n, eval[int](p, "layouts", `window.laid`))
		}
		return n
	}
	if n := least(func(int) {
		p.do("a resize of nothing", chromedp.Evaluate[chromedp.Void](`void window.dispatchEvent(new Event("resize"))`))
	}); n != 0 {
		t.Errorf("a resize that leaves the drawing its size laid the map out %d times", n)
	}
	if n := least(func(i int) {
		p.do("a narrower screen", chromedp.EmulateViewport(int64(1420-20*i), 900))
		p.wait("the new layout", `window.laid > 0`, 5*time.Second)
	}); n != 1 {
		t.Errorf("a narrower screen laid the map out %d times, want once", n)
	}
	p.finish(&site{port: f.port})
}

// TestHomeHall: with the hall over the words the window shows the whole picture, so that nobody at the table
// is cut.
func TestHomeHall(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	p := newTab(t, viewport{name: "hall", width: 1024, height: 768, scale: 1})
	openHome(p, f)
	for _, w := range []int64{701, 768, 1024, 1140} {
		p.do("the width", chromedp.EmulateViewport(w, 900))
		if got := eval[string](p, "the picture in its window", `(() => { const h = document.querySelector(".hall").getBoundingClientRect(), v = document.querySelector(".view").getBoundingClientRect();
			return v.left < h.left || v.right > h.right || v.top < h.top || v.bottom > h.bottom || v.width < h.width - 12 ? [v.left, v.right, v.top, v.bottom].map(Math.round) + " in " + [h.left, h.right, h.top, h.bottom].map(Math.round) : ""; })()`); got != "" {
			t.Errorf("at %d px the picture of the hall stands at %s", w, got)
		}
	}
	p.do("to the hall", chromedp.Evaluate[chromedp.Void](`void document.querySelector(".pane").scrollIntoView({ block: "center", behavior: "instant" })`))
	p.wait("the picture", `document.querySelector(".view img").complete`, 5*time.Second)
	p.snap("1140", "")
	p.finish(&site{port: f.port})
}

// TestHomeBigScreen: from 1920 px on every letter of the page is 20 px or more, and all of it fits.
func TestHomeBigScreen(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, busyEvents()...)
	for _, vp := range []viewport{
		{name: "big-1920", width: 1920, height: 1080, scale: 1},
		{name: "big-2200", width: 2200, height: 1200, scale: 1},
		{name: "big-2560", width: 2560, height: 1440, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openHome(p, f)
			p.wait("the events", activityLines+`.length === 5`, 10*time.Second)
			look := func(what string) {
				t.Helper()
				if small := eval[[]string](p, what, `[...document.querySelectorAll("body *")].filter((el) => [...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim()) && el.checkVisibility() && !el.closest(".visually-hidden, .skip, .cube, script, style"))
					.map((el) => [el, parseFloat(getComputedStyle(el).fontSize)]).filter(([, size]) => size < 20).map(([el, size]) => el.textContent.trim().slice(0, 30) + " " + size)`); len(small) > 0 {
					t.Errorf("%s: under 20 px: %q", what, small)
				}
				for _, bad := range eval[[]string](p, what, pageFaults) {
					t.Errorf("%s: %s", what, bad)
				}
				if cut := eval[[]string](p, what, taskCuts); len(cut) > 0 {
					t.Errorf("%s: the taskbar cuts %q", what, cut)
				}
			}
			look("the page")
			for _, door := range []string{"share", "key"} {
				behindDoor(p, door)
				look("the door " + door)
				p.click(".door.open [data-shut]")
			}
			p.do("to the top", chromedp.Evaluate[chromedp.Void](`void scrollTo({ top: 0, behavior: "instant" })`))
			if why := eval[string](p, "the first screen", overTask+`(document.querySelector("#home-activity")) + `+overTask+`(document.querySelector("#network-window"))`); why != "" {
				t.Errorf("the map and the activity are off the first screen: %s", why)
			}
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeBoxesApart: between two boxes of the shelf some of the wall shows, at every width of a row, and the
// words on their strips are whole.
func TestHomeBoxesApart(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	s.gw.ShowcaseEntries = true
	p := newTab(t, viewport{name: "boxes-apart", width: 1440, height: 900, scale: 1})
	openShowcase(p, s.origin+"/")
	for _, w := range []int64{701, 768, 900, 901, 1024, 1239, 1240, 1359, 1360, 1440, 1919, 1920, 2560} {
		p.do("the width", chromedp.EmulateViewport(w, 900))
		gaps := eval[[]float64](p, "the wall between the boxes", `(() => {
			const at = [...document.querySelectorAll(".store .slot")].map((s) => ({ top: Math.round(s.querySelector(".tag").getBoundingClientRect().top), left: s.querySelector(".spine").getBoundingClientRect().left, right: s.querySelector(".cover").getBoundingClientRect().right }));
			return at.slice(1).map((b, i) => (Math.abs(b.top - at[i].top) < 3 ? b.left - at[i].right : 1000));
		})()`)
		if g := slices.Min(gaps); g < 6 {
			t.Errorf("at %d px the boxes stand %.0f px apart", w, g)
		}
		if rows := slices.DeleteFunc(gaps, func(g float64) bool { return g != 1000 }); len(rows) != 1 {
			t.Errorf("at %d px the eight boxes stand in %d rows", w, len(rows)+1)
		}
		if cut := eval[[]string](p, "the strips", `[...document.querySelectorAll(".store .lime > span")].filter((s) => { const r = document.createRange(); r.selectNodeContents(s);
			return r.getBoundingClientRect().width > s.closest(".lime").getBoundingClientRect().width; }).map((s) => s.closest(".slot").dataset.entry)`); len(cut) > 0 {
			t.Errorf("at %d px the strip of %q is cut", w, cut)
		}
		if broken := eval[[]string](p, "titles", brokenTitles); len(broken) > 0 {
			t.Errorf("at %d px titles break %q inside a word", w, broken)
		}
	}
	p.finish(s)
}

// TestHomeMenuRow: at every width the pages of the menu stand on one row with the two for giving and for help
// beside them, or the menu is folded behind its button.
func TestHomeMenuRow(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHomeAPI(t)
	p := newTab(t, viewport{name: "menu-row", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	for _, w := range []int64{701, 768, 1024, 1140, 1200, 1249, 1250, 1279, 1280, 1339, 1340, 1366, 1439, 1440, 1479, 1480, 1920, 2560} {
		p.do("the width", chromedp.EmulateViewport(w, 900))
		want := "11 words on 1 rows, 2 beside them, no button"
		if w < 1250 {
			want = "0 words on 0 rows, 0 beside them, a button"
		}
		if got := eval[string](p, "the menu", `(() => { const seen = [...document.querySelectorAll("#menubar a")].filter((a) => a.checkVisibility()), l = seen.filter((a) => !a.closest(".aid")).map((a) => Math.round(a.getBoundingClientRect().top));
			const m = document.querySelector("#menubar");
			return l.length + " words on " + new Set(l).size + " rows, " + (seen.length - l.length) + " beside them, " + (m.scrollWidth > m.clientWidth ? "too wide, " : "") + (document.querySelector("#menu-toggle").checkVisibility() ? "a button" : "no button"); })()`); got != want {
			t.Errorf("at %d px the menu has %s, want %s", w, got, want)
		}
	}
	p.do("a tablet", chromedp.EmulateViewport(768, 900))
	p.click("#menu-toggle")
	for _, bad := range eval[[]string](p, "the open menu", pageFaults) {
		t.Error(strings.TrimSpace(bad))
	}
	p.snap("open", "")
	p.finish(&site{port: f.port})
}
