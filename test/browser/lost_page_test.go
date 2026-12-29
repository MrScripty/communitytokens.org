package browser

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestLostPage: somebody who types a wrong address sees the alley, where they are and every way on, whole on the
// first screen of a laptop and of a phone. The hint leads to the page that was meant, the notice at the shop to
// the form for a computer, and all of it works without a script.
func TestLostPage(t *testing.T) {
	skipWithoutBrowser(t)
	s := startShelves(t)
	const whole = `[...document.querySelectorAll("#lost-sign, .line, .meant, .way")].filter((el) => {
		const r = el.getBoundingClientRect();
		return r.top < 0 || r.left < 0 || r.right > innerWidth || r.bottom > document.querySelector(".task").getBoundingClientRect().top;
	}).map((el) => el.textContent.trim().slice(0, 30))`
	for _, vp := range []viewport{
		{name: "lost-1920", width: 1920, height: 1080, scale: 1},
		{name: "lost-1440", width: 1440, height: 900, scale: 1},
		{name: "lost-1366", width: 1366, height: 768, scale: 1},
		{name: "lost-1024", width: 1024, height: 768, scale: 1},
		{name: "lost-390", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.expect("/dashbord", http.StatusNotFound)
			p.expect("/nowhere/at-all", http.StatusNotFound)
			openShowcase(p, s.origin+"/nowhere/at-all")
			if got := eval[[]string](p, "what the first screen lacks", whole); len(got) > 0 {
				t.Errorf("the first screen cuts %q", got)
			}
			if got := eval[int](p, "ways", `document.querySelectorAll(".way").length`); got < 3 {
				t.Errorf("%d ways out", got)
			}
			// The notice hangs in front of the shop, whole and over no face.
			if got := eval[string](p, "the notice", `(() => {
				const at = (sel) => document.querySelector(sel).getBoundingClientRect();
				const n = at(".free"), shop = at(".shop"), pc = at(".asleep");
				if (n.left < 0 || n.right > innerWidth || n.bottom > shop.bottom || n.top < shop.top) return "hangs outside the shop";
				return n.right > pc.left + pc.width * 0.16 && n.top < pc.top + pc.height * 0.6 && n.bottom > pc.top ? "covers the computer" : "";
			})()`); got != "" {
				t.Errorf("the notice %s", got)
			}
			p.snap("nowhere", "")
			openShowcase(p, s.origin+"/dashbord")
			if got := eval[[]string](p, "what the first screen lacks", whole); len(got) > 0 {
				t.Errorf("with a hint the first screen cuts %q", got)
			}
			p.snap("hint", "")
			// With the way to the human team, which the site has or gets, all of it still fits, and beside the
			// window the shop shows its sleeper, or on a small screen its sign.
			if got := eval[int](p, "ways with the Sysop's", `(() => {
				const ways = document.querySelector(".ways");
				if (!ways.querySelector('[href="/sysop"]')) {
					const li = ways.lastElementChild.cloneNode(true);
					li.querySelector("b").textContent = "Message the Sysop";
					li.querySelector("span").textContent = "Contact our human team";
					ways.append(li);
				}
				return ways.children.length;
			})()`); got != 4 {
				t.Errorf("%d ways with the Sysop's", got)
			}
			if got := eval[[]string](p, "what the first screen lacks", whole); len(got) > 0 {
				t.Errorf("with a hint and four ways the first screen cuts %q", got)
			}
			beside := map[int]string{1024: ".tubes", 1366: ".asleep", 1440: ".asleep", 1920: ".asleep"}[int(vp.width)]
			if beside != "" && !eval[bool](p, beside+" in sight", `document.querySelector("`+beside+`").getBoundingClientRect().bottom <= document.querySelector(".task").getBoundingClientRect().top`) {
				t.Errorf("with a hint and four ways the shop sinks: %s is out of sight", beside)
			}
			p.snap("hint-four", "")
			p.click(".meant")
			p.wait("the dashboard", `location.pathname === "/dashboard"`, 10*time.Second)
			openShowcase(p, s.origin+"/nowhere/at-all")
			p.click(".free")
			p.wait("the form for a computer", `location.pathname === "/" && location.hash === "#share-your-computer"`, 10*time.Second)
			p.finish(s)
		})
	}
	t.Run("in motion", func(t *testing.T) {
		p := newTab(t, viewport{name: "lost-motion", width: 1440, height: 900, scale: 1})
		p.do("motion", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error { return setMotion(ctx, tg, "no-preference") }))
		openShowcase(p, s.origin+"/404")
		const moving = `document.getAnimations().filter((a) => a.playState === "running").length`
		p.wait("the sleeper, the cat and the loose wire", moving+` >= 5`, 5*time.Second)
		p.click(".tray .calm")
		p.wait("a still alley", moving+` === 0`, 5*time.Second)
		p.click(".tray .calm")
		p.finish(s)
	})
	t.Run("without scripts", func(t *testing.T) {
		p := newTab(t, viewport{name: "lost-no-scripts", width: 390, height: 844, scale: 2, mobile: true})
		p.expect("/dashbord", http.StatusNotFound)
		scriptsOff(p)
		p.do("open", chromedp.Navigate(s.origin+"/dashbord"))
		settles(p, "the ways", `[...document.querySelectorAll(".way, .meant, .free")].length >= 5 && [...document.querySelectorAll(".way, .meant, .free")].every((a) => a.checkVisibility())`)
		if got := eval[[]string](p, "buttons that need a script", `[...document.querySelectorAll("button")].filter((b) => b.checkVisibility() && !b.hasAttribute("popovertarget")).map((b) => b.textContent.trim())`); len(got) > 0 {
			t.Errorf("without scripts the page shows %q, which do nothing", got)
		}
		p.snap("page", "")
	})
}
