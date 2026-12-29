package browser

// The Support page (/donate) in the frame: money and compute in halves of one size, and the place of the DONATE
// picture while the gateway's answer is on its way. TestDonate walks the page with and without a payment link.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestSupport|TestDonate' ./test/browser/

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// heldSettings holds the gateway's answer to /api/site back until the test calls answer(), and then gives what
// it was called with: a status and a payment link.
const heldSettings = `(() => {
	const fetched = window.fetch;
	let answer;
	const told = new Promise((ok) => { answer = ok; });
	window.answer = (status, link) => { answer(new Response(JSON.stringify({ donate_url: link }), { status: status, headers: { "Content-Type": "application/json" } })); return true; };
	window.fetch = (what, how) => (String(what.url || what).includes("/api/site") ? told.then((r) => r.clone()) : fetched(what, how));
})();`

// TestSupportHalves: a shared computer has as much room as the money, from a phone's width on. Beside each
// other their windows are of one size and their buttons stand at one height. One above the other, they come in
// the order in which they are read.
func TestSupportHalves(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	for _, vp := range []viewport{
		{name: "support-320", width: 320, height: 568, scale: 1, mobile: true},
		{name: "support-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "support-768", width: 768, height: 1024, scale: 1},
		{name: "support-1024", width: 1024, height: 768, scale: 1},
		{name: "support-1366", width: 1366, height: 768, scale: 1},
		{name: "support-1440", width: 1440, height: 900, scale: 1},
		{name: "support-1920", width: 1920, height: 1080, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openShowcase(p, s.origin+"/donate")
			got := eval[map[string]float64](p, "the halves", `(() => {
				const at = (sel) => document.querySelector(sel).getBoundingClientRect();
				const a = at("#support-give"), b = at("#give-compute"), ha = at("#support-give .hand"), hb = at("#give-compute .hand"), ba = at(".donate-banner"), bb = at(".donate-gift img");
				return { width: b.width - a.width, height: b.height - a.height, top: b.top - a.top, below: bb.top - a.bottom, board: bb.width - ba.width, hand: hb.top - ha.top, handSize: hb.width - ha.width };
			})()`)
			for _, k := range []string{"width", "board", "handSize"} {
				if d := got[k]; d > 1 || d < -1 {
					t.Errorf("%s differs by %.1f px between the halves", k, d)
				}
			}
			if vp.width <= 700 {
				if got["below"] < 0 {
					t.Errorf("the billboard for compute stands %.0f px above the end of the window for money", -got["below"])
				}
				return
			}
			for _, k := range []string{"height", "top", "hand"} {
				if d := got[k]; d > 1 || d < -1 {
					t.Errorf("%s differs by %.1f px between the halves", k, d)
				}
			}
		})
	}
}

// TestSupportWaits: until the gateway has said whether there is a payment link neither the DONATE picture nor the
// mail line shows, and their place is kept: the words below stay where they are when one of them comes. What
// comes stands on the first screen, and so does the button for sharing on a laptop. The billboard over the money
// becomes a link together with the DONATE picture, and is a picture alone without a payment link.
func TestSupportWaits(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	for _, vp := range []viewport{
		{name: "support-waits-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "support-waits-1440", width: 1440, height: 900, scale: 1},
	} {
		for _, c := range []struct{ name, answer, shown, hidden string }{
			{"link", `answer(200, "` + donateURL + `")`, "a.donate-go", "[data-donate-fallback]"},
			{"no-link", `answer(200, "")`, "[data-donate-fallback]", "a.donate-go"},
			{"foreign-link", `answer(200, "https://example.org/pay")`, "[data-donate-fallback]", "a.donate-go"},
			{"error", `answer(500, "")`, "[data-donate-fallback]", "a.donate-go"},
		} {
			t.Run(vp.name+"-"+c.name, func(t *testing.T) {
				p := newTab(t, viewport{name: vp.name + "-" + c.name, width: vp.width, height: vp.height, scale: 1, mobile: vp.mobile})
				p.before(heldSettings)
				openShowcase(p, s.origin+"/donate")
				const note = `document.querySelector("#support-give .donate-note").getBoundingClientRect().top`
				was := eval[float64](p, "the words below", note)
				if eval[bool](p, "nothing yet", `[...document.querySelectorAll("a.donate-go, [data-donate-fallback]")].some((e) => e.checkVisibility())`) {
					t.Error("the page offers a way to give before the gateway has answered")
				}
				eval[bool](p, "the answer", c.answer)
				p.wait("what the gateway said", `document.querySelector("`+c.shown+`").checkVisibility()`, 5*time.Second)
				if eval[bool](p, "the other way", `document.querySelector("`+c.hidden+`").checkVisibility()`) {
					t.Errorf("%s shows as well", c.hidden)
				}
				if now := eval[float64](p, "the words below", note); now-was > 1 || was-now > 1 {
					t.Errorf("the words below moved by %.1f px", now-was)
				}
				const screen = `innerHeight - document.querySelector(".task").offsetHeight`
				if d := eval[float64](p, "on the first screen", `document.querySelector("`+c.shown+`").getBoundingClientRect().bottom - (`+screen+`)`); d > 0 {
					t.Errorf("%s ends %.0f px below the first screen", c.shown, d)
				}
				if d := eval[float64](p, "sharing on the first screen", `document.querySelector("#give-compute .btn.go").getBoundingClientRect().bottom - (`+screen+`)`); !vp.mobile && d > 0 {
					t.Errorf("the button for sharing ends %.0f px below the first screen", d)
				}
				// The billboard over the money leads where the DONATE picture leads, or nowhere.
				board, want := eval[string](p, "the billboard", `document.querySelector(".board a.donate-board").getAttribute("href") ?? ""`), ""
				if c.shown == "a.donate-go" {
					want = donateURL
				}
				if board != want {
					t.Errorf("the billboard for money leads to %q, want %q", board, want)
				}
				p.snap("answered", "")
			})
		}
	}
}

// TestSupportMarks: money and compute stand at one height, and the taskbar still marks the one that somebody
// chose there, or the one that fills the screen.
func TestSupportMarks(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "support-marks", width: 1440, height: 900, scale: 1})
	openShowcase(p, s.origin+"/donate")
	const marked = `[...document.querySelectorAll('.task .parts a[aria-current="true"]')].map((a) => a.hash).join()`
	is := func(what, want string) {
		t.Helper()
		p.wait(what, marked+` === "`+want+`"`, 3*time.Second)
	}
	is("the page opens on the money", "#support-give")
	p.click(`.task a[href="#give-compute"]`)
	is("compute chosen", "#give-compute")
	p.click(`.task a[href="#support-give"]`)
	is("money chosen", "#support-give")
	for _, id := range []string{"give-compute", "support-give"} {
		p.click("#" + id + " .tb-max")
		is(id+" fills the screen", "#"+id)
		p.click("#" + id + " .tb-max")
	}
	p.click(`.task a[href="#pathways"]`)
	is("the market", "#pathways")
}

// TestSupportHallWaits: the picture of the hall, the largest one of the page itself, stays out of what a
// visitor fetches first, and is there by the time somebody comes to it.
func TestSupportHallWaits(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "support-hall", width: 1440, height: 900, scale: 1})
	openShowcase(p, s.origin+"/donate")
	pause(t.Context(), 700*time.Millisecond) // the browser goes on to fetch what is close to the screen
	const fetched = `performance.getEntriesByType("resource").some((r) => r.name.endsWith("/img/hall.webp"))`
	if eval[bool](p, "the picture", fetched) {
		t.Error("the page fetches the picture of the hall before anybody scrolls")
	}
	eval[bool](p, "scroll to the market", `(document.getElementById("pathways").scrollIntoView({ behavior: "instant" }), true)`)
	p.wait("the picture, before one reaches it", fetched, 5*time.Second)
	p.wait("the picture in its frame", `(() => { const i = document.querySelector(".framed img"); return i.checkVisibility() && i.complete && i.naturalWidth === 1536; })()`, 5*time.Second)
}

// TestSupportWithoutScripts: the page tells how to give, how to share and how to help, and shows one mail line.
func TestSupportWithoutScripts(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "support-no-scripts", width: 1440, height: 900, scale: 1})
	scriptsOff(p)
	p.do("open", chromedp.Navigate(s.origin+"/donate"))
	settles(p, "the parts", `["#support-give h1", "#give-compute .btn.go", ".stalls", ".funds", ".framed img", "#give-time .rows"].every((sel) => { const e = document.querySelector(sel); return e && e.checkVisibility(); })`)
	if got := eval[int](p, "mail lines", `[...document.querySelectorAll(".donate-mail")].filter((e) => e.checkVisibility()).length`); got != 1 {
		t.Errorf("%d lines tell how to give by mail, want one", got)
	}
	if got := eval[[]string](p, "buttons that need a script", `[...document.querySelectorAll("button")].filter((b) => b.checkVisibility() && !b.hasAttribute("popovertarget")).map((b) => b.getAttribute("aria-label") || b.textContent.trim())`); len(got) > 0 {
		t.Errorf("without scripts the page shows %q, which do nothing", got)
	}
	p.snap("page", "")
}
