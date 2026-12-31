package browser

// The Donate button in the head of the landing page and the dashboard, and the /donate page, in
// headless Chrome at 1920x1080 and 390x844. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run TestDonate ./test/browser/
//
// Screenshots go to dist/screenshots/ as <size>-donate-NN-<step>.png.

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/past5/communitytokens.org/internal/gateway"
)

func TestDonate(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []viewport{
		{name: "donate-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "donate-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) { donateWalk(t, vp) })
	}
}

// fits reports what runs past the edge of the screen: the page's width, and any image wider than
// its container or the window.
func fits(t *testing.T, p *tab, what string) {
	t.Helper()
	over := eval[float64](p, what+" sideways scroll", `document.documentElement.scrollWidth - window.innerWidth`)
	if over > 0 {
		t.Errorf("%s scrolls sideways by %.0f px", what, over)
	}
	wide := eval[[]string](p, what+" wide elements", `[...document.querySelectorAll("body *")]
		.filter(el => !el.closest(".ticker, .store .shop, .sky, .hall, .scene, .ground, .lintel, .mascot-row")) // the ticker and the shelf scroll in a box of their own, and frames and floors cut these pictures
		.filter(el => el.getClientRects().length && el.getBoundingClientRect().right > innerWidth + 0.5)
		.map(el => el.tagName.toLowerCase() + "." + el.className)`)
	if len(wide) > 0 {
		t.Errorf("%s: elements past the right edge: %q", what, wide)
	}
}

// headButton checks the head's DONATE image: shown, a link to /donate, named, and large enough.
func headButton(t *testing.T, p *tab, what string, inTitleBar bool) {
	t.Helper()
	p.wait(what+" head button", `(() => { const a = document.querySelector("header a.donate-head"); return !!a && a.getClientRects().length > 0; })()`, 5*time.Second)
	got := eval[map[string]any](p, what+" head button", `(() => {
		const a = document.querySelector("header a.donate-head"), i = a.querySelector("img"), r = a.getBoundingClientRect();
		const row = a.closest(".in"), head = (row || a.closest("header")).getBoundingClientRect(), edge = row ? parseFloat(getComputedStyle(row).paddingRight) : 0;
		return { href: a.getAttribute("href"), alt: i.alt, loaded: i.complete && i.naturalWidth > 0,
			width: r.width, right: head.right - edge - r.right, top: r.top - head.top, inView: r.bottom <= innerHeight };
	})()`)
	if got["href"] != "/donate" || got["alt"] != "Donate" || got["loaded"] != true {
		t.Errorf("%s head button: %v", what, got)
	}
	minWidth := 160.0
	switch {
	case inTitleBar:
		minWidth = 80 // the dashboard's title bar leaves 30 px of height
	case what == "landing page" && p.vp.mobile:
		minWidth = 84 // beside the name and the menu's button
	case what == "landing page":
		minWidth = 135
	}
	if w, _ := got["width"].(float64); w < minWidth {
		t.Errorf("%s head button is %.0f px wide, want at least %.0f to read", what, w, minWidth)
	}
	if r, _ := got["right"].(float64); r > 60 && !inTitleBar {
		t.Errorf("%s head button sits %.0f px from the right edge of the head, want the top right", what, r)
	}
	if got["inView"] != true {
		t.Errorf("%s head button is below the first screen", what)
	}
}

func donateWalk(t *testing.T, vp viewport) {
	s := startSite(t)
	p := newTab(t, vp)

	// ---- The head button on the landing page and the dashboard, with no payment link set ----
	p.do("open the landing page", chromedp.Navigate(s.origin+"/"))
	p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
	headButton(t, p, "landing page", false)
	fits(t, p, "landing page")
	p.snap("landing-top", "")
	p.do("open the dashboard", chromedp.Navigate(s.origin+"/dashboard"))
	p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
	if !vp.mobile {
		headButton(t, p, "dashboard", true)
	}
	fits(t, p, "dashboard")
	p.snap("dashboard-top", "")

	// The button leads to /donate, and on a phone, whose head has no room for it, the menu's Support does.
	if vp.mobile {
		p.click(".menu-door")
		p.click(`#menu a[href="/donate"]`)
	} else {
		p.click(`header a.donate-head`)
	}
	p.wait("the donation page", `location.pathname === "/donate" && document.fonts.status === "loaded"`, 10*time.Second)

	// ---- /donate without a payment link: the email line, no Stripe button ----
	p.wait("the email line", `!document.querySelector("[data-donate-fallback]").hidden`, 5*time.Second)
	got := eval[map[string]any](p, "the page", `(() => {
		const go = document.querySelector("a.donate-go"), mail = document.querySelector("[data-donate-fallback]");
		const line = document.querySelector("[data-donate-line]");
		return { goShown: go.getClientRects().length > 0, mail: mail.textContent.trim(), mailto: mail.querySelector("a").getAttribute("href"),
			footerShown: line.getClientRects().length > 0, h1: document.querySelector("h1").textContent.trim(),
			people: document.querySelector(".people").textContent.trim(), lede: document.querySelector(".lede").textContent.trim(),
			banners: [...document.querySelectorAll('main img:not([alt=""], .donate-go img)')].map(i => i.alt + "|" + (i.complete && i.naturalWidth > 0)),
			gift: document.querySelector("a.donate-gift").getAttribute("href") };
	})()`)
	if got["goShown"] != false || got["footerShown"] != false {
		t.Errorf("without a payment link the page shows a Stripe button or the footer Donate line: %v", got)
	}
	if got["mail"] != "To contribute now, email donations@communitytokens.org" || got["mailto"] != "mailto:donations@communitytokens.org" {
		t.Errorf("email line %q linking %q", got["mail"], got["mailto"])
	}
	if got["h1"] != "Support the Future of Public AI" || got["people"] != "By the People. For the People." ||
		got["lede"] != "Help build community-powered infrastructure, expand access to artificial intelligence and support a shared technological future." {
		t.Errorf("Sev's lines: %v", got)
	}
	if got["gift"] != "/#share-your-computer" {
		t.Errorf("the gift banner links to %q", got["gift"])
	}
	banners, _ := got["banners"].([]any)
	var seen []string
	for _, b := range banners {
		seen = append(seen, fmt.Sprint(b))
	}
	if strings.Join(seen, ",") != "Support Public AI. By the People. For the People.|true,Give the gift of compute: contribute compute power to Public AI|true" {
		t.Errorf("banners %q", seen)
	}
	fits(t, p, "donation page without a link")
	p.snap("donate-email", "")
	checkNames(t, p)

	// The gift banner leads to the share form.
	p.click(`a.donate-gift`)
	p.wait("the share form", `location.pathname === "/" && location.hash === "#share-your-computer"`, 10*time.Second)
	p.finish(s)

	// ---- /donate with a payment link: the Stripe button, no email line ----
	// The link is the admin donate-url setting here, not the flag: the page shows it with no restart.
	s2 := startSite(t)
	if err := gateway.Admin(t.Context(), s2.st, []string{"donate-url", donateURL}, io.Discard); err != nil {
		t.Fatal(err)
	}
	q := newTab(t, viewport{name: vp.name + "-link", width: vp.width, height: vp.height, scale: vp.scale, mobile: vp.mobile})
	q.do("open the donation page", chromedp.Navigate(s2.origin+"/donate"))
	q.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
	q.wait("the Stripe button", `!document.querySelector("a.donate-go").hidden`, 5*time.Second)
	got = eval[map[string]any](q, "the page", `(() => {
		const go = document.querySelector("a.donate-go"), i = go.querySelector("img");
		return { href: go.href, target: go.target, rel: go.rel, alt: i.alt, loaded: i.complete && i.naturalWidth > 0,
			width: go.getBoundingClientRect().width, mailShown: document.querySelector("[data-donate-fallback]").getClientRects().length > 0,
			footer: document.querySelector("[data-donate-line] a").href, footerShown: document.querySelector("[data-donate-line]").getClientRects().length > 0 };
	})()`)
	if got["href"] != donateURL || got["target"] != "_blank" || got["rel"] != "noopener noreferrer" || got["alt"] != "Donate" || got["loaded"] != true {
		t.Errorf("Stripe button: %v", got)
	}
	if got["mailShown"] != false {
		t.Error("the email line shows beside the Stripe button")
	}
	if got["footerShown"] != true || got["footer"] != donateURL {
		t.Errorf("footer line: %v", got)
	}
	if w, _ := got["width"].(float64); w < 200 {
		t.Errorf("the Stripe button is %.0f px wide", w)
	}
	fits(t, q, "donation page with a link")
	q.snap("donate-link", "")
	q.finish(s2)
}

// TestDonateHeadDirect: with a payment link set, every Donate button (including the head Donate
// image) opens the Stripe page directly in a new tab, while the nav Support link always opens
// /donate (SupportPublicAI.exe); with no payment link set, the head Donate button falls back to
// /donate.
func TestDonateHeadDirect(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []viewport{
		{name: "donate-direct-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "donate-direct-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			const probe = `(() => {
				const a = document.querySelector("header a.donate-head"), i = a && a.querySelector("img");
				const nav = document.querySelector('header nav a[href="/donate"]');
				return { href: a ? a.href : "", target: a ? a.target : "", rel: a ? a.rel : "",
					label: a ? a.getAttribute("aria-label") : "", alt: i ? i.alt : "",
					loaded: !!i && i.complete && i.naturalWidth > 0,
					navText: nav ? nav.textContent.trim() : "", navHref: nav ? nav.href : "" };
			})()`
			for _, link := range []string{donateURL, ""} {
				s := startSite(t)
				if err := s.gw.SetDonateURL(link); err != nil {
					t.Fatal(err)
				}
				p := newTab(t, vp)
				for _, path := range []string{"/", "/dashboard", "/badges", "/leaderboard"} {
					what := fmt.Sprintf("%s with link %q", path, link)
					p.do("open "+path, chromedp.Navigate(s.origin+path))
					p.wait("fonts", `document.fonts.status === "loaded"`, 10*time.Second)
					want := s.origin + "/donate"
					if link != "" {
						want = link
						p.wait(what+" head link", `document.querySelector("header a.donate-head").href === "`+link+`"`, 5*time.Second)
					} else {
						pause(t.Context(), 500*time.Millisecond) // /api/site has answered
					}
					got := eval[map[string]any](p, what, probe)
					if got["href"] != want || got["label"] != "Donate" || got["alt"] != "Donate" || got["loaded"] != true {
						t.Errorf("%s: head link %v, want href %s", what, got, want)
					}
					if got["navText"] != "Support Public AI" || got["navHref"] != s.origin+"/donate" {
						t.Errorf("%s: nav Support link %v, want %s/donate", what, got, s.origin)
					}
					wantTarget, wantRel := "", ""
					if link != "" {
						wantTarget, wantRel = "_blank", "noopener noreferrer"
					}
					if got["target"] != wantTarget || got["rel"] != wantRel {
						t.Errorf("%s: head link opens %q rel %q, want %q %q", what, got["target"], got["rel"], wantTarget, wantRel)
					}
				}
			}
		})
	}
}
