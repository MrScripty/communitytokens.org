package browser

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestCallerLeft: a call whose caller stopped waiting (499 in the ledger) reads as that, in the calm
// colour of the lines beside it, and a call that failed keeps its status and the colour of a failure.
func TestCallerLeft(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	f := startFakeAPI(t)
	call := func(id, status int) map[string]any {
		return map[string]any{"id": id, "ts": time.Now().UTC().Add(time.Duration(id-60) * time.Second).Format(time.RFC3339), "kind": "call",
			"box": "sevslaptop", "model": "qwen2.5:0.5b", "status": status}
	}
	f.set(typical[:2], []map[string]any{call(1, 499), call(2, 503)})

	p := newTab(t, viewport{name: "caller-left-1440", width: 1440, height: 900, scale: 1})
	p.name = "dash"
	p.do("open the dashboard", chromedp.Navigate(f.origin()+"/dashboard"))
	p.wait("both lines", `document.querySelectorAll("#activity li").length === 2 && document.querySelectorAll("#console-lines .line").length === 2`, 10*time.Second)
	for _, c := range []struct {
		where, lines string
		want         []string
	}{
		{"Recent Activity", `[...document.querySelectorAll("#activity li")].map((li) => [li, li.textContent.replace(/^[\d:]+\s*/, "")])`,
			[]string{"bad: A call to sevslaptop ended with status 503", "A caller stopped waiting for sevslaptop"}},
		{"the console", `[...document.querySelectorAll("#console-lines .line")].map((li) => [li, li.textContent.replace(/^\S+\s*/, "")])`,
			[]string{"caller stopped waiting sevslaptop qwen2.5:0.5b", "bad: call ended sevslaptop qwen2.5:0.5b status 503"}},
	} {
		got := eval[[]string](p, c.where, c.lines+`.map(([li, words]) => (li.querySelector(".bad") ? "bad: " : "") + words)`)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s reads %q, want %q", c.where, got, c.want)
		}
	}
	p.finish(&site{port: f.port})
}
