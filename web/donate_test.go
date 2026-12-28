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
		`<link rel="stylesheet" href="/style.css">`,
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
	words := visible(read(t, "donate.html"))
	for _, bad := range []string{"—", "–", " just ", " really ", " basically ", " actually ", " simply "} {
		if strings.Contains(words, bad) {
			t.Errorf("donate.html has %q", bad)
		}
	}
	if regexp.MustCompile(`(?i)\bnot\b[^.]*,\s*(but\s+)?\b`).MatchString(strings.ReplaceAll(words, "not-for-profit", "")) {
		t.Errorf("donate.html has an X-not-Y sentence: %q", words)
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
		"donate.html":      `<li><a href="/donate" aria-current="page">Support</a></li>`,
	} {
		if !strings.Contains(read(t, page), want) {
			t.Errorf("%s lacks Support nav link %q", page, want)
		}
	}
}
