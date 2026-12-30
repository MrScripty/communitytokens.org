package browser

import (
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestSecurityPage: a link to a section, such as the one beside the box that everybody ticks for a key, arrives
// there and stays, with the list of questions folded on a phone. On a laptop the list stands open beside the
// paper and marks the section one reads, also when the window fills the screen.
func TestSecurityPage(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	t.Run("phone", func(t *testing.T) {
		p := newTab(t, viewport{name: "security-390", width: 390, height: 844, scale: 1, mobile: true})
		openShowcase(p, s.origin+"/security#community-rules")
		pause(t.Context(), 600*time.Millisecond) // everything that loads late has loaded
		if got := eval[float64](p, "the rules", `document.querySelector("#community-rules").getBoundingClientRect().top`); got < -1 || got > 40 {
			t.Errorf("the rules begin at %.0f px", got)
		}
		if eval[bool](p, "the list", `document.querySelector(".jump").open`) {
			t.Error("the list of questions is open on a phone")
		}
		p.snap("rules", "")
		p.click(".jump summary")
		p.click(`.jump a[href="#q-resources"]`)
		p.wait("the section", `Math.abs(document.querySelector("#q-resources").getBoundingClientRect().top) < 40`, 3*time.Second)
	})
	// The FAQ promises the full answer, and its buttons lead to a question.
	t.Run("from the FAQ", func(t *testing.T) {
		p := newTab(t, viewport{name: "security-from-faq", width: 390, height: 844, scale: 1, mobile: true})
		openShowcase(p, s.origin+"/faq#private")
		p.click(`#private a[href="/security#q-prompts"]`)
		p.wait("the whole answer", `location.pathname === "/security" && document.querySelector("#q-prompts .more").open`, 5*time.Second)
		pause(t.Context(), 600*time.Millisecond)
		if got := eval[float64](p, "the question", `document.querySelector("#q-prompts").getBoundingClientRect().top`); got < -1 || got > 40 {
			t.Errorf("the question begins at %.0f px", got)
		}
		p.snap("answer", "")
		p.click(".jump summary")
		p.click(`.jump a[href="#q-resources"]`)
		p.wait("the next question", `Math.abs(document.querySelector("#q-resources").getBoundingClientRect().top) < 40`, 3*time.Second)
		if eval[bool](p, "its whole answer", `document.querySelector("#q-resources .more").open`) {
			t.Error("the list of the page opens a whole answer, where the short one comes first")
		}
	})
	t.Run("laptop", func(t *testing.T) {
		p := newTab(t, viewport{name: "security-1440", width: 1440, height: 900, scale: 1})
		openShowcase(p, s.origin+"/security")
		const marked = `[...document.querySelectorAll('.jump a[aria-current="true"]')].map((a) => a.hash).join()`
		for _, filled := range []bool{false, true} {
			if filled {
				p.click("#security-faq .tb-max")
			}
			for _, id := range []string{"q-access", "q-abuse", "q-prompts", "q-resources", "q-governance", "community-rules"} {
				p.do("press "+id, chromedp.Click(chromedp.CSS(`.jump a[href="#`+id+`"]`)))
				p.wait(fmt.Sprintf("%s marked, on the whole screen %v", id, filled), marked+` === "#`+id+`"`, 3*time.Second)
				if !eval[bool](p, "in sight", `(() => { const r = document.querySelector("#`+id+` h3").getBoundingClientRect(); return r.top >= 0 && r.bottom < innerHeight - 52; })()`) {
					t.Errorf("%s is out of sight, on the whole screen %v", id, filled)
				}
			}
			p.snap(map[bool]string{true: "filled", false: "sections"}[filled], "")
		}
	})
	t.Run("without scripts", func(t *testing.T) {
		p := newTab(t, viewport{name: "security-no-scripts", width: 1440, height: 900, scale: 1})
		scriptsOff(p)
		p.do("open", chromedp.Navigate(s.origin+"/security"))
		settles(p, "the paper", `document.querySelectorAll(".chapter").length === 6 && [...document.querySelectorAll(".chapter")].every((c) => c.checkVisibility())`)
		if got := eval[[]string](p, "buttons that need a script", `[...document.querySelectorAll("button")].filter((b) => b.checkVisibility() && !b.hasAttribute("popovertarget")).map((b) => b.getAttribute("aria-label") || b.textContent.trim())`); len(got) > 0 {
			t.Errorf("without scripts the page shows %q, which do nothing", got)
		}
		p.do("open the list", chromedp.Click(chromedp.CSS(".jump summary")))
		settles(p, "the list", `document.querySelector(".jump a").checkVisibility()`)
		p.snap("page", "")
	})
}
