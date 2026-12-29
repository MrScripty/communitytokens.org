package browser

// The Hero Profile page against the stand-in API of dashboard_test.go:
//
//	CT_BROWSER=1 go test -v -count=1 -run TestHeroPage ./test/browser/

import (
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func openHero(t *testing.T, name, path string, set func(*fakeAPI)) (*tab, *fakeAPI) {
	t.Helper()
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	f := startFakeAPI(t)
	f.set([]standIn{{"harbour", "Vancouver"}}, nil)
	set(f)
	p := newTab(t, viewport{name: "hero-" + name, width: 1440, height: 900, scale: 1})
	p.do("open "+path, chromedp.Navigate(f.origin()+path))
	return p, f
}

// TestHeroPageUnknownBox: the page says that it knows no box of that name, above the directory, and
// goes on saying so once the directory is there. A directory that fails says so in its own place.
func TestHeroPageUnknownBox(t *testing.T) {
	const unknown = "We found no hero called nobody."
	t.Run("the directory loads", func(t *testing.T) {
		p, _ := openHero(t, "unknown", "/hero/nobody", func(*fakeAPI) {})
		p.wait("the directory", `document.querySelectorAll("#hero-dir-list .hero-dir-card").length === 1`, 10*time.Second)
		if got := p.text("#hero-error"); got != unknown {
			t.Errorf("above the directory the page says %q, want %q", got, unknown)
		}
		if !eval[bool](p, "the line is above the directory", `document.getElementById("hero-error").getBoundingClientRect().bottom <=
			document.getElementById("hero-directory").getBoundingClientRect().top`) {
			t.Error("the line is not above the directory")
		}
	})
	t.Run("the directory fails", func(t *testing.T) {
		p, _ := openHero(t, "unknown-down", "/hero/nobody", func(f *fakeAPI) { f.down = []string{"/api/boxes"} })
		p.wait("both messages", `document.getElementById("hero-error").textContent === `+jsString(unknown)+` &&
			document.getElementById("directory-error").textContent === "The server had a problem (500). Try again in a minute."`, 10*time.Second)
	})
}

// TestHeroPageServerAway: when the card does not load, the page gives the server's failure and leaves
// open whether the box exists.
func TestHeroPageServerAway(t *testing.T) {
	const card = "/api/boxes/harbour"
	for _, tc := range []struct {
		name, want string
		set        func(*fakeAPI)
	}{
		{"away", "Cannot reach the server. Check the connection and try again.", func(f *fakeAPI) { f.away = []string{card} }},
		{"error", "The server had a problem (500). Try again in a minute.", func(f *fakeAPI) { f.down = []string{card} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := openHero(t, "server-"+tc.name, "/hero/harbour", tc.set)
			p.wait("a message", `document.getElementById("hero-error").textContent !== ""`, 10*time.Second)
			if got := p.text("#hero-error"); got != tc.want {
				t.Errorf("the page says %q, want %q", got, tc.want)
			}
		})
	}
}

// TestHeroPageFigures: a figure the card lacks shows a dash, and a 0 the card gives shows 0.
func TestHeroPageFigures(t *testing.T) {
	const tiles = `[...document.querySelectorAll("#hero-stats .hero-stat")].map((s) => s.querySelector("dt").textContent + ": " +
		s.querySelector(".hero-stat-val").textContent).filter((s) => /^(Calls|Tokens|Hours|Peer)/.test(s)).join(" | ")`
	for _, tc := range []struct {
		name, want string
		set        map[string]any
	}{
		{"missing", "Calls served: – | Tokens served: – | Hours online: – | Peer vouches: –",
			map[string]any{"usage": nil, "hours_online": nil, "vouches": nil}},
		{"zero", "Calls served: 0 | Tokens served: 0 | Hours online: 0.0 h | Peer vouches: 0",
			map[string]any{"usage": map[string]any{"requests_served": 0, "prompt_tokens": 0, "completion_tokens": 0, "tokens_served": 0}, "hours_online": 0, "vouches": 0}},
		{"given", "Calls served: 1,234 | Tokens served: 1,500 | Hours online: 1.5 h | Peer vouches: 2",
			map[string]any{"usage": map[string]any{"requests_served": 1234, "prompt_tokens": 1000, "completion_tokens": 500, "tokens_served": 1500}, "vouches": 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := openHero(t, "figures-"+tc.name, "/hero/harbour", func(f *fakeAPI) { f.cardSet = tc.set })
			p.wait("the figures", `document.querySelectorAll("#hero-stats .hero-stat").length === 4`, 10*time.Second)
			if got := eval[string](p, "the figures", tiles); got != tc.want {
				t.Errorf("the page shows %q, want %q", got, tc.want)
			}
		})
	}
}

// TestHeroPageChatFollowsStatus: Chat with this box shows while the box is online, as it does when the
// page opens, and the focus it held goes to the next button when it leaves. A box that leaves the network
// while its page is open counts as offline.
func TestHeroPageChatFollowsStatus(t *testing.T) {
	p, f := openHero(t, "chat", "/hero/harbour", func(*fakeAPI) {})
	setOffline := func(n int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.offline = n
	}
	status := func(want string) {
		t.Helper()
		p.wait(want, `document.getElementById("hero-status").textContent === `+jsString(want), 15*time.Second)
	}
	chat := func() bool {
		t.Helper()
		return eval[bool](p, "the chat button", `document.getElementById("hero-chat-link").checkVisibility()`)
	}
	status("Box: online")
	if !chat() {
		t.Fatal("no chat button for a box that is online")
	}
	p.do("focus the chat button", chromedp.Focus(chromedp.CSS("#hero-chat-link")))

	setOffline(1)
	status("Box: offline")
	if chat() {
		t.Error("the chat button is still there once the box is offline")
	}
	if got := eval[string](p, "the focus", `document.activeElement.id`); got != "hero-dash-link" {
		t.Errorf("the focus is on %q, want the dashboard button", got)
	}

	setOffline(0)
	status("Box: online")
	if !chat() {
		t.Error("the chat button did not come back with the box")
	}
	if got, want := eval[string](p, "the chat address", `document.getElementById("hero-chat-link").getAttribute("href")`), "/messenger?box=harbour"; got != want {
		t.Errorf("the chat button opens %q, want %q, where nobody needs a key", got, want)
	}

	f.set([]standIn{{"kits", "Vancouver"}}, nil)
	status("Box: offline")
	if chat() {
		t.Error("the chat button is still there once the box has left the network")
	}
}
