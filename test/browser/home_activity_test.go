package browser

// Recent activity beside the home page's map (ADR 0075).
//
//	CT_BROWSER=1 go test -v -count=1 -run TestHomeActivity ./test/browser/

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	activityLines  = `[...document.querySelectorAll("#home-events > li")].map((li) => li.querySelector("span").textContent + " | " + li.querySelector("time").textContent)`
	activityStatus = `document.querySelector("#home-events-status").textContent`
	activityQuiet  = `(() => { const q = document.querySelector("#home-quiet"); return q.getClientRects().length ? q.textContent : ""; })()`
	activitySpan   = `(() => { const s = document.querySelector("#home-events-span"); return s.getClientRects().length ? s.textContent : ""; })()`
	// A tab hidden and shown again reads at once, so a test need not wait ten seconds for each read.
	readNow = `[true, false].forEach((h) => {
		Object.defineProperty(document, "hidden", { get: () => h, configurable: true });
		document.dispatchEvent(new Event("visibilitychange"));
	})`
	// lit collects the boxes the map lights up from here on, each with what its screen does.
	watchLit = `(() => {
		window.lit = [];
		const on = new Set();
		new MutationObserver((all) => {
			for (const m of all) {
				if (!m.target.matches(".node")) continue;
				const box = m.target.dataset.box, now = m.target.classList.contains("flash");
				if (now && !on.has(box)) window.lit.push(box + " " + getComputedStyle(m.target.querySelector(".screen")).animationName);
				if (now) on.add(box); else on.delete(box);
			}
		}).observe(document.querySelector("#net-svg"), { subtree: true, attributes: true, attributeFilter: ["class"] });
	})()`
)

// homeEvent is an event of the stand-in journal, ago before now. A status of 0 makes no call of it.
func homeEvent(id int, ago time.Duration, kind, box string, status int, tokens ...int) map[string]any {
	e := map[string]any{"id": id, "ts": time.Now().UTC().Add(-ago).Format(time.RFC3339Nano), "kind": kind, "box": box, "location": ""}
	if kind == "call" {
		e["model"], e["status"], e["prompt_tokens"], e["completion_tokens"], e["tokens_per_second"] = "qwen2.5:0.5b", status, nil, nil, nil
		if len(tokens) == 2 {
			e["prompt_tokens"], e["completion_tokens"] = tokens[0], tokens[1]
		}
	}
	return e
}

func (f *fakeAPI) addEvents(es ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, es...)
}

func (f *fakeAPI) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.activityAsk)
}

// setAhead moves the clock of the stand-in's answers on by d, so a test need not wait for time to pass.
func (f *fakeAPI) setAhead(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ahead = d
}

// readPast has the page read on until it asks for what came after event id: by then it has taken in
// every event up to that one.
func (p *tab) readPast(f *fakeAPI, id int) {
	p.t.Helper()
	want := fmt.Sprintf("after=%d&limit=200", id)
	for range 100 {
		if got := f.asked(); len(got) > 0 && got[len(got)-1] == want {
			return
		}
		p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
		pause(p.t.Context(), 100*time.Millisecond)
	}
	p.t.Fatalf("the page never asked for %q: %q", want, f.asked())
}

func startActivityAPI(t *testing.T, events ...map[string]any) *fakeAPI {
	t.Helper()
	f := startHomeAPI(t)
	f.paged = true
	f.setGateways(vancouver())
	f.set(homeBoxes, events)
	return f
}

// TestHomeActivity: beside the map a gateway's own journal reads as a few lines, newest first, with how
// long ago each happened by the gateway's clock. Calls one box answered in the hour share a line, which
// counts them and the tokens their engine reported. A gateway restart, a drop that may yet end, a call
// no box answered, a test box and what is older than an hour stay out.
func TestHomeActivity(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	const tower, rtl = "strathcona-community-hub-tower-2", "القاهرة"
	for name, place := range map[string]string{"night-owl": "", "sevslaptop": "Vancouver", "souk-mini": rtl, tower: "", "test-hidden": ""} {
		enrollOverHTTPAt(t, s, name, place)
	}
	begun := time.Now()
	ago := func(minutes int) time.Time { return begun.Add(-time.Duration(minutes)*time.Minute - 5*time.Second) }
	conns := map[string]int64{}
	on := func(box string, at time.Time) {
		t.Helper()
		id, err := s.st.OpenConnection(t.Context(), box, at)
		if err != nil {
			t.Fatal(err)
		}
		conns[box] = id
	}
	off := func(box string, at time.Time) {
		t.Helper()
		if err := s.st.CloseConnection(t.Context(), conns[box], at); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	served := func(box string, at time.Time, status int, test bool, tokens ...int) {
		t.Helper()
		calls++
		u := store.Usage{ID: "u" + strconv.Itoa(calls), TS: at, Box: box, KeyID: "k1", Model: "qwen2.5:0.5b", Status: status, Test: test}
		if len(tokens) == 2 {
			u.PromptTokens, u.CompletionTokens = &tokens[0], &tokens[1]
		}
		if err := s.st.InsertUsage(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	on("night-owl", ago(180))
	on("souk-mini", ago(50))
	on(tower, ago(45))
	if err := s.st.CloseOpenConnections(t.Context(), ago(40)); err != nil { // the gateway starts again
		t.Fatal(err)
	}
	for _, box := range []string{"night-owl", "souk-mini", tower} {
		on(box, ago(40).Add(3*time.Second))
	}
	served("sevslaptop", ago(30), 200, false, 100, 50)
	off("souk-mini", ago(20))
	served("night-owl", ago(12), 200, false)
	served("sevslaptop", ago(10), 200, false)
	served("night-owl", ago(9), 503, false)
	served("sevslaptop", ago(8), 429, false)
	served("night-owl", ago(8), 499, false, 10, 3)
	served("sevslaptop", ago(5), 200, false, 200, 3000)
	served("test-hidden", ago(4), 200, false, 1, 1)
	served("sevslaptop", ago(3), 200, true, 1, 1)
	off(tower, begun.Add(-20*time.Second))

	want := []string{
		"sevslaptop answered 3 calls, 3,350 tokens reported for 2 of them | 5 min ago",
		"night-owl answered 1 call, tokens not reported | 12 min ago",
		"souk-mini · " + rtl + " went offline | 20 min ago",
		tower + " came online | 45 min ago",
		"souk-mini · " + rtl + " came online | 50 min ago",
	}
	for _, clock := range []string{"right", "three hours fast"} {
		t.Run(clock, func(t *testing.T) {
			p := newTab(t, viewport{name: "activity-words", width: 1440, height: 900, scale: 1})
			if clock != "right" {
				p.do("set the visitor's clock", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
					_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
						Source: `Date.now = ((now) => () => now() + 3 * 3600e3)(Date.now);`})
					return err
				}))
			}
			p.do("open the home page", chromedp.Navigate(s.origin+"/"))
			p.wait("the events", activityLines+`.length > 0`, 10*time.Second)
			if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, want) {
				t.Errorf("the panel reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if got := eval[string](p, "what the counts cover", activitySpan); got != "In the last hour" {
				t.Errorf("the counts are said to cover %q", got)
			}
			if got := eval[string](p, "the quiet line", activityQuiet) + eval[string](p, "the status", activityStatus); got != "" {
				t.Errorf("a busy network also reads %q", got)
			}
			if got := eval[[]string](p, "isolated places", `[...document.querySelectorAll("#home-events bdi")].map((b) => b.textContent)`); !slices.Equal(got, []string{rtl, rtl}) {
				t.Errorf("isolated: %q, want the declared place on its two lines", got)
			}
			// A heading, a list, and nothing that speaks up: the status line alone is a live region.
			if got := eval[[]string](p, "what a screen reader meets", `(() => {
				const w = document.querySelector("#home-activity"), list = document.querySelector("#home-events");
				return [document.getElementById(w.getAttribute("aria-labelledby")).tagName, document.getElementById(w.getAttribute("aria-labelledby")).textContent,
					list.tagName, list.getAttribute("role"), [...list.children].every((li) => li.tagName === "LI" && !isNaN(Date.parse(li.querySelector("time").dateTime))) ? "timed" : "untimed",
					list.closest("[aria-live], [role=status], [role=log], [role=alert]") || list.querySelector("[aria-live], [role]") ? "live" : "silent",
					document.querySelector("#home-quiet").closest("[aria-live], [role]") ? "live" : "silent"];
			})()`); !slices.Equal(got, []string{"H2", "Recent Activity", "UL", "list", "timed", "silent", "silent"}) {
				t.Errorf("a screen reader meets %q", got)
			}
			if got := eval[string](p, "the way to the rest", `[...document.querySelectorAll("#home-activity .window-body a")].map((a) => a.textContent + " " + a.getAttribute("href")).join("|")`); got != "All activity on the dashboard /dashboard#activity-window" {
				t.Errorf("the panel's links: %q", got)
			}
			p.snap("words", "#home-activity")
			p.finish(s)
		})
	}
}

// TestHomeActivityQuiet: with no event to show, a plain line says so, for the time the feed covers, and
// what came before that when the feed has it. Calls no box answered leave the network quiet.
func TestHomeActivityQuiet(t *testing.T) {
	skipWithoutBrowser(t)
	const quiet = "The network is quiet: no box came online or answered a call in the last "
	var refused []map[string]any
	for i := range 250 {
		refused = append(refused, homeEvent(i+1, time.Duration(250-i)*3*time.Second+time.Second, "call", "sev", 429))
	}
	for _, c := range []struct {
		name, want string
		events     []map[string]any
	}{
		{"empty", quiet + "hour.", nil},
		{"old", quiet + "hour. Before that: kk-macbook answered 1 call, 32 tokens, 3 h ago.", []map[string]any{
			homeEvent(1, 9*time.Hour, "box_online", "apr", 0), homeEvent(2, 3*time.Hour+time.Minute, "call", "kk-macbook", 200, 21, 11),
			homeEvent(3, 2*time.Hour, "call", "kk-macbook", 502), {"id": 4, "ts": time.Now().UTC().Format(time.RFC3339), "kind": "box_renamed", "box": "apr"}}},
		{"refused", quiet + "10 min.", refused}, // the newest 200 of them reach ten minutes back
	} {
		t.Run(c.name, func(t *testing.T) {
			f := startActivityAPI(t, c.events...)
			p := newTab(t, viewport{name: "activity-quiet-" + c.name, width: 1440, height: 900, scale: 1})
			openHome(p, f)
			p.wait("the quiet line", activityQuiet+` !== ""`, 10*time.Second)
			if got := eval[string](p, "the quiet line", activityQuiet); got != c.want {
				t.Errorf("a quiet network reads %q, want %q", got, c.want)
			}
			if got := eval[string](p, "the rest", activityStatus+` + `+activitySpan+` + `+activityLines); got != "" {
				t.Errorf("beside the quiet line: %q", got)
			}
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeActivityFollows: a call answered while the page is open lights its box up on the map and joins
// its box's line; the history does not light, and a call no box answered neither lights nor shows. The
// row and the focus stay where they were. Each poll makes one small read, none while the tab is hidden.
func TestHomeActivityFollows(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, homeEvent(1, 10*time.Minute, "box_online", "apr", 0), homeEvent(2, 3*time.Second, "call", "sev", 200, 21, 11))
	p := newTab(t, viewport{name: "activity-follows", width: 1440, height: 900, scale: 1})
	// The boxes stand on the map before the first activity comes, so the history could light them.
	p.expect("/api/activity", 500)
	f.setDown("/api/activity")
	openHome(p, f)
	p.do("watch the map", chromedp.Evaluate[chromedp.Void](watchLit))
	f.setDown()
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the first events", activityLines+`.length === 2`, 10*time.Second)
	pause(t.Context(), 500*time.Millisecond)
	const lit = `window.lit`
	if got := eval[[]string](p, "boxes lit by the history", lit); len(got) != 0 {
		t.Errorf("events from before the page opened lit %q", got)
	}
	p.do("mark the rows, and focus the panel's link", chromedp.Evaluate[chromedp.Void](`(() => {
		document.querySelectorAll("#home-events > li").forEach((li) => { li.dataset.was = li.textContent.split(" ")[0]; });
		document.querySelector("#home-activity .window-body a").focus();
	})()`))

	f.addEvents(homeEvent(3, 2*time.Second, "call", "sev", 200, 100, 900), homeEvent(4, 2*time.Second, "call", "warden", 429),
		homeEvent(5, time.Second, "call", "apr", 499, 5, 5), homeEvent(6, time.Second, "call", "krugpalace", 200),
		homeEvent(7, 5*time.Minute+5*time.Second, "call", "treeislandai", 200, 1, 1)) // reached the journal late
	asked := len(f.asked())
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the new calls", activityLines+`.length === 4`, 8*time.Second)
	want := []string{"treeislandai answered 1 call, 2 tokens | 5 min ago", "krugpalace answered 1 call, tokens not reported | under 1 min ago",
		"sev answered 2 calls, 1,032 tokens | under 1 min ago", "apr came online | 10 min ago"}
	if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, want) {
		t.Errorf("after the new calls\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	pause(t.Context(), 300*time.Millisecond)
	if got := eval[[]string](p, "boxes lit", lit); !slices.Equal(got, []string{"sev none", "krugpalace none"}) {
		t.Errorf("lit, with what the screen does for someone who asked for less motion: %q, want sev and krugpalace, still", got)
	}
	if got := eval[string](p, "the rows and the focus", `[...document.querySelectorAll("#home-events > li")].map((li) => li.dataset.was || "new").join(" ") + ", " + document.activeElement.textContent`); got != "new new sev apr, All activity on the dashboard" {
		t.Errorf("the rows, and where the focus is: %q", got)
	}
	if got := f.asked(); len(got) != asked+1 || got[0] != "limit=200" || got[asked] != "after=2&limit=200" {
		t.Errorf("the page asked for %q, want the newest 200 first and then what came after event 2, once", got)
	}

	motion(p, "no-preference")
	f.addEvents(homeEvent(8, time.Second, "call", "warden", 200, 1, 1))
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the box lit, moving", lit+`.includes("warden blink")`, 8*time.Second)
	motion(p, "reduce")

	p.do("hide the tab", chromedp.Evaluate[chromedp.Void](`(() => {
		Object.defineProperty(document, "hidden", { get: () => true, configurable: true });
		document.dispatchEvent(new Event("visibilitychange"));
	})()`))
	pause(t.Context(), 500*time.Millisecond)
	before := f.hit("/api/activity")
	pause(t.Context(), 11*time.Second)
	if n := f.hit("/api/activity") - before; n != 0 {
		t.Errorf("a hidden tab read the activity %d times in 11 s", n)
	}
	p.finish(&site{port: f.port})
}

// TestHomeActivityDrops: a box that drops shows as offline once it has stayed so for two minutes, by the
// gateway's clock. Back before that, it leaves no trace. Back later, it came online and is offline no more.
func TestHomeActivityDrops(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, homeEvent(1, 90*time.Second, "box_offline", "apr", 0), homeEvent(2, 10*time.Second, "box_offline", "sev", 0),
		homeEvent(3, 20*time.Minute+5*time.Second, "box_offline", "warden", 0))
	p := newTab(t, viewport{name: "activity-drops", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	p.wait("the first event", activityLines+`.length > 0`, 10*time.Second)
	if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, []string{"warden went offline | 20 min ago"}) {
		t.Errorf("with drops of 20 minutes, 90 seconds and 10 seconds the panel reads %q", got)
	}
	f.addEvents(homeEvent(4, 0, "box_online", "sev", 0), homeEvent(5, 0, "box_online", "warden", 0))
	f.setAhead(35 * time.Second)
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the box back", activityLines+`.length === 2`, 8*time.Second)
	if got, want := eval[[]string](p, "the lines", activityLines), []string{"warden came online | under 1 min ago", "apr went offline | 2 min ago"}; !slices.Equal(got, want) {
		t.Errorf("later the panel reads %q, want %q", got, want)
	}
	p.finish(&site{port: f.port})
}

// TestHomeActivityQuietRestart: a restart of the gateway on a quiet network leaves the quiet line as it
// was, with the last event before it, while the boxes are gone and once they are back.
func TestHomeActivityQuietRestart(t *testing.T) {
	skipWithoutBrowser(t)
	const want = "The network is quiet: no box came online or answered a call in the last hour. Before that: sev answered 1 call, 32 tokens, 3 h ago."
	f := startActivityAPI(t, homeEvent(1, 9*time.Hour, "box_online", "apr", 0), homeEvent(2, 3*time.Hour+time.Minute, "call", "sev", 200, 21, 11))
	p := newTab(t, viewport{name: "activity-quiet-restart", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	check := func(when string) {
		t.Helper()
		if got := eval[string](p, "the panel "+when, activityLines+`.join() + `+activityQuiet); got != want {
			t.Errorf("%s the panel reads %q, want %q", when, got, want)
		}
	}
	p.readPast(f, 2)
	check("at first")
	f.addEvents(homeEvent(3, 0, "box_offline", "sev", 0), homeEvent(4, 0, "box_offline", "apr", 0))
	p.readPast(f, 4)
	check("with the boxes gone")
	f.addEvents(homeEvent(5, 0, "box_online", "sev", 0), homeEvent(6, 0, "box_online", "apr", 0))
	p.readPast(f, 6)
	check("with the boxes back")
	p.finish(&site{port: f.port})
}

// TestHomeActivityBounds: the panel shows five lines at most, the page keeps 500 events, and the window
// says how far back its counts reach when that is less than the hour. A page of events that begins in the
// middle of a restart makes no arrival of the boxes coming back.
func TestHomeActivityBounds(t *testing.T) {
	skipWithoutBrowser(t)
	calls := func(first, n int, ago time.Duration, status int) []map[string]any {
		var es []map[string]any
		for i := range n {
			es = append(es, homeEvent(first+i, ago-time.Duration(i)*time.Millisecond, "call", "sev", status, 1, 1))
		}
		return es
	}
	open := func(t *testing.T, name string, events ...map[string]any) (*fakeAPI, *tab) {
		t.Helper()
		f := startActivityAPI(t, events...)
		p := newTab(t, viewport{name: "activity-" + name, width: 1440, height: 900, scale: 1})
		openHome(p, f)
		p.wait("the events", activityLines+`.length > 0`, 10*time.Second)
		return f, p
	}
	check := func(t *testing.T, p *tab, span string, lines ...string) {
		t.Helper()
		if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, lines) {
			t.Errorf("the panel reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(lines, "\n"))
		}
		if got := eval[string](p, "what the counts cover", activitySpan); got != span {
			t.Errorf("the counts are said to cover %q, want %q", got, span)
		}
	}
	t.Run("five lines", func(t *testing.T) {
		var events []map[string]any
		for i, box := range []string{"apr", "sev", "warden", "kk-macbook", "krugpalace", "treeislandai", "rocky"} {
			events = append(events, homeEvent(i+1, time.Duration(40-5*i)*time.Minute+5*time.Second, "call", box, 200, 1, 1))
		}
		f, p := open(t, "five", events...)
		check(t, p, "In the last hour", "rocky answered 1 call, 2 tokens | 10 min ago", "treeislandai answered 1 call, 2 tokens | 15 min ago",
			"krugpalace answered 1 call, 2 tokens | 20 min ago", "kk-macbook answered 1 call, 2 tokens | 25 min ago", "warden answered 1 call, 2 tokens | 30 min ago")
		p.finish(&site{port: f.port})
	})
	t.Run("500 events", func(t *testing.T) {
		first := append(calls(1, 70, 30*time.Minute+5*time.Second, 200), calls(71, 120, 20*time.Minute+5*time.Second, 200)...)
		f, p := open(t, "kept", first...)
		check(t, p, "In the last hour", "sev answered 190 calls, 380 tokens | 20 min ago")
		for i := range 2 {
			f.addEvents(calls(191+190*i, 190, 15*time.Minute+5*time.Second, 200)...)
			p.readPast(f, 380+190*i)
		}
		check(t, p, "In the last 30 min", "sev answered 500 calls, 1,000 tokens | 15 min ago")
		p.finish(&site{port: f.port})
	})
	t.Run("from the middle of a restart", func(t *testing.T) {
		const start = 40*time.Minute + 5*time.Second
		events := append([]map[string]any{homeEvent(1, start, "box_online", "sev", 0), homeEvent(2, start-time.Second, "box_online", "apr", 0),
			homeEvent(3, start-100*time.Second, "box_online", "warden", 0), homeEvent(4, start-10*time.Minute, "box_online", "rocky", 0)}, calls(5, 196, 5*time.Minute, 429)...)
		f, p := open(t, "midway", events...)
		check(t, p, "In the last 40 min", "rocky came online | 30 min ago")
		p.finish(&site{port: f.port})
	})
	t.Run("under a minute", func(t *testing.T) {
		var events []map[string]any
		for i := range 250 {
			events = append(events, homeEvent(i+1, time.Duration(250-i)*100*time.Millisecond, "call", "sev", 200, 1, 1))
		}
		f, p := open(t, "burst", events...)
		if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, []string{"sev answered 200 calls, 400 tokens | under 1 min ago"}) {
			t.Errorf("a page of 200 calls in 20 seconds reads %q", got)
		}
		var seconds int
		got := eval[string](p, "what the counts cover", activitySpan)
		if _, err := fmt.Sscanf(got, "In the last %d s", &seconds); err != nil || seconds < 19 || seconds > 60 {
			t.Errorf("the counts of the last 20 seconds and a little are said to cover %q", got)
		}
		p.finish(&site{port: f.port})
	})
}

// TestHomeActivityAnchors: a link from another page to a part of this one stops at that part, for the
// panel keeps its height from the first paint to the first lines.
func TestHomeActivityAnchors(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, busyEvents()...)
	for _, vp := range []viewport{
		{name: "activity-anchor-1440x900", width: 1440, height: 900, scale: 1},
		{name: "activity-anchor-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			for _, part := range []string{"how-it-works", "share-your-computer"} {
				p := newTab(t, vp)
				motion(p, "no-preference")
				p.do("follow the link", chromedp.Navigate(f.origin()+"/#"+part))
				p.wait("the live map and the events", homeReady+` && `+activityLines+`.length === 5`, 15*time.Second)
				pause(t.Context(), 1500*time.Millisecond)
				if top := eval[float64](p, "where the part begins", `document.getElementById(`+jsString(part)+`).getBoundingClientRect().top`); top < -40 || top > 60 {
					t.Errorf("the link to %s stops with it %.0f px down the screen", part, top)
				}
				p.snap(part, "")
				p.finish(&site{port: f.port})
			}
		})
	}
}

// TestHomeActivityHeight: at each width the panel is as high before the first read as with five lines.
func TestHomeActivityHeight(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, busyEvents()...)
	f.setDown("/api/activity")
	p := newTab(t, viewport{name: "activity-height", width: 1920, height: 900, scale: 1})
	p.expect("/api/activity", 500)
	openHome(p, f)
	p.wait("no events yet", activityStatus+` === "The activity did not load. Trying again."`, 10*time.Second)
	widths := []int64{1920, 1440, 1280, 1024, 820, 390}
	heights := func() []float64 {
		var hs []float64
		for _, w := range widths {
			p.do("width "+strconv.FormatInt(w, 10), chromedp.EmulateViewport(w, 900))
			pause(t.Context(), 100*time.Millisecond)
			hs = append(hs, eval[float64](p, "the panel's height", `document.querySelector("#home-activity").getBoundingClientRect().height`))
		}
		return hs
	}
	empty := heights()
	f.setDown()
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the events", activityLines+`.length === 5`, 8*time.Second)
	for i, h := range heights() {
		if d := h - empty[i]; d > 12 || d < -12 {
			t.Errorf("at %d px the panel is %.0f px high without lines and %.0f with five", widths[i], empty[i], h)
		}
	}
	p.finish(&site{port: f.port})
}

// TestHomeActivityOld: a read that fails keeps the last lines and says when they are from, on a line of
// its own beside the map's. What happened meanwhile shows once a read succeeds.
func TestHomeActivityOld(t *testing.T) {
	skipWithoutBrowser(t)
	const activity, boxes = "/api/activity", "/api/boxes"
	f := startActivityAPI(t, homeEvent(1, 10*time.Minute, "call", "sev", 200, 21, 11))
	f.setDown(activity)
	p := newTab(t, viewport{name: "activity-old", width: 1440, height: 900, scale: 1})
	p.expect(activity, 500)
	p.expect(boxes, 500)
	openHome(p, f)
	p.wait("the first failure", activityStatus+` === "The activity did not load. Trying again."`, 10*time.Second)
	if got := eval[string](p, "the panel", activityQuiet+` + `+activitySpan+` + `+activityLines); got != "" {
		t.Errorf("before any answer the panel says %q", got)
	}
	f.setDown()
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the first event", activityLines+`.length === 1 && `+activityStatus+` === ""`, 8*time.Second)
	before := eval[[]string](p, "the lines", activityLines)
	f.setDown(activity)
	f.addEvents(homeEvent(2, time.Second, "call", "warden", 200, 1, 1))
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the line that they are old", `/^The activity did not load\. What you see is from \d\d:\d\d:\d\d\.$/.test(`+activityStatus+`)`, 8*time.Second)
	if got := eval[[]string](p, "the lines", activityLines); !slices.Equal(got, before) {
		t.Errorf("a failed read left %q, want %q", got, before)
	}
	if got := eval[string](p, "what the counts cover", activitySpan); got != "" {
		t.Errorf("old lines are said to be from %q", got)
	}
	if got := p.text("#net-status"); got != "" {
		t.Errorf("the map and the figures loaded, and their line reads %q", got)
	}
	f.setDown(boxes)
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the activity back, the map old", activityLines+`.length === 2 && `+activityStatus+` === "" && document.querySelector("#net-status").textContent.startsWith("The map did not load.")`, 8*time.Second)
	p.finish(&site{port: f.port})
}

// TestHomeActivityStartsAgain: when the journal's end is behind the page's place in it (a database put
// back from a backup), or more than a page of events is waiting, the page reads the newest events afresh
// and lights nothing. It says how far back its counts reach. One poll makes at most two reads.
func TestHomeActivityStartsAgain(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, homeEvent(500, 10*time.Minute, "call", "sev", 200, 21, 11))
	p := newTab(t, viewport{name: "activity-again", width: 1440, height: 900, scale: 1})
	openHome(p, f)
	p.wait("the first event", activityLines+`.length === 1`, 10*time.Second)
	p.do("watch the map", chromedp.Evaluate[chromedp.Void](watchLit))

	f.set(homeBoxes, []map[string]any{homeEvent(90, 30*time.Minute, "call", "apr", 200, 1, 1), homeEvent(91, time.Second, "call", "apr", 200, 1, 1)})
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the restored journal", activityLines+`.join() === "apr answered 2 calls, 4 tokens | under 1 min ago"`, 8*time.Second)
	f.addEvents(homeEvent(92, time.Second, "call", "warden", 200, 1, 1))
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("a call after it", activityLines+`.length === 2`, 8*time.Second)
	pause(t.Context(), 300*time.Millisecond)
	if got := eval[[]string](p, "boxes lit", `window.lit`); !slices.Equal(got, []string{"warden none"}) {
		t.Errorf("lit: %q, want the call after the restored journal alone", got)
	}

	var burst []map[string]any
	for i := range 250 {
		burst = append(burst, homeEvent(100+i, time.Duration(250-i)*3*time.Second+time.Second, "call", "sev", 200, 1, 1))
	}
	f.addEvents(burst...)
	asked := len(f.asked())
	p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
	p.wait("the newest page", activitySpan+` === "In the last 10 min"`, 8*time.Second)
	// The page holds the newest 200, three seconds apart, and counts the whole minutes it covers.
	got := eval[[]string](p, "the lines", activityLines)
	var n int
	if len(got) != 1 {
		t.Fatalf("after a burst the panel reads %q", got)
	}
	if _, err := fmt.Sscanf(got[0], "sev answered %d calls", &n); err != nil || n < 195 || n > 200 {
		t.Errorf("after a burst the panel reads %q, want the calls of ten minutes at three seconds each", got)
	}
	if reads := f.asked()[asked:]; !slices.Equal(reads, []string{"after=92&limit=200", "limit=200"}) {
		t.Errorf("one poll read %q", reads)
	}
	if got := eval[[]string](p, "boxes lit", `window.lit`); len(got) != 1 {
		t.Errorf("a burst read at once lit %q", got[1:])
	}
	p.finish(&site{port: f.port})
}

// shortHost writes the site's own host where the page names the test's, whose port makes a word too long
// for a line at 320 px.
const shortHost = `document.querySelectorAll("#enroll-gateway, .gateway-host").forEach((el) => { el.textContent = el.textContent.replace(location.host, "communitytokens.org"); })`

// busyEvents fill the panel: calls by boxes with long names, a box that came online and one that left.
func busyEvents() []map[string]any {
	es := []map[string]any{homeEvent(1, 41*time.Minute, "box_online", "treeislandai", 0), homeEvent(2, 33*time.Minute, "box_offline", "rocky", 0)}
	es[0]["location"], es[1]["location"] = "Denman Island", "Erid"
	for i := range 12 {
		es = append(es, homeEvent(3+i, time.Duration(30-i)*time.Minute, "call", "sev", 200, 100, 183))
	}
	return append(es, homeEvent(20, 7*time.Minute, "call", "kk-macbook", 200), homeEvent(21, 2*time.Minute+30*time.Second, "call", "dread-pirate-roberts", 200, 2100, 1300))
}

// TestHomeActivityLayout: with two columns the panel stands under the four buttons, beside the map, and
// all of it is on the first screen of a laptop, above the taskbar. With one column it comes after the map and
// the buttons, under the first screen. A low screen shows the newest lines of the five. From 320 to 1920 px, and at twice the size, everything in it fits and is large
// enough to press.
func TestHomeActivityLayout(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t)
	states := []struct {
		name   string
		events []map[string]any
		ready  string
	}{
		{"busy", busyEvents(), activityLines + `.length === 5`},
		{"quiet", []map[string]any{homeEvent(1, 3*time.Hour+time.Minute, "call", "dread-pirate-roberts", 200, 21, 11)}, activityQuiet + ` !== ""`},
		{"failed", busyEvents(), `/ What you see is from /.test(` + activityStatus + `)`},
	}
	for _, vp := range []viewport{
		{name: "activity-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "activity-1440x900", width: 1440, height: 900, scale: 1},
		{name: "activity-1024x768", width: 1024, height: 768, scale: 1},
		{name: "activity-912x1368", width: 912, height: 1368, scale: 1},
		{name: "activity-820x1180", width: 820, height: 1180, scale: 1},
		{name: "activity-768x1024", width: 768, height: 1024, scale: 1},
		{name: "activity-720x450", width: 720, height: 450, scale: 2}, // 1440x900 at 200%
		{name: "activity-430x932", width: 430, height: 932, scale: 2, mobile: true},
		{name: "activity-390x844", width: 390, height: 844, scale: 2, mobile: true},
		{name: "activity-360x740", width: 360, height: 740, scale: 2, mobile: true},
		{name: "activity-320x568", width: 320, height: 568, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.expect("/api/activity", 500)
			for _, a := range states {
				f.set(homeBoxes, a.events)
				openHome(p, f)
				if a.name == "failed" {
					p.wait("the events", activityLines+`.length === 5`, 10*time.Second)
					f.setDown("/api/activity")
					p.do("read now", chromedp.Evaluate[chromedp.Void](readNow))
				}
				p.wait(a.name, a.ready, 10*time.Second)
				f.setDown()
				p.wait("the gateways", `document.querySelector(".gateway-host") !== null`, 5*time.Second)
				p.do("the site's own host", chromedp.Evaluate[chromedp.Void](shortHost))
				motion(p, "no-preference") // the headline scrolls on one line, as most visitors see it
				pause(t.Context(), 300*time.Millisecond)
				p.snap(a.name, "")
				for _, bad := range eval[[]string](p, "the layout", `(() => {
					const out = [], box = (s) => document.querySelector(s).getBoundingClientRect();
					const w = document.querySelector("#home-activity"), r = w.getBoundingClientRect(), map = box("#network-window");
					const buttons = [...document.querySelectorAll(".begin a.btn")].map((b) => b.getBoundingClientRect());
					const under = Math.max(...buttons.map((b) => b.bottom));
					if (buttons.length !== 4) out.push(buttons.length + " buttons, want four");
					const foot = box("nav.task").top; // where the first screen ends
					const lines = [...w.querySelectorAll("#home-events > li")], shown = lines.filter((li) => li.checkVisibility()).length;
					if (lines.length && (shown < 2 || !lines[0].checkVisibility() || (innerHeight >= 1000 && innerWidth > 480 && shown < 5))) out.push(shown + " of " + lines.length + " lines show");
					if (r.top < under) out.push("the panel begins at " + Math.round(r.top) + ", over the buttons, which end at " + Math.round(under));
					if (innerWidth >= 1000) {
						if (r.left < map.right || r.top > map.bottom) out.push("the panel is not beside the map");
						if (innerWidth === 1440 || innerWidth === 1024 && w.querySelector("#home-events-status").textContent === "") for (const [name, b] of [["the map", map.bottom], ["the buttons", under], ["the panel", r.bottom]])
							if (b > foot) out.push(name + " ends at " + Math.round(b) + " of " + foot);
					} else {
						if (r.top < map.bottom) out.push("the panel comes before the map ends");
						if (r.top < foot) out.push("the panel begins at " + Math.round(r.top) + ", on the first screen of " + foot);
						// On a phone the taskbar has the ways to the two forms.
						if (innerHeight > 600) for (const b of innerWidth > 700 ? buttons : buttons.slice(0, 1)) if (b.bottom > foot) out.push("a main button ends at " + Math.round(b.bottom) + " of " + foot);
					}
					if (document.documentElement.scrollWidth > innerWidth) out.push("the page scrolls sideways");
					// Every line has its rows whole: names of the length people give, and what the engine did not report.
					const last = lines.filter((li) => li.checkVisibility()).at(-1), end = w.querySelector(".last-line");
					if (last && end.getBoundingClientRect().top - Math.max(...[...last.querySelectorAll("b, span, time")].map((e) => e.getBoundingClientRect().bottom)) < 6) out.push("the last line stands on the rule");
					const said = [...end.children].filter((e) => e.checkVisibility() && e.textContent), base = (e) => { const i = e.appendChild(document.createElement("i")); i.style.cssText = "display:inline-block"; const y = i.getBoundingClientRect().bottom; i.remove(); return y; };
					if (said.length === 2 && Math.abs(said[0].getBoundingClientRect().top - said[1].getBoundingClientRect().top) < 12 && Math.abs(base(said[0]) - base(said[1])) > 0.6) out.push("the two texts of the foot stand at two heights");
					if (innerWidth >= 1360) for (const li of lines.filter((li) => li.checkVisibility())) if (li.getBoundingClientRect().height > 1.6 * parseFloat(getComputedStyle(li).fontSize)) out.push(li.textContent + " takes two lines");
					for (const el of w.querySelectorAll("*")) {
						const e = el.getBoundingClientRect();
						if (e.width && (e.left < r.left - 0.5 || e.right > r.right + 0.5 || e.bottom > r.bottom + 0.5) && !el.closest(".titlebar")) out.push(el.tagName + " " + el.textContent.slice(0, 40) + " runs out of the panel");
						if (e.width && [...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim()) && parseFloat(getComputedStyle(el).fontSize) < 16) out.push("text under 16 px: " + el.textContent);
						if (e.width && el.matches(".window-body a") && (e.width < 24 || e.height < 24)) out.push(el.textContent + " is " + Math.round(e.width) + "x" + Math.round(e.height) + " to press");
					}
					const pics = [...document.querySelectorAll(".mascots img")].filter((i) => i.getBoundingClientRect().width >= 40).length;
					if (pics !== 4) out.push(pics + " mascots");
					return out;
				})()`) {
					t.Errorf("%s: %s", a.name, bad)
				}
				p.do("show the panel", chromedp.Evaluate[chromedp.Void](`document.querySelector("#home-activity").scrollIntoView({ block: "center", behavior: "instant" })`))
				p.snap(a.name+"-panel", "#home-activity")
				checkMap(t, p, a.name)
				checkPage(t, p)
				motion(p, "reduce")
			}
			p.finish(&site{port: f.port})
		})
	}
}

// TestHomeActivityWidths: at every width the panel stays inside the page. The windows of the heroes slide on
// a phone, inside their wall.
func TestHomeActivityWidths(t *testing.T) {
	skipWithoutBrowser(t)
	f := startActivityAPI(t, busyEvents()...)
	p := newTab(t, viewport{name: "activity-widths", width: 1920, height: 900, scale: 1})
	openHome(p, f)
	p.wait("the events", activityLines+`.length === 5`, 10*time.Second)
	p.wait("the gateways", `document.querySelector(".gateway-host") !== null`, 5*time.Second)
	p.do("the site's own host", chromedp.Evaluate[chromedp.Void](shortHost))
	for _, w := range []int64{1920, 1700, 1512, 1366, 1280, 1100, 1000, 999, 900, 700, 600, 599, 480, 412, 375, 320} {
		p.do("width "+strconv.FormatInt(w, 10), chromedp.EmulateViewport(w, 900))
		pause(t.Context(), 100*time.Millisecond)
		if got := eval[string](p, "the fit", `(() => {
			const wide = [...document.querySelectorAll("main *")].filter((e) => !e.closest(".store, .night > :is(.sky, .lead), .mascots, .hall, .scene, .signal, .wall, .bulbs, .v, .h")).filter((e) => e.getBoundingClientRect().right > document.documentElement.clientWidth + 0.5 || e.getBoundingClientRect().left < 0);
			return (document.documentElement.scrollWidth > innerWidth ? "sideways " : "") + wide.map((e) => e.tagName + "." + e.className).join(" ");
		})()`); got != "" {
			t.Errorf("at %d px: %s", w, got)
		}
	}
	p.finish(&site{port: f.port})
}

// TestHomeActivityLive: an agent connects to a gateway and answers a call while the home page is open.
// The box comes online in the panel, then lights up on the map as its line counts the call.
func TestHomeActivityLive(t *testing.T) {
	skipWithoutBrowser(t)
	s := startChatSite(t)
	env := chatEnrollNamed(t, s, chatBox, "Studio laptop", stubEngine(t), "qwen2.5:0.5b")
	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true}, nil, &k)
	p := newTab(t, viewport{name: "activity-live", width: 1440, height: 900, scale: 1})
	p.do("open the home page", chromedp.Navigate(s.origin+"/"))
	p.wait("a network with no event yet", activityQuiet+` !== ""`, 10*time.Second)
	p.do("watch the map", chromedp.Evaluate[chromedp.Void](watchLit))

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := agent.Run(ctx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() { stop(); <-done })
	p.wait("the box online", activityLines+`.join() === "`+chatBox+` · Vancouver came online | under 1 min ago" && !!document.querySelector('#net-svg .node[data-box="`+chatBox+`"][data-status="online"]')`, 25*time.Second)

	req, err := http.NewRequestWithContext(t.Context(), "POST", s.server+"/v1/chat/completions",
		bytes.NewReader([]byte(`{"model":"qwen2.5:0.5b","messages":[{"role":"user","content":"a poem"}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = fmt.Sprintf("%s.%s:%d", chatBox, chatDomain, s.port)
	req.Header.Set("Authorization", "Bearer "+k.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the call: %d %s", resp.StatusCode, body)
	}
	p.wait("the call's line", activityLines+`[0] === "`+chatBox+` answered 1 call, 32 tokens | under 1 min ago"`, 15*time.Second)
	if got := eval[[]string](p, "boxes lit", `window.lit`); !slices.Equal(got, []string{chatBox + " none"}) {
		t.Errorf("lit: %q", got)
	}
	p.finish(&site{port: s.port})
}
