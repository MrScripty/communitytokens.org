// Invite a friend at YourBox.exe in headless Chrome, against a running gateway (ADR 0086): the owner
// makes a link, a friend's box joins with it, and both lists follow. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run InviteFriend ./test/browser/
//
// The pictures go to dist/screenshots/invites/.
package browser

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	inviteFull = "This box may have 3 invites out at a time: a place is free again when a new box answers its first call for another key, " +
		"or when you take back an invite that is still open."
	inviteIdle = "Bring a friend's computer. Your link lets one computer in."
	inviteLine = "Bring a friend's computer. Your link lets one computer in and works for 30 days."
	inviteCard = "h" // the hostname of the friends' cards
)

// invitePage is a tab at a box's hero profile.
type invitePage struct {
	*tab
	s *site
}

func inviteTab(t *testing.T, s *site, vp viewport) *invitePage {
	t.Helper()
	if err := os.MkdirAll(filepath.Join("..", "..", "dist", "screenshots", "invites"), 0o750); err != nil {
		t.Fatal(err)
	}
	vp.name = "invites/" + vp.name
	return &invitePage{tab: newTab(t, vp), s: s}
}

func (p *invitePage) visit(box string) {
	p.t.Helper()
	p.do("open the hero profile of "+box, chromedp.Navigate(p.s.origin+"/hero/"+box))
	p.ready()
}

// ready waits for YourBox.exe, and puts a gate before the page's requests about invites: they wait
// while window.__gate is a promise, and fail as without a network while window.__away is set. The
// clipboard and the share sheet are the test's own.
func (p *invitePage) ready() {
	p.t.Helper()
	p.wait("YourBox.exe", `!document.querySelector("#own-window").hidden`, 10*time.Second)
	eval[bool](p.tab, "stand in for the clipboard and the share sheet", `(window.fetch = ((call) => async (url, init) => {
		if (String(url).includes("/invites")) {
			if (window.__gate) { await window.__gate; }
			if (window.__away) { throw new TypeError("Failed to fetch"); }
		}
		return call(url, init);
	})(window.fetch.bind(window)),
	Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (s) => { window.__copied = s; } } }),
	Object.defineProperty(navigator, "share", { configurable: true, value: async (d) => { window.__shared = d; } }), true)`)
}

func (p *invitePage) key(key string) {
	p.t.Helper()
	p.click("#own-forget")
	p.typeInto("#own-key", key)
}

// says waits for the words under the button.
func (p *invitePage) says(want string) {
	p.t.Helper()
	p.wait("the words "+want, `document.querySelector("#own-invite-result").textContent === `+jsString(want), 10*time.Second)
}

// list is the rows of a list, "" when it does not show.
func (p *invitePage) list(sel string) string {
	p.t.Helper()
	return eval[string](p.tab, "the rows of "+sel, `[...document.querySelectorAll(`+jsString(sel+" li")+`)].filter((li) => li.getClientRects().length)
		.map((li) => li.textContent.replace(/\s+/g, " ").trim()).join("\n")`)
}

// make presses the button and returns the link.
func (p *invitePage) make() string {
	p.t.Helper()
	p.click("#own-invite-make")
	p.says("Your link is ready.")
	return p.link()
}

func (p *invitePage) link() string {
	p.t.Helper()
	return eval[string](p.tab, "the link", `document.querySelector("#own-invite-ready").hidden ? "" : document.querySelector("#own-invite-link").textContent`)
}

// gone checks that the page holds nothing of the invites, as before a key.
func (p *invitePage) gone(when string) {
	p.t.Helper()
	p.wait(when+": the invites are gone from the page", `document.querySelector("#own-invite-ready").hidden && !document.documentElement.outerHTML.includes("cti_") &&
		!document.querySelector("#invite-a-friend li") && document.querySelector("#own-invite-none").hidden && !document.querySelector("#own-invite-make").hidden &&
		!document.querySelector("#own-invite-make").disabled && document.querySelector("#own-invite-places").textContent === "" &&
		document.querySelector("#own-invite-line").textContent === `+jsString(inviteIdle), 5*time.Second)
}

func (p *invitePage) hold(what, js string) {
	p.t.Helper()
	if !eval[bool](p.tab, what, js) {
		p.t.Errorf("%s: it does not hold", what)
	}
}

// served writes a call that box answered for a key other than its owner's.
func served(t *testing.T, s *site, box string) {
	t.Helper()
	if err := s.st.InsertUsage(t.Context(), store.Usage{ID: "first-" + box, TS: time.Now(), Box: box, KeyID: "k-friend", Model: "qwen2.5:0.5b", Status: 200, DurationMS: 900}); err != nil {
		t.Fatal(err)
	}
}

func steward(t *testing.T, s *site, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, args, &out); err != nil {
		t.Fatalf("admin %q: %v", args, err)
	}
}

// befriend enrolls box with the code in link.
func befriend(t *testing.T, s *site, link, box string) {
	t.Helper()
	_, code, _ := strings.Cut(link, "#invite=")
	enrollWithInvite(t, s, code, box, "", proto.Card{Hostname: inviteCard + "-" + box, Engine: proto.EngineInfo{Name: "Ollama"}, Models: []proto.Model{{Name: "qwen2.5:0.5b"}}})
}

// TestInviteFriend: from the button on the profile to a friend's first answered question. The link shows
// once, with Copy and the share sheet, and leaves with the key. It fits a phone.
func TestInviteFriend(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "1440x900", width: 1440, height: 900, scale: 1},
		{name: "390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			key, other := enrollOverHTTPAt(t, s, "sev", "Vancouver"), enrollOverHTTPAt(t, s, "apr", "")
			served(t, s, "sev")
			p := inviteTab(t, s, vp)
			p.expect("/api/boxes/sev/invites", http.StatusForbidden)

			// The way there: the card in the dashboard, then the button on the profile.
			p.do("open the dashboard", chromedp.Navigate(s.origin+"/dashboard"))
			p.wait("the box's card", `!!document.querySelector("#box-sev a[data-f=invite]")`, 10*time.Second)
			p.pick("sev")
			p.click("#box-sev a[data-f=invite]")
			const atKey = `document.activeElement?.id === "own-key" &&
				document.querySelector("#own-result").textContent === "Enter the owner key of sev, then press Make an invite link."`
			p.wait("the owner key's field, from the dashboard", `location.pathname + location.hash === "/hero/sev#invite-a-friend" && `+atKey, 10*time.Second)
			p.visit("sev")
			p.click("#hero-invite")
			p.wait("the owner key's field, from the profile", atKey, 5*time.Second)
			p.gone("before a key")
			p.snap("before", "#own-window")

			p.click("#own-invite-make")
			p.says("Enter the owner key of sev in the field Owner key first.")
			p.typeInto("#own-key", other)
			p.click("#own-invite-make")
			p.says("That key does not open this box. Enter the owner key of sev.")
			p.gone("after a refusal")
			p.hold("the focus is on the key's field after a refusal", `document.activeElement.id === "own-key"`)
			p.snap("refused", "#invite-a-friend")

			// Enter in the key's field opens the windows, and an owner who came to invite stays with the invite.
			p.click("#hero-invite")
			p.key(key)
			p.click("#hero-invite")
			p.wait("with a key the button takes the focus", `document.activeElement.id === "own-invite-make"`, 5*time.Second)
			p.typeInto("#own-key", kb.Enter)
			p.wait("the invites", `document.querySelector("#own-invite-places").textContent === "3 of 3 places free." && document.activeElement.id === "own-invite-make" &&
				!document.querySelector("#own-perf-window").hidden`, 10*time.Second)
			if got := p.text("#own-invite-line"); got != inviteLine {
				t.Errorf("the line reads %q, want %q", got, inviteLine)
			}
			if got := p.list("#own-invite-open") + p.list("#own-invite-friends"); got != "" {
				t.Errorf("before the first invite a list shows %q", got)
			}

			eval[bool](p.tab, "hold the answer", `(window.__gate = new Promise((go) => { window.__go = go; }), true)`)
			p.click("#own-invite-make")
			p.says("Making your link.")
			p.hold("the button waits", `document.querySelector("#own-invite-make").disabled`)
			p.snap("loading", "#invite-a-friend")
			eval[bool](p.tab, "let it go", `(window.__go(), window.__gate = null, true)`)
			p.says("Your link is ready.")
			link := p.link()
			if !regexp.MustCompile(`^` + regexp.QuoteMeta(s.origin) + `/\?ref=sev#invite=cti_[a-z2-7]{52}$`).MatchString(link) {
				t.Fatalf("the link has another shape (%d characters)", len(link))
			}
			p.hold("the focus is on Copy", `document.activeElement.dataset.copy === "own-invite-link"`)
			p.hold("Copy and Share stand apart", `document.querySelector("#own-invite-share").getBoundingClientRect().left - document.querySelector("#own-invite-ready .copy").getBoundingClientRect().right >= 8`)
			p.click("#own-invite-ready .copy")
			p.wait("the link on the clipboard", `window.__copied === document.querySelector("#own-invite-link").textContent`, 5*time.Second)
			p.click("#own-invite-share")
			p.wait("the message in the share sheet", `JSON.stringify(window.__shared) === JSON.stringify({ text:
				"My computer answers people's questions on Community Tokens. Would yours like to join? This link lets one computer in: " +
				document.querySelector("#own-invite-link").textContent })`, 5*time.Second)
			p.hold("the code stays out of the title, the address and the stores", `![document.title, location.href, JSON.stringify(history.state),
				JSON.stringify({ ...localStorage }), JSON.stringify({ ...sessionStorage }), document.cookie].join(" ").includes("cti_")`)
			p.hold("the code stands in one place on the page", `document.documentElement.outerHTML.split("cti_").length === 2`)
			if got := p.list("#own-invite-open"); !regexp.MustCompile(`^Made \d+ \w+ 20\d\d at \d\d:\d\d\. Ends \d+ \w+ 20\d\d\. This is the link above\. ?Take back$`).MatchString(got) {
				t.Errorf("the open invites read %q", got)
			}
			if got := p.text("#own-invite-places"); got != "2 of 3 places free." {
				t.Errorf("after one invite: %q", got)
			}
			checkCode(t, p.tab)
			p.snap("ready", "#own-window")

			// A friend joins with it. The link is used up, so it leaves the page, and the page says who came.
			befriend(t, s, link, "pal")
			p.click("#own-open")
			p.says("pal joined with your link.")
			if got := p.list("#own-invite-friends"); !regexp.MustCompile(`^pal Joined .+ 20\d\d\. Waiting for its first question\.$`).MatchString(got) {
				t.Errorf("the friends read %q", got)
			}
			p.hold("the friend's name leads to its profile", `document.querySelector("#own-invite-friends a").getAttribute("href") === "/hero/pal"`)
			if got := p.link() + p.list("#own-invite-open"); got != "" {
				t.Errorf("the used link still shows: %d characters", len(got))
			}

			// Two more take every place: the gateway's words stand where the button was, the link stays.
			p.make()
			p.click("#own-invite-ready .copy")
			p.wait("copied", `document.querySelector("#own-invite-ready .copy").textContent === "Copied"`, 5*time.Second)
			eval[bool](p.tab, "scroll the button to the top", `(document.querySelector("#own-invite-make").scrollIntoView({ block: "start", behavior: "instant" }), true)`)
			p.click("#own-invite-make")
			p.wait("another link", `document.querySelectorAll("#own-invite-open li").length === 2`, 5*time.Second)
			p.hold("the new link has a Copy of its own", `document.querySelector("#own-invite-ready .copy").textContent === "Copy"`)
			p.wait("the new link on the screen, under its words", `(() => {
				const link = document.querySelector("#own-invite-link").getBoundingClientRect(), words = document.querySelector("#own-invite-result");
				return words.textContent === "Your link is ready." && words.getBoundingClientRect().bottom <= link.top && link.top >= 0 && link.bottom <= innerHeight;
			})()`, 5*time.Second)
			p.wait("every place taken", `document.querySelector("#own-invite-make").hidden && document.querySelector("#own-invite-none").textContent === `+jsString(inviteFull), 5*time.Second)
			if p.link() == "" {
				t.Error("the last link went when the places were full")
			}
			p.snap("full", "#own-window")
			p.click("#own-invite-open li button")
			p.says("Taken back. That link lets nobody in now.")
			if got := p.link(); got != "" {
				t.Error("the link taken back still shows")
			}
			p.hold("a place is free, and the focus is on the button", `!document.querySelector("#own-invite-make").hidden && document.activeElement.id === "own-invite-make" &&
				document.querySelectorAll("#own-invite-open li").length === 1 && document.querySelector("#own-invite-places").textContent === "1 of 3 places free."`)

			// The friend's computer answers its first question.
			served(t, s, "pal")
			p.click("#own-open")
			p.wait("the friend's first answer", `document.querySelector("#own-invite-places").textContent === "2 of 3 places free." &&
				/^pal Joined .+ 20\d\d\. First question answered .+ 20\d\d\.$/.test(document.querySelector("#own-invite-friends li").textContent.replace(/\s+/g, " ").trim())`, 10*time.Second)
			p.snap("friend", "#own-window")
			p.hold("every control has a name", `[...document.querySelectorAll("#invite-a-friend button, #invite-a-friend a")].every((el) => el.getAttribute("aria-label") || el.textContent.trim())`)
			if w := eval[int64](p.tab, "layout width", `window.innerWidth`); w != vp.width {
				t.Errorf("the page lays out %d px wide on a %d px screen: something is too wide", w, vp.width)
			}

			// The link and the lists leave with the key.
			p.make()
			p.click("#own-forget")
			p.gone("Forget key")
			p.finish(s)
		})
	}
}

// TestInviteFriendStates: a box that may not invite reads why, a second tab's changes show, and a server
// that is away, a lost key and a friend who left each say so.
func TestInviteFriendStates(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	keys := map[string]string{}
	for _, name := range []string{"sev", "young", "apr"} {
		keys[name] = enrollOverHTTPAt(t, s, name, "")
	}
	served(t, s, "sev")
	served(t, s, "apr")
	p := inviteTab(t, s, viewport{name: "states-1440x900", width: 1440, height: 900, scale: 1})
	// stands presses the button with the key alone, without Open first.
	stands := func(what, box, want string) {
		t.Helper()
		p.visit(box)
		p.key(keys[box])
		p.click("#own-invite-make")
		p.wait(what, `document.querySelector("#own-invite-make").hidden && !document.querySelector("#own-invite-none").hidden &&
			document.querySelector("#own-invite-none").textContent === `+jsString(want), 10*time.Second)
	}
	const noCall = "A box may invite once it has answered a call made with a key other than its own."
	stands("a box without a first call", "young", noCall)
	p.snap("no-call-yet", "#invite-a-friend")
	steward(t, s, "invites-off", "apr")
	stands("a box the steward stopped", "apr", "The gateway's steward has stopped invites from this box.")
	steward(t, s, "owner-invites", "0")
	stands("invites turned off", "sev", "Invites from owners are off on this gateway for now.")
	p.snap("off", "#invite-a-friend")
	steward(t, s, "owner-invites", "3")
	steward(t, s, "invites-on", "apr")

	// Two tabs with the same box.
	p.visit("sev")
	p.key(keys["sev"])
	first := p.make()
	q := &invitePage{tab: p.openTab("second"), s: s}
	q.visit("sev")
	q.key(keys["sev"])
	q.make()
	id := eval[string](q.tab, "the older invite", `document.querySelectorAll("#own-invite-open li button")[1].dataset.invite`)
	q.click(`#own-invite-open li button[data-invite="` + id + `"]`)
	q.says("Taken back. That link lets nobody in now.")
	p.expect("/api/boxes/sev/invites/"+id, http.StatusNotFound)
	p.click(`#own-invite-open li button[data-invite="` + id + `"]`)
	p.says("That invite was no longer open.")
	p.hold("the first tab has the second's invite, and its own link is gone", `document.querySelectorAll("#own-invite-open li").length === 1 &&
		document.querySelector("#own-invite-ready").hidden && document.querySelector("#own-invite-open button").dataset.invite !== `+jsString(id))
	q.make()
	q.make()
	p.expect("/api/boxes/sev/invites", http.StatusConflict)
	p.click("#own-invite-make")
	p.wait("the first tab hears that the second took the last place", `document.querySelector("#own-invite-make").hidden &&
		document.querySelector("#own-invite-none").textContent === `+jsString(inviteFull)+` && document.querySelectorAll("#own-invite-open li").length === 3 &&
		document.querySelector("#own-invite-result").textContent === ""`, 10*time.Second)
	last := q.link()
	befriend(t, s, last, "pal")
	served(t, s, "pal")
	eval[bool](q.tab, "come back to the tab", `(document.dispatchEvent(new Event("visibilitychange")), true)`)
	q.says("pal joined with your link.")
	q.hold("the second tab follows without a press", `document.querySelectorAll("#own-invite-open li").length === 2 && !document.querySelector("#own-invite-make").hidden &&
		document.querySelector("#own-invite-friends a").textContent === "pal"`)
	if first == last {
		t.Error("two invites have one link")
	}
	q.finish(s)

	// The friend's box goes: its name may be another's later, so it is no link.
	steward(t, s, "release-name", "pal")
	p.visit("sev")
	p.key(keys["sev"] + kb.Enter)
	p.wait("the friend who left", `/^pal Joined .+ 20\d\d\. Has left the network since\.$/.test(document.querySelector("#own-invite-friends li")?.textContent.replace(/\s+/g, " ").trim()) &&
		!document.querySelector("#own-invite-friends a")`, 10*time.Second)
	p.hold("Open puts the focus on the ranking for an owner who did not ask to invite", `document.activeElement.id === "own-perf-title"`)

	// The server away: the lists stay, and the button works again after.
	eval[bool](p.tab, "the server goes away", `(window.__away = true)`)
	p.click("#own-invite-make")
	p.says("Cannot reach the server. Check the connection and try again.")
	p.hold("the lists and the button stay", `document.querySelectorAll("#own-invite-open li").length === 2 && !document.querySelector("#own-invite-make").disabled`)
	p.snap("away", "#invite-a-friend")
	eval[bool](p.tab, "the server comes back", `!(window.__away = false)`)

	// Forget key while the gateway answers: what comes after it stays off the page.
	eval[bool](p.tab, "hold the answer", `(window.__gate = new Promise((go) => { window.__go = go; }), true)`)
	p.click("#own-invite-make")
	p.says("Making your link.")
	p.click("#own-forget")
	p.gone("Forget key during a request")
	eval[bool](p.tab, "let it go", `(window.__go(), window.__gate = null, true)`)
	pause(t.Context(), 500*time.Millisecond)
	p.gone("after the late answer")

	// The late answer above was an invite and took the last place. With the places raised the owner makes
	// one more. Then the key changes in its field, and the link goes with the old one.
	steward(t, s, "owner-invites", "5")
	p.key(keys["sev"])
	p.make()
	p.typeInto("#own-key", "x")
	p.gone("another key in the field")
	p.key(keys["sev"])
	p.make()
	// Its invite is taken back elsewhere: nobody came with it.
	if got := run(p.tab, "take the invite back elsewhere", chromedp.Evaluate[int](`fetch("/api/boxes/sev/invites/" + document.querySelector("#own-invite-open button").dataset.invite,
		{ method: "DELETE", headers: { Authorization: "Bearer " + document.querySelector("#own-key").value } }).then((r) => r.status)`, chromedp.EvalAwaitPromise)); got != http.StatusNoContent {
		t.Fatalf("taking the invite back: %d", got)
	}
	eval[bool](p.tab, "come back to the tab", `(document.dispatchEvent(new Event("visibilitychange")), true)`)
	p.says("The link that stood here is used up or was taken back.")
	p.make()
	p.hold("leaving clears the page", `(window.dispatchEvent(new PageTransitionEvent("pagehide")), !document.documentElement.outerHTML.includes("cti_"))`)

	// A browser without a share sheet shows Copy alone.
	p.visit("apr")
	eval[bool](p.tab, "no share sheet", `(Object.defineProperty(navigator, "share", { configurable: true, value: undefined }), true)`)
	p.key(keys["apr"])
	p.make()
	p.hold("Copy alone", `document.querySelector("#own-invite-share").hidden && document.querySelector("#own-invite-ready .copy").getClientRects().length === 1`)

	// The owner key changes on the gateway while the page is open.
	steward(t, s, "rotate-owner-key", "apr")
	p.expect("/api/boxes/apr/invites", http.StatusUnauthorized)
	p.click("#own-invite-make")
	p.says("That key was not accepted. Check it and try again.")
	p.gone("after the key was changed")
	p.finish(s)
}
