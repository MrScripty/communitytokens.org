package browser

// The badges page beyond what it lists (badges_test.go): the window with the code of the picked badge, wherever it
// stands, what the page says while it waits or when an answer fails, and the last day of Genesis Member.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestBadges' ./test/browser/

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// atFirst runs js in every page of the tab ahead of the page's own scripts.
func atFirst(p *tab, js string) {
	p.t.Helper()
	p.do("a script ahead of the page's", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: js})
		return err
	}))
}

// theHolder says where the window with the code stands: "" while it is out of sight, else beside the cases or
// under an entry, and whose code it has.
const theHolder = `(() => {
	const h = document.getElementById("holder"), code = h.querySelector("code");
	if (!h.checkVisibility()) return "";
	const under = h.previousElementSibling && h.previousElementSibling.matches(".pinned") ? "under " + h.previousElementSibling.id : "beside";
	return under + ", " + code.id;
})()`

// picks lists what the page marks as picked: the pressed buttons and the framed entries.
const picks = `[...document.querySelectorAll('[data-pick][aria-pressed="true"]')].map((b) => b.dataset.pick).join() + "|" + [...document.querySelectorAll(".chosen")].map((e) => e.id).join()`

const badgesReady = `document.fonts.status === "loaded" && document.querySelectorAll(".badge-entry").length === 23 && document.querySelectorAll(".sticker-entry").length === 4`

func openBadges(p *tab, s *site, rest string) {
	p.t.Helper()
	openShowcase(p, s.origin+"/badges"+rest)
	p.wait("the badges and stickers", badgesReady, 10*time.Second)
}

// TestBadgesPick: on a wide screen the code of the first badge stands beside the cases, and a press on another one
// brings its code there. In the case in front the code opens under the badge. Somebody who closed or rolled up the
// window gets it back with the next badge, the focus stays on that badge, and a mark over a label's words picks
// nothing. A part of the taskbar leaves the pick alone.
func TestBadgesPick(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSiteOn(t, inDecember)
	p := newTab(t, viewport{name: "badges-pick", width: 1440, height: 900, scale: 1})
	w := wbOf(p)
	openBadges(p, s, "")
	at := func(what, where, marked string) {
		t.Helper()
		if got := eval[string](p, "the code", theHolder); got != where {
			t.Errorf("%s: the code stands %q, want %q", what, got, where)
		}
		if got := eval[string](p, "the marks", picks); got != marked+"|"+marked {
			t.Errorf("%s: picked are %q, want %s alone", what, got, marked)
		}
	}
	focused := func(what, id string) {
		t.Helper()
		if got := eval[string](p, "the focus", `document.activeElement.dataset.pick || document.activeElement.tagName`); got != id {
			t.Errorf("%s: the focus is on %s, want %s", what, got, id)
		}
	}
	at("at first", "beside, embed-image-generator", "image-generator")

	p.click("#uptime-hero .badge-how") // anywhere on the entry
	at("a press on the words", "beside, embed-uptime-hero", "uptime-hero")
	p.wait("the announcement", `document.querySelector("#announce").textContent === "The code for Uptime Hero is ready."`, 3*time.Second)
	if !eval[bool](p, "the code in sight", `(() => { const r = document.querySelector("#holder .copy").getBoundingClientRect(); return r.top > 0 && r.bottom < document.querySelector("nav.task").getBoundingClientRect().top; })()`) {
		t.Error("the code stands out of sight of the picked badge")
	}

	// The code stays in sight, clear of the taskbar, all the way down the long case.
	for _, id := range []string{"speed-tuner", "growth-ambassador"} {
		eval[bool](p, "go to "+id, `(document.getElementById(`+jsString(id)+`).scrollIntoView({ block: "center", behavior: "instant" }), true)`)
		if got := eval[string](p, "where the code stands", `(() => { const r = document.querySelector("#holder").getBoundingClientRect(), foot = document.querySelector("nav.task").getBoundingClientRect().top; return r.top >= 0 && r.bottom <= foot ? "" : r.top + " to " + r.bottom + " of " + foot; })()`); got != "" {
			t.Errorf("beside %s the code stands from %s", id, got)
		}
	}

	eval[bool](p, "mark words", `(getSelection().selectAllChildren(document.querySelector("#ai-worker .badge-how")), document.querySelector("#ai-worker .badge-how").click(), true)`)
	at("words marked with the pointer", "beside, embed-uptime-hero", "uptime-hero")
	eval[bool](p, "unmark", `(getSelection().removeAllRanges(), true)`)

	p.click("#compute-provider [data-pick]")
	at("a badge in front", "under compute-provider, embed-compute-provider", "compute-provider")
	focused("a badge in front", "compute-provider")
	p.wait("the code on the screen", `(() => { const r = document.querySelector("#holder").getBoundingClientRect(); return r.top >= 0 && r.bottom <= document.querySelector("nav.task").getBoundingClientRect().top; })()`, 3*time.Second)
	if n := eval[int](p, "the rows in front", `new Set([...document.querySelectorAll("#first-day .pinned")].map((e) => Math.round(e.getBoundingClientRect().top))).size`); n != 1 {
		t.Errorf("the badges in front stand in %d rows once the code opened under one", n)
	}
	p.snap("in-front", "")

	const code = "Code for your site"
	w.click("Close", btn(code, "close"))
	w.waitState(code, "closed")
	p.click(`.task a[href="#stickers-window"]`)
	if got := eval[string](p, "the code", theHolder); got != "" {
		t.Errorf("the taskbar brought the closed code back: %s", got)
	}
	p.click("#friend-bringer [data-pick]")
	at("a pick after Close", "beside, embed-friend-bringer", "friend-bringer")
	focused("a pick after Close", "friend-bringer")
	if eval[bool](p, "its button on the taskbar", `!!document.querySelector(".task .reopen")`) {
		t.Error("the taskbar still has a button for the code that is open")
	}
	w.click("Minimize", btn(code, "min"))
	w.waitState(code, "min")
	p.click("#seed-recruiter [data-pick]")
	w.waitState(code, "normal")
	at("a pick after Minimize", "beside, embed-seed-recruiter", "seed-recruiter")

	p.click(`.task a[href="#icons-window"]`)
	p.wait("the icons", `location.hash === "#icons-window"`, 3*time.Second)
	at("a part of the taskbar", "beside, embed-seed-recruiter", "seed-recruiter")

	// In a window that fills the screen the code comes along, within reach, and goes back to its side after it.
	w.click("Maximize", btn("Rule badges", "max"))
	w.waitState("Rule badges", "max")
	at("a case that fills the screen", "under seed-recruiter, embed-seed-recruiter", "seed-recruiter")
	p.click("#network-weaver [data-pick]")
	at("a pick in it", "under network-weaver, embed-network-weaver", "network-weaver")
	if eval[bool](p, "out of reach", `!!document.querySelector("#holder").closest("[inert]")`) {
		t.Error("the code in the window that fills the screen is out of reach")
	}
	p.snap("filled", "")
	w.key("Escape", kb.Escape)
	w.waitState("Rule badges", "normal")
	at("the case back in its place", "beside, embed-network-weaver", "network-weaver")
	p.finish(s)
}

// TestBadgesPickPhone: on a phone no code shows until somebody picks a badge, and it opens under that badge with
// both on the screen, though the code left a badge above it. A pick from the address works for a sticker too and names the box. What
// was picked outlives a turn of the screen, and the keyboard does all of it.
func TestBadgesPickPhone(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSiteOn(t, inDecember)
	p := newTab(t, viewport{name: "badges-pick-390", width: 390, height: 844, scale: 2, mobile: true})
	openBadges(p, s, "")
	if got := eval[string](p, "the code", theHolder) + eval[string](p, "the marks", picks); got != "|" {
		t.Errorf("before a pick the page shows %q", got)
	}
	p.click("#image-generator [data-pick]")
	if got := eval[string](p, "the code", theHolder); got != "under image-generator, embed-image-generator" {
		t.Errorf("the code stands %q", got)
	}
	p.snap("picked", "")
	eval[bool](p, "go to the next", `(document.querySelector("#transcribe-bot").scrollIntoView({ block: "center", behavior: "instant" }), true)`)
	pause(t.Context(), 200*time.Millisecond)
	if got := eval[string](p, "press it", `(() => { const e = document.querySelector("#transcribe-bot"); e.querySelector("button").click();
		const label = e.querySelector(".label").getBoundingClientRect(), code = document.querySelector("#holder .code").getBoundingClientRect(), foot = document.querySelector("nav.task").getBoundingClientRect().top;
		return label.top >= 0 && code.bottom <= foot ? "" : "the label begins at " + label.top + ", the code ends at " + code.bottom + " and the taskbar begins at " + foot; })()`); got != "" {
		t.Errorf("after the press %s", got)
	}
	if got := eval[string](p, "the code", theHolder); got != "under transcribe-bot, embed-transcribe-bot" {
		t.Errorf("the code stands %q", got)
	}
	for _, f := range eval[[]string](p, "faults", pageFaults) {
		t.Error(f)
	}

	eval[bool](p, "focus", `(document.querySelector("#ai-worker [data-pick]").focus(), true)`)
	p.do("Enter", chromedp.KeyEvent(kb.Enter))
	p.do("Tab", chromedp.KeyEvent(kb.Tab), chromedp.KeyEvent(kb.Tab), chromedp.KeyEvent(kb.Tab))
	if got := eval[string](p, "the focus", `document.querySelector("#holder").contains(document.activeElement) && document.activeElement.id + "|" + document.activeElement.className`); got != "embed-ai-worker|code" {
		t.Errorf("after Enter and three Tabs, past Minimize and Close, the focus is on %q", got)
	}

	p.do("the wide screen", chromedp.EmulateViewport(1280, 800))
	p.wait("the code at the side", theHolder+` === "beside, embed-ai-worker"`, 3*time.Second)
	p.do("and back", chromedp.EmulateViewport(390, 844))
	p.wait("the code under its badge", theHolder+` === "under ai-worker, embed-ai-worker"`, 3*time.Second)

	openBadges(p, s, "?box="+box+"#modality-audio")
	p.wait("the sticker of the address", theHolder+` === "under modality-audio, embed-modality-audio" && Math.abs(document.querySelector("#modality-audio").getBoundingClientRect().top) < 60`, 10*time.Second)
	if got, want := p.text("#embed-modality-audio"), `<a href="`+s.origin+`/hero/`+box+`"><img src="`+s.origin+`/img/badges/modality-audio.png" width="88" height="31" alt="Audio speech and transcription"></a>`; got != want {
		t.Errorf("the code of the sticker from a card %q, want %q", got, want)
	}
	p.snap("from-a-card", "")
	p.finish(s)
}

// TestBadgesFaults: while the answers are on their way the page says so. Each of the three can fail alone, says why
// and offers to ask again, and the others stand. Without badges there is no empty case and no code, and the way to
// join stays.
func TestBadgesFaults(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSiteOn(t, inDecember)
	p := newTab(t, viewport{name: "badges-faults", width: 1440, height: 900, scale: 1})
	atFirst(p, `{ const f = window.fetch; window.wrong = new Set(["/api/badges"]); window.held = [];
		window.fetch = async (u, o) => {
			const path = String(u);
			if (path === "/api/badges" && window.held) await new Promise((go) => window.held.push(go));
			return window.wrong.has(path) ? new Response('{"error":{"message":"The books are shut."}}', { status: 503 }) : f(u, o);
		}; }`)
	openShowcase(p, s.origin+"/badges")
	p.wait("the stickers and icons", `document.querySelectorAll(".sticker-entry").length === 4 && document.querySelectorAll(".icon-list li").length > 10`, 10*time.Second)
	if got := eval[string](p, "the cases that wait", `[...document.querySelectorAll(".case")].map((c) => c.checkVisibility() + " " + c.textContent.trim()).join("|")`); got != "true Waiting for the badges.|true Waiting for the badges.|true Waiting for the badges." {
		t.Errorf("before the badges came the cases say %q", got)
	}
	eval[bool](p, "let it answer", `(window.held.splice(0).forEach((go) => go()), window.held = null, true)`)
	p.wait("the fault", `document.querySelector("#badges-error").textContent === "The books are shut."`, 5*time.Second)
	const shown = `["#first-case", "#badges-window", "#group-admin", "#holder", "#sticker-list", "#icon-groups", "#first-day .counter p", '#first-day .go', '[data-again="badges"]', '[data-again="stickers"]', '.task a[href="#badges-window"]', '.task a[href="#group-admin"]'].map((q) => document.querySelector(q).checkVisibility()).join()`
	if got := eval[string](p, "what shows", shown); got != "false,false,false,false,true,true,false,true,true,false,false,false" {
		t.Errorf("without badges the page shows %s", got)
	}
	p.snap("no-badges", "")
	eval[bool](p, "mend it", `(window.wrong.clear(), true)`)
	p.click(`[data-again="badges"]`)
	p.wait("the badges", badgesReady, 5*time.Second)
	if got := eval[string](p, "what shows", shown); got != "true,true,true,true,true,true,true,true,false,false,true,true" {
		t.Errorf("with badges again the page shows %s", got)
	}
	if got := eval[string](p, "the message", `document.querySelector("#badges-error").textContent + document.activeElement.id`); got != "first-day-title" {
		t.Errorf("after the second try the message and the focus are %q", got)
	}
	eval[bool](p, "one more fault", `(window.wrong.add("/api/stickers").add("/img/icons/icons.json"), true)`)
	atFirst(p, `window.held = null; window.wrong = new Set(["/api/stickers", "/img/icons/icons.json"]);`)
	openShowcase(p, s.origin+"/badges")
	p.wait("the badges", `document.querySelectorAll(".badge-entry").length === 23 && document.querySelector("#stickers-error").textContent !== "" && document.querySelector("#icons-error").textContent !== ""`, 10*time.Second)
	if got := eval[string](p, "the faults", `[...document.querySelectorAll(".trouble > p")].map((e) => e.textContent).join("|") + "|" + [...document.querySelectorAll("[data-again]")].map((b) => !b.hidden).join()`); got != "|The books are shut.|The books are shut.|false,true,true" {
		t.Errorf("without stickers and icons the page says %q", got)
	}
	for _, f := range eval[[]string](p, "faults", pageFaults) {
		t.Error(f)
	}
}

// TestBadgesGenesis: Genesis Member stands in front with its last day while a computer that joins still gets it.
// Once the gateway says that the day is over it lies on a shelf with that day, and two badges stand in front. A
// rule badge that the page has not heard of has a shelf too, and one with a strange address is left out.
func TestBadgesGenesis(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSiteOn(t, inDecember)
	for _, vp := range []viewport{{name: "badges-genesis", width: 1440, height: 900, scale: 1}, {name: "badges-genesis-390", width: 390, height: 844, scale: 1, mobile: true}} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			atFirst(p, `{ const f = window.fetch; window.fetch = async (u, o) => {
				const r = await f(u, o);
				if (String(u) !== "/api/badges") return r;
				const all = await r.json(), over = location.search === "?box=late", g = all.find((b) => b.id === "genesis-member");
				delete g.over;
				if (over) {
					g.over = true;
					all.push({ ...all[0], id: "brand-new", label: "Brand New" }, { ...all[0], id: "strange", image: "https://example.org/x.png" });
				}
				return new Response(JSON.stringify(all), { status: 200 });
			}; }`)
			openBadges(p, s, "")
			if got := p.text("#first-day #genesis-member .dated"); got != "Until 31 December 2026" {
				t.Errorf("in front the badge says %q", got)
			}
			openShowcase(p, s.origin+"/badges?box=late")
			p.wait("the badges", `document.querySelectorAll(".badge-entry").length === 24`, 10*time.Second)
			if got := eval[string](p, "the case in front", `[...document.querySelectorAll("#first-day .pinned")].map((e) => e.id).join()`); got != "compute-provider,gpu-contributor" {
				t.Errorf("after the last day %s stand in front", got)
			}
			if got := p.text("#badges-window #genesis-member .dated"); got != "Its last day was 31 December 2026" {
				t.Errorf("on its shelf the badge says %q", got)
			}
			if got := eval[string](p, "the shelves", `[...document.querySelectorAll("#badges-window .shelf-name h3")].map((h) => h.textContent).join()`); got != "From the first days,Kinds of work,Steady work,Strong machines,Good company,New in the library" {
				t.Errorf("the shelves are %s", got)
			}
			for _, f := range eval[[]string](p, "faults", pageFaults) {
				t.Error(f)
			}
			p.snap("over", "")
			p.finish(s)
		})
	}
}

// TestBadgesComeNear: the pictures of the Foundation, the heaviest of the page, wait until somebody comes near.
func TestBadgesComeNear(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSiteOn(t, inDecember)
	p := newTab(t, viewport{name: "badges-near", width: 390, height: 844, scale: 3, mobile: true})
	openBadges(p, s, "")
	pause(t.Context(), 700*time.Millisecond)
	const art = `performance.getEntriesByType("resource").filter((r) => r.name.includes("/img/badges/art/")).length`
	if n := eval[int](p, "the art", art); n != 0 {
		t.Errorf("%d of the Foundation's pictures load on the first screen", n)
	}
	eval[bool](p, "go there", `(document.querySelector("#group-admin").scrollIntoView({ behavior: "instant" }), true)`)
	p.wait("the emblem and two pictures", art+` === 3 && [...document.querySelectorAll("#group-admin picture img")].every((i) => i.complete && i.naturalWidth > 0)`, 5*time.Second)
	p.finish(s)
}
