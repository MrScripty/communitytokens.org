package browser

// The messenger in the frame of every page (ADR 0082), on phones with little height above all: the main lime button
// of the site leads here, so its start button has to be in sight there without a swipe. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -count=1 -run 'TestMessengerPage' ./test/browser/

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/past5/communitytokens.org/internal/agent"
)

// startAnsweringSite is a gateway with one computer that answers, and a tab of size vp.
func startAnsweringSite(t *testing.T, vp chatViewport) (*chatSite, *chatTab) {
	t.Helper()
	s, eng := startChatSite(t), startChatEngine(t)
	env := chatEnroll(t, s, eng.url, &chatBuffer{})
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		if err := agent.Run(ctx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-ran
	})
	return s, newChatTab(t, vp)
}

const chatConnected = `document.readyState === "complete" && document.fonts.status === "loaded" && document.querySelector("#status").textContent.startsWith("Connected to ")`

// jsReach tells of each selector why nobody can press it: it is away, out of the screen or under something else.
const jsReach = `((sels) => sels.flatMap((sel) => {
	const el = document.querySelector(sel);
	if (!el || !el.checkVisibility()) return [sel + " is not shown"];
	const r = el.getBoundingClientRect(), n = 3;
	if (r.top < 0 || r.left < 0 || r.bottom > innerHeight || r.right > innerWidth) return [sel + " stands at " + [r.left, r.top, r.right, r.bottom].map(Math.round) + " of " + innerWidth + " by " + innerHeight];
	return [[r.left + n, r.top + n], [r.right - n, r.top + n], [r.left + n, r.bottom - n], [r.right - n, r.bottom - n]].flatMap(([x, y]) => {
		const over = document.elementFromPoint(x, y);
		return el.contains(over) ? [] : [sel + " lies under " + (over ? over.tagName + "#" + over.id + "." + over.className : "nothing")];
	}).slice(0, 1);
}))`

// reach fails the test for each of sels that a finger cannot press where the page stands now.
func (p *chatTab) reach(when string, sels ...string) {
	p.t.Helper()
	list := make([]string, len(sels))
	for i, s := range sels {
		list[i] = fmt.Sprintf("%q", s)
	}
	for _, bad := range chatRun(p, "what is in reach", chromedp.Evaluate[[]string](jsReach+`([`+strings.Join(list, ",")+`])`)) {
		p.t.Errorf("%s, %s: %s", p.vp.name, when, bad)
	}
}

// finish fails the test for whatever went wrong on the page.
func (p *chatTab) finish() {
	p.t.Helper()
	p.collectCSP()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, bad := range append(p.problems, p.csp...) {
		p.t.Error(bad)
	}
}

// TestMessengerPageStart: on every phone, a short one too, the start button is in sight as the page opens, and after it
// the conversation, its field and Send. While there is a conversation, a link out of here opens a tab of its own.
func TestMessengerPageStart(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []chatViewport{
		{name: "360x640", width: 360, height: 640, scale: 2, mobile: true},
		{name: "375x553", width: 375, height: 553, scale: 2, mobile: true},
		{name: "320x568", width: 320, height: 568, scale: 2, mobile: true},
		{name: "390x664", width: 390, height: 664, scale: 2, mobile: true},
		{name: "390x844", width: 390, height: 844, scale: 2, mobile: true},
		{name: "844x390", width: 844, height: 390, scale: 2, mobile: true},
		{name: "768x1024", width: 768, height: 1024, scale: 1, mobile: true},
		{name: "1366x768", width: 1366, height: 768, scale: 1},
		{name: "1440x900", width: 1440, height: 900, scale: 1},
		{name: "1920x1080", width: 1920, height: 1080, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s, p := startAnsweringSite(t, vp)
			p.open(s.origin + "/messenger")
			p.wait("the messenger", chatConnected, 15*time.Second)
			p.snap("page-start", "")
			p.reach("at the start", "#quick-start-btn", ".task .start")
			p.click("#quick-start-btn")
			p.wait("a key", `document.querySelector("#quick-start").hidden`, 10*time.Second)
			p.snap("page-empty", "")
			p.reach("with a key", "#message", "#send", ".task .start")
			p.send("Hello there", true)
			p.waitAnswered(1, 15*time.Second)
			p.snap("page-talk", "")
			p.reach("in a conversation", "#message", "#send", ".task .start")
			if h := chatRun(p, "the height of the conversation", chromedp.Evaluate[float64](`document.querySelector("#transcript").clientHeight`)); h < 110 {
				t.Errorf("%s: the conversation is %.0f px high", vp.name, h)
			}
			over := chatRun(p, "what sticks out", chromedp.Evaluate[[]string](`(() => {
				const out = [], root = document.documentElement;
				if (root.scrollWidth > innerWidth || root.scrollHeight > innerHeight + 1) out.push("the page scrolls: " + root.scrollWidth + " by " + root.scrollHeight);
				for (const e of document.querySelectorAll("main *")) {
					const r = e.getBoundingClientRect();
					if (!e.checkVisibility() || r.width < 2 || e.closest(".pane, .band, .transcript, .cap-badges, .visually-hidden, .compose-media")) continue;
					if (r.right > innerWidth + 0.5 || r.left < -0.5) out.push(e.tagName + "#" + e.id + "." + e.className + " sticks out");
				}
				return out; })()`))
			if len(over) > 0 {
				t.Errorf("%s: %q", vp.name, over)
			}
			p.click(".task .start")
			p.wait("the Start menu", `document.querySelector("#menu").matches(":popover-open")`, 5*time.Second)
			p.reach("in the Start menu", `#menu a[href="/"]`)
			p.do("hold the link", chromedp.Evaluate[chromedp.Void](`document.querySelector('#menu a[href="/"]').addEventListener("click", (e) => { e.preventDefault(); })`))
			p.click(`#menu a[href="/"]`)
			if got := p.eval("where the way home opens", `document.querySelector('#menu a[href="/"]').target`); got != "_blank" {
				t.Errorf("the way home throws the conversation away: target %q", got)
			}
			p.finish()
		})
	}
}

// TestMessengerPageParts: the taskbar opens the sheet with the box, the model and the key on a phone, the Options and
// what the page is about. Each covers what lies under it, closes on Escape, and stays out of the address.
func TestMessengerPageParts(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []chatViewport{
		{name: "360x640", width: 360, height: 640, scale: 2, mobile: true},
		{name: "1366x768", width: 1366, height: 768, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s, p := startAnsweringSite(t, vp)
			p.open(s.origin + "/messenger")
			p.wait("the messenger", chatConnected, 15*time.Second)
			p.click("#quick-start-btn")
			p.wait("a key", `document.querySelector("#quick-start").hidden`, 10*time.Second)
			escape := func() {
				p.do("press Escape", chromedp.Evaluate[chromedp.Void](`document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }))`))
			}
			cut := `[...document.querySelectorAll("#box-pick, #model-pick")].filter((e) => e.checkVisibility()).map((e) => {
				const c = document.createElement("canvas").getContext("2d"), s = getComputedStyle(e);
				c.font = s.fontWeight + " " + s.fontSize + " " + s.fontFamily;
				const room = e.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight), need = c.measureText(e.selectedOptions[0].textContent).width;
				return need > room + 1 ? e.id + " cuts its words: " + Math.round(need) + " in " + Math.round(room) : ""; }).filter(Boolean)`
			if vp.mobile {
				p.click(`.task a[href="#toolbar"]`)
				p.wait("the sheet", `document.querySelector("#toolbar").checkVisibility()`, 5*time.Second)
				p.snap("page-sheet", "")
				p.reach("on the sheet", "#box-pick", "#model-pick", "#key-forget", "#toolbar-close")
			}
			for _, bad := range chatRun(p, "words of the two menus", chromedp.Evaluate[[]string](cut)) {
				t.Errorf("%s: %s", vp.name, bad)
			}
			if vp.mobile {
				escape()
				p.wait("the sheet away", `!document.querySelector("#toolbar").checkVisibility()`, 5*time.Second)
			}
			for _, d := range []struct{ part, dialog, inside string }{
				{"#options-panel", "#options-panel", "#options-ok"},
				{"#about", "#about", "#about-close"},
			} {
				p.click(`.task a[href="` + d.part + `"]`)
				p.wait(d.dialog, `document.querySelector("`+d.dialog+`").matches(":modal")`, 5*time.Second)
				p.snap("page-"+d.dialog[1:], "")
				p.reach("in "+d.dialog, d.inside)
				if d.dialog == "#options-panel" {
					escape()
				} else {
					p.click(d.inside)
				}
				p.wait(d.dialog+" away", `!document.querySelector("`+d.dialog+`").open`, 5*time.Second)
			}
			if got := p.eval("the address", `location.href`); got != s.origin+"/messenger" {
				t.Errorf("the taskbar wrote into the address: %s", got)
			}
			p.click(`#chat > .titlebar .tb-close`)
			p.wait("the window away", `!document.querySelector("#chat").checkVisibility()`, 5*time.Second)
			p.snap("page-closed", "")
			p.click(`.task a[href="#chat"]`)
			p.wait("the window back", `document.querySelector("#chat").checkVisibility()`, 5*time.Second)
			p.finish()
		})
	}
}

// TestMessengerPageOfABox: a card's Chat leads to the messenger with that computer chosen, where the start needs no key.
// On the computer's own address, where a key is needed, the lime button leads there too.
func TestMessengerPageOfABox(t *testing.T) {
	skipWithoutBrowser(t)
	s, p := startAnsweringSite(t, chatViewport{name: "390x664", width: 390, height: 664, scale: 2, mobile: true})
	p.open(s.boxOrigin + "/")
	p.wait("the box's own page", chatConnected, 15*time.Second)
	p.snap("page-box", "")
	p.reach("on the box's own page", "#box-start-free", "#box-start-paste")
	p.click("#box-start-paste")
	p.wait("the field for the key", `document.activeElement.id === "key"`, 5*time.Second)
	p.reach("with the sheet open", "#key", "#key-use")
	p.click("#toolbar-close")
	p.click("#box-start-free")
	p.wait("the messenger of the site", `location.pathname === "/messenger" && `+chatConnected+` && document.querySelector("#box-pick").value === "`+chatBox+`"`, 15*time.Second)
	if got, want := p.eval("the address", `location.href`), s.origin+"/messenger?box="+chatBox; got != want {
		t.Errorf("the lime button leads to %s, want %s", got, want)
	}
	p.click("#quick-start-btn")
	p.wait("a key", `document.querySelector("#quick-start").hidden`, 10*time.Second)
	p.send("Hello there", true)
	p.waitAnswered(1, 15*time.Second)
	if got := p.text("#chat-runs"); got != "on "+chatBox+" · "+chatModel {
		t.Errorf("the conversation runs %q", got)
	}

	p.open(s.origin + "/messenger?box=nobody-home")
	p.wait("the pool in its place", chatConnected+` && document.querySelector("#key-note").textContent === "nobody-home is not online now. The Community Pool answers in its place."`, 15*time.Second)
	p.finish()
}
