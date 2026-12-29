package browser

// The way in on a phone: the lime button of the landing page is on the first screen of a short one too, and whoever
// begins to share there learns where the command belongs. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -count=1 -run 'TestHomeFirstPress|TestHomeJoin' ./test/browser/

import (
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestHomeFirstPress: Try Public AI stands whole above the taskbar as the page opens, on phones whose browser bars leave
// little height, in motion and at rest.
func TestHomeFirstPress(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	for _, vp := range []viewport{
		{name: "press-390x664", width: 390, height: 664, scale: 2, mobile: true},
		{name: "press-360x640", width: 360, height: 640, scale: 2, mobile: true},
		{name: "press-375x553", width: 375, height: 553, scale: 2, mobile: true},
		{name: "press-320x568", width: 320, height: 568, scale: 2, mobile: true},
		{name: "press-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			for _, moves := range []string{"reduce", "no-preference"} {
				motion(p, moves)
				openHome(p, f)
				if got := eval[[]string](p, "the lime button", jsReach+`(["#try-public-ai", ".task .start"])`); len(got) > 0 {
					t.Errorf("motion %s: %q", moves, got)
				}
				if got := eval[float64](p, "the strip of lights", `document.querySelector(".zipper").getBoundingClientRect().height`); got > 56 {
					t.Errorf("motion %s: the strip of lights is %.0f px high, more than its one line", moves, got)
				}
			}
			p.snap("first", "")
		})
	}
}

// TestHomeJoinFromAPhone: the first step says that the steps belong on the computer that is to be shared and sends the
// page there. The last one has the command for a PC behind a tab of its own, with the same code. At the end the computer
// stands in its window, and the links to its page and to the invite open beside this page, which shows the owner key once.
func TestHomeJoinFromAPhone(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "join-phone", width: 390, height: 844, scale: 2, mobile: true})
	const asPhone = `(() => { window.sent = "";
		Object.defineProperty(navigator, "share", { configurable: true, value: async (what) => { window.sent = what.url; } }); })()`
	openSteps(p, s, "/?ref=harbour")
	p.click(`[data-open="share"]`)
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	p.do("a phone's own way to share", chromedp.Evaluate[chromedp.Void](asPhone))
	p.click("#send-page")
	p.wait("whoever invited goes along", `window.sent === location.origin + "/?ref=harbour#share-your-computer"`, 5*time.Second)

	openSteps(p, s, "/")
	p.click(`[data-open="share"]`)
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	if got := p.text("#invite-there"); got != "Take these steps on the computer you want to share: the last one is a command to paste there." {
		t.Errorf("the first step says %q", got)
	}
	if !eval[bool](p, "the button", `document.querySelector("#send-page").checkVisibility()`) {
		t.Error("the first step has no button that sends the page to that computer")
	}
	p.do("a phone's own way to share", chromedp.Evaluate[chromedp.Void](asPhone))
	p.click("#send-page")
	p.wait("the page sent", `window.sent === location.origin + "/#share-your-computer"`, 5*time.Second)
	p.snap("one", "")

	p.next()
	p.fill("#invite", invited(t, s))
	p.next()
	p.fill("#box", "porch")
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")
	unix := p.text("#command")
	p.click("#on-windows")
	p.wait("the other command", `document.querySelector("#command-windows").checkVisibility() && !document.querySelector("#command").checkVisibility()`, 5*time.Second)
	pc, code := p.text("#command-windows"), unix[strings.LastIndex(unix, " ")+1:]
	for _, want := range []string{"$server = '" + s.origin + "'", "ct-agent.exe\" enroll " + code + " --server $server", "SHA256SUMS"} {
		if !strings.Contains(pc, want) {
			t.Errorf("the command for a PC lacks %q", want)
		}
	}
	if !eval[bool](p, "its room", `(() => { const r = document.querySelector("#command-windows").getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth; })()`) {
		t.Error("the command for a PC runs past the screen, where it should scroll in its own box")
	}
	p.snap("windows", "")

	confirm := p.runs(s)
	p.stands("share 4; Step 4 of 4; #confirm-code")
	p.typeInto("#confirm-code", confirm)
	p.click("#confirm-button")
	p.stands("share 4; Step 4 of 4; Your computer has joined")
	if got := eval[string](p, "the ways on", `["#live-hero-link", "#live-friend-link", "#live-card-link"].map((s) => { const a = document.querySelector(s); return a.getAttribute("href") + " " + a.target; }).join("|")`); got !=
		"/hero/porch _blank|/hero/porch#invite-a-friend _blank|/dashboard#porch _blank" {
		t.Errorf("the ways on are %s", got)
	}
	if got := p.text("#live-name"); got != "porch" {
		t.Errorf("the window belongs to %q", got)
	}
	p.wait("the computer in its window", `[...document.querySelectorAll(".lit img")].every((i) => i.complete && i.naturalWidth > 0)`, 10*time.Second)
	for _, bad := range eval[[]string](p, "faults", pageFaults) {
		t.Error(bad)
	}
	p.snap("joined", "")
	p.finish(s)
}
