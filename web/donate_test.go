package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// donateImages are April's art, cut and sized for the pages: each display size in PNG and WebP,
// at 1x and 2x.
var donateImages = []string{
	"donate-button-240", "donate-button-480", "donate-button-440", "donate-button-880",
	"support-public-ai-680", "support-public-ai-1360", "gift-of-compute-680", "gift-of-compute-1360",
}

// TestDonateRoute: /donate serves the donation page, and only at that address.
func TestDonateRoute(t *testing.T) {
	h := Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/donate", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" || rec.Header().Get("ETag") == "" {
		t.Fatalf("/donate: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), "Support the Future of Public AI") {
		t.Error("/donate does not serve the donation page")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "HEAD", "/donate", nil))
	if rec.Code != 200 {
		t.Errorf("HEAD /donate: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/donate", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /donate: %d", rec.Code)
	}
	for _, p := range []string{"/donate.html", "/donate/", "/donate.js/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
		if rec.Code != 404 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/donate.js", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("/donate.js: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// TestDonateImages: each cut image is served as PNG and WebP and stays small.
func TestDonateImages(t *testing.T) {
	h := Handler()
	for _, name := range donateImages {
		for ext, ct := range map[string]string{"png": "image/png", "webp": "image/webp"} {
			p := "/img/donate/" + name + "." + ext
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
			if rec.Code != 200 || rec.Header().Get("Content-Type") != ct {
				t.Errorf("%s: %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
				continue
			}
			if n := rec.Body.Len(); n > 300*1024 {
				t.Errorf("%s is %d bytes, want under 300 KB", p, n)
			}
		}
	}
}

// TestDonatePage: Sev's three lines verbatim, the banners with their alt text, the button, the
// email line, the footer line and the scripts the page runs under the CSP.
func TestDonatePage(t *testing.T) {
	html := squash(read(t, "donate.html"))
	for _, want := range []string{
		`lang="en-CA"`,
		"<title>Support the Future of Public AI</title>",
		`<h1>Support the Future of Public AI</h1>`,
		`<p class="people">By the People. For the People.</p>`,
		`<p class="lede">Help build community-powered infrastructure, expand access to artificial intelligence and support a shared technological future.</p>`,
		`alt="Support Public AI. By the People. For the People."`,
		`alt="Give the gift of compute: contribute compute power to Public AI"`,
		`<a class="donate-gift" href="/#share-your-computer"`,
		`<a class="donate-go" data-donate target="_blank" rel="noopener noreferrer" hidden aria-label="Donate">`,
		`<p class="donate-mail" data-donate-fallback hidden>To give now, email <a href="mailto:sev@economyofwisdom.com">sev@economyofwisdom.com</a>.</p>`,
		`<p data-donate-line hidden><a data-donate target="_blank" rel="noopener noreferrer">Donate</a> · ` +
			"The Economy of Wisdom Foundation is a not-for-profit society, so it does not issue tax receipts.",
		`An initiative under the Economy of Wisdom Foundation · <a href="https://github.com/economyofwisdom/communitytokens.org" target="_blank" rel="noopener noreferrer">Contribute on GitHub</a>`,
		`© 2026 Economy of Wisdom Foundation · Code under <a href="https://www.gnu.org/licenses/agpl-3.0.en.html" rel="license">AGPL-3.0</a> · Artwork under <a href="https://creativecommons.org/licenses/by-nc-nd/4.0/">CC BY-NC-ND 4.0</a>`,
		`<li><a href="/showcase">Showcase</a></li>`,
		`<script src="/common.js" defer>`, `<script src="/donate.js" defer>`, `<script src="/window-buttons.js" defer>`,
		`<link rel="stylesheet" href="/frame.css"> <link rel="stylesheet" href="/donate.css">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("donate.html lacks %q", want)
		}
	}
	// The Stripe button is the DONATE image, and the banner comes before the heading.
	if !regexp.MustCompile(`<a class="donate-go"[^>]*>.*?/img/donate/donate-button-440\.webp.*?alt="Donate".*?</a>`).MatchString(html) {
		t.Error("the Stripe button is not the DONATE image")
	}
	if b, h := strings.Index(html, "support-public-ai-680"), strings.Index(html, "<h1>"); b < 0 || h < 0 || b > h {
		t.Error("the Support Public AI banner is not above the heading")
	}
	if strings.Contains(html, "<img") && strings.Contains(html, `href="https://donate.stripe.com`) {
		t.Error("the page hard-codes a Stripe link")
	}
	// One house-style pass over the visible words.
	words := strings.Replace(visible(read(t, "donate.html")), "Open Government Licence – Vancouver", "", 1) // the licence's own name, in the foot
	for _, bad := range []string{"—", "–", " just ", " really ", " basically ", " actually ", " simply "} {
		if strings.Contains(words, bad) {
			t.Errorf("donate.html has %q", bad)
		}
	}
	if regexp.MustCompile(`(?i)\bnot\b[^.]*,\s*(but\s+)?\b`).MatchString(strings.ReplaceAll(words, "not-for-profit", "")) {
		t.Errorf("donate.html has an X-not-Y sentence: %q", words)
	}
}

// TestThreeGifts: money, compute and time each have a window of their own with the way to begin. A shared
// computer stands beside the money, with a billboard, a heading and a big button as the money has. One line
// says where to get help, and without a script the page still tells how to give.
func TestThreeGifts(t *testing.T) {
	html := squash(read(t, "donate.html"))
	page := parsePage(t, "donate.html", html)
	const repo = "https://github.com/economyofwisdom/communitytokens.org"
	for id, want := range map[string][]string{
		"support-give": {`<h1>Support the Future of Public AI</h1>`, `Looking for help? Ask our human team: <a href="mailto:sev@economyofwisdom.com?subject=Help">sev@economyofwisdom.com</a>.`, `<noscript><p class="donate-mail">To give now, email <a href="mailto:sev@economyofwisdom.com">sev@economyofwisdom.com</a>.</p></noscript>`},
		"give-compute": {
			`<h2>Give the Gift of Compute</h2>`, `<a class="btn big go" href="/#share-your-computer">Share your computer</a>`,
			"Let your own AI model answer for the community. One command sets it up, and Ctrl-C stops it.", // the landing page's own words
			"a model in Ollama, LM Studio, vLLM or llama.cpp", `href="mailto:sev@economyofwisdom.com?subject=Community%20Tokens%20invite%20request&amp;body=`, `href="/browser-node"`,
			`or write to <span class="mail">sev@economyofwisdom.com</span>.`, // a mail link opens nothing on a computer without a mail program (ADR 0079)
		},
		"give-time": {`<h2 id="time-title">Give Your Time</h2>`, `href="` + repo + `/issues/new/choose"`, `href="` + repo + `/blob/main/CONTRIBUTING.md"`, `href="/showcase#add"`},
	} {
		if got := page.find(byID(id)); len(got) != 1 || !got[0].is("window") {
			t.Errorf("the page has no window #%s", id)
			continue
		}
		part, _, _ := strings.Cut(html[strings.Index(html, `id="`+id+`"`):], "</section>")
		for _, w := range want {
			if !strings.Contains(part, w) {
				t.Errorf("#%s lacks %q", id, w)
			}
		}
	}
	// Both billboards show a hand that presses. The one for money leads to the payment link once there is one,
	// and stays a picture while there is none.
	if want := `<a class="donate-board" data-donate target="_blank" rel="noopener noreferrer">`; !strings.Contains(html, want) {
		t.Errorf("the billboard for money lacks %q", want)
	}
	// The money and the compute are two halves of one floor, and the rest comes below them.
	at := -1
	for _, id := range []string{"support-give", "give-compute", "pathways", "give-time", "sustainability"} {
		i := strings.Index(html, `id="`+id+`"`)
		if i <= at {
			t.Errorf("#%s stands at %d, ahead of the part before it", id, i)
		}
		at = i
	}
	if n := len(page.find(byClass("side"))); n != 2 {
		t.Errorf("the first floor has %d halves, want one for the money and one for the compute", n)
	}
	if n := len(page.find(func(n *node) bool { return n.is("btn") && n.is("go") })); n != 1 {
		t.Errorf("%d buttons are lime, want the one that begins sharing a computer", n)
	}
	if n := strings.Count(html, "Looking for help?"); n != 1 {
		t.Errorf("%d lines say where to get help, want one", n)
	}
	for _, a := range page.find(func(n *node) bool { return n.tag == "a" && n.attr["target"] == "_blank" }) {
		if a.attr["rel"] != "noopener noreferrer" {
			t.Errorf("the link to %q opens a tab that can reach back", a.attr["href"])
		}
	}
}

// TestDonateHeadButton: index.html, dashboard.html, the showcase and the page of an entry carry April's
// DONATE image as a link to /donate in the site head, always shown, and no Donate button that waits for
// a payment link. On a phone the head of the showcase has no room for it, and its menu leads there.
func TestDonateHeadButton(t *testing.T) {
	for _, page := range []string{"index.html", "dashboard.html", "showcase.html", "entry.html"} {
		html := squash(read(t, page))
		head := regexp.MustCompile(`(?s)<header\b.*?</header>`).FindString(html)
		re := regexp.MustCompile(`<a class="donate-head" href="/donate" aria-label="Donate">.*?alt="Donate".*?</a>`)
		if !re.MatchString(head) {
			t.Errorf("%s: the head has no DONATE image linking to /donate: %q", page, head)
			continue
		}
		if m := re.FindString(head); strings.Contains(m, "hidden") || strings.Contains(m, "data-donate") ||
			!strings.Contains(m, "/img/donate/donate-button-240.webp") || !strings.Contains(m, "/img/donate/donate-button-480.webp 2x") {
			t.Errorf("%s: the head button is hidden, tied to the payment link or lacks its 1x and 2x files: %q", page, m)
		}
		if strings.Contains(html, `class="button go" data-donate`) {
			t.Errorf("%s still has the hidden Donate button", page)
		}
		if !strings.Contains(html, `<p data-donate-line hidden><a data-donate target="_blank" rel="noopener noreferrer">Donate</a> · `) {
			t.Errorf("%s lost its footer Donate line", page)
		}
	}
}

// TestSiteInfoFallback: common.js shows the email line when no payment link is set or the
// settings do not load, and the Stripe button when one is.
func TestSiteInfoFallback(t *testing.T) {
	js := read(t, "common.js")
	if !strings.Contains(js, "[data-donate-fallback]") {
		t.Error("common.js does not show the email line when there is no payment link")
	}
	if got := strings.TrimSpace(read(t, "donate.js")); !strings.Contains(got, "CT.siteInfo()") {
		t.Errorf("donate.js does not ask for the site's settings: %q", got)
	}
	if !strings.Contains(js, "header a.donate-head") {
		t.Error("common.js should point header a.donate-head directly to Stripe when donate_url is set")
	}
}

// TestNavSupportLink verifies every page's navigation bar links to /donate ("Support").
func TestNavSupportLink(t *testing.T) {
	for page, want := range map[string]string{
		"index.html":       `<li><a href="/donate">Support</a></li>`,
		"dashboard.html":   `<li><a class="button" href="/donate">Support</a></li>`,
		"badges.html":      `<li><a href="/donate">Support</a></li>`,
		"leaderboard.html": `<li><a href="/donate">Support</a></li>`,
		"showcase.html":    `<li><a href="/donate">Support</a></li>`,
		"hero.html":        `<li><a href="/donate">Support</a></li>`,
		"security.html":    `<li><a href="/donate">Support</a></li>`,
		"entry.html":       `<li><a href="/donate">Support</a></li>`,
		"donate.html":      `<a href="/donate" aria-current="page"><img src="/img/icons/seedling-24.png" width="24" height="24" alt="">Support</a></li>`, // in the Start menu
	} {
		if !strings.Contains(read(t, page), want) {
			t.Errorf("%s lacks Support nav link %q", page, want)
		}
	}
}
