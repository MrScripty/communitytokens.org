package browser

// The heroes on the landing page (ADR 0083): the hero of the day, a window for each computer, the free
// window and the badge for joining, against the stand-in API of dashboard_test.go.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestHomeHeroes|TestFigure' ./test/browser/

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/web"
)

// heroesOf is /api/heroes for the boxes: the first is the day's hero, each is a Mac that joined, and
// heroesSet stands over that.
func (f *fakeAPI) heroesOf(boxes []standIn) map[string]any {
	list := []map[string]any{}
	for _, b := range boxes {
		list = append(list, map[string]any{"name": b.name, "kind": "mac", "line": "Here since 13 December. Its first call came 9 minutes later.", "about": "joined"})
	}
	body := map[string]any{"day": "2026-12-28", "next_at": "2026-12-29T08:00:00Z", "hero": nil, "boxes": list}
	if len(boxes) > 0 {
		hero := maps.Clone(list[0])
		hero["display_name"], hero["location"], hero["joined"] = boxes[0].name, boxes[0].place, "2026-12-13"
		body["hero"] = hero
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.Copy(body, f.heroesSet)
	return body
}

// theFifteen are the computers of 28 December 2026 in the order they joined, with what the site knew of
// them and the line that the gateway's rule gave each.
var theFifteen = []struct {
	name, display, place, kind, line, about, joined string
	off                                             bool
	usage                                           map[string]any
}{
	{"sev", "Sev's MacBook", "Vancouver", "mac", "Helped make “FieldGuide.exe: Pacific Northwest Illustrated Public Art Guide”.", "story", "2026-12-11", false, map[string]any{"requests_served": 8120, "images_generated": 2}},
	{"apr", "APR", "Vancouver", "pc", "Read “Echo and the Thousand Lights” aloud.", "story", "2026-12-11", false, map[string]any{"requests_served": 4445, "audio_seconds": 139.5}},
	{"kk-macbook", "KK's MacBook", "", "mac", "Helped make “CommunityTokens Icon Library”.", "story", "2026-12-12", false, map[string]any{"requests_served": 225, "images_generated": 99}},
	{"athena-mac-mini", "M4 Mac mini", "Vancouver", "mac", "Helped make “FieldGuide.exe: Pacific Northwest Illustrated Public Art Guide”.", "story", "2026-12-12", true, map[string]any{"requests_served": 868}},
	{"kk-m2", "M2", "Vancouver", "mac", "Turned 3 hours of recordings into text.", "media", "2026-12-12", true, map[string]any{"requests_served": 193, "audio_seconds": 12142.9}},
	{"warden", "warden", "yonder", "station", "Painted pictures for “Echo and the Thousand Lights”.", "story", "2026-12-12", false, map[string]any{"requests_served": 1635, "images_generated": 25}},
	{"krugpalace", "RTX 3090", "Vancouver", "pc", "Made every video the network has made: 703.", "media", "2026-12-13", false, map[string]any{"requests_served": 8514, "videos_generated": 703}},
	{"sev-mac-mini", "Sev's Mac Mini", "Burnaby", "mac", "Helped make “Echo and the Thousand Lights”.", "story", "2026-12-14", false, map[string]any{"requests_served": 2210, "audio_seconds": 657.2}},
	{"astrophage", "RTX 3070 Ti", "Sol", "pc", "Helped make “ResilienceKit.exe: Peer-Verified Emergency Preparedness”.", "story", "2026-12-16", false, map[string]any{"requests_served": 4419}},
	{"dread-pirate-roberts", "dread-pirate-roberts", "Richmond", "pc", "Wrote for “Echo and the Thousand Lights”.", "story", "2026-12-16", false, map[string]any{"requests_served": 5108}},
	{"images", "Sev's images", "Burnaby", "mac", "Painted pictures for “Echo and the Thousand Lights”.", "story", "2026-12-20", true, map[string]any{"requests_served": 30, "images_generated": 30}},
	{"pandorasbox", "Pandora's Box", "Vancouver", "mac", "Here since 22 December. Its first call came 5 minutes later.", "joined", "2026-12-22", true, map[string]any{"requests_served": 10}},
	{"treeislandai", "Tree Island AI (Colin)", "Denman Island", "pc", "Earned the AI Worker badge on 25 December.", "badge", "2026-12-23", false, map[string]any{"requests_served": 4528}},
	{"rocky", "Mac Mini M6", "Erid", "mac", "Wrote for “Echo and the Thousand Lights”.", "story", "2026-12-24", true, map[string]any{"requests_served": 2096}},
	{"xenonite", "MBP M5 32GB", "Tau Ceti", "mac", "Earned the Public AI Supporter badge on 27 December.", "badge", "2026-12-27", false, map[string]any{"requests_served": 283}},
}

// startHeroesAPI is a network of theFifteen with krugpalace as the hero of the day.
func startHeroesAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := startMapAPI(t)
	f.cardOf = map[string]map[string]any{}
	f.joining = &web.Joining{ID: "genesis-member", Label: "Genesis Member", LastDay: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), Founding: true}
	var boxes []standIn
	list := []map[string]any{}
	online := 0
	for _, b := range theFifteen {
		boxes = append(boxes, standIn{b.name, b.place})
		card := map[string]any{"display_name": b.display, "usage": b.usage, "badges": []any{map[string]any{"id": "genesis-member", "label": "Genesis Member",
			"image": "/img/badges/genesis-member.png", "image_2x": "/img/badges/genesis-member@2x.png", "show_order": 4}}}
		if b.off {
			card["status"], card["in_flight"], card["queue"] = "offline", 0, 0
		} else {
			online++
		}
		f.cardOf[b.name] = card
		list = append(list, map[string]any{"name": b.name, "kind": b.kind, "line": b.line, "about": b.about})
	}
	f.set(boxes, nil)
	f.statsSet = map[string]any{"boxes_online": online, "calls_today": 2361, "tokens_all": 144742554}
	f.heroesSet = map[string]any{"boxes": list}
	f.setHero("krugpalace")
	return f
}

// namedForChips are those of theFifteen whose name tells of a chip: the gateway leaves the place off their
// card as hero (TestHeroPlaceBesideChip).
var namedForChips = []string{"athena-mac-mini", "kk-m2", "krugpalace", "astrophage", "rocky", "xenonite"}

// setHero makes one of theFifteen the hero of the day.
func (f *fakeAPI) setHero(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range theFifteen {
		if b.name == name {
			place := b.place
			if slices.Contains(namedForChips, name) {
				place = ""
			}
			f.heroesSet["hero"] = map[string]any{"name": b.name, "kind": b.kind, "line": b.line, "about": b.about, "display_name": b.display, "location": place, "joined": b.joined}
		}
	}
}

// change sets one field of /api/heroes, and of the card of a box when card is given.
func (f *fakeAPI) change(field string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heroesSet = maps.Clone(f.heroesSet)
	if f.heroesSet == nil {
		f.heroesSet = map[string]any{}
	}
	f.heroesSet[field] = v
}

func (f *fakeAPI) status(box, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	card := maps.Clone(f.cardOf[box])
	card["status"], card["in_flight"], card["queue"] = status, 0, 0
	f.cardOf = maps.Clone(f.cardOf)
	f.cardOf[box] = card
}

func (p *tab) readNow() {
	p.t.Helper()
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
}

const heroesReady = `document.fonts.status === "loaded" && !document.querySelector("#the-heroes").classList.contains("waits")`

// openHeroes opens the page and goes to the heroes, once they are there.
func openHeroes(p *tab, address string) {
	p.t.Helper()
	p.do("open the home page", chromedp.Navigate(address))
	p.wait("the heroes", heroesReady, 15*time.Second)
	p.toHeroes()
}

// toHeroes goes to each picture of the section until it has loaded, and back to its start.
func (p *tab) toHeroes() {
	p.t.Helper()
	p.do("go to the heroes", chromedp.Evaluate[chromedp.Void](`(async () => {
		const s = document.querySelector("#the-heroes");
		for (const i of s.querySelectorAll("img")) {
			for (let n = 0; n < 200 && i.checkVisibility() && !(i.complete && i.naturalWidth > 0); n++) {
				i.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
				await new Promise((r) => setTimeout(r, 25));
			}
		}
		s.querySelector(".wall").scrollLeft = 0;
		s.scrollIntoView({ block: "start", behavior: "instant" });
	})()`, chromedp.EvalAwaitPromise))
	p.wait("their pictures", `[...document.querySelectorAll("#the-heroes img")].filter((i) => i.checkVisibility()).every((i) => i.complete && i.naturalWidth > 0)`, 15*time.Second)
}

// aWindow is what the page shows of one computer.
type aWindow struct {
	Box, Href, Name, Called, Place, Said, Figure, Room, Beside string
	Lit, Laurel                                                bool
}

const windowsNow = `[...document.querySelectorAll("#windows > li[data-box]")].map((li) => {
	const one = (s) => li.querySelector(s), src = (el) => (el && !el.hidden ? el.getAttribute("src").split("/").pop().replace(".webp", "") : "");
	return { Box: li.dataset.box, Href: one("a").getAttribute("href"), Name: one(".nameplate b").textContent, Called: one(".nameplate .called").checkVisibility() ? one(".nameplate .called").textContent : "", Place: one(".nameplate .at").hidden ? "" : one(".nameplate .at").textContent,
		Said: one(".nameplate .visually-hidden").textContent, Figure: src(one(".pet")), Room: src(one(".interior")), Beside: src(one(".beside-it")), Lit: li.classList.contains("on"), Laurel: !!src(one(".laurel")) };
})`

// TestHomeHeroes: the hero of the day stands on the roof in the figure of its kind with the name and the
// place that its owner typed. Every computer of the answer has a window with its own figure, which smiles in
// a lit room while the box is online and sleeps in a dark one while it is offline, by the next read, and
// leads to its Hero Profile. A box that the steward takes off the front page is gone at the next read.
func TestHomeHeroes(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	p := newTab(t, viewport{name: "heroes-walk", width: 1440, height: 900, scale: 1})
	openHeroes(p, f.origin()+"/")
	windows := eval[[]aWindow](p, "the windows", windowsNow)
	if len(windows) != len(theFifteen) {
		t.Fatalf("there are %d windows, want %d", len(windows), len(theFifteen))
	}
	rooms := map[string]string{"sev": "pictures", "apr": "sounds", "krugpalace": "videos", "treeislandai": "books", "athena-mac-mini": "plain"}
	for i, b := range theFifteen {
		w, face, said := windows[i], "computer-"+b.kind, ", awake"
		if b.off {
			face, said = face+"-asleep", ", asleep"
		}
		beside := ""
		if b.name == "warden" {
			beside = "character-warden"
		}
		called := "" // the name on the map, where the title is another
		if plain := strings.NewReplacer(" ", "", "-", "", "'", "").Replace; !strings.EqualFold(plain(b.display), plain(b.name)) {
			called = b.name
		}
		if w.Called != called {
			t.Errorf("the window of %s says %q under its title, want %q", b.name, w.Called, called)
		}
		if w.Box != b.name || w.Href != "/hero/"+b.name || w.Name != b.display || w.Place != b.place || w.Said != said || w.Figure != face || w.Beside != beside ||
			w.Lit == b.off || strings.HasSuffix(w.Room, "-dark") != b.off || !strings.HasPrefix(w.Room, "room-"+rooms[b.name]) || !w.Laurel {
			t.Errorf("window %d is %+v, want %+v", i+1, w, b)
		}
	}
	const count = `document.querySelector("#awake-now").textContent`
	if got := eval[string](p, "the count", count); got != "10 awake, 5 asleep, 1 window free" {
		t.Errorf("the count says %q", got)
	}
	if got := eval[string](p, "the free window", `document.querySelector("#windows > .free .nameplate").innerText.replace(/\s+/g, " ").trim()`); got != "Window 16 Yours?" {
		t.Errorf("the free window says %q", got)
	}
	type day struct{ Name, Where, Line, Meet, Share, Date, Figure, Scene string }
	hero := func() day {
		t.Helper()
		return eval[day](p, "the hero", `(() => { const one = (s) => document.querySelector("#hero-day " + s), t = (s) => one(s).textContent;
			return { Name: t("h3"), Where: t(".where"), Line: t(".deed"), Meet: one(".meet").getAttribute("href"), Share: one(".share").getAttribute("href"), Date: t("time"),
				Figure: one(".caped").getAttribute("src").split("/").pop(), Scene: one(".signal").getAttribute("aria-label") }; })()`)
	}
	const scene = "A roof in Vancouver at night. A lamp throws the smiling face of a computer onto the clouds. Beside the lamp stands today's hero in a red cape, "
	want := day{"RTX 3090", "A PC. Here since 13 December.", "Made every video the network has made: 703.", "/hero/krugpalace",
		"/?ref=krugpalace#share-your-computer", "28 December", "hero-pc.webp", scene + "awake."}
	if got := hero(); got != want {
		t.Errorf("the hero of the day is %+v, want %+v", got, want)
	}
	if got := p.text("#joining"); got != "Computers that join by 31 December 2026 are founding members, and wear the Genesis Member badge." {
		t.Errorf("the plaque says %q", got)
	}
	if got := eval[string](p, "the taskbar", `document.querySelector('.task a[href="#the-heroes"]').innerText.trim()`); got != "Heroes" {
		t.Errorf("the taskbar calls the part %q", got)
	}

	// One falls asleep, one wakes, and the hero goes to sleep on its own day.
	f.status("sev", "offline")
	f.status("rocky", "online")
	f.status("krugpalace", "offline")
	p.readNow()
	p.wait("the faces follow", `(() => { const w = `+windowsNow+`, is = (n) => w.find((x) => x.Box === n); return !is("sev").Lit && is("sev").Figure === "computer-mac-asleep" && is("rocky").Lit && is("rocky").Figure === "computer-mac" && !is("krugpalace").Lit; })()`, 10*time.Second)
	if got := hero(); got.Figure != "hero-pc-asleep.webp" || got.Scene != scene+"asleep." {
		t.Errorf("the hero sleeps, and the page shows %+v", got)
	}
	if got := eval[string](p, "the count", count); got != "9 awake, 6 asleep, 1 window free" {
		t.Errorf("then the count says %q", got)
	}

	// The next hero is warden, and the steward takes sev off the front page.
	f.setHero("warden")
	f.mu.Lock()
	all, _ := f.heroesSet["boxes"].([]map[string]any)
	f.mu.Unlock()
	f.change("boxes", slices.Clone(all[1:]))
	p.readNow()
	p.wait("warden's day", `document.querySelector("#hero-day h3").textContent === "warden" && !document.querySelector('#windows [data-box="sev"]')`, 10*time.Second)
	if got := hero(); got.Where != "A workstation in yonder. Here since 12 December." || got.Figure != "hero-station.webp" || got.Scene != scene+"awake. A horned knight stands with it." || got.Share != "/?ref=warden#share-your-computer" {
		t.Errorf("warden's day looks like %+v", got)
	}
	if !eval[bool](p, "the knight", `(() => { const k = document.querySelector("#hero-day .beside-it"); return !k.hidden && k.getAttribute("src") === "/img/figures/character-warden.webp"; })()`) {
		t.Error("the knight is missing on warden's day")
	}
	if got := eval[string](p, "the count", count); got != "9 awake, 5 asleep, 1 window free" {
		t.Errorf("without sev the count says %q", got)
	}
	p.finish(&site{port: f.port})
}

// TestHomeHeroesShare: "Share yours too" opens the form with the hero's name on the invitation. A visitor
// whom a friend sent keeps the friend's. The free window opens the form where it is, and what stands in the
// address stays.
func TestHomeHeroesShare(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	p := newTab(t, viewport{name: "heroes-share", width: 1440, height: 900, scale: 1})
	const open = `document.querySelector('[data-door="share"]').classList.contains("open") && document.querySelector('[data-door="share"] .steps').checkVisibility()`
	const invited = `document.querySelector("#referral-note").hidden ? "" : document.querySelector("#referral-note strong").textContent`

	openHeroes(p, f.origin()+"/")
	p.do("mark this visit", chromedp.Evaluate[chromedp.Void](`void (window.sameVisit = true)`))
	p.click("#windows > .free a")
	p.wait("the form behind the free window", open+` && window.sameVisit === true && location.search === ""`, 10*time.Second)
	if got := eval[string](p, "the invitation", invited); got != "" {
		t.Errorf("the free window says that %q invited the visitor", got)
	}

	openHeroes(p, f.origin()+"/?again")
	p.click("#hero-day .share")
	p.wait("the form with the hero's invitation", open+` && location.search === "?ref=krugpalace" && `+invited+` === "krugpalace"`, 15*time.Second)
	p.wait("in sight", overTask+`(document.querySelector('[data-door="share"] .steps h2')) === ""`, 5*time.Second)

	openHeroes(p, f.origin()+"/?ref=apr")
	if got := eval[string](p, "the link", `document.querySelector("#hero-day .share").getAttribute("href")`); got != "#share-your-computer" {
		t.Errorf("apr sent this visitor, and Share yours too leads to %q", got)
	}
	p.click("#hero-day .share")
	p.wait("the form with the friend's invitation", open+` && location.search === "?ref=apr" && `+invited+` === "apr"`, 10*time.Second)
	p.finish(&site{port: f.port})
}

// TestHomeHeroesLand: an address that names a part under the heroes still leads there once they have come.
func TestHomeHeroesLand(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	for _, vp := range []viewport{
		{name: "heroes-land-1440", width: 1440, height: 900, scale: 1},
		{name: "heroes-land-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		p := newTab(t, vp)
		for part, seen := range map[string]string{"how-it-works": "#how-title", "share-your-computer": `[data-door="share"] .steps h2`, "the-heroes": "#hero-day h2"} {
			p.do("leave", chromedp.Navigate("about:blank"))
			p.do("come by the address", chromedp.Navigate(f.origin()+"/#"+part))
			p.wait("the heroes", heroesReady, 15*time.Second)
			p.wait(seen+" in sight at "+vp.name, overTask+`(document.querySelector(`+jsString(seen)+`)) === ""`, 5*time.Second)
			pause(t.Context(), 300*time.Millisecond)
			if why := eval[string](p, "still", overTask+`(document.querySelector(`+jsString(seen)+`))`); why != "" {
				t.Errorf("%s: #%s ends with %s at %s", vp.name, part, seen, why)
			}
		}
		p.finish(&site{port: f.port})
	}
}

// TestHomeHeroesNobody: with nobody in the queue the hero's window is absent and the computers stay. With no
// computer at all the first window is free. While an answer is missing the section says so and shows no
// window, and it fills once the answer comes. What came stays when a later read fails.
func TestHomeHeroesNobody(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	hero := f.heroesSet["hero"]
	p := newTab(t, viewport{name: "heroes-nobody", width: 1440, height: 900, scale: 1})
	p.expect("/api/heroes", 500)
	p.expect("/api/boxes", 500)
	const state = `[!document.querySelector("#hero-day").hidden, document.querySelectorAll("#windows > li[data-box]").length, document.querySelector("#awake-now").textContent, document.querySelector("#joining").hidden].join("|")`
	check := func(what, want string) {
		t.Helper()
		p.wait(what, heroesReady+` && `+state+` === `+jsString(want), 10*time.Second)
	}
	const away = "The computers did not load. Trying again."

	f.change("hero", nil)
	openHeroes(p, f.origin()+"/")
	check("nobody in the queue", "false|15|10 awake, 5 asleep, 1 window free|false")
	p.snap("no-hero", "#the-heroes")
	f.change("hero", hero)
	p.readNow()
	check("a hero again", "true|15|10 awake, 5 asleep, 1 window free|false")
	for _, path := range []string{"/api/heroes", "/api/boxes"} {
		f.setDown(path)
		p.readNow()
		pause(t.Context(), 600*time.Millisecond)
		check("what came stays without "+path, "true|15|10 awake, 5 asleep, 1 window free|false")
		p.do("open the page anew", chromedp.Navigate(f.origin()+"/?without="+path[5:]))
		check("the page without "+path, "false|0|"+away+"|true")
		if !eval[bool](p, "the free window", `document.querySelector("#windows > .free a").checkVisibility()`) {
			t.Errorf("without %s the free window is gone too", path)
		}
		f.setDown()
		p.readNow()
		check("back with "+path, "true|15|10 awake, 5 asleep, 1 window free|false")
	}

	f.set(nil, nil)
	f.change("hero", nil)
	f.change("boxes", []any{})
	openHeroes(p, f.origin()+"/?empty")
	check("no computer", "false|0|1 window free|false")
	if got := eval[string](p, "the free window", `document.querySelector("#windows > .free .nameplate").innerText.replace(/\s+/g, " ").trim()`); got != "Window 1 Yours?" {
		t.Errorf("the first window says %q", got)
	}
	p.snap("no-computer", "#the-heroes")
	p.finish(&site{port: f.port})
}

// TestHomeHeroesFocus: whoever stands on a window or on "Meet this hero" with the keyboard still stands there
// after a read, when a window before it goes or comes back, when its own light goes out and when the hero
// changes. A phone's row of windows stays where a finger left it.
func TestHomeHeroesFocus(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	p := newTab(t, viewport{name: "heroes-focus", width: 390, height: 844, scale: 1, mobile: true})
	openHeroes(p, f.origin()+"/")
	stands := func(when, selector, until string) {
		t.Helper()
		p.readNow()
		p.wait(when, until, 10*time.Second)
		if !eval[bool](p, when, `document.activeElement === document.querySelector(`+jsString(selector)+`)`) {
			t.Errorf("%s: the keyboard has left %s", when, selector)
		}
	}
	const rocky = `#windows [data-box="rocky"] a`
	all, _ := f.heroesSet["boxes"].([]map[string]any)
	p.do("stand on rocky's window", chromedp.Evaluate[chromedp.Void](`void document.querySelector(`+jsString(rocky)+`).focus()`))
	at := eval[float64](p, "the row", `document.querySelector(".wall").scrollLeft`)
	if at < 500 {
		t.Errorf("the row slid %.0f px to rocky's window", at)
	}
	f.status("rocky", "online")
	stands("rocky wakes", rocky, `document.querySelector('#windows [data-box="rocky"]').classList.contains("on")`)
	if now := eval[float64](p, "the row", `document.querySelector(".wall").scrollLeft`); now != at {
		t.Errorf("the row slid from %.0f to %.0f px with a read", at, now)
	}
	f.change("boxes", slices.Clone(all[1:]))
	stands("sev is off the front page", rocky, `!document.querySelector('#windows [data-box="sev"]')`)
	f.change("boxes", all)
	stands("sev is back", rocky, `document.querySelector("#windows > li").dataset.box === "sev"`)
	p.do("stand on the hero's button", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#hero-day .meet").focus()`))
	f.setHero("warden")
	stands("the hero changes", "#hero-day .meet", `document.activeElement.getAttribute("href") === "/hero/warden"`)
	p.finish(&site{port: f.port})
}

// TestHomeHeroesOdd: an answer that is not what the page knows puts no window up and breaks nothing: names
// that are no names, a kind that is none, a box without a card, and markup in what somebody typed.
func TestHomeHeroesOdd(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	f.cardOf["sev"] = map[string]any{"display_name": `<img src=x onerror="window.hit=1">`, "location": "<b>here</b>", "usage": nil, "badges": nil}
	f.change("boxes", []any{map[string]any{"name": "sev", "kind": "toaster", "line": "<i>x</i>"}, map[string]any{"name": "../dashboard", "kind": "mac"}, nil, "apr",
		map[string]any{"name": "ghost", "kind": "pc", "line": ""}, map[string]any{"name": "sev", "kind": "mac"}, map[string]any{"name": "warden"}})
	f.change("hero", map[string]any{"name": "sev", "kind": 3, "line": "<i>x</i>", "about": "joined", "display_name": `<img src=x onerror="window.hit=1">`, "location": "", "joined": "soon"})
	p := newTab(t, viewport{name: "heroes-odd", width: 1440, height: 900, scale: 1})
	openHeroes(p, f.origin()+"/")
	windows := eval[[]aWindow](p, "the windows", windowsNow)
	if len(windows) != 2 || windows[0].Box != "sev" || windows[0].Figure != "computer-mac" || windows[0].Name != `<img src=x onerror="window.hit=1">` || windows[0].Place != "<b>here</b>" || windows[0].Laurel ||
		windows[1].Box != "warden" || windows[1].Beside != "character-warden" {
		t.Errorf("the windows are %+v, want sev's Mac and warden's", windows)
	}
	if got := p.text("#awake-now"); got != "2 awake, 0 asleep, 1 window free" {
		t.Errorf("sev came twice, and the count says %q", got)
	}
	if got := eval[string](p, "the hero", `[...document.querySelectorAll("#hero-day h3, #hero-day .where, #hero-day .deed")].map((e) => e.textContent).join("|")`); got != `<img src=x onerror="window.hit=1">|A Mac.|<i>x</i>` {
		t.Errorf("the hero says %q", got)
	}
	if eval[bool](p, "a script ran", `window.hit === 1`) {
		t.Error("what an owner typed ran as markup")
	}
	p.finish(&site{port: f.port})
}

// TestHomeHeroesJoining: the plaque about founding members and the line in the share door go by the gateway's day and
// are gone with the first read of the new year, on a page that stayed open and whatever the visitor's own clock says.
func TestHomeHeroesJoining(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	p := newTab(t, viewport{name: "heroes-joining", width: 1440, height: 900, scale: 1})
	const shown = `document.querySelector("#joining").checkVisibility()`
	const inDoor = `document.querySelector(".invite > .joining").checkVisibility()`
	f.change("day", "2026-12-31")
	openHeroes(p, f.origin()+"/")
	if !eval[bool](p, "the line", shown+" && "+inDoor) {
		t.Error("on 31 December the line is gone")
	}
	f.change("day", "2027-01-01")
	p.readNow()
	p.wait("the line gone", `!`+shown+` && !`+inDoor+` && document.querySelector("#hero-day time").textContent === "1 January"`, 10*time.Second)
	if got := eval[string](p, "the hero's day", `document.querySelector("#hero-day .where").textContent`); got != "A PC. Here since 13 December 2026." {
		t.Errorf("in January the hero is %q", got)
	}
	f.change("day", "tomorrow")
	p.readNow()
	p.wait("a day that is no day", `!`+shown+` && document.querySelector("#hero-day time").hidden`, 10*time.Second)
	p.finish(&site{port: f.port})
}

// heroFaults lists what is wrong with the picture of the section: windows that touch or leave the wall, a
// figure outside its window, a hero who hides the way on, a cable that misses a lit window or the wire.
const heroFaults = `(() => {
	const out = [], s = document.querySelector("#the-heroes"), wall = s.querySelector(".wall"), box = (el) => el.getBoundingClientRect();
	const w = box(wall), slides = getComputedStyle(wall).overflowX === "auto" && wall.scrollWidth > wall.clientWidth + 1;
	if (slides && innerWidth > 700) out.push("the windows slide on a wide screen");
	const lis = [...s.querySelectorAll("#windows > li")], rects = lis.map((li) => box(li));
	rects.forEach((r, i) => {
		if (!slides && (r.left < w.left - 1 || r.right > w.right + 1)) out.push("window " + (i + 1) + " leaves the wall");
		rects.slice(i + 1).forEach((q, j) => { if (r.left < q.right - 1 && q.left < r.right - 1 && r.top < q.bottom - 1 && q.top < r.bottom - 1) out.push("windows " + (i + 1) + " and " + (i + j + 2) + " touch"); });
		const flat = box(lis[i].querySelector(".flat")), pet = lis[i].querySelector(".pet");
		if (flat.width < 100 || flat.height < 80) out.push("window " + (i + 1) + " is " + flat.width + " by " + flat.height);
		if (pet && (box(pet).bottom > flat.bottom + 1 || box(pet).top < flat.top - 1)) out.push("the figure of window " + (i + 1) + " stands outside it");
	});
	const rows = [...new Set(rects.map((r) => Math.round(r.top)))], cables = [...s.querySelectorAll(".cable")].map(box), middle = box(s.querySelector(":scope > .v")).left + 3;
	for (const [i, li] of lis.entries()) {
		if (!li.classList.contains("on")) continue;
		const x = rects[i].left + rects[i].width / 2;
		if (!cables.some((c) => c.top >= rects[i].top - 1 && c.bottom < rects[i].top + 40 && c.left <= x && c.right >= x)) out.push("no cable over the lit window " + (i + 1));
	}
	for (const c of cables) if (c.left > middle + 2 || c.right < middle - 2) out.push("a cable from " + c.left + " to " + c.right + " misses the wire at " + middle);
	if (cables.length > rows.length) out.push(cables.length + " cables on " + rows.length + " rows");
	const day = s.querySelector("#hero-day");
	if (day.checkVisibility()) {
		const sig = box(day.querySelector(".signal")), hero = box(day.querySelector(".caped"));
		if (hero.bottom > sig.bottom || hero.height > sig.height || hero.left + hero.width * 0.33 < sig.left || hero.right > sig.right + hero.width * 0.2) out.push("the hero stands outside the scene");
	}
	return out;
})()`

// manyBoxes are n boxes; the first ones have the longest names and places that a producer can declare.
func manyBoxes(n int) []standIn {
	odd := append(slices.Clone(longest), standIn{"abcdefghijklmnopqrstuvwxyz012345", "Солнечногорск"})
	out := odd[:min(n, len(odd))]
	for i := len(out); i < n; i++ {
		out = append(out, standIn{fmt.Sprintf("computer-%d", i+1), "Vancouver"})
	}
	return out
}

// TestHomeHeroesWidths: at every width, with one computer, fifteen and forty, with the longest names and
// with names that run from right to left, the section fits, nothing in it is cut or too small, and each lit
// window hangs on the wire.
func TestHomeHeroesWidths(t *testing.T) {
	skipWithoutBrowser(t)
	named := startHeroesAPI(t)
	apis := map[string]*fakeAPI{"fifteen": named}
	for _, n := range []int{1, 40} {
		f := startMapAPI(t)
		f.set(manyBoxes(n), nil)
		f.offline = n / 3
		f.cardOf = map[string]map[string]any{"northshore-den": {"display_name": "حاسوب المكتبة الكبيرة في وسط المدينة"}, "surrey-makerspace": {"display_name": "המחשב של הספרייה"},
			"burnaby-lab-tower": {"display_name": strings.Repeat("W", 64)}}
		apis[fmt.Sprint(n)] = f
	}
	apis["1"].change("hero", map[string]any{"name": "strathcona-community-hub-tower-2", "kind": "station", "line": "Painted pictures for “" + strings.Repeat("A long title of a story ", 4) + "”.", "about": "story",
		"display_name": strings.Repeat("W", 64), "location": "Llanfairpwllgwyngyll-gogerychwyrndrobwll", "joined": "2026-12-13"})
	apis["40"].change("hero", map[string]any{"name": "northshore-den", "kind": "mac", "line": "Answered 868 calls.", "about": "calls",
		"display_name": "حاسوب المكتبة الكبيرة في وسط المدينة", "location": "القاهرة", "joined": "2026-12-13"})
	p := newTab(t, viewport{name: "heroes-widths", width: 1440, height: 900, scale: 1})
	for name, f := range apis {
		openHeroes(p, f.origin()+"/")
		for _, w := range []int64{320, 360, 390, 430, 600, 700, 701, 768, 999, 1000, 1140, 1279, 1280, 1440, 1919, 1920, 2560} {
			p.do("the width", chromedp.EmulateViewport(w, 900))
			var faults []string
			for end := time.Now().Add(3 * time.Second); ; pause(t.Context(), 100*time.Millisecond) {
				faults = append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "the section", heroFaults)...)
				if len(faults) == 0 || time.Now().After(end) {
					break
				}
			}
			for _, bad := range faults {
				t.Errorf("%s computers at %d px: %s", name, w, bad)
			}
		}
	}
}

// TestHomeHeroesMotion: the figures move while somebody looks at them, rest out of sight, and stand still
// with the page's pause and for a visitor who takes no motion.
func TestHomeHeroesMotion(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	p := newTab(t, viewport{name: "heroes-motion", width: 1440, height: 900, scale: 1})
	const moving = `document.getAnimations().filter((a) => a.playState === "running" && a.effect.target.closest("#the-heroes")).length`
	openHeroes(p, f.origin()+"/")
	if n := eval[int](p, "moving", moving); n != 0 {
		t.Errorf("%d figures move for a visitor who takes no motion", n)
	}
	motion(p, "no-preference")
	p.wait("the hero moves", `document.querySelector(".caped").getAnimations().some((a) => a.playState === "running")`, 5*time.Second)
	p.do("to the windows", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#windows").scrollIntoView({ block: "center", behavior: "instant" })`))
	p.wait("the figures move", `[...document.querySelectorAll("#windows .pet:not(.beside-it)")].filter((i) => i.getAnimations().some((a) => a.playState === "running")).length === 16`, 5*time.Second)
	p.do("to the stone under them", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#joining").scrollIntoView({ block: "start", behavior: "instant" })`))
	p.wait("the windows rest above the screen, the wire beside them moves", `document.querySelector("#windows").getBoundingClientRect().bottom < 40 && [...document.querySelectorAll("#windows .pet")].every((i) => i.getAnimations().every((a) => a.playState !== "running")) && `+moving+` === 1`, 5*time.Second)
	p.do("to the top", chromedp.Evaluate[chromedp.Void](`void scrollTo({ top: 0, behavior: "instant" })`))
	p.wait("rest out of sight", moving+` === 0`, 5*time.Second)
	p.do("back", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#windows").scrollIntoView({ block: "center", behavior: "instant" })`))
	p.wait("they move again", moving+` > 10`, 5*time.Second)
	p.click(".tray .calm")
	p.wait("the pause stops them", moving+` === 0`, 5*time.Second)
	p.finish(&site{port: f.port})
}

// TestHomeHeroesWithoutScript: with scripts off the section says why its windows are missing, leads to the
// form and claims nothing of any computer.
func TestHomeHeroesWithoutScript(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	for _, vp := range []viewport{{name: "heroes-no-script-1440", width: 1440, height: 900, scale: 1}, {name: "heroes-no-script-390", width: 390, height: 844, scale: 1, mobile: true}} {
		p := newTab(t, vp)
		p.do("scripts off", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true})
			return err
		}))
		p.do("open the page", chromedp.Navigate(f.origin()+"/"))
		settles(p, "the logo", `document.querySelector(".headbar .logo").naturalWidth > 0`)
		got := eval[string](p, "the section", `document.querySelector("#the-heroes").innerText.replace(/\s+/g, " ").trim()`)
		if want := "Who is awake now? The windows need JavaScript. Free A free window Yours?"; got != want {
			t.Errorf("without scripts the section says %q, want %q", got, want)
		}
		if h := eval[float64](p, "its height", `document.querySelector("#the-heroes").getBoundingClientRect().height`); h > 700 {
			t.Errorf("without scripts the section is %.0f px of bare wall", h)
		}
		p.snap("heroes", "#the-heroes")
	}
}

// TestFigure: CT.figure gives a card the kind that the gateway's kindOfComputer gives it (TestKindOfComputer
// has the same cards), takes a kind that the gateway named, and knows who stands beside warden.
func TestFigure(t *testing.T) {
	skipWithoutBrowser(t)
	f := startFakeAPI(t)
	p := newTab(t, viewport{name: "figure", width: 1440, height: 900, scale: 1})
	p.do("open a page", chromedp.Navigate(f.origin()+"/badges"))
	hw := func(os, gpu string) map[string]any {
		return map[string]any{"name": "maple", "hardware": map[string]any{"os": os, "gpu": gpu}}
	}
	for _, c := range []struct {
		what string
		card any
		want string
	}{
		{"a Mac", hw("macOS 15.7", "Apple M4 Pro"), "mac"},
		{"a Mac with two GPUs", hw("Darwin 25", "AMD Radeon Pro, AMD Radeon Pro"), "mac"},
		{"one GPU", hw("Linux", "NVIDIA GeForce RTX 3090 (24 GB)"), "pc"},
		{"two of one GPU", hw("Linux", "2× Tesla V100-SXM2-16GB (16 GB)"), "station"},
		{"two of one GPU, typed with an x", hw("Linux", "2 x Tesla V100"), "station"},
		{"two GPUs by name", hw("Windows 11", "RTX 3090 (24 GB), RTX 3060 (12 GB)"), "station"},
		{"a GPU and an error of nvidia-smi", hw("Linux", "RTX 3090 (24 GB), NVIDIA-SMI has failed because it could not talk to the driver"), "pc"},
		{"no GPU", hw("Windows 11", ""), "pc"},
		{"no card yet", map[string]any{"name": "maple"}, "pc"},
		{"no hardware", map[string]any{"name": "maple", "hardware": nil}, "pc"},
		{"nothing", nil, "pc"},
		{"a kind that the gateway named", map[string]any{"name": "maple", "kind": "station"}, "station"},
		{"a kind that is none", map[string]any{"name": "maple", "kind": "constructor"}, "pc"},
	} {
		b, err := json.Marshal(c.card)
		if err != nil {
			t.Fatal(err)
		}
		if got := eval[string](p, c.what, `(() => { const f = CT.figure(`+string(b)+`); return [f.kind, f.awake, f.asleep, f.caped, f.capedAsleep, f.character].join(" "); })()`); got !=
			fmt.Sprintf("%[1]s /img/figures/computer-%[1]s.webp /img/figures/computer-%[1]s-asleep.webp /img/figures/hero-%[1]s.webp /img/figures/hero-%[1]s-asleep.webp ", c.want) {
			t.Errorf("%s: %q, want a %s", c.what, got, c.want)
		}
	}
	if got := eval[string](p, "warden", `CT.figure({ name: "warden", kind: "station" }).character.strip`); got != "/img/figures/character-warden.webp" {
		t.Errorf("beside warden stands %q", got)
	}
}

// TestHomeHeroesLook takes the pictures for a reviewer into dist/screenshots/heroes.
func TestHomeHeroesLook(t *testing.T) {
	skipWithoutBrowser(t)
	f := startHeroesAPI(t)
	dir := filepath.Join("..", "..", "dist", "screenshots", "heroes")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, vp := range []viewport{
		{name: "1440", width: 1440, height: 900, scale: 1},
		{name: "390", width: 390, height: 844, scale: 2, mobile: true},
		{name: "768", width: 768, height: 1024, scale: 1},
		{name: "1100", width: 1100, height: 800, scale: 1},
		{name: "1920", width: 1920, height: 1080, scale: 1},
		{name: "320", width: 320, height: 640, scale: 2, mobile: true},
	} {
		p := newTab(t, vp)
		openHeroes(p, f.origin()+"/")
		p.do("scroll the whole page, so its pictures load", chromedp.Evaluate[chromedp.Void](`(async () => {
			for (let y = 0; y < document.body.scrollHeight; y += 500) { scrollTo({ top: y, behavior: "instant" }); await new Promise((r) => setTimeout(r, 60)); }
			scrollTo({ top: 0, behavior: "instant" });
			document.body.style.position = "relative";
			document.querySelector("nav.task").style.position = "absolute"; // one bar at the foot of the picture
		})()`, chromedp.EvalAwaitPromise))
		save := func(name string, a chromedp.Action[[]byte]) {
			t.Helper()
			path := filepath.Join(dir, name+".png")
			if err := os.WriteFile(path, run(p, name, a), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Logf("picture %s", path)
		}
		save("heroes-"+vp.name, chromedp.Screenshot(chromedp.CSS("#the-heroes")))
		if vp.name == "1440" || vp.name == "390" {
			save("home-full-"+vp.name, chromedp.FullScreenshot(100))
		}
		if vp.name == "1440" || vp.name == "390" {
			for name, title := range map[string]string{"warden": "warden", "sev": "Sev's MacBook", "treeislandai": "Tree Island AI (Colin)"} {
				f.setHero(name)
				p.readNow()
				p.wait(name+"'s day", `document.querySelector("#hero-day h3").textContent === `+jsString(title)+` && document.querySelector("#hero-day .caped").complete`, 10*time.Second)
				pause(t.Context(), 300*time.Millisecond)
				save("heroes-"+name+"-"+vp.name, chromedp.Screenshot(chromedp.CSS("#hero-day")))
			}
			f.setHero("krugpalace")
		}
	}
}
