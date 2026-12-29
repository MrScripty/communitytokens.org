package browser

// The list of computers on the dashboard, and the one of them in view (ADR 0084).
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestBoxList' ./test/browser/

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const (
	rowsShown  = `[...document.querySelectorAll("#cards-rows > li")].filter((li) => li.checkVisibility()).map((li) => li.dataset.box)`
	cardsShown = `[...document.querySelectorAll("#cards .card")].filter((c) => c.checkVisibility()).map((c) => c.id.slice(4))`
	focusedBox = `document.activeElement.closest("#cards-rows > li")?.dataset.box || document.activeElement.id || document.activeElement.tagName`
)

func rowOf(box string) string { return `#cards-rows > li[data-box="` + box + `"] > .row` }

// pick brings the card of a box in view, as a visitor does: with a press on its row.
func (p *tab) pick(box string) {
	p.t.Helper()
	p.wait("the row of "+box, `!!document.querySelector(`+jsString(rowOf(box))+`)`, 15*time.Second)
	if !eval[bool](p, "in view already", `document.querySelector("#box-`+box+`").checkVisibility()`) {
		p.click(rowOf(box))
	}
	p.wait("the card of "+box, `document.querySelector("#box-`+box+`").checkVisibility()`, 5*time.Second)
}

// cardInSight: the card of the box begins on the screen, under its row or beside the list.
func cardInSight(box string) string {
	return `(() => { const c = document.querySelector("#box-` + box + `"); if (!c || !c.checkVisibility()) return false;
		const top = c.getBoundingClientRect().top; return top > -2 && top < 260; })()`
}

func (p *tab) openList(f *fakeAPI, fragment string, boxes int) {
	p.t.Helper()
	p.do("leave", chromedp.Navigate("about:blank"))
	p.do("open the dashboard", chromedp.Navigate(f.origin()+"/dashboard"+fragment))
	p.wait("the list", `document.fonts.status === "loaded" && document.querySelectorAll("#cards-rows > li").length === `+strconv.Itoa(boxes)+
		` && document.querySelector("#dash-status").textContent.startsWith("Live")`, 20*time.Second)
}

func (p *tab) same(what, js string, want ...string) {
	p.t.Helper()
	if got := eval[[]string](p, what, js); !slices.Equal(got, want) {
		p.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// setCard sets fields of one box's card.
func (f *fakeAPI) setCard(box string, fields map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	card := maps.Clone(f.cardOf[box])
	maps.Copy(card, fields)
	f.cardOf[box] = card
}

const listKey = "#k=ctk_abcdefghijklmnopqrstuvwxyz234567"

// TestBoxListRows: a row says what its box is: the figure of its computer awake or asleep, its names and place,
// what it can do and how busy it is. One card is in view, the first box online at first and then the one that
// somebody presses.
func TestBoxListRows(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.setCard("sev", map[string]any{"capabilities": []any{"chat", "images"}, "in_flight": 2, "queue": 1})
	f.setCard("krugpalace", map[string]any{"in_flight": nil, "queue": nil})
	p := newTab(t, viewport{name: "list-rows", width: 1440, height: 900, scale: 1})
	p.openList(f, "", 15)
	first := eval[[]string](p, "the rows", rowsShown)
	if len(first) != 15 {
		t.Fatalf("the list shows %d boxes, want 15", len(first))
	}
	p.same("the card in view", cardsShown, first[0])
	const row = `((b) => {
		const r = document.querySelector('#cards-rows > li[data-box="' + b + '"] > .row');
		const at = (c) => r.querySelector(c).textContent.replace(/\s+/g, " ").trim();
		return [[...r.querySelectorAll(".row-fig img")].map((i) => i.getAttribute("src").split("/").pop().replace(".webp", "")).join("+"), at(".row-who"), at(".row-can"), at(".row-busy")]; })`
	for box, want := range map[string][]string{
		"sev":             {"computer-mac", "Sev's MacBook, sev · Vancouver", ", can do: Text, Images", ", online, 2 running, 1 waiting"},
		"warden":          {"computer-station+character-warden", "warden, yonder", ", can do: Text", ""},
		"athena-mac-mini": {"computer-mac-asleep", "", ", can do: Text", ", Offline"},
		"krugpalace":      {"computer-pc", "", ", can do: Text", ", online, – running, – waiting"},
	} {
		got := eval[[]string](p, "the row of "+box, row+`(`+jsString(box)+`)`)
		for i, w := range want {
			if w != "" && got[i] != w {
				t.Errorf("the row of %s says %q, want %q", box, got[i], w)
			}
		}
	}
	p.click(rowOf("rocky"))
	p.same("after a press", cardsShown, "rocky")
	p.same("the marked row", `[...document.querySelectorAll('#cards-rows [aria-current="true"]')].map((r) => r.parentElement.dataset.box)`, "rocky")
	p.wait("the words for it", `document.querySelector("#announce").textContent.includes("is in view.")`, 3*time.Second)
	p.snap("picked", "#compute-you-can-use")
	p.finish(&site{port: f.port})
}

// TestBoxListAddresses: the address of a box brings its card in view: online or offline, while a search or a tab
// hides its row, with the window closed, as the page loads and later, on a laptop and on a phone.
func TestBoxListAddresses(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	for _, vp := range []viewport{
		{name: "list-addresses-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "list-addresses-768", width: 768, height: 1024, scale: 1},
		{name: "list-addresses-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			w := wbOf(p)
			p.openList(f, "#rocky", 15)
			p.wait("rocky, which is offline", cardInSight("rocky"), 10*time.Second)
			p.do("go to apr", chromedp.Evaluate[chromedp.Void](`void (location.hash = "apr")`))
			p.wait("apr", cardInSight("apr"), 5*time.Second)
			p.same("one card", cardsShown, "apr")
			p.do("search", chromedp.Evaluate[chromedp.Void](`(() => { const s = document.querySelector("#cards-find"); s.value = "warden"; s.dispatchEvent(new Event("input", { bubbles: true })); })()`))
			p.click(`#cards-tabs [data-show="online"]`)
			p.same("the search", rowsShown, "warden")
			p.do("go to a box that the search hides", chromedp.Evaluate[chromedp.Void](`void (location.hash = "kk-m2")`))
			p.wait("kk-m2", cardInSight("kk-m2")+` && document.querySelector('`+rowOf("kk-m2")+`').checkVisibility() && document.querySelector("#cards-find").value === ""`, 5*time.Second)
			w.click("close the window", btn("Compute you can use", "close"))
			w.waitState("Compute you can use", "closed")
			p.do("go to sev", chromedp.Evaluate[chromedp.Void](`void (location.hash = "sev")`))
			p.wait("sev", cardInSight("sev"), 5*time.Second)
			p.do("go to another part", chromedp.Evaluate[chromedp.Void](`void (location.hash = "usage-ledger")`))
			p.wait("the ledger", `Math.abs(document.querySelector("#usage-ledger").getBoundingClientRect().top) < 60`, 5*time.Second)
			p.same("the card stays", cardsShown, "sev")
			p.finish(&site{port: f.port})
		})
	}
}

// answers stands in for the boxes' own addresses: each call to one waits in window.calls under the box's name.
const answers = `(() => {
	const own = window.fetch;
	window.calls = {};
	window.fetch = (url, init) => {
		const m = /^https?:\/\/([a-z0-9-]+)\..*\/chat\/completions$/.exec(String(url));
		if (!m) return own(url, init);
		return new Promise((done, fail) => {
			const enc = new TextEncoder();
			let c;
			const body = new ReadableStream({ start(x) { c = x; } });
			window.calls[m[1]] = {
				asked: JSON.parse(init.body).messages[0].content,
				say(text) { c.enqueue(enc.encode("data: " + JSON.stringify({ choices: [{ delta: { content: text } }] }) + "\n\n")); },
				end() { c.enqueue(enc.encode('data: {"choices":[],"usage":{"prompt_tokens":21,"completion_tokens":11}}\n\ndata: [DONE]\n\n')); c.close(); },
			};
			init.signal.addEventListener("abort", () => { try { c.error(new DOMException("aborted", "AbortError")); } catch (e) {} fail(new DOMException("aborted", "AbortError")); });
			done(new Response(body, { headers: { "Content-Type": "text/event-stream" } }));
		});
	};
	return true;
})()`

// TestBoxListTryIt: what somebody types in Try it, the caret, the model and the answers stay while they look at
// another computer and through refreshes that change the order. Two boxes answer at once while a third is in view.
func TestBoxListTryIt(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	for _, vp := range []viewport{
		{name: "list-try-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "list-try-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			f.setCard("treeislandai", map[string]any{"status": "online"})
			p := newTab(t, vp)
			p.openList(f, listKey, 15)
			eval[bool](p, "stand-ins for the boxes", answers)
			ask := func(box, words string) {
				t.Helper()
				p.pick(box)
				p.do("write to "+box, chromedp.SetValue(chromedp.CSS("#box-"+box+"_prompt"), words))
				p.click("#box-" + box + " [data-f=send]")
				p.wait(box+" is asked", `window.calls["`+box+`"]?.asked === `+jsString(words), 5*time.Second)
			}
			ask("apr", "First")
			ask("sev", "Second")
			p.pick("warden")
			const draft = "A draft for warden"
			p.do("a draft", chromedp.SetValue(chromedp.CSS("#box-warden_prompt"), draft))
			eval[bool](p, "the caret", `(() => { const e = document.querySelector("#box-warden_prompt"); e.focus(); e.setSelectionRange(2, 7); return true; })()`)
			eval[bool](p, "the boxes answer", `(calls.apr.say("Apr says hello."), calls.sev.say("Sev says"), true)`)
			f.setCard("treeislandai", map[string]any{"status": "offline"}) // the order changes
			before := f.hit("/api/boxes")
			for deadline := time.Now().Add(30 * time.Second); f.hit("/api/boxes") < before+5 && time.Now().Before(deadline); {
				pause(t.Context(), 100*time.Millisecond)
			}
			if got := eval[string](p, "the draft", `((e) => e.id + " " + e.value + " " + e.selectionStart + " " + e.selectionEnd)(document.activeElement)`); got != "box-warden_prompt "+draft+" 2 7" {
				t.Errorf("after five refreshes the draft is %q", got)
			}
			p.same("one card", cardsShown, "warden")
			eval[bool](p, "apr ends", `(calls.apr.end(), true)`)
			p.pick("sev")
			if got := eval[string](p, "sev", `document.querySelector("#box-sev [data-f=answer]").textContent + "|" + document.querySelector("#box-sev [data-f=send]").textContent + "|" + document.querySelector("#box-sev [data-f=meta]").textContent`); got != "Sev says|Stop|Streaming." {
				t.Errorf("sev, still answering, shows %q", got)
			}
			p.snap("streaming", "#box-sev")
			p.click("#box-sev [data-f=send]")
			p.wait("sev stopped", `document.querySelector("#box-sev [data-f=meta]").textContent === "Stopped." && document.querySelector("#box-sev [data-f=answer]").textContent === "Sev says"`, 5*time.Second)
			p.pick("apr")
			if got := eval[string](p, "apr", `document.querySelector("#box-apr_prompt").value + "|" + document.querySelector("#box-apr [data-f=answer]").textContent + "|" + document.querySelector("#box-apr [data-f=meta]").textContent.split(",")[0]`); got != "First|Apr says hello.|21 prompt and 11 completion tokens" {
				t.Errorf("apr, which answered out of view, shows %q", got)
			}
			p.pick("warden")
			if got := eval[string](p, "the draft", `document.querySelector("#box-warden_prompt").value`); got != draft {
				t.Errorf("the draft became %q", got)
			}
			p.finish(&site{port: f.port})
		})
	}
}

// TestBoxListWithoutKey: without a key Try it is one way to get one, and no form. A key that arrives in the
// address of the open page brings the form.
func TestBoxListWithoutKey(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	p := newTab(t, viewport{name: "list-key", width: 1440, height: 900, scale: 1})
	p.openList(f, "#sev", 15)
	const ways = `[...document.querySelectorAll('#cards a[href="/#get-an-api-key"], #compute-you-can-use .lede a, #cards [data-f=send], #cards textarea')].filter((e) => e.checkVisibility()).map((e) => e.textContent.trim())`
	p.same("ways to try it without a key", ways, "Get an API key")
	p.snap("without", "#box-sev")
	p.do("a key arrives", chromedp.Evaluate[chromedp.Void](`void (location.hash = `+jsString(listKey)+`)`))
	p.wait("the form", `document.querySelector("#box-sev [data-f=send]").checkVisibility() && document.querySelector("#key-held").checkVisibility()`, 5*time.Second)
	p.same("the way to a key is gone", `[...document.querySelectorAll('#cards a[href="/#get-an-api-key"]')].filter((e) => e.checkVisibility()).map((e) => e.textContent)`)
	p.snap("with", "#box-sev")
	p.finish(&site{port: f.port})
}

// TestBoxListKeyboard: the list is one stop of Tab. Arrows, Home and End move in it, Enter picks, and the next
// Tab goes into the card. The focus holds through refreshes, also when its box leaves.
func TestBoxListKeyboard(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	p := newTab(t, viewport{name: "list-keys", width: 1440, height: 900, scale: 1})
	p.openList(f, "", 15)
	rows := eval[[]string](p, "the rows", rowsShown)
	if got := eval[int](p, "stops of Tab in the list", `document.querySelectorAll('#cards-rows .row[tabindex="0"]').length + document.querySelectorAll("#cards-rows .row:not([tabindex])").length`); got != 1 {
		t.Errorf("Tab stops at %d rows, want 1", got)
	}
	eval[bool](p, "the last head", `(document.querySelector("#cards-heads button:last-child").focus(), true)`)
	at := func(what, key, want string) {
		t.Helper()
		p.do(what, chromedp.KeyEvent(key))
		if got := eval[string](p, what, focusedBox); got != want {
			t.Errorf("%s goes to %q, want %q", what, got, want)
		}
	}
	at("Tab", kb.Tab, rows[0])
	at("Down", kb.ArrowDown, rows[1])
	at("Down", kb.ArrowDown, rows[2])
	at("Up", kb.ArrowUp, rows[1])
	at("End", kb.End, rows[14])
	at("Down at the end", kb.ArrowDown, rows[14])
	at("Home", kb.Home, rows[0])
	at("Down", kb.ArrowDown, rows[1])
	p.same("the card before Enter", cardsShown, rows[0])
	at("Enter", kb.Enter, rows[1])
	p.same("the card after Enter", cardsShown, rows[1])
	p.do("Tab", chromedp.KeyEvent(kb.Tab))
	if got := eval[string](p, "into the card", `document.activeElement.closest(".card")?.id || document.activeElement.className`); got != "box-"+rows[1] {
		t.Errorf("Tab after Enter goes to %q, want the card of %s", got, rows[1])
	}
	eval[bool](p, "back to a row", `(document.querySelector('`+rowOf(rows[4])+`').focus(), true)`)
	f.setCard(rows[4], map[string]any{"status": "offline"})
	p.wait("the row offline", `document.querySelector('`+rowOf(rows[4])+` .row-busy').textContent.includes("Offline")`, 10*time.Second)
	if got := eval[[]string](p, "the order under a hand", rowsShown); !slices.Equal(got, rows) || eval[string](p, "the focus", focusedBox) != rows[4] {
		t.Errorf("a refresh moved the rows while the focus is in the list, or the focus: %q", got)
	}
	f.mu.Lock()
	f.boxes = slices.DeleteFunc(slices.Clone(f.boxes), func(b standIn) bool { return b.name == rows[4] || b.name == rows[1] })
	f.mu.Unlock()
	p.wait("two boxes gone", `document.querySelectorAll("#cards-rows > li").length === 13`, 10*time.Second)
	if got := eval[bool](p, "the focus", `!!document.activeElement.closest("#cards-rows > li")`); !got {
		t.Error("the focus fell out of the list when its box left")
	}
	p.same("a card for the one that left", cardsShown, rows[0])
	p.wait("the words for it", `document.querySelector("#announce").textContent.includes("has left the list.")`, 3*time.Second)
	p.finish(&site{port: f.port})
}

// TestBoxListPhone: on a phone the page opens with the list alone. A press opens the card right under its row and
// closes the one before, the row stays where the finger is or comes to the top, and a second press closes it.
func TestBoxListPhone(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	for _, w := range []int64{390, 320} {
		vp := viewport{name: fmt.Sprintf("list-phone-%d", w), width: w, height: 844, scale: 1, mobile: true}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.openList(f, "", 15)
			p.same("no card at first", cardsShown)
			height := eval[int](p, "the page", `document.documentElement.scrollHeight`)
			t.Logf("the page is %d px long", height)
			if height > 11000 {
				t.Errorf("the page is %d px long, want 11000 at most", height)
			}
			const under = `((b) => { const li = document.querySelector('#cards-rows > li[data-box="' + b + '"]'), r = li.querySelector(".row").getBoundingClientRect(), c = document.querySelector("#box-" + b).getBoundingClientRect();
				return Math.abs(c.top - r.bottom) < 4 && r.top >= -1 && c.top < innerHeight * 0.6; })`
			for _, box := range []string{"dread-pirate-roberts", "sev", "rocky"} {
				p.click(rowOf(box))
				p.wait("the card of "+box+" under its row", under+`("`+box+`")`, 5*time.Second)
				p.same("one card", cardsShown, box)
				p.same("the open row", `[...document.querySelectorAll('#cards-rows [aria-expanded="true"]')].map((r) => r.parentElement.dataset.box)`, box)
			}
			for _, fault := range eval[[]string](p, "faults", pageFaults) {
				t.Error(fault)
			}
			p.snap("open", "")
			p.click(rowOf("rocky"))
			p.same("after a second press", cardsShown)
			p.pick("sev")
			p.do("a wide screen", chromedp.EmulateViewport(1440, 900))
			p.wait("the card beside the list", `document.querySelector("#cards-view").contains(document.querySelector("#box-sev")) && document.querySelector("#box-sev").checkVisibility()`, 5*time.Second)
			p.do("a phone again", chromedp.EmulateViewport(w, 844))
			p.wait("the card under its row", `document.querySelector('#cards-rows > li[data-box="sev"]').contains(document.querySelector("#box-sev"))`, 5*time.Second)
			p.finish(&site{port: f.port})
		})
	}
}

// TestBoxListHundred: a hundred computers stay within reach. The list scrolls in its own frame beside the card,
// a search or a tab makes it short, its heads sort it, and a refresh costs the page little.
func TestBoxListHundred(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.mu.Lock()
	for i := range 85 {
		name := fmt.Sprintf("garage-%02d", i)
		f.boxes = append(f.boxes, standIn{name, "Burnaby"})
		f.cardOf[name] = map[string]any{"display_name": fmt.Sprintf("Garage %02d", i), "in_flight": 0, "queue": 0, "status": map[bool]string{true: "online", false: "offline"}[i%2 == 0]}
	}
	f.cardOf["garage-41"]["models"] = []any{map[string]any{"name": "rare-model:30b"}}
	f.cardOf["garage-42"]["queue"] = 9
	f.mu.Unlock()
	for _, vp := range []viewport{
		{name: "list-hundred-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "list-hundred-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.openList(f, "", 100)
			if !vp.mobile {
				if got := eval[float64](p, "the window", `document.querySelector("#compute-you-can-use").getBoundingClientRect().height`); got > 1300 {
					t.Errorf("with a hundred boxes the window is %.0f px high", got)
				}
				if !eval[bool](p, "the list scrolls", `((l) => l.scrollHeight > l.clientHeight + 100)(document.querySelector("#cards-rows"))`) {
					t.Error("the list does not scroll in its frame")
				}
			}
			if got := eval[string](p, "the tabs", `document.querySelector("#cards-tabs").textContent.replace(/\s+/g, " ").trim()`); got != "All 100 Online 53 Offline 47" {
				t.Errorf("the tabs say %q", got)
			}
			search := func(words string) {
				t.Helper()
				p.do("search "+words, chromedp.Evaluate[chromedp.Void](`(() => { const s = document.querySelector("#cards-find"); s.value = `+jsString(words)+`; s.dispatchEvent(new Event("input", { bubbles: true })); })()`))
			}
			search("rare-model")
			p.same("a model", rowsShown, "garage-41")
			p.wait("the count, spoken", `document.querySelector("#cards-found").textContent === "Showing 1 of 100 boxes."`, 3*time.Second)
			search("garage 7 burnaby")
			if got := eval[[]string](p, "two words", rowsShown); len(got) != 17 {
				t.Errorf("a search for two words finds %d boxes, want 17: %q", len(got), got)
			}
			search("nobody at all")
			p.same("no match", rowsShown)
			if !eval[bool](p, "the words for it", `document.querySelector("#cards-none").checkVisibility()`) {
				t.Error("a search without a match says so nowhere")
			}
			p.click("#cards-none button")
			if got := eval[[]string](p, "all of them", rowsShown); len(got) != 100 {
				t.Errorf("Show all boxes shows %d", len(got))
			}
			p.click(`#cards-tabs [data-show="offline"]`)
			if got := eval[[]string](p, "offline", rowsShown); len(got) != 47 {
				t.Errorf("Offline shows %d boxes, want 47", len(got))
			}
			p.click(`#cards-tabs [data-show="all"]`)
			start := eval[[]string](p, "the order", rowsShown)
			p.click(`#cards-heads [data-sort="busy"]`)
			if got := eval[[]string](p, "by queue", rowsShown); got[0] != "garage-42" {
				t.Errorf("the busiest first gives %q", got[:3])
			}
			p.click(`#cards-heads [data-sort="busy"]`)
			if got := eval[[]string](p, "a second press", rowsShown); !slices.Equal(got, start) {
				t.Error("a second press on a head does not bring back online first")
			}
			p.click(rowOf("garage-42"))
			p.wait("its card", `document.querySelector("#box-garage-42").checkVisibility()`, 5*time.Second)
			if long := run(p, "the longest task in five seconds", chromedp.Evaluate[float64](`new Promise((done) => { let most = 0;
				const seen = new PerformanceObserver((l) => l.getEntries().forEach((e) => { most = Math.max(most, e.duration); }));
				seen.observe({ entryTypes: ["longtask"] });
				setTimeout(() => { seen.disconnect(); done(most); }, 5000); })`, chromedp.EvalAwaitPromise)); long > 200 {
				t.Errorf("a refresh with a hundred boxes takes %.0f ms", long)
			}
			p.snap("list", "")
			p.finish(&site{port: f.port})
		})
	}
}

// asTheGatewayLists puts the boxes in the order of /api/boxes, online ones first and then by name, with eight of
// the fifteen online as on the evening of 28 December 2026.
func (f *fakeAPI) asTheGatewayLists() {
	f.mu.Lock()
	defer f.mu.Unlock()
	awake := []string{"apr", "dread-pirate-roberts", "kk-macbook", "krugpalace", "sev", "sev-mac-mini", "treeislandai", "warden"}
	for _, b := range f.boxes {
		card := maps.Clone(f.cardOf[b.name])
		card["status"] = map[bool]string{true: "online", false: "offline"}[slices.Contains(awake, b.name)]
		f.cardOf[b.name] = card
	}
	slices.SortFunc(f.boxes, func(a, b standIn) int {
		if x, y := slices.Contains(awake, a.name), slices.Contains(awake, b.name); x != y {
			return map[bool]int{true: -1, false: 1}[x]
		}
		return strings.Compare(a.name, b.name)
	})
}

// TestBoxListHoldsOpenCard: on a phone the card that somebody reads stays where it is on the screen when its box
// goes offline and the gateway lists it further down, or under the tab Online. The order follows once it is shut.
func TestBoxListHoldsOpenCard(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.asTheGatewayLists()
	p := newTab(t, viewport{name: "list-holds", width: 390, height: 844, scale: 1, mobile: true})
	p.openList(f, "#dread-pirate-roberts", 15)
	p.wait("its card", cardInSight("dread-pirate-roberts"), 5*time.Second)
	eval[bool](p, "the tab Online, with no pointer left over the list", `(document.querySelector('#cards-tabs [data-show="online"]').click(), true)`)
	eval[bool](p, "read on", `(document.querySelector("#box-dread-pirate-roberts").scrollIntoView({ behavior: "instant" }), scrollBy({ top: 300, behavior: "instant" }), true)`)
	const top = `Math.round(document.querySelector("#box-dread-pirate-roberts").getBoundingClientRect().top)`
	before := eval[int](p, "where the card stands", top)
	f.setCard("dread-pirate-roberts", map[string]any{"status": "offline"})
	f.mu.Lock()
	f.boxes = append(slices.Delete(slices.Clone(f.boxes), 1, 2), f.boxes[1])
	f.mu.Unlock()
	p.wait("the row offline", `document.querySelector('`+rowOf("dread-pirate-roberts")+` .row-busy').textContent.includes("Offline")`, 10*time.Second)
	p.same("the card in view", cardsShown, "dread-pirate-roberts")
	if got := eval[int](p, "where the card stands", top); got < before-1 || got > before+1 { // a row is not a whole number of px high
		t.Errorf("the card that somebody reads moved from %d to %d px", before, got)
	}
	eval[bool](p, "shut it", `(document.querySelector('`+rowOf("dread-pirate-roberts")+`').click(), true)`)
	p.wait("the order of the gateway", `!`+rowsShown+`.includes("dread-pirate-roberts")`, 10*time.Second)
	p.finish(&site{port: f.port})
}

// TestBoxListLeft: when the box in view leaves the network, the page says so where people see it, until they pick
// another one.
func TestBoxListLeft(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "list-left-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "list-left-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			f := startControlRoom(t)
			p := newTab(t, vp)
			p.openList(f, "", 15)
			p.pick("krugpalace")
			f.mu.Lock()
			f.boxes = slices.DeleteFunc(slices.Clone(f.boxes), func(b standIn) bool { return b.name == "krugpalace" })
			f.mu.Unlock()
			p.wait("it is gone", `document.querySelectorAll("#cards-rows > li").length === 14`, 10*time.Second)
			const note = `[...document.querySelectorAll("#cards-left")].filter((e) => e.checkVisibility()).map((e) => e.textContent)`
			p.same("the words for it", note, "\u2068RTX 3090\u2069 has left the list.")
			p.snap("left", "#compute-you-can-use")
			p.pick("sev-mac-mini")
			p.same("after another one is picked", note)
			p.finish(&site{port: f.port})
		})
	}
}

// TestBoxListHardware: a row says what the models of a box run on, and how much memory that has: a graphics card's
// own, or a Mac's. The memory of the computer beside a graphics card stays on its card, where it has its name.
func TestBoxListHardware(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	for box, hw := range map[string]map[string]any{
		"krugpalace":   {"chip": "13th Gen Intel(R) Core(TM) i7-13700", "gpu": "NVIDIA GeForce RTX 3090 (24 GB)", "memory_gb": 31, "os": "Linux"},
		"warden":       {"chip": "AMD Ryzen Threadripper PRO 3945WX 12-Cores", "gpu": "2\u00d7 Tesla V100-SXM2-16GB (16 GB), Quadro M2000 (4 GB)", "memory_gb": 63, "os": "Linux"},
		"astrophage":   {"chip": "12th Gen Intel(R) Core(TM) i5-12600KF", "gpu": "", "memory_gb": 31, "os": "Linux"},
		"treeislandai": {"chip": "AMD Ryzen 9", "gpu": "NVIDIA GeForce RTX 5090", "memory_gb": 128, "os": "Linux"},
		"rocky":        {},
	} {
		f.setCard(box, map[string]any{"hardware": hw})
	}
	p := newTab(t, viewport{name: "list-hardware", width: 1440, height: 900, scale: 1})
	p.openList(f, "", 15)
	for box, want := range map[string]string{
		"krugpalace":   "RTX 3090|24 GB VRAM",
		"warden":       "2\u00d7 Tesla V100-SXM2-16GB, Quadro M2000|36 GB VRAM",
		"astrophage":   "Intel Core i5-12600KF|31 GB memory",
		"treeislandai": "RTX 5090|",
		"sev":          "Apple M4 Pro|48 GB memory",
		"rocky":        "Not reported|",
	} {
		if got := eval[string](p, box, `((r) => r.querySelector("bdi").textContent + "|" + (r.querySelector("small")?.textContent || ""))(document.querySelector('`+rowOf(box)+` .row-hw'))`); got != want {
			t.Errorf("the row of %s says %q, want %q", box, got, want)
		}
	}
	p.click(`#cards-heads [data-sort="hardware"]`)
	if got := eval[[]string](p, "by hardware", rowsShown); got[14] != "rocky" {
		t.Errorf("a box that reports no hardware stands before others: %q", got)
	}
	p.finish(&site{port: f.port})
}

// TestBoxListFits: a busy box and the marks of a card keep inside their edges on every width.
func TestBoxListFits(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.setCard("sev", map[string]any{"slots": 16, "in_flight": 16, "queue": 128})
	for _, w := range []int64{320, 390, 768, 1024, 1366, 1440, 1920} {
		vp := viewport{name: fmt.Sprintf("list-fits-%d", w), width: w, height: 900, scale: 1, mobile: w < 700}
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.openList(f, "#sev", 15)
			p.same("words that reach past an edge", `(() => {
				const past = (list, edge, room) => [...document.querySelectorAll(list)].filter((e) => e.checkVisibility()).filter((e) => { const r = document.createRange(); r.selectNodeContents(e);
					return r.getBoundingClientRect().right > e.closest(edge).getBoundingClientRect().right - room; }).map((e) => e.textContent);
				return past('#cards-rows .row :is(.mark, small, b)', ".row", 6).concat(past("#box-sev .src", ".facts, .card-head", 6));
			})()`)
			p.finish(&site{port: f.port})
		})
	}
}

// TestBoxListAway: while the gateway has given no list yet, the page says that it keeps trying.
func TestBoxListAway(t *testing.T) {
	skipWithoutBrowser(t)
	f := startControlRoom(t)
	f.mu.Lock()
	f.away = []string{"/api/boxes"}
	f.mu.Unlock()
	p := newTab(t, viewport{name: "list-away", width: 1440, height: 900, scale: 1})
	p.do("open the dashboard", chromedp.Navigate(f.origin()+"/dashboard"))
	const says = `[...document.querySelectorAll("#cards-error, #cards-wait")].filter((e) => e.checkVisibility()).map((e) => e.textContent)`
	p.wait("the error", says+`[0]?.startsWith("Cannot reach the server.")`, 10*time.Second)
	p.same("before the first list", says, "Cannot reach the server. The page keeps trying.")
	f.mu.Lock()
	f.away = nil
	f.mu.Unlock()
	p.wait("the list", `document.querySelectorAll("#cards-rows > li").length === 15`, 10*time.Second)
	f.mu.Lock()
	f.away = []string{"/api/boxes"}
	f.mu.Unlock()
	p.wait("the error again", says+`.length === 1`, 10*time.Second)
	p.same("with a list on the page", says, "Cannot reach the server. This list may be out of date.")
} // finish would report the reads that failed, which this test asks for
