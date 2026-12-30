package browser

// BrowserNode.exe in the frame: the first press, the wait for a model, what the page says when a share is
// refused or ends, and the row of lit windows, one for each shared tab.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestBrowserNode' ./test/browser/

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/past5/communitytokens.org/internal/store"
)

// limes are the buttons in lime: what the page asks for next.
const limes = `[...document.querySelectorAll("main .btn.go:not(:disabled)")].filter((b) => b.checkVisibility()).map((b) => b.id).join()`

// doneSteps are the steps with a lime number.
const doneSteps = `[...document.querySelectorAll(".step.done")].map((s) => s.id).join()`

const chosenModel = `document.querySelector('[name="bn-model"]:checked').value`

// fits checks the page as it stands now on a phone, a tablet and a laptop, and takes a picture of each.
func (p *nodePage) fits(state string) {
	p.t.Helper()
	for _, size := range [][2]int64{{320, 640}, {390, 844}, {1024, 768}, {1920, 1080}, {1440, 900}} {
		p.do("another screen", chromedp.EmulateViewport(size[0], size[1]))
		for _, f := range eval[[]string](p.tab, "faults", pageFaults) {
			p.t.Errorf("%s at %d px: %s", state, size[0], f)
		}
		p.snap(fmt.Sprintf("%s-%d", state, size[0]), "")
	}
}

// want waits until expr is want.
func (p *nodePage) want(what, expr, want string) {
	p.t.Helper()
	p.wait(what, `String(`+expr+`) === `+jsString(want), 10*time.Second)
}

// TestBrowserNodeFirstPress: Load model stands in lime on the first screen, works as soon as the page has
// opened, and is the only button in lime. WebLLM, which weighs several megabytes, comes with that press.
func TestBrowserNodeFirstPress(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	for _, vp := range []viewport{
		{name: "first-press-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "first-press-1024", width: 1024, height: 768, scale: 1},
		{name: "first-press-1440", width: 1440, height: 900, scale: 1},
		{name: "first-press-1920", width: 1920, height: 1080, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openShowcase(p, s.origin+"/browser-node")
			p.wait("Load model ready", limes+` === "bn-load"`, 10*time.Second)
			if gap := eval[float64](p, "the room under Load model", `document.querySelector("nav.task").getBoundingClientRect().top - document.querySelector("#bn-load").getBoundingClientRect().bottom`); gap < 8 {
				t.Errorf("Load model ends %.0f px above the taskbar", gap)
			}
			if eval[bool](p, "WebLLM", `performance.getEntriesByType("resource").some((r) => r.name.endsWith("/vendor/web-llm.js"))`) {
				t.Error("the page fetches WebLLM before anybody presses Load model")
			}
			p.snap("first", "")
			p.finish(s)
		})
	}
}

// TestBrowserNodePicksForTheCPU: in a browser without WebGPU the first press loads a model that runs there.
// Somebody who chooses another one hears why it cannot run.
func TestBrowserNodePicksForTheCPU(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := &nodePage{tab: newTab(t, viewport{name: "tab-cpu", width: 1440, height: 900, scale: 1}), s: s}
	defer p.finish(s)
	p.before(`Object.defineProperty(navigator, "gpu", { configurable: true, value: undefined });`)
	openShowcase(p.tab, s.origin+"/browser-node")
	p.contains("#cap-webgpu", "Unavailable in this browser")
	p.want("the choice", chosenModel, "stories15M-wasm")
	p.contains("#bn-load-note", "WebGPU is unavailable here, so a small model for the CPU is chosen. The first load downloads ~61 MB.")
	if !eval[bool](p.tab, "the choice in sight", `(() => { const l = document.querySelector(".models").getBoundingClientRect(), r = document.querySelector(".row:has(:checked)").getBoundingClientRect(); return r.top >= l.top && r.bottom <= l.bottom; })()`) {
		t.Error("the list does not show the model that is chosen")
	}
	if y := eval[float64](p.tab, "the page's scroll", `scrollY`); y != 0 {
		t.Errorf("the choice scrolled the page by %.0f px", y)
	}
	p.startLoad(webLLMModel)
	p.contains("#bn-load-note", "The first load downloads "+eval[string](p.tab, "what the row says", `document.querySelector(".row:has(:checked) .first").textContent`)+". The model comes from Hugging Face")
	p.contains("#bn-load-status", "This browser cannot use the graphics chip here (WebGPU).")
	p.want("the error colour", `document.getElementById("bn-load-status").classList.contains("error")`, "true")
}

// TestBrowserNodeSlowAnswers: a browser may take long to answer for its GPU or for its own model, or never do it.
// The page then says so and chooses the model that needs neither, and an answer that comes later still counts.
func TestBrowserNodeSlowAnswers(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := &nodePage{tab: newTab(t, viewport{name: "tab-slow", width: 1440, height: 900, scale: 1}), s: s}
	defer p.finish(s)
	p.before(`
		Object.defineProperty(navigator, "gpu", { configurable: true, value: { requestAdapter: () => new Promise((ok) => { window.gpuAnswers = ok; }) } });
		window.LanguageModel = class { static availability() { return new Promise((ok) => { window.modelAnswers = ok; }); } };`)
	openShowcase(p.tab, s.origin+"/browser-node")
	const asked = "The browser has not answered yet"
	p.want("the GPU", `document.getElementById("cap-webgpu").textContent`, "Checking...")
	p.wait("the end of the page's patience", `["cap-webgpu", "cap-builtin"].every((id) => document.getElementById(id).textContent === "`+asked+`")`, 15*time.Second)
	p.want("the choice", chosenModel, "stories15M-wasm")
	p.js("both answer", `(gpuAnswers({ info: { vendor: "late" } }), modelAnswers("available"))`)
	p.contains("#cap-webgpu", "late (WebGPU)")
	p.contains("#cap-builtin", "LanguageModel (available)")
	p.want("the choice, left as it is", chosenModel, "stories15M-wasm")
}

// TestBrowserNodeModelList: the models are one choice, which the arrow keys walk through, over the ends of
// its three groups too.
func TestBrowserNodeModelList(t *testing.T) {
	p := openNodePage(t, "tab-models")
	defer p.finish(p.s)
	p.want("the first choice", chosenModel, webLLMModel)
	p.want("the models", `document.querySelectorAll('#bn-model [name="bn-model"]').length`, "17")
	p.js("focus the list", `document.querySelector('[name="bn-model"]:checked').focus()`)
	for range 5 {
		p.do("arrow down", chromedp.KeyEvent(kb.ArrowDown))
	}
	p.want("five further", chosenModel, "gemma-4-E2B-it-q4f16_1-MLC")
	if !eval[bool](p.tab, "the row in sight", `(() => { const l = document.querySelector(".models").getBoundingClientRect(), r = document.activeElement.closest(".row").getBoundingClientRect(); return r.top >= l.top && r.bottom <= l.bottom; })()`) {
		t.Error("the chosen row is out of sight")
	}
	p.snap("arrow-keys", "")
	p.js("the last model", `document.querySelector('[value="local-bin-wasm"]').click()`)
	p.want("the fields for files", `document.getElementById("bn-local-files").checkVisibility()`, "true")
}

// slowLoad is a load as WebLLM reports it, one report for each call of stubNext.
const slowLoad = `window.stubReports = [
	{ progress: 0, timeElapsed: 0, text: "Start to fetch params" },
	{ progress: 0.45, timeElapsed: 12, text: "Fetching param cache[3/11]: 120MB fetched. 45% completed, 12 secs elapsed. It can take a while when we first visit this page to populate the cache. Later refreshes will become faster." },
	{ progress: 0.5, timeElapsed: 1, text: "Loading model from cache[6/11]: 253MB loaded. 50% completed, 1 secs elapsed." },
	{ progress: 0.15, timeElapsed: 1, text: "Loading GPU shader modules[12/80]: 15% completed, 1 secs elapsed." },
	{ progress: 1, timeElapsed: 1, text: "Some new words of the engine" },
];`

// TestBrowserNodeWait: while a model loads the page says what loads, how much of it and for how long, in the
// engine's own figures, and one line afterwards says how long it took. The next button turns lime at each step.
func TestBrowserNodeWait(t *testing.T) {
	p := openNodePage(t, "tab-wait")
	defer p.finish(p.s)
	const now, size = `document.getElementById("bn-wait-now").textContent`, `document.getElementById("bn-wait-size").textContent`
	const bar = `(() => { const b = document.getElementById("bn-bar"); return b.position < 0 ? "none" : Math.round(b.value * 100); })()`
	const swapped = `["bn-wait", "bn-model"].map((id) => document.getElementById(id).checkVisibility()).join()`
	const lit = `document.getElementById("bn-pc").classList.contains("lit")`
	next := func() {
		t.Helper()
		p.js("the next report", `stubNext()`)
	}
	p.js("a slow load", slowLoad)
	p.startLoad(webLLMModel)
	p.contains("#bn-load-status", "Initializing WebGPU + WebAssembly for "+webLLMModel+"...")
	p.want("the wait in place of the list", swapped, "true,false")
	p.want("the start", now, "Fetching the model's files")
	next()
	p.want("the download", now, "Downloading the model, part 3 of 11")
	p.want("its size", size, "120 MB, 45%")
	p.want("the bar", bar, "45")
	p.wait("the time", `/^[1-9]\d* s$/.test(document.getElementById("bn-wait-time").textContent)`, 5*time.Second)
	p.want("the buttons", `["bn-load", "bn-test-run", "bn-share-start"].map((id) => document.getElementById(id).disabled).join() + " " + `+limes, "true,true,true ")
	if got := p.text("#bn-load-status"); strings.Contains(got, "120") {
		t.Errorf("a screen reader hears each step of the download: %q", got)
	}
	p.fits("download")
	next()
	p.want("the GPU", now, "Moving the model onto the GPU, part 6 of 11")
	p.want("its size", size, "253 MB, 50%")
	next()
	p.want("the programs", now, "Building the GPU's programs, 12 of 80")
	p.want("a size that the engine did not give", size, "15%")
	next()
	p.want("words that the page does not know", now, "Some new words of the engine")
	next()
	p.contains("#bn-load-status", "Ready: "+webLLMModel+" (WebGPU + WebAssembly (WebLLM)).")
	p.wait("the receipt", `/^Loaded in \d+\.\d s: 253 MB of model files\. /.test(document.getElementById("bn-load-took").textContent)`, 3*time.Second)
	p.want("the list back", swapped, "false,true")
	p.contains("#cap-wasm", "Verified (WASM + WebLLM ready)")
	p.want("the first step", doneSteps, "bn-load-step")
	p.want("the lime button", limes, "bn-test-run")
	p.want("the computer on the sill", lit, "true")
	p.contains("#bn-test-out", "Press Run locally")
	p.fits("ready")

	p.click("#bn-test-run")
	p.contains("#bn-test-out", "WebLLM answer.")
	p.want("two steps", doneSteps, "bn-load-step,bn-test-step")
	p.want("the lime button", limes, "bn-share-start")
	p.typeInto("#bn-share-key", p.ownerKey)
	tabID := p.share()
	p.want("three steps", doneSteps, "bn-load-step,bn-test-step,bn-share-step")
	p.want("no button left", limes, "")
	p.want("the address in a piece of its own", `document.querySelector("#bn-endpoint-line code").textContent.endsWith("/api/browser-nodes/`+tabID+`/v1")`, "true")
	p.fits("live")

	p.js("a load that fails", `window.stubReports = null; window.stubLoadFails = true;`)
	p.startLoad(webLLMModel)
	p.contains("#bn-load-status", "stub load failed")
	p.want("the steps after a failed load", doneSteps, "")
	p.want("the lime button", limes, "bn-load")
	p.want("the computer on the sill", lit, "false")
	p.want("the console after a failed load", `document.getElementById("bn-test-out").textContent`, "WebLLM answer.")
	p.want("the receipt of the last load", `document.getElementById("bn-load-took").textContent`, "")
}

// TestBrowserNodeKeepsTheOldModel: a model for the CPU goes on working when the next one fails to load, and
// the page says so beside the fault.
func TestBrowserNodeKeepsTheOldModel(t *testing.T) {
	p := openNodePage(t, "tab-old-model")
	defer p.finish(p.s)
	p.pickFiles(tinyLlama())
	p.load("local-bin-wasm")
	p.js("the next load fails", `window.stubLoadFails = true`)
	p.startLoad(webLLMModel)
	p.contains("#bn-load-status", "stub load failed. tiny-wasm is still loaded.")
	p.want("the first step", doneSteps, "bn-load-step")
	p.click("#bn-test-run")
	p.contains("#bn-log", "Local test")
}

// TestBrowserNodeShareSays: a share without a key, one that the gateway refuses and one that ends from the
// other side each say why, and the page goes back to where a share can begin.
func TestBrowserNodeShareSays(t *testing.T) {
	p := openNodePage(t, "tab-refused")
	defer p.finish(p.s)
	p.expect("/api/browser-nodes/session", 403)
	const state = `[document.getElementById("bn-share-start").disabled, ...["bn-share-start", "bn-share-stop", "bn-endpoint-line"].map((id) => document.getElementById(id).checkVisibility()), document.getElementById("bn-share-pill").textContent].join()`
	const idle = "false,true,false,false,LOCAL ONLY"
	p.load(webLLMModel)

	p.click("#bn-share-start")
	p.contains("#bn-share-status", "Paste your vouched key first, or a box's owner key.")
	p.want("the focus", `document.activeElement.id`, "bn-share-key")
	p.want("the buttons", state, idle)

	key, _ := issueTestKey(t, p.s.origin, "Without a vouch")
	p.typeInto("#bn-share-key", key)
	p.click("#bn-share-start")
	p.contains("#bn-share-status", "This key has no vouch yet. Ask somebody who shares a box to vouch for it, or use a box's owner key.")
	p.want("the error colour", `document.getElementById("bn-share-status").classList.contains("error")`, "true")
	p.want("the buttons", state, idle)
	p.fits("refused")

	p.js("another key", `document.getElementById("bn-share-key").value = ""`)
	p.typeInto("#bn-share-key", p.ownerKey)
	p.share()
	_, leave := connectStubBrowserTab(t, p.s.origin, p.ownerKey, "Newer tab", "stub-model")
	defer leave()
	p.contains("#bn-share-status", "This tab is no longer shared (replaced by newer tab). Press Share this tab to share it again.")
	p.want("the buttons", state, idle)
}

// TestBrowserNodeBusyTab: while the tab answers a call, a press on Run locally says so.
func TestBrowserNodeBusyTab(t *testing.T) {
	p := openNodePage(t, "tab-busy")
	defer p.finish(p.s)
	p.load(webLLMModel)
	p.typeInto("#bn-share-key", p.ownerKey)
	tabID := p.share()
	p.js("answer without end", `window.stubEndless = true`)
	resp := p.call(t.Context(), tabID, strings.Replace(chatHi, "{", `{"stream":true,`, 1))
	defer func() { _ = resp.Body.Close() }()
	p.contains("#bn-pool-list", "BUSY (1/1)")
	p.click("#bn-test-run")
	p.contains("#bn-test-out", "This tab is answering a call. Try again when it ends.")
	p.js("answer to the end", `window.stubEndless = false`)
	p.contains("#bn-log", "Served call")
}

// TestBrowserNodeWindows: each shared tab is a lit window of the house with a card. A refresh keeps the cards,
// so a selection in one and the room behind a name last. A tab that leaves takes its window along, one's own
// is marked, and a list that has failed to refresh twice says since when.
func TestBrowserNodeWindows(t *testing.T) {
	p := openNodePage(t, "tab-windows")
	defer p.finish(p.s)
	other, otherID := issueTestKey(t, p.s.origin, "Another")
	if err := p.s.st.AddVouch(t.Context(), store.VouchSubjectKey, otherID, box, time.Now()); err != nil {
		t.Fatal(err)
	}
	const cards = `[...document.querySelectorAll("#bn-pool-list > li:not(.dark)")]`
	const ids = cards + `.map((c) => c.dataset.tab).join()`
	const dark = `[...document.querySelectorAll("#bn-pool-list > .dark .room")].filter((r) => r.checkVisibility()).length`
	p.want("dark windows with nobody there", dark, "3")
	p.want("a computer asleep in each of them", `[...document.querySelectorAll("#bn-pool-list > .dark .room")].filter((r) => r.checkVisibility()).every((r) => r.querySelector("img[src*=asleep]"))`, "true")

	const odd = "\u202eodd <b>name</b>"
	otherTab, leave := connectStubBrowserTab(t, p.s.origin, other, odd, "stub-model")
	p.load(webLLMModel)
	p.typeInto("#bn-share-key", p.ownerKey)
	p.typeInto("#bn-display-name", "Spare Laptop Tab")
	own := p.share()
	p.want("two lit windows", ids, otherTab+","+own)
	p.want("a dark one beside them", dark, "1")
	p.want("the name as it was typed", cards+`[0].querySelector("h3 bdi").textContent`, odd)
	p.want("one's own tab", cards+`.map((c) => !!c.querySelector(".own")).join()`, "false,true")
	p.contains("#bn-pool-list", "Calls served: 0")
	p.js("select a name", `(() => {
		window.kept = `+cards+`;
		window.rooms = kept.map((c) => c.dataset.room).join();
		getSelection().selectAllChildren(kept[0].querySelector("h3"));
	})()`)
	p.answer(own, chatHi)
	p.contains("#bn-pool-list", "Calls served: 1")
	p.want("the cards, the rooms and the selection after a refresh", `[`+cards+`.every((c, i) => c === kept[i]), `+cards+`.map((c) => c.dataset.room).join() === rooms, getSelection().toString().length > 3].join()`, "true,true,true")
	p.js("to the house", `document.getElementById("bn-live-window").scrollIntoView()`)
	p.fits("windows")

	leave()
	p.want("one window left", ids, own)

	p.js("a list that cannot be read", `(() => {
		const ask = window.fetch;
		window.fetch = (u, o) => String(u).endsWith("/api/browser-nodes") ? Promise.reject(new TypeError("offline")) : ask(u, o);
	})()`)
	p.wait("the age of the list", `/^The list has not refreshed since \d\d:\d\d\.$/.test(document.getElementById("bn-pool-stale").textContent)`, 20*time.Second)
	p.want("the last list", ids, own)
}

// TestBrowserNodeOddTabs: what strangers type stays in its place. A name that shows nothing gives way to the id,
// a long one breaks inside its card, and letters that turn the writing around leave the figure after them alone.
func TestBrowserNodeOddTabs(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := &nodePage{tab: newTab(t, viewport{name: "tab-odd", width: 390, height: 844, scale: 1, mobile: true}), s: s}
	defer p.finish(s)
	p.before(`(() => {
		const ask = window.fetch;
		const list = [{ id: "tab-blank", display_name: "\u200b \u2800\u3164" }, { id: "tab-long", display_name: "W".repeat(64), model: "m".repeat(64) }, { id: "tab-turned", display_name: "Turned", gpu: "\u202eGPU", calls_served: 1234 }];
		window.fetch = (u, o) => String(u).endsWith("/api/browser-nodes") ? Promise.resolve(new Response(JSON.stringify(list), { headers: { "Content-Type": "application/json" } })) : ask(u, o);
	})()`)
	openShowcase(p.tab, s.origin+"/browser-node")
	p.want("a picture before each name, as every title bar has", `[...document.querySelectorAll("#bn-pool-list .bar")].map((b) => b.firstElementChild.naturalWidth > 0 && b.firstElementChild.alt === "").join()`, "true,true,true")
	p.want("the names", `[...document.querySelectorAll("#bn-pool-list h3 bdi")].map((b) => b.textContent).join()`, "tab-blank,"+strings.Repeat("W", 64)+",Turned")
	p.want("the figure after a name that turns the writing", `(() => {
		const line = document.querySelector('[data-tab="tab-turned"] .pad p:last-child').firstChild, r = document.createRange();
		const x = (i) => { r.setStart(line, i); r.setEnd(line, i + 1); return r.getBoundingClientRect().left; };
		const at = line.data.indexOf("1,234");
		return at > 0 && x(at) < x(at + 2);
	})()`, "true")
	for _, f := range eval[[]string](p.tab, "faults", pageFaults) {
		t.Error(f)
	}
}

// TestBrowserNodeWithoutScripts: the page says that it needs a script, and shows no button that does nothing.
func TestBrowserNodeWithoutScripts(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "tab-no-scripts", width: 1440, height: 900, scale: 1})
	scriptsOff(p)
	p.do("open", chromedp.Navigate(s.origin+"/browser-node"))
	p.do("open the folds", chromedp.Evaluate[chromedp.Void](`document.querySelectorAll("#bn-setup-window details").forEach((d) => { d.open = true; })`))
	settles(p, "the models", `document.querySelectorAll('[name="bn-model"]').length === 17 && document.querySelector("#bn-model").checkVisibility()`)
	if !eval[bool](p, "the line", `document.querySelector("main").innerText.includes("BrowserNode.exe needs JavaScript.")`) {
		t.Error("the page does not say that it needs JavaScript")
	}
	if got := eval[string](p, "buttons that do nothing", `[...document.querySelectorAll("main button")].filter((b) => b.checkVisibility() && !b.disabled).map((b) => b.textContent.trim()).join()`); got != "" {
		t.Errorf("without scripts the page shows %q", got)
	}
	p.snap("page", "")
}

// TestBrowserNodeCountsADownload: the page counts the bytes of a model for the CPU as they come, against the
// length that the server gives, and says at the next load that the files came from the browser's own store.
func TestBrowserNodeCountsADownload(t *testing.T) {
	p := openNodePage(t, "tab-download")
	defer p.finish(p.s)
	weights, tokenizer := tinyLlama()
	weights = append(weights, make([]byte, 4<<20-len(weights))...) // the engine reads what it needs of the 4 MB
	p.js("a slow server", `(() => {
		const bytes = (b64) => Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
		const ask = window.fetch, weights = bytes("`+base64.StdEncoding.EncodeToString(weights)+`"), tokenizer = bytes("`+base64.StdEncoding.EncodeToString(tokenizer)+`");
		window.fetch = async (u, o) => {
			const file = String(u).endsWith("/stories15M.bin") ? weights : String(u).endsWith("/tokenizer.bin") ? tokenizer : null;
			if (!file) return ask(u, o);
			const half = file.length >> 1;
			const body = new ReadableStream({ async start(c) {
				c.enqueue(file.slice(0, half));
				if (file === weights) await new Promise((go) => { window.stubNext = go; });
				c.enqueue(file.slice(half));
				c.close();
			} });
			return new Response(body, { headers: { "content-length": String(file.length) } });
		};
	})()`)
	p.startLoad("stories15M-wasm")
	p.want("what loads", `document.getElementById("bn-wait-now").textContent`, "Downloading the model")
	p.wait("half of it", `/^3 MB, 50%$/.test(document.getElementById("bn-wait-size").textContent)`, 10*time.Second)
	p.want("the bar in place of the list", `document.getElementById("bn-bar").checkVisibility()`, "true")
	p.js("the other half", `stubNext()`)
	p.contains("#bn-load-status", "Ready: stories15M-wasm")
	p.contains("#bn-load-took", ": 5 MB of model files. This browser keeps them for the next time while it has room.")
	p.load("stories15M-wasm")
	p.contains("#bn-load-took", ": 5 MB of model files. They came from this browser's own store.")
	p.click("#bn-test-run")
	p.contains("#bn-log", "Local test")
}
