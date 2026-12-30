package browser

// The Heroes page and a computer's own page, in the frame (ADR 0082), against the stand-in API of
// dashboard_test.go with the fifteen computers of home_heroes_test.go:
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestHero' ./test/browser/

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/past5/communitytokens.org/internal/badges"
)

// badgeOn is a badge on a card, awarded at noon of a day of December 2026 in Vancouver.
func badgeOn(id string, day int) map[string]any {
	b, _ := badges.Get(id)
	return map[string]any{"id": id, "label": b.Label, "how_earned": b.HowEarned, "awarded_at": fmt.Sprintf("2026-12-%02dT20:00:00Z", day),
		"image": "/img/badges/" + id + ".png", "image_2x": "/img/badges/" + id + "@2x.png", "show_order": badges.ShowOrder(id)}
}

// library is /api/badges for every badge of the site.
func library() []map[string]any {
	var out []map[string]any
	for _, b := range badges.All() {
		out = append(out, map[string]any{"id": b.ID, "label": b.Label, "kind": b.Kind, "how_earned": b.HowEarned,
			"image": "/img/badges/" + b.ID + ".png", "image_2x": "/img/badges/" + b.ID + "@2x.png", "image_4x": "/img/badges/" + b.ID + "@4x.png"})
	}
	return out
}

// startHeroSite is the fifteen computers with badges, vouches and the pages they helped make.
func startHeroSite(t *testing.T) *fakeAPI {
	t.Helper()
	f := startHeroesAPI(t)
	for _, card := range f.cardOf {
		card["badges"] = []any{badgeOn("genesis-member", 11), badgeOn("compute-provider", 11), badgeOn("network-node", 14), badgeOn("public-ai-supporter", 15)}
		card["enrolled_at"] = "2026-12-11T20:00:00Z"
	}
	maps.Copy(f.cardOf["warden"], map[string]any{"description": "Keeps watch and answers when called.", "vouches": 2, "engine": map[string]any{"name": "vLLM", "version": "0.9"},
		"hardware": map[string]any{"chip": "AMD EPYC 7551", "gpu": "2× Tesla V100-SXM2-16GB", "memory_gb": 64, "os": "Linux"}})
	f.answers = map[string]any{
		"/api/badges":  library(),
		"/api/vouches": map[string]any{"vouchers": []any{"sev", "apr"}},
		"/api/showcase": []any{
			map[string]any{"id": "echo-thousand-lights", "title": "Echo and the Thousand Lights", "summary": "A picture story.", "updated_at": "2026-12-24T20:00:00Z",
				"nodes": []any{map[string]any{"box": "warden", "role": "paints"}, map[string]any{"box": "apr", "role": "reads"}}, "preview_url": "/api/showcase/echo-thousand-lights/preview"},
			map[string]any{"id": "older-than-the-box", "title": "Of an earlier holder", "updated_at": "2026-12-01T20:00:00Z",
				"nodes": []any{map[string]any{"box": "warden"}}, "preview_url": "/api/showcase/older-than-the-box/preview"},
		},
	}
	return f
}

func heroTab(t *testing.T, vp viewport, set func(*fakeAPI)) (*tab, *fakeAPI) {
	t.Helper()
	skipWithoutBrowser(t)
	f := startHeroSite(t)
	if set != nil {
		set(f)
	}
	return newTab(t, vp), f
}

var heroDesk = viewport{name: "heroes-1440", width: 1440, height: 900, scale: 1}

const shelfReady = `document.fonts.status === "loaded" && document.querySelectorAll("#hero-dir-list .hero-dir-card").length === 15`

// TestHeroDirectory: every computer stands on the shelf in the gateway's order, with its figure lit or dark, its
// line of praise and a link to its page. The tabs count them, and the free place shows under All alone.
func TestHeroDirectory(t *testing.T) {
	p, f := heroTab(t, heroDesk, nil)
	p.do("open the heroes", chromedp.Navigate(f.origin()+"/hero"))
	p.wait("the shelf", shelfReady, 10*time.Second)
	if got := p.text("h1"); got != "Heroes" {
		t.Errorf("the sign says %q", got)
	}
	if eval[bool](p, "a part that waits", `document.querySelector(".waits") !== null`) {
		t.Error("the shelf is there, and a part of the page still waits, so TestLook takes no picture of it")
	}
	card := func(box string) string { return `document.querySelector('.hero-dir-card[href="/hero/` + box + `"]')` }
	for _, b := range theFifteen {
		got := eval[string](p, b.name, `(() => { const c = `+card(b.name)+`, src = (s) => { const i = c.querySelector(s); return i && !i.hidden ? i.getAttribute("src") : ""; };
			return [c.querySelector(".who").textContent, c.querySelector(".state").textContent.trim(), c.querySelector(".deed").textContent, src(".pet:not(.beside-it)"), src(".beside-it")].join("|"); })()`)
		state, asleep, beside := "Online", "", ""
		if b.off {
			state, asleep = "Offline", "-asleep"
		}
		if b.name == "warden" {
			beside = "/img/figures/character-warden.webp"
		}
		if want := strings.Join([]string{b.display, state, b.line, "/img/figures/computer-" + b.kind + asleep + ".webp", beside}, "|"); got != want && b.name != "krugpalace" {
			t.Errorf("the box on the shelf reads\n%s, want\n%s", got, want)
		}
	}
	// The hero of the day wears its cape here too.
	if got := eval[string](p, "the day's hero", card("krugpalace")+`.querySelector(".caped").getAttribute("src") + " " + `+card("krugpalace")+`.querySelector(".today").textContent + " " + `+card("krugpalace")+`.querySelector(".hero-dir-sub").textContent`); got != "/img/figures/hero-pc.webp Hero of the day @krugpalace" { // the API keeps its place back, since its name tells of a chip
		t.Errorf("the hero of the day shows as %q", got)
	}
	const seen = `[...document.querySelectorAll("#hero-dir-list > li")].filter((li) => li.checkVisibility()).length`
	const room = `document.querySelector("#hero-dir-list .free").checkVisibility()`
	for _, tab := range []struct {
		which, label string
		cards        int
		free         bool
	}{{"off", "Offline 5", 5, false}, {"on", "Online 10", 10, false}, {"all", "All 15", 16, true}} {
		if got := strings.Join(strings.Fields(p.text(`[data-which="`+tab.which+`"]`)), " "); got != tab.label {
			t.Errorf("the tab reads %q, want %q", got, tab.label)
		}
		p.click(`[data-which="` + tab.which + `"]`)
		if got := eval[int](p, "the cards", seen); got != tab.cards || eval[bool](p, "the free place", room) != tab.free {
			t.Errorf("under %s stand %d, want %d", tab.label, got, tab.cards)
		}
	}
	if got := eval[string](p, "the free place leads", `document.querySelector("#hero-dir-list .free a").getAttribute("href")`); got != "/#share-your-computer" {
		t.Errorf("the free place leads to %q", got)
	}
	if got := eval[[]string](p, "the taskbar", taskParts); !slices.Equal(got, []string{"Heroes", "Share your computer"}) {
		t.Errorf("the taskbar has %q", got)
	}
	if n := f.hit("/api/boxes"); n != 1 {
		t.Errorf("the page read the boxes %d times, want once, so what somebody reads stays", n)
	}
}

const taskParts = `[...document.querySelectorAll(".task .parts a")].filter((a) => a.checkVisibility()).map((a) => (a.querySelector(".long") || a.querySelector("span")).textContent)`

// TestHeroDirectoryStates: a tab without a computer says so, a network without computers has the free place, and a
// list that fails can be asked for again, with the chosen tab as it was. Without the lines and the hero of the day
// the computers still stand there.
func TestHeroDirectoryStates(t *testing.T) {
	t.Run("a tab without a computer", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.set([]standIn{{"harbour", "Vancouver"}}, nil) })
		p.do("open the heroes", chromedp.Navigate(f.origin()+"/hero"))
		p.wait("the shelf", `document.querySelectorAll(".hero-dir-card").length === 1`, 10*time.Second)
		p.click(`[data-which="off"]`)
		if got := p.text("#shelf-note"); got != "Every computer is online now." {
			t.Errorf("the shelf says %q", got)
		}
	})
	t.Run("a network without computers", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.set(nil, nil); f.heroesSet = nil })
		p.do("open the heroes", chromedp.Navigate(f.origin()+"/hero"))
		p.wait("the words", `document.querySelector("#shelf-note").textContent === "The first computer that joins gets its place here."`, 10*time.Second)
		if !eval[bool](p, "the free place", `document.querySelector("#hero-dir-list .free").checkVisibility()`) {
			t.Error("the free place is missing")
		}
	})
	t.Run("a list that fails", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.down = []string{"/api/boxes"} })
		p.do("open the heroes", chromedp.Navigate(f.origin()+"/hero"))
		p.wait("the message", `document.querySelector("#directory-error").textContent === "The server had a problem (500). Try again in a minute."`, 10*time.Second)
		if got := strings.TrimSpace(p.text(`[data-which="on"]`)); got != "Online" {
			t.Errorf("a tab counts without a list: %q", got)
		}
		p.click(`[data-which="on"]`)
		f.mu.Lock()
		f.down = nil
		f.mu.Unlock()
		p.click("#directory-again")
		p.wait("the shelf", shelfReady, 10*time.Second)
		if got := eval[string](p, "the tab, the message and the focus", `document.querySelector('[data-which][aria-pressed="true"]').dataset.which + "|" + document.querySelector("#directory-error").textContent + "|" + document.activeElement.id`); got != "on||directory-title" {
			t.Errorf("after Try again: %q", got)
		}
	})
	t.Run("no answer about heroes", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.down = []string{"/api/heroes"} })
		p.do("open the heroes", chromedp.Navigate(f.origin()+"/hero"))
		p.wait("the shelf", shelfReady, 10*time.Second)
		if eval[bool](p, "an empty line", `[...document.querySelectorAll(".hero-dir-card .deed")].some((d) => d.checkVisibility())`) {
			t.Error("a card has a line that the gateway did not give")
		}
	})
}

// TestHeroNobody: a name that no computer has gets a kind answer: what may have happened, the way to share a
// computer, and every hero below it.
func TestHeroNobody(t *testing.T) {
	p, f := heroTab(t, heroDesk, nil)
	p.do("open a page of nobody", chromedp.Navigate(f.origin()+"/hero/nobody"))
	p.wait("the shelf", shelfReady, 10*time.Second)
	if got := p.text("#hero-error"); got != "We found no hero called nobody." {
		t.Errorf("the page says %q", got)
	}
	if got := eval[string](p, "the ways on", `[...document.querySelectorAll("#hero-notice .acts > *")].filter((a) => a.checkVisibility()).map((a) => a.textContent + " " + a.getAttribute("href")).join(", ")`); got != "Share your computer /#share-your-computer, See all heroes #directory-window" {
		t.Errorf("the ways on are %q", got)
	}
}

const heroReady = `document.fonts.status === "loaded" && document.querySelectorAll("#hero-stats .hero-stat").length === 4 && !document.querySelector("#profile").classList.contains("waits")`

// TestHeroProfile: a computer's own page: its room, awake or asleep, with the character beside it, its line, what it
// did, the pages it helped make, its models, the way to share one more, and the heroes next door.
func TestHeroProfile(t *testing.T) {
	p, f := heroTab(t, heroDesk, func(f *fakeAPI) {
		f.leaderboard = map[string]any{"founding": []any{map[string]any{"box": "warden", "rank": 6, "class": "Public AI Supporter", "badges": []any{}}}, "contributors": []any{}}
	})
	p.do("open warden", chromedp.Navigate(f.origin()+"/hero/warden"))
	p.wait("the room", heroReady, 10*time.Second)
	is := func(what, js, want string) {
		t.Helper()
		if got := eval[string](p, what, js); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	const room = `[...document.querySelectorAll("#room img")].filter((i) => i.checkVisibility()).map((i) => i.getAttribute("src").split("/").pop()).join(" ")`
	is("the sign", `document.querySelector("h1").textContent`, "warden")
	is("the room", room, "room-pictures-3.webp laurel.webp computer-station.webp character-warden.webp")
	is("the room in words", `document.querySelector("#room").getAttribute("aria-label")`, "The room of warden: a workstation, awake and smiling, and a horned knight beside it.")
	is("the line", `document.querySelector("#hero-line").textContent`, "Painted pictures for “Echo and the Thousand Lights”.")
	is("the facts", `document.querySelector("#hero-meta").textContent`, "@warden · Founding Hero #6 · Public AI Supporter · yonder")
	is("the vouches", `document.querySelector("#hero-vouch-line").textContent`, "Peer vouched by: sev, apr")
	is("the way to share", `document.querySelector("#hero-share").getAttribute("href")`, "/?ref=warden#share-your-computer")
	is("next door", `["#hero-before", "#hero-after"].map((s) => document.querySelector(s).getAttribute("href")).join(" ")`, "/hero/kk-m2 /hero/krugpalace")
	is("what it made", `[...document.querySelectorAll("#hero-made li")].map((li) => li.textContent.replace(/\s+/g, " ").trim()).join(" | ")`, "25 pictures painted")
	is("its days", `[...document.querySelectorAll("#hero-days li")].map((li) => li.textContent.replace(/\s+/g, " ").trim()).join(" | ")`,
		"11 December 2026 Joined the network. Received the Genesis Member and Compute Provider badges. | 14 December 2026 Received the Network Node badge. | 15 December 2026 Received the Public AI Supporter badge.")
	is("the pages it helped make", `[...document.querySelectorAll("#hero-works a")].map((a) => a.textContent.replace(/\s+/g, " ").trim() + " " + a.getAttribute("href")).join(" | ")`,
		"Echo and the Thousand Lights Painted the pictures /api/showcase/echo-thousand-lights/preview")
	is("the hardware", `document.querySelector("#hero-hardware").textContent.replace(/\s+/g, " ").trim()`, "64 GB memory AMD EPYC 7551 · 2× Tesla V100-SXM2-16GB · Linux")
	is("the models", `[...document.querySelectorAll("#hero-models tbody tr > *")].map((c) => c.textContent).join(" ")`, "qwen2.5:0.5b 494.03M Q4_K_M 32,768 tokens")
	is("the badges", `document.querySelector("#hero-badges-intro").textContent + " " + [...document.querySelectorAll("#hero-badges-list .badge-entry")].map((b) => b.id).join(" ")`,
		"warden holds 4 verified Community Tokens badges. held-genesis-member held-compute-provider held-network-node held-public-ai-supporter")
	is("the name in the sentence, apart from it", `document.querySelector("#hero-badges-intro bdi")?.textContent || ""`, "warden")
	if got := eval[[]string](p, "the taskbar", taskParts); !slices.Equal(got, []string{"Profile", "Story", "Badges", "Your box", "Share yours too"}) {
		t.Errorf("the taskbar has %q", got)
	}

	// The poll puts it to sleep, and what somebody had typed stays.
	p.click("#hero-edit-toggle")
	p.typeInto("#edit-description", "x")
	f.status("warden", "offline")
	p.wait("asleep", `document.querySelector("#hero-status").textContent === "Box: offline"`, 15*time.Second)
	is("the dark room", room, "room-pictures-3-dark.webp laurel.webp computer-station-asleep.webp character-warden.webp")
	is("the typed words", `document.querySelector("#edit-description").value`, "Keeps watch and answers when called.x")

	// The hero of the day has a cape and the ribbon.
	p.do("open krugpalace", chromedp.Navigate(f.origin()+"/hero/krugpalace"))
	p.wait("the room", heroReady, 10*time.Second)
	is("the cape", room, "room-videos-1.webp laurel.webp hero-pc.webp")
	is("the ribbon", `[...document.querySelectorAll("#hero-today")].filter((r) => r.checkVisibility()).map((r) => r.textContent).join()`, "Hero of the day")
	// The API keeps this hero's place back, since its name tells of a chip.
	is("the place", `document.querySelector("#hero-meta").textContent`, "@krugpalace")
}

// TestHeroProfileStates: the page has the computer's name before the answer comes, a server that is away can be asked
// again from the page itself, a computer without badges has a case with one label, and what does not load is
// left out.
func TestHeroProfileStates(t *testing.T) {
	t.Run("away, then back", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.away = []string{"/api/boxes/warden"} })
		p.do("open warden", chromedp.Navigate(f.origin()+"/hero/warden"))
		p.wait("the message", `document.querySelector("#hero-error").textContent === "Cannot reach the server. Check the connection and try again."`, 10*time.Second)
		if got := p.text("h1"); got != "warden" {
			t.Errorf("the sign says %q", got)
		}
		f.mu.Lock()
		f.away = nil
		f.mu.Unlock()
		p.click("#hero-again")
		p.wait("the room", heroReady, 10*time.Second)
		p.wait("the focus in the window that came", `document.activeElement.id === "hero-title"`, 5*time.Second)
	})
	t.Run("away, then nobody", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) { f.away = []string{"/api/boxes/nobody"} })
		p.do("open a page of nobody", chromedp.Navigate(f.origin()+"/hero/nobody"))
		p.wait("the message", `document.querySelector("#hero-error").textContent === "Cannot reach the server. Check the connection and try again."`, 10*time.Second)
		if eval[bool](p, "the shelf", `document.querySelector("#shopfront").checkVisibility()`) {
			t.Error("the shelf stands under a page that may still come")
		}
		f.mu.Lock()
		f.away = nil
		f.mu.Unlock()
		p.click("#hero-again")
		p.wait("the shelf", shelfReady+` && document.querySelector("#shopfront").checkVisibility()`, 10*time.Second)
		p.wait("the focus on what the page says now", `document.activeElement.id === "notice-title"`, 5*time.Second)
	})
	t.Run("little is known", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, func(f *fakeAPI) {
			f.set([]standIn{{"harbour", ""}}, nil)
			f.answers = nil
			f.down = []string{"/api/heroes", "/api/leaderboard", "/api/showcase", "/api/vouches", "/api/badges"}
			f.cardSet = map[string]any{"models": []any{}, "hardware": nil, "engine": nil, "badges": []any{}, "usage": nil, "hours_online": nil, "vouches": nil}
		})
		p.do("open harbour", chromedp.Navigate(f.origin()+"/hero/harbour"))
		p.wait("the page", heroReady, 10*time.Second)
		got := eval[string](p, "the page", `["#hero-line", "#hero-meta", "#hero-hardware", "#hero-models", "#hero-badges-list", "#hero-made", "#hero-days", "#hero-works", "#hero-embed-window", "#hero-before"]
			.map((s) => { const e = document.querySelector(s); return e.checkVisibility() ? e.textContent.replace(/\s+/g, " ").trim() : "hidden"; }).join(" | ")`)
		if want := "hidden | @harbour | Community computer | This computer lists no model yet. | The first badge comes by itself, once this computer has done enough for one. | hidden | hidden | hidden | hidden | hidden"; got != want {
			t.Errorf("the page reads\n%s, want\n%s", got, want)
		}
	})
	t.Run("a window in the address", func(t *testing.T) {
		p, f := heroTab(t, heroDesk, nil)
		for _, id := range []string{"hero-embed-window", "own-window", "hero-badges-window"} {
			p.do("open warden at "+id, chromedp.Navigate(f.origin()+"/hero/warden#"+id))
			p.wait("the window "+id+" at the head of the screen", `Math.abs(document.getElementById(`+jsString(id)+`).getBoundingClientRect().top) < 60`, 10*time.Second)
			p.do("leave", chromedp.Navigate("about:blank"))
		}
	})
}

// TestHeroEmbedCode: the code that owners put on their own sites has the form it always had, one link for all
// badges or one for each, with a name that holds quotes made safe. Copy waits while no badge is picked.
func TestHeroEmbedCode(t *testing.T) {
	p, f := heroTab(t, heroDesk, func(f *fakeAPI) {
		f.cardOf["warden"]["display_name"] = `The "Warden" & <co>`
		f.cardOf["warden"]["badges"] = []any{badgeOn("genesis-member", 11), badgeOn("compute-provider", 11)}
	})
	at := f.origin()
	p.do("open warden", chromedp.Navigate(at+"/hero/warden"))
	p.wait("the page", heroReady, 10*time.Second)
	img := func(id, label string) string {
		return `<img src="` + at + `/img/badges/` + id + `.png" width="88" height="31" alt="` + label + `">`
	}
	is := func(what, want string) {
		t.Helper()
		if got := p.text("#embed-bundle"); got != want {
			t.Errorf("%s: the code is\n%s, want\n%s", what, got, want)
		}
	}
	const name = `aria-label="The &quot;Warden&quot; &amp; &lt;co> on Community Tokens `
	is("two badges in one link", `<a href="`+at+`/hero/warden" `+name+`(2 badges)">`+img("genesis-member", "Genesis Member")+img("compute-provider", "Compute Provider")+`</a>`)
	p.click("#embed-single-link")
	is("a link for each", `<a href="`+at+`/hero/warden">`+img("genesis-member", "Genesis Member")+`</a>`+"\n"+`<a href="`+at+`/hero/warden">`+img("compute-provider", "Compute Provider")+`</a>`)
	p.click("#embed-single-link")
	p.click(`#embed-checks input[value="genesis-member"]`)
	is("one badge", `<a href="`+at+`/hero/warden" `+name+`(1 badge)">`+img("compute-provider", "Compute Provider")+`</a>`)
	p.click(`#embed-checks input[value="compute-provider"]`)
	is("none", "")
	if got := eval[string](p, "without a badge", `document.querySelector("#embed-preview").textContent + document.querySelector("#embed-copy").disabled`); got != "Select at least one badge above.true" {
		t.Errorf("without a badge: %q", got)
	}
}

// TestHeroEdit: the owner's words on the page: each message, what was typed stays after a refusal, and after a save
// the focus is back on the button.
func TestHeroEdit(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	key := enrollOverHTTPAt(t, s, "alice", "Vancouver")
	p := newTab(t, heroDesk)
	p.expect("/api/boxes/alice", http.StatusUnauthorized)
	p.do("open alice", chromedp.Navigate(s.origin+"/hero/alice"))
	p.wait("the page", heroReady, 10*time.Second)
	p.click("#hero-edit-toggle")
	if got := eval[string](p, "the open form", `document.activeElement.id + " " + document.querySelector("#edit-location").value + " " + document.querySelector("#hero-edit-toggle").getAttribute("aria-expanded")`); got != "edit-owner-key Vancouver true" {
		t.Errorf("the form opens with %q", got)
	}
	p.click("#edit-save")
	p.wait("the words without a key", `document.querySelector("#edit-owner-key-message").textContent === "Paste this box's owner key first."`, 5*time.Second)
	p.typeInto("#edit-owner-key", "ctk_wrong")
	p.typeInto("#edit-display-name", "x")
	p.click("#edit-save")
	p.wait("a refusal in the server's words", `document.querySelector("#edit-status.error")?.textContent === "We do not know this key. Check that you copied all of it, and try again."`, 5*time.Second)
	if got := eval[string](p, "what was typed", `document.querySelector("#edit-display-name").value`); !strings.HasSuffix(got, "x") {
		t.Errorf("a refusal cleared what was typed: %q", got)
	}
	// Whoever leaves the page takes the key along, so Back brings a page without it.
	if got := eval[string](p, "the key once the page is left", `(dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true })), document.querySelector("#edit-owner-key").value)`); got != "" {
		t.Errorf("a page that was left keeps the owner key %q", got)
	}
	const after = `document.querySelector("#edit-owner-key").value + document.querySelector("#hero-edit-panel").hidden + " " + document.activeElement.id`
	p.click("#edit-cancel")
	if got := eval[string](p, "after Cancel", after); got != "true hero-edit-toggle" {
		t.Errorf("after Cancel: %q", got)
	}
	p.click("#hero-edit-toggle")
	p.typeInto("#edit-owner-key", key)
	p.do("a new name", chromedp.SetValue(chromedp.CSS("#edit-display-name"), "Alice's Mac"))
	p.do("into its field", chromedp.Focus(chromedp.CSS("#edit-display-name")))
	p.do("press Enter", chromedp.KeyEvent(kb.Enter))
	p.wait("the new name", `document.querySelector("#hero-name").textContent === "Alice's Mac" && document.querySelector("h1").textContent === "Alice's Mac"`, 10*time.Second)
	p.wait("the focus back on the button", after+` === "true hero-edit-toggle"`, 5*time.Second)
	p.finish(s)
}

// longNames are the longest words that an owner can give a computer, and words that run from right to left.
var longNames = []map[string]any{
	{"display_name": "RenderFarmOfTheExtraordinarilyLongNamedNeighbourhoodWorkshopNr12", "location": "Llanfairpwllgwyngyllgogerychwyrndrobwllllantysiliogogogoch, Wales", "description": strings.Repeat("Abcdefghij", 16)},
	{"display_name": "מחשב השכונה של הקהילה", "location": "ירושלים", "description": "עונה לשאלות"},
}

// shelfOfStories is six pages of the Showcase that krugpalace helped make.
func shelfOfStories() []any {
	var out []any
	for i, title := range []string{"FieldGuide.exe: Pacific Northwest Illustrated Public Art Guide", "ResilienceKit.exe: Peer-Verified Emergency Preparedness",
		"CivicBrief: Vancouver council votes 2026-01-13 to 2026-12-02", "CommunityChronicles.exe: From Squatchies to Squatchies (APR Archive)",
		"200-Photo Distributed Vision Catalog (5.8x Speedup)", "CommunityTokens Icon Library"} {
		id := []string{"pnw-field-guide", "resilience-kit", "civic-brief", "community-portfolio", "photo-archive-200", "a-new-one"}[i]
		out = append(out, map[string]any{"id": id, "title": title, "updated_at": "2026-12-24T20:00:00Z",
			"nodes": []any{map[string]any{"box": "krugpalace"}}, "preview_url": "/api/showcase/" + id + "/preview"})
	}
	return out
}

// shelfFaults are the words of a line of praise or of a story's title that break in the middle, the counts of further
// badges that their frame cuts, a shelf whose board ends before the wall does, and a hole beside the stories or the days.
const shelfFaults = `(() => {
	const out = [];
	for (const e of document.querySelectorAll(".hero-dir-card .deed, .hero-works b")) {
		if (!e.checkVisibility()) continue;
		const r = document.createRange();
		for (const n of [...e.childNodes].filter((c) => c.nodeType === Node.TEXT_NODE)) for (const m of n.data.matchAll(/[A-Za-z]+/g)) {
			r.setStart(n, m.index); r.setEnd(n, m.index + m[0].length);
			if (new Set([...r.getClientRects()].map((x) => Math.round(x.top))).size > 1) out.push("the word " + m[0] + " breaks");
		}
	}
	for (const e of document.querySelectorAll(".badge-more")) {
		const r = document.createRange();
		r.selectNodeContents(e);
		const t = r.getBoundingClientRect(), f = e.getBoundingClientRect();
		if (e.checkVisibility() && (t.top < f.top - 1 || t.bottom > f.bottom + 1 || t.right > f.right)) out.push(e.textContent + " is cut by its frame");
	}
	const go = document.querySelector(".free .btn"), slip = go.closest(innerWidth > 700 ? ".ticket" : "a");
	if (go.checkVisibility() && go.getBoundingClientRect().right > slip.getBoundingClientRect().right - 4) out.push("the button of the free place runs over its ticket");
	const wall = document.querySelector("#hero-dir-list"), last = [...document.querySelectorAll(".hero-dir-item")].filter((li) => li.checkVisibility()).pop();
	if (last && innerWidth > 700) {
		const toy = last.querySelector(".toy"), board = toy.getBoundingClientRect().left + parseFloat(getComputedStyle(toy, "::before").width);
		if (board < wall.getBoundingClientRect().right - 4) out.push("the last shelf ends " + Math.round(wall.getBoundingClientRect().right - board) + " px before the wall");
	}
	const works = document.querySelector("#hero-works"), days = document.querySelector("#hero-days-part");
	if (works.checkVisibility() && days.checkVisibility() && Math.abs(works.getBoundingClientRect().top - days.getBoundingClientRect().top) < 40) {
		const hole = works.querySelector("li:last-child").getBoundingClientRect().bottom - days.getBoundingClientRect().bottom;
		if (hole > 300) out.push("a hole of " + Math.round(hole) + " px stands under the days");
	}
	return out;
})()`

// TestHeroFits: with the longest words, at every width, nothing on a computer's page or on the shelf is cut, runs out
// of its frame or is too small to press, and nothing moves for a visitor who takes no motion.
func TestHeroFits(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroSite(t)
	maps.Copy(f.cardOf["apr"], longNames[0])
	maps.Copy(f.cardOf["warden"], longNames[1])
	var many []any
	for _, b := range badges.All()[:18] {
		many = append(many, badgeOn(b.ID, 12))
	}
	f.cardOf["krugpalace"]["badges"] = many
	f.answers["/api/showcase"] = shelfOfStories()
	for _, vp := range []viewport{
		{name: "hero-fits-320", width: 320, height: 568, scale: 1, mobile: true},
		{name: "hero-fits-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "hero-fits-720", width: 720, height: 450, scale: 2},
		{name: "hero-fits-768", width: 768, height: 1024, scale: 1},
		{name: "hero-fits-1024", width: 1024, height: 768, scale: 1},
		{name: "hero-fits-1290", width: 1290, height: 800, scale: 1},
		{name: "hero-fits-1440", width: 1440, height: 900, scale: 1},
		{name: "hero-fits-1920", width: 1920, height: 1080, scale: 1},
		{name: "hero-fits-2560", width: 2560, height: 1440, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			for _, path := range []string{"/hero", "/hero/nobody", "/hero/apr", "/hero/warden", "/hero/krugpalace"} {
				p.do("open "+path, chromedp.Navigate(f.origin()+path))
				if path == "/hero" || path == "/hero/nobody" {
					p.wait("the shelf", shelfReady, 10*time.Second)
				} else {
					p.wait("the page", heroReady, 10*time.Second)
				}
				eval[bool](p, "load the pictures", near)
				for _, fault := range eval[[]string](p, "faults", pageFaults) {
					t.Errorf("%s: %s", path, fault)
				}
				for _, fault := range eval[[]string](p, "the shelves", shelfFaults) {
					t.Errorf("%s: %s", path, fault)
				}
				if got := eval[[]string](p, "cut figures", cutFigures); len(got) > 0 {
					t.Errorf("%s: the edge of the screen cuts %q", path, got)
				}
				if n := eval[int](p, "motion", `document.getAnimations().filter((a) => a.playState === "running").length`); n != 0 {
					t.Errorf("%s: %d animations run for a visitor who takes no motion", path, n)
				}
				p.snap("first"+strings.ReplaceAll(path, "/", "-"), "")
			}
		})
	}
}

// TestHeroReadable: every line of a computer's page, awake and asleep, and of the page that nobody has stands out
// at 4.5 to 1 from what is behind it, as TestShowcasePagesReadable asks of the shop, and its windows, buttons and
// fields are the frame's.
func TestHeroReadable(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroSite(t)
	for _, vp := range []viewport{
		{name: "hero-readable-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "hero-readable-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			for path, ready := range map[string]string{"/hero": shelfReady, "/hero/nobody": shelfReady, "/hero/krugpalace": heroReady, "/hero/kk-m2": heroReady} {
				p.do("open "+path, chromedp.Navigate(f.origin()+path))
				p.wait("the page "+path, ready, 10*time.Second)
				sameParts(p, path)
				readable(p, path)
			}
		})
	}
}

// TestHeroWeight: the first screen of both pages weighs at most 900 KB on a laptop and 700 KB on a phone, less than
// TestShowcaseWeight allows a page of the frame.
func TestHeroWeight(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroSite(t)
	for limit, vp := range map[float64]viewport{
		900_000: {name: "hero-weight-1440", width: 1440, height: 900, scale: 2},
		700_000: {name: "hero-weight-390", width: 390, height: 844, scale: 3, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			for path, ready := range map[string]string{"/hero": shelfReady, "/hero/warden": heroReady} {
				p := newTab(t, vp) // a Chrome of its own, so its cache is empty
				p.do("open "+path, chromedp.Navigate(f.origin()+path))
				p.wait("the page", ready, 10*time.Second)
				pause(t.Context(), 700*time.Millisecond)
				sum := eval[float64](p, "the bytes", `[...performance.getEntriesByType("navigation"), ...performance.getEntriesByType("resource")].reduce((n, e) => n + e.transferSize, 0)`)
				t.Logf("%s weighs %.0f KB", path, sum/1000)
				if sum > limit || sum < 50_000 {
					t.Errorf("%s weighs %.0f KB, over %.0f, or the test counted nothing", path, sum/1000, limit/1000)
				}
			}
		})
	}
}

// TestHeroMotion: the figures move for a visitor who takes motion, each step a whole figure, rest while they are
// out of sight, and stop at Pause motion.
func TestHeroMotion(t *testing.T) {
	p, f := heroTab(t, heroDesk, nil)
	p.do("motion", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error { return setMotion(ctx, tg, "no-preference") }))
	for path, c := range map[string]struct{ ready, figure, still string }{
		"/hero":            {shelfReady, ".hero-dir-card .pet", ".free .pet"},
		"/hero/krugpalace": {heroReady, "#room .caped", ".back-room .pet"},
	} {
		p.do("open "+path, chromedp.Navigate(f.origin()+path))
		p.wait("the page", c.ready, 10*time.Second)
		p.wait("a figure that moves", `document.querySelector(`+jsString(c.figure)+`).getAnimations().some((a) => a.playState === "running")`, 5*time.Second)
		if off := eval[float64](p, "a step", `(() => {
			const i = document.querySelector(`+jsString(c.figure)+`), at = -parseFloat(getComputedStyle(i).objectPosition) / i.getBoundingClientRect().width;
			return Math.abs(at - Math.round(at));
		})()`); off > 0.02 {
			t.Errorf("%s: a step shows %.2f of the next figure", path, off)
		}
		p.wait("what nobody sees at rest", `document.querySelector(`+jsString(c.still)+`).getAnimations().every((a) => a.playState === "paused")`, 5*time.Second)
		p.click(".tray .calm")
		p.wait("everything still", `document.getAnimations().filter((a) => a.playState === "running").length === 0`, 3*time.Second)
		p.click(".tray .calm")
	}
}

// TestHeroProfileWindows: every window of a computer's page fills the screen beside the taskbar, rolls up, closes
// and comes back.
func TestHeroProfileWindows(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroSite(t)
	for _, vp := range []viewport{
		{name: "hero-windows-1440", width: 1440, height: 900, scale: 1},
		{name: "hero-windows-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.do("open warden", chromedp.Navigate(f.origin()+"/hero/warden"))
			p.wait("the page", heroReady, 10*time.Second)
			frameWindows(p, "/hero/warden")
		})
	}
}
