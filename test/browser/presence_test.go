// An owner's own status in headless Chrome, against a running gateway: one browser turns it on, and
// another browser sees it. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run OwnerStatus ./test/browser/
package browser

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/past5/communitytokens.org/web"
)

// TestOwnerStatus (#436, ADR 0070): an owner turns sharing on at the hero profile with the box's
// owner key, which the browser does not keep. A visitor in another browser then sees the box's
// status and the owner's side by side on the card and the profile, and the owner in the list of
// people. Away, ten quiet minutes, an hour of quiet, input in another tab, a closed tab and Stop
// sharing each show there. Everything fits a phone.
func TestOwnerStatus(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []viewport{
		{name: "presence-1440x900", width: 1440, height: 900, scale: 1},
		{name: "presence-360x740", width: 360, height: 740, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			s.gw.Chat = web.Chat()
			alice := enrollOverHTTPAt(t, s, "alice", "Vancouver")
			bob := enrollOverHTTPAt(t, s, "bob", "Whistler")

			owner := newTab(t, vp)
			owner.expect("/api/presence", http.StatusForbidden)
			owner.do("open the hero profile", chromedp.Navigate(s.origin+"/hero/alice"))
			owner.wait("YourBox.exe", `!document.querySelector("#own-window").hidden`, 10*time.Second)
			seen := vp
			seen.name = "presence-visitor" + strings.TrimPrefix(vp.name, "presence")
			visitor := newTab(t, seen) // a Chrome of its own, so a store of its own
			profile := visitor.openTab("profile")
			visitor.do("open the dashboard", chromedp.Navigate(s.origin+"/dashboard"))
			profile.do("open the same profile", chromedp.Navigate(s.origin+"/hero/alice"))

			const bar = `document.querySelector(".presence-bar")`
			const store = `JSON.stringify(Object.entries(localStorage))`
			// everywhere waits until the card, the profile and the list all show status; "" is blank.
			everywhere := func(what, status string) {
				t.Helper()
				card, row := `document.querySelector("#box-alice .status.owner")`, `document.querySelector('#people a[href="/hero/alice"]')`
				pill := `document.querySelector("#hero-owner")`
				if status == "" {
					visitor.wait(what+": the card and the list blank", card+`?.hidden === true && !`+row+` && !document.querySelector("#people-empty").hidden`, 20*time.Second)
					profile.wait(what+": the profile blank", pill+`.hidden && document.querySelector("#hero-status").textContent === "Box: offline"`, 20*time.Second)
					return
				}
				visitor.wait(what+": the card and the list", card+`?.hidden === false && `+card+`.textContent.trim() === "Owner: `+status+`" &&
					document.querySelector("#box-alice .status").textContent.trim() === "Box: offline" &&
					`+row+`?.closest("li").textContent.toLowerCase() === "owner of alice`+status+`"`, 20*time.Second)
				profile.wait(what+": the profile", `!`+pill+`.hidden && `+pill+`.textContent === "Owner: `+status+`" &&
					document.querySelector("#hero-status").textContent === "Box: offline"`, 20*time.Second)
			}
			// ago puts the last input back in time, as quiet minutes would, from a page that takes none.
			ago := func(p *tab, minutes string) {
				t.Helper()
				eval[string](p, "quiet for "+minutes+" minutes", `(localStorage.setItem("ct.presence.input.v1", String(Date.now() - `+minutes+` * 60000)), "")`)
			}

			everywhere("before", "")
			if got := eval[string](owner, "the bar and the store", `String(`+bar+`) + `+store); got != "null[]" {
				t.Errorf("before sharing: %s, want no bar and an empty store", got)
			}
			if got := owner.text(".own-share"); !strings.Contains(got, "Off until you turn it on.") || !strings.Contains(got, "Everyone can see it") {
				t.Errorf("the switch does not say who sees the status: %q", got)
			}
			owner.click("#own-share")
			owner.wait("a key is needed", `document.querySelector("#own-share-result").textContent === "Enter the owner key of alice in the field Owner key first." && document.activeElement.id === "own-key"`, 5*time.Second)
			owner.typeInto("#own-key", bob)
			owner.click("#own-share")
			owner.wait("the refusal", `document.querySelector("#own-share-result").textContent === "That key does not own this box. Enter the owner key of alice."`, 5*time.Second)
			everywhere("after a refusal", "")

			// On, with the keyboard.
			owner.click("#own-forget")
			owner.typeInto("#own-key", alice)
			owner.do("focus the switch", chromedp.Focus(chromedp.CSS("#own-share")))
			owner.do("press it", chromedp.KeyEvent(kb.Enter))
			owner.wait("sharing", bar+` !== null && `+bar+`.querySelector(".presence-text").textContent === "Everyone can see that you are online, as the owner of alice." &&
				document.querySelector("#own-share").textContent === "Stop sharing" && document.activeElement.id === "own-share"`, 10*time.Second)
			everywhere("on", "online")
			if got := eval[string](owner, "the store", store); strings.Contains(got, alice) || strings.Contains(got, "ctk_") || !strings.Contains(got, "cts_") {
				t.Error("the store holds the owner key, or no pass")
			}
			owner.wait("the owner's own profile", `document.querySelector("#hero-owner").textContent === "Owner: online"`, 10*time.Second)
			for _, p := range []*tab{owner, visitor, profile} {
				if w := eval[int64](p, "layout width", `window.innerWidth`); w != vp.width {
					t.Errorf("a page lays out %d px wide on a %d px screen: something is too wide", w, vp.width)
				}
			}
			checkNames(t, visitor)
			owner.snap("bar", "header.window")
			owner.snap("switch", "#own-window")
			visitor.pick("alice")
			visitor.snap("card-online", "#box-alice")
			visitor.snapPart("people-online", "people-window") // its tab stays open, for the focus below
			profile.snap("profile-online", "#hero-window")

			// Away by hand, from the bar.
			owner.click(".presence-actions button:first-child")
			everywhere("away by hand", "away")

			// Bob comes online: he stands before alice, who is away. The focus stays on her link.
			visitor.do("focus alice", chromedp.Focus(chromedp.CSS(`#people a[href="/hero/alice"]`)))
			say := func(method, secret, body string) string {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), method, s.server+"/api/presence", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Host = strings.TrimPrefix(s.origin, "http://")
				req.Header.Set("Authorization", "Bearer "+secret)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				var v struct {
					Pass string `json:"pass"`
				}
				if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || resp.StatusCode != http.StatusOK {
					t.Fatalf("%s /api/presence: %d, %v", method, resp.StatusCode, err)
				}
				return v.Pass
			}
			const rows = `[...document.querySelectorAll("#people a")].map((a) => a.pathname).join(" ")`
			pass := say("POST", bob, `{"box":"bob"}`)
			say("PUT", pass, `{"page":"bbbbbbbbbbbbbbbb","status":"online"}`)
			visitor.wait("online before away", rows+` === "/hero/bob /hero/alice" && document.activeElement.pathname === "/hero/alice"`, 10*time.Second)
			visitor.snap("people-two", "#people-window")
			say("DELETE", pass, "")
			visitor.wait("bob gone at once", rows+` === "/hero/alice"`, 10*time.Second)
			visitor.snap("card-away", "#box-alice")
			visitor.snap("people-away", "#people-window")
			profile.snap("profile-away", "#hero-window")
			owner.click(".presence-actions button:first-child")
			everywhere("back by hand", "online")

			// A second page of the same browser shares the clock: a quiet stretch shows as away, an hour
			// as blank, and input in either page brings the status back. The clock is the same at every
			// width, so the phone takes only the messenger of it.
			second := owner.openTab("second")
			second.do("open the badges", chromedp.Navigate(s.origin+"/badges"))
			second.wait("the bar there", bar+`?.textContent.includes("you are online")`, 10*time.Second)
			if vp.mobile {
				second.do("to the messenger", chromedp.Navigate(s.origin+"/messenger"))
				second.wait("the bar in the messenger", bar+`?.dataset.status === "online"`, 10*time.Second)
				second.snap("messenger", "")
			} else {
				ago(second, "11")
				everywhere("ten quiet minutes", "away")
				owner.click("#own-title")
				everywhere("input in the first page", "online")
				ago(second, "61")
				owner.wait("the bar says why", bar+`.querySelector(".presence-text").textContent.startsWith("This browser shares nothing after an hour without input.")`, 5*time.Second)
				// The second page reloads, as a browser that restores its tabs does: that is no input.
				second.do("reload", chromedp.Reload())
				second.wait("still paused", bar+`?.dataset.status === "paused"`, 10*time.Second)
				everywhere("an hour of quiet", "")
				owner.click("#own-title")
				everywhere("back after the hour", "online")

				// A page kept in the browser's cache and shown again after an hour says what holds now.
				eval[string](owner, "into the cache and out again", `(window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true })),
					localStorage.setItem("ct.presence.input.v1", String(Date.now() - 61 * 60000)),
					window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true })), "")`)
				owner.wait("the bar after the cache", bar+`.dataset.status === "paused" && `+bar+`.querySelector(".presence-text").textContent.startsWith("This browser shares nothing")`, 5*time.Second)
				owner.click("#own-title")
				everywhere("back from the cache", "online")

				// The first page leaves the site; the second still renews. Then the messenger, alone.
				second.wait("the second page online", bar+`?.dataset.status === "online"`, 10*time.Second)
				owner.do("leave the site", chromedp.Navigate("about:blank"))
				pause(t.Context(), 12*time.Second) // past the grace a closed page has
				everywhere("one page closed", "online")
				second.do("to the messenger", chromedp.Navigate(s.origin+"/messenger"))
				second.wait("the bar in the messenger", bar+`?.dataset.status === "online"`, 10*time.Second)
				second.snap("messenger", "")
				pause(t.Context(), 12*time.Second)
				everywhere("in the messenger alone", "online")
				second.do("leave the site too", chromedp.Navigate("about:blank"))
				everywhere("every page closed", "")
			}

			// Coming back turns nothing on by hand: this browser still shares. Stop ends it everywhere.
			owner.do("back to the profile", chromedp.Navigate(s.origin+"/hero/alice"))
			second.do("and to the badges", chromedp.Navigate(s.origin+"/badges"))
			everywhere("back on the site", "online")
			second.wait("the bar", bar+`?.dataset.status === "online"`, 10*time.Second)
			second.click(".presence-actions button:last-child")
			second.wait("the words after Stop", bar+`.querySelector(".presence-text").textContent === "Sharing is off. Your status shows as blank." &&
				document.activeElement === `+bar+`.querySelector(".presence-text")`, 5*time.Second)
			owner.wait("the other page follows", bar+`.hidden && document.querySelector("#own-share").textContent === "Show when I am online"`, 5*time.Second)
			everywhere("off", "")
			if got := eval[string](second, "the store after Stop", store); got != "[]" {
				t.Errorf("Stop leaves %d characters in the store", len(got))
			}
			visitor.snap("people-nobody", "#people-window")
			for _, p := range []*tab{owner, second, visitor, profile} {
				p.finish(s)
			}
		})
	}
}

// TestOwnerStatusTwoBrowsers (#436, ADR 0070): an owner shares from a laptop and from a phone. The bar
// of each says what everyone sees, also when that is the other browser's word. After a quiet stretch
// the button keeps its words when the owner comes back, and a press does what it says. Stop sharing leaves the browser's store empty and
// no old words on the page, and a dashboard that loses the server shows no owner as here.
func TestOwnerStatusTwoBrowsers(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	s.gw.Chat = web.Chat()
	alice := enrollOverHTTPAt(t, s, "alice", "Vancouver")
	laptop := newTab(t, viewport{name: "presence-laptop", width: 1440, height: 900, scale: 1})
	phone := newTab(t, viewport{name: "presence-phone", width: 360, height: 740, scale: 2, mobile: true})
	visitor := newTab(t, viewport{name: "presence-watcher", width: 1440, height: 900, scale: 1})
	visitor.do("open the dashboard", chromedp.Navigate(s.origin+"/dashboard"))

	const (
		mode    = ".presence-actions button:first-child"
		off     = ".presence-actions button:last-child"
		barText = `document.querySelector(".presence-text").textContent`
		result  = `document.querySelector("#own-share-result").textContent`
		card    = `document.querySelector("#box-alice .status.owner")`
	)
	// quiet puts the last input back in time and has the page look, as its own timer would.
	quiet := func(p *tab, minutes string) {
		t.Helper()
		eval[string](p, "quiet for "+minutes+" minutes", `(localStorage.setItem("ct.presence.input.v1", String(Date.now() - `+minutes+` * 60000)),
			document.dispatchEvent(new Event("visibilitychange")), "")`)
	}
	move := func(p *tab) {
		t.Helper()
		eval[string](p, "move the pointer", `(document.body.dispatchEvent(new PointerEvent("pointermove", { bubbles: true })), "")`)
	}
	// barState is what the press left: the page's status, the button's next offer and the kept choice.
	const barState = `document.querySelector(".presence-bar").dataset.status + ", " + document.querySelector("` + mode + `").textContent + ", " +
		JSON.parse(localStorage.getItem("ct.presence.v1")).away`

	for name, p := range map[string]*tab{"laptop": laptop, "phone": phone} {
		p.do("open the hero profile", chromedp.Navigate(s.origin+"/hero/alice"))
		p.wait("YourBox.exe", `!document.querySelector("#own-window").hidden`, 10*time.Second)
		p.typeInto("#own-key", alice)
		p.click("#own-share")
		p.wait("sharing", result+` === "Sharing is on."`, 10*time.Second)
		for press, how := range map[string]func(){
			"a click": func() { p.click(mode) },
			"Enter": func() {
				p.do("focus the button", chromedp.Focus(chromedp.CSS(mode)))
				p.do("press Enter", chromedp.KeyEvent(kb.Enter))
			},
		} {
			// The way to the button moves the pointer over the page, which is input too.
			for _, step := range []struct {
				what string
				do   func()
				want string
			}{
				{"ten quiet minutes", func() { quiet(p, "11") }, "away, I'm away, false"},
				{"a move", func() { move(p) }, "online, I'm away, false"},
				{"a press on I'm away", how, "away, I'm online, true"},
				{"an hour of quiet, away by hand", func() { quiet(p, "61") }, "paused, I'm online, true"},
				{"a move after the hour", func() { move(p) }, "away, I'm online, true"},
				{"a press on I'm online", how, "online, I'm away, false"},
				{"ten quiet minutes again", func() { quiet(p, "11") }, "away, I'm away, false"},
				{"a press on I'm away with no move before it", how, "away, I'm online, true"},
				{"a second press", how, "online, I'm away, false"},
			} {
				step.do()
				if got := eval[string](p, "the bar after "+step.what, barState); got != step.want {
					t.Errorf("%s, with %s, after %s: %s, want %s", name, press, step.what, got, step.want)
				}
			}
		}
	}

	// Away on the phone: everyone still sees the laptop's word.
	phone.click(mode)
	phone.wait("away here, online there", barText+` === "You are away in this browser. Everyone still sees you as online, as the owner of alice, from another page or browser of yours."`, 10*time.Second)
	phone.wait("the profile on the same screen", `document.querySelector("#hero-owner").textContent === "Owner: online"`, 10*time.Second)
	phone.snap("bar-away-here", "header.window")
	// An hour of quiet on the phone.
	quiet(phone, "61")
	const paused = "This browser shares nothing after an hour without input. It shares again when you are back."
	phone.wait("paused", barText+`.startsWith(`+jsString(paused)+`)`, 5*time.Second)
	phone.wait("paused here, online there", barText+` === `+jsString(paused+" Everyone still sees you as online, as the owner of alice, from another page or browser of yours."), 20*time.Second)
	phone.snap("bar-paused-here", "header.window")

	// The dashboard loses the server: neither the card nor the list says that anyone is here.
	visitor.wait("the card", card+`?.textContent.trim() === "Owner: online" && !`+card+`.hidden`, 10*time.Second)
	eval[string](visitor, "lose the server", `(window.kept = window.fetch, window.fetch = () => Promise.reject(new TypeError("offline")), "")`)
	visitor.wait("the list is waiting", `document.querySelector("#people-empty").textContent === "The list is waiting for the server."`, 10*time.Second)
	if !eval[bool](visitor, "the card without the server", card+`.hidden`) {
		t.Error("a card says that its owner is online while the cards do not load")
	}
	eval[string](visitor, "the server is back", `(window.fetch = window.kept, "")`)
	visitor.wait("the card again", card+`.hidden === false`, 20*time.Second)

	// Stop on the laptop, with a slow answer and the pointer still moving.
	eval[string](laptop, "slow the goodbye", `(window.kept = window.fetch, window.fetch = (url, init) => init && init.method === "DELETE" ?
		new Promise((go) => setTimeout(go, 1000)).then(() => window.kept(url, init)) : window.kept(url, init), "")`)
	laptop.click(off)
	eval[string](laptop, "move the pointer", `(window.dispatchEvent(new PointerEvent("pointermove")), "")`)
	laptop.wait("stopped", barText+` === "Sharing is off. Your status shows as blank."`, 10*time.Second)
	if got := eval[string](laptop, "the store after Stop", `JSON.stringify(Object.keys(localStorage))`); got != "[]" {
		t.Errorf("Stop sharing leaves %s in the store", got)
	}
	if got := eval[string](laptop, "the words by the switch", result); got != "" {
		t.Errorf("after a stop from the bar the switch still says %q", got)
	}
	quiet(phone, "61")
	phone.wait("paused, and blank for everyone", barText+` === `+jsString(paused+" Your status shows as blank."), 10*time.Second)
	visitor.wait("blank on the card", card+`.hidden`, 10*time.Second)
	// The first touch after the hour is the press itself, and the words above the button get shorter.
	phone.click(off)
	phone.wait("stopped on the phone", barText+` === "Sharing is off. Your status shows as blank."`, 5*time.Second)
	for _, p := range []*tab{laptop, phone, visitor} {
		p.finish(s)
	}
}

// TestOwnerStatusBar (#436, ADR 0070): the bar stays where the focus is and claims nothing early while
// Stop sharing waits for its answers, with a renewal still on its way. Keys on its buttons count as
// input. When one of two passes ends, the bar says which.
func TestOwnerStatusBar(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	s.gw.Chat = web.Chat()
	keys := map[string]string{"alice": enrollOverHTTPAt(t, s, "alice", "Vancouver"), "bob": enrollOverHTTPAt(t, s, "bob", "Whistler")}
	p := newTab(t, viewport{name: "presence-bar", width: 1440, height: 900, scale: 1})
	p.expect("/api/presence", http.StatusUnauthorized)
	for _, box := range []string{"bob", "alice"} {
		p.do("open the hero profile of "+box, chromedp.Navigate(s.origin+"/hero/"+box))
		p.wait("YourBox.exe", `!document.querySelector("#own-window").hidden`, 10*time.Second)
		p.typeInto("#own-key", keys[box])
		p.click("#own-share")
		p.wait("sharing", `document.querySelector("#own-share-result").textContent === "Sharing is on."`, 10*time.Second)
	}
	const (
		mode    = ".presence-actions button:first-child"
		off     = ".presence-actions button:last-child"
		barText = `document.querySelector(".presence-text").textContent`
	)

	// Input is written down at most once in five seconds, so the key comes after that.
	pause(t.Context(), 6*time.Second)
	eval[string](p, "nine quiet minutes", `(localStorage.setItem("ct.presence.input.v1", String(Date.now() - 9 * 60000)), "")`)
	p.do("focus the button", chromedp.Focus(chromedp.CSS(mode)))
	p.do("press a key there", chromedp.KeyEvent(kb.PageDown))
	if !eval[bool](p, "the last input", `Date.now() - Number(localStorage.getItem("ct.presence.input.v1")) < 60000`) {
		t.Error("a key on the bar's button does not count as input")
	}

	eval[string](p, "spoil bob's pass", `(() => { const s = JSON.parse(localStorage.getItem("ct.presence.v1")); const was = s.boxes.bob.pass;
		s.boxes.bob.pass = was.slice(0, 5) + (was[5] === "a" ? "b" : "a") + was.slice(6);
		localStorage.setItem("ct.presence.v1", JSON.stringify(s)); document.dispatchEvent(new Event("visibilitychange")); return ""; })()`)
	p.wait("the bar says that bob's ended", barText+` === "Everyone can see that you are online, as the owner of alice. Your status as the owner of bob is off: the site no longer takes this browser's pass. Turn it on again on the box's Hero Profile."`, 10*time.Second)

	eval[string](p, "slow the server", `(window.kept = window.fetch, window.fetch = (url, init) => new Promise((go) =>
		setTimeout(go, init && init.method === "PUT" ? 500 : init && init.method === "DELETE" ? 2500 : 0)).then(() => window.kept(url, init)), "")`)
	p.click(mode) // its renewal is answered while the stop still waits
	p.do("focus Stop sharing", chromedp.Focus(chromedp.CSS(off)))
	p.do("press it", chromedp.KeyEvent(kb.Enter))
	const waiting = `(() => { const b = document.querySelector(".presence-bar"); return b.hidden + ", " + b.querySelector(".presence-actions").hidden + ", " +
		(document.activeElement === b.querySelector(".presence-text")) + ", " + b.querySelector(".presence-text").textContent; })()`
	for _, when := range []string{"at once", "after the renewal's answer"} {
		if got := eval[string](p, "the bar "+when, waiting); got != "false, true, true, Turning sharing off." {
			t.Errorf("while Stop waits, %s: %s", when, got)
		}
		pause(t.Context(), 1200*time.Millisecond)
	}
	p.wait("stopped", barText+` === "Sharing is off. Your status shows as blank."`, 10*time.Second)
	if got := eval[string](p, "the bar in the end", waiting); got != "false, true, true, Sharing is off. Your status shows as blank." {
		t.Errorf("after Stop: %s", got)
	}
	p.finish(s)
}
