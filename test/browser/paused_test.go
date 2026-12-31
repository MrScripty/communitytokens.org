// How the pages show a box that is connected and takes no new work (#229), in headless Chrome. Only
// with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run Paused ./test/browser/
package browser

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// backAt is how a page words the time a box is back, in the reader's own zone, which is the test's:
// with the date when that is another day.
func backAt(at time.Time) string {
	at = at.Local()
	if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		return "back at " + at.Format("15:04")
	}
	return "back on " + at.Format(time.DateOnly) + " at " + at.Format("15:04")
}

// TestPausedOnPages: a paused box says Paused, and when it is back, on its card, its row, the shelf of heroes,
// its own page, the map's list and the leaderboard. It stands under All alone, since it is neither online nor
// offline, and its page offers no chat with it.
func TestPausedOnPages(t *testing.T) {
	skipWithoutBrowser(t)
	soon, later := time.Now().Add(time.Hour), time.Now().Add(50*time.Hour)
	f := startMapAPI(t)
	f.set([]standIn{{"box-serving", "Vancouver"}, {"box-soon", "Burnaby"}, {"box-later", "Surrey"}, {"box-unsaid", "Richmond"}, {"box-gone", "Langley"}}, nil)
	f.mu.Lock()
	f.offline = 1
	f.cardOf = map[string]map[string]any{
		"box-soon":   {"status": "paused", "next_change": soon.UTC().Format(time.RFC3339)},
		"box-later":  {"status": "paused", "next_change": later.UTC().Format(time.RFC3339)},
		"box-unsaid": {"status": "paused", "next_change": nil},
	}
	f.leaderboard = founders(computer(founderRow(1, "box-serving", "box-serving"), "online", "Linux", ""),
		computer(founderRow(2, "box-soon", "box-soon"), "paused", "Linux", ""), computer(founderRow(3, "box-gone", "box-gone"), "offline", "Linux", ""))
	f.mu.Unlock()
	back := map[string]string{"box-soon": "B" + backAt(soon)[1:] + ".", "box-later": "B" + backAt(later)[1:] + ".", "box-unsaid": ""}
	for _, vp := range []viewport{
		{name: "paused-1512x860", width: 1512, height: 860, scale: 1},
		{name: "paused-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.name = "pages"
			p.openList(f, "", 5)
			field := func(box, name string) string {
				return eval[string](p, box+"'s "+name, `document.querySelector('#box-`+box+` [data-f="`+name+`"]').textContent`)
			}
			if got := field("box-serving", "status"); got != "Box: online" {
				t.Errorf("the serving card says %q, want Box: online", got)
			}
			for box, b := range back {
				if s, seen := field(box, "status"), field(box, "seen"); s != "Box: paused" || seen != b {
					t.Errorf("%s: the card says %q and %q, want Box: paused and %q", box, s, seen, b)
				}
			}
			const rows = `[...document.querySelectorAll("#cards-rows > li")].filter((li) => li.checkVisibility())`
			const busy = `.map((li) => li.dataset.box + li.querySelector(".row-busy").textContent.replace(/^, online.*/, ", Online"))`
			p.same("the rows", rows+busy, "box-serving, Online", "box-soon, Paused", "box-later, Paused", "box-unsaid, Paused", "box-gone, Offline")
			const counts = ` button")].map((b) => b.textContent.replace(/\s+/g, " ").trim())`
			p.same("the counts on the tabs", `[...document.querySelectorAll("#cards-tabs`+counts, "All 5", "Online 1", "Offline 1")
			for tab, box := range map[string]string{"online": "box-serving", "offline": "box-gone"} {
				p.click(`#cards-tabs [data-show="` + tab + `"]`)
				p.same("the rows under "+tab, rows+`.map((li) => li.dataset.box)`, box)
			}
			p.click(`#cards-tabs [data-show="all"]`)
			light := func(box string) string {
				return eval[string](p, "the light of "+box, `((s) => s.backgroundImage + s.backgroundColor)(getComputedStyle(document.querySelector("#box-`+box+` .status:not(.owner) .dot")))`)
			}
			if on, paused, off := light("box-serving"), light("box-later"), light("box-gone"); paused == on || paused == off {
				t.Errorf("the light of a paused box is %q, as of one online (%q) or offline (%q)", paused, on, off)
			}
			p.click(rowOf("box-later"))
			checkPage(t, p)
			p.snap("card", "#box-box-later")

			p.do("open the shelf", chromedp.Navigate(f.origin()+"/hero"))
			p.wait("the shelf", `document.querySelectorAll("#hero-dir-list > li[data-side]").length === 5`, 10*time.Second)
			const shelf = `[...document.querySelectorAll("#hero-dir-list > li[data-side]")].filter((li) => li.checkVisibility()).map((li) => li.querySelector(".mark").textContent)`
			p.same("the marks on the shelf", shelf, "Online", "Paused", "Paused", "Paused", "Offline")
			p.same("the counts over the shelf", `[...document.querySelectorAll("#directory-window .tabs`+counts, "All 5", "Online 1", "Offline 1")
			for tab, mark := range map[string]string{"on": "Online", "off": "Offline"} {
				p.click(`#directory-window [data-which="` + tab + `"]`)
				p.same("the shelf under "+mark, shelf, mark)
			}
			checkPage(t, p)

			for box, b := range back {
				p.do("open "+box+"'s page", chromedp.Navigate(f.origin()+"/hero/"+box))
				p.wait(box+"'s page", `document.querySelector("#hero-profile").checkVisibility() && document.querySelector("#hero-status").textContent !== ""`, 10*time.Second)
				want := "Box: paused"
				if b != "" {
					want += ". " + b
				}
				if got := p.text("#hero-status"); got != want {
					t.Errorf("%s: its page says %q, want %q", box, got, want)
				}
				if eval[bool](p, "the chat link", `document.querySelector("#hero-chat-link").checkVisibility()`) {
					t.Errorf("%s: its page offers a chat with a paused box", box)
				}
			}
			if !eval[bool](p, "the page fits", `document.documentElement.scrollWidth <= innerWidth`) {
				t.Error("the hero page scrolls sideways")
			}
			checkTextSizes(t, p)
			p.snap("hero", "#hero-window")

			p.do("open the home page", chromedp.Navigate(f.origin()+"/"))
			p.wait("the map's list", `document.querySelectorAll("#net-boxes li").length === 5`, 15*time.Second)
			p.same("the map's list", `[...document.querySelectorAll("#net-boxes li")].map((li) => li.textContent).sort()`,
				"box-gone offline", "box-later paused", "box-serving online", "box-soon paused", "box-unsaid paused")
			if got := p.text("#net-summary"); !strings.Contains(got, "1 box online.") || !strings.Contains(got, "Paused: box-soon") || !strings.Contains(got, "Offline: box-gone") {
				t.Errorf("the map's summary is %q", got)
			}
			// A phone's map draws the boxes online alone, so it has no key.
			if got := eval[string](p, "the map's key", `document.querySelector("#net-key-off").textContent`); !vp.mobile && got != "Paused or offline" {
				t.Errorf("the map's key says %q for the dark boxes", got)
			}

			p.do("open the leaderboard", chromedp.Navigate(f.origin()+"/leaderboard"))
			p.wait("the players", `document.querySelectorAll("#hall-rows .mark").length === 3`, 10*time.Second)
			p.same("the marks on the leaderboard", `[...document.querySelectorAll("#hall-rows .mark")].map((m) => m.textContent + " " + m.className)`,
				"Online mark on", "Paused mark away", "Offline mark off")
			checkPage(t, p)
			p.finish(&site{port: f.port})
		})
	}
}

// TestPausedShelfWithoutOnline: with no computer online the Online tab says so in words that hold for the
// paused ones too.
func TestPausedShelfWithoutOnline(t *testing.T) {
	p, f := openHero(t, "paused-shelf", "/hero", func(f *fakeAPI) { f.cardSet = map[string]any{"status": "paused"} })
	p.wait("the shelf", `document.querySelectorAll("#hero-dir-list > li[data-side]").length === 1`, 10*time.Second)
	p.click(`#directory-window [data-which="on"]`)
	if got := p.text("#shelf-note"); got != "Every computer is offline or paused now." {
		t.Errorf("the empty shelf says %q", got)
	}
	p.finish(&site{port: f.port})
}

// statusSet answers a box host's status with fields of its own over the gateway's.
type statusSet struct {
	mu     sync.Mutex
	fields map[string]any
}

func (s *statusSet) put(fields map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fields = fields
}

func (s *statusSet) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		fields := s.fields
		s.mu.Unlock()
		if fields == nil || r.URL.Path != "/_/status" {
			next.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		maps.Copy(body, fields)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

// TestPausedChat: the messenger on a paused box says so and when it is back, and sends nothing; what
// was typed stays in the message box. It sends once the box serves again.
func TestPausedChat(t *testing.T) {
	skipWithoutBrowser(t)
	h := &statusSet{}
	s := startChatSiteWith(t, h.wrap)
	eng, p := chatBoxHost(t, chatViewport{name: "paused-390x844", width: 390, height: 844, scale: 2, mobile: true}, s)
	const (
		plain = `.textContent.replace(/[\u2066-\u2069]/g, "")` // without the marks that isolate a box's name
		send  = `document.querySelector("#send").disabled`
	)
	back := time.Now().Add(50 * time.Hour)
	h.put(map[string]any{"status": "paused", "next_change": back.UTC().Format(time.RFC3339)})
	line := chatBox + " is paused, " + backAt(back)
	p.wait("the paused line and no send", `document.querySelector("#status")`+plain+` === "`+line+`" && `+send+` &&
		document.querySelector("#load").textContent === "" && document.querySelector("#contacts").dataset.status === "paused"`, 10*time.Second)
	before := len(eng.requests())
	p.typeInto("#message", "hello there")
	p.do("press Enter", enterKey())
	p.wait("the refusal in the chat", `[...document.querySelectorAll(".convo:not([hidden]) .system")].some((e) => e`+plain+`.includes("`+line+`"))`, 5*time.Second)
	if got := p.eval("the message box", `document.querySelector("#message").value`); got != "hello there" {
		t.Errorf("the message box holds %q, want what was typed", got)
	}
	if n := len(eng.requests()) - before; n != 0 {
		t.Errorf("%d calls reached the engine while the box was paused", n)
	}
	p.snap("chat", "")
	h.put(map[string]any{"status": "paused", "next_change": nil})
	p.wait("paused with no time", `document.querySelector("#status")`+plain+` === "`+chatBox+` is paused"`, 10*time.Second)
	h.put(nil)
	p.wait("the box serving, with send offered", `document.querySelector("#status").dataset.state === "online" && !`+send, 10*time.Second)
	p.do("press Enter again", enterKey())
	p.waitAnswered(1, 10*time.Second)
}

// enterKey presses Enter as a keyboard does: one event that carries its character, which a page's
// preventDefault holds back. chromedp.KeyEvent sends the character on its own, so it lands in the
// message box whatever the page does.
func enterKey() chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		k := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyDown, Key: "Enter", Code: "Enter", WindowsVirtualKeyCode: 13, Text: "\r"}
		if _, err := cdp.Call(ctx, tg, input.DispatchKeyEvent, k); err != nil {
			return err
		}
		k.Type, k.Text = input.DispatchKeyEventTypeKeyUp, ""
		_, err := cdp.Call(ctx, tg, input.DispatchKeyEvent, k)
		return err
	})
}

// TestPausedChosenBox: on the site's messenger a chosen box that pauses says so and takes no
// message, and choosing the pool offers Send again.
func TestPausedChosenBox(t *testing.T) {
	skipWithoutBrowser(t)
	f := startFakeAPI(t)
	f.set([]standIn{{"box-serving", "Vancouver"}, {"box-soon", "Burnaby"}}, nil)
	p := newTab(t, viewport{name: "paused-chosen", width: 1280, height: 900, scale: 1})
	choose := func(name string) {
		p.do("choose "+name, chromedp.Evaluate[chromedp.Void](`(() => {
			const s = document.querySelector("#box-pick"); s.value = "`+name+`"; s.dispatchEvent(new Event("change")); })()`))
	}
	const send = `document.querySelector("#send").disabled`
	p.do("open the messenger", chromedp.Navigate(f.origin()+"/messenger"))
	p.wait("the boxes", `document.querySelectorAll("#box-pick option").length === 3 && !`+send, 10*time.Second)
	choose("box-soon")
	p.wait("the chosen box", `document.querySelector("#contacts").dataset.status === "online" && document.querySelector("#box-pick").value === "box-soon" && !`+send, 5*time.Second)
	f.mu.Lock()
	f.cardOf = map[string]map[string]any{"box-soon": {"status": "paused", "next_change": nil}}
	f.mu.Unlock()
	p.wait("the chosen box paused", `document.querySelector("#status").textContent.includes("is paused") && `+send, 15*time.Second)
	choose("__pool__")
	p.wait("the pool, with Send offered", `document.querySelector("#status").dataset.state === "online" && !`+send, 5*time.Second)
}
