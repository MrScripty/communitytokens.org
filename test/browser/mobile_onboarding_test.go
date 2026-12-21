package browser

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/past5/communitytokens.org/internal/agent"
)

// TestMobileTwoTapOnboarding verifies Issue #247 and Issue #255 on a 375x812 mobile viewport:
//  1. A first-time visitor lands on / and sees the three clear paths (Try Public AI, Join the
//     Community, Share Compute) with zero sideways scroll, and Developer API reachable in one tap.
//  2. Tap 1 ("Try Public AI") opens /messenger without any key in the URL or history, hiding the
//     raw key paste bar on mobile and showing the Start Public AI Chat card with the privacy notice.
//  3. Tap 2 ("Accept & Start Chatting") calls POST /api/keys with {"accept":true,"session":true},
//     holds the 24-hour session key in page memory alone (zero localStorage, sessionStorage, or
//     cookies; never in location.href), focuses the chat input, and lets the visitor send a prompt
//     to the stub box and receive a streamed reply without copying or pasting any API key.
func TestMobileTwoTapOnboarding(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}

	s := startChatSite(t)
	eng := startChatEngine(t)
	env := chatEnroll(t, s, eng.url, &chatBuffer{})
	runCtx, stopAgent := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		if err := agent.Run(runCtx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() {
		stopAgent()
		<-ran
	})

	vp := chatViewport{name: "375x812", width: 375, height: 812, scale: 2, mobile: true}
	p := newChatTab(t, vp)

	// Landing page on a 375 px phone viewport.
	p.open(s.origin + "/")
	p.wait("landing ready", `document.fonts.status === "loaded" && !!document.querySelector("#try-public-ai")`, 10*time.Second)

	if over := chatRun(p, "landing sideways scroll", chromedp.Evaluate[float64](`document.documentElement.scrollWidth - window.innerWidth`)); over > 0 {
		t.Errorf("landing page scrolls sideways by %.0f px at 375 px", over)
	}

	// Verify the three unmistakable paths and one-tap Developer API link.
	paths := p.eval("three paths", `["#try-public-ai", "#join-community", "#share-compute"]
		.map(s => { const el = document.querySelector(s); return el ? el.textContent.trim() + "@" + el.getAttribute("href") : "missing"; })
		.join("|")`)
	if want := "Try Public AI@/messenger|Join the Community@#compute-community-centre|Share Compute@#share-your-computer"; paths != want {
		t.Errorf("landing paths = %q, want %q", paths, want)
	}

	// Developer API section is reachable in one tap from the landing page.
	if got := p.eval("developer api link", `(() => {
		const a = document.querySelector('.hero-secondary a[href="#get-an-api-key"]');
		if (!a) return "missing";
		const r = a.getBoundingClientRect();
		return r.width > 0 && r.height > 0 ? a.textContent.trim() : "hidden";
	})()`); got != "Get an API key" {
		t.Errorf("developer api link = %q, want Get an API key", got)
	}
	p.click(`.hero-secondary a[href="#get-an-api-key"]`)
	p.wait("developer key section visible", `!!document.querySelector("#key-button") && location.hash === "#get-an-api-key"`, 5*time.Second)

	// Scroll back up and execute Tap 1: Try Public AI -> /messenger.
	p.do("scroll top", chromedp.Evaluate[chromedp.Void](`window.scrollTo(0, 0)`))
	p.click("#try-public-ai")
	// Clicking an <a> swaps the page's execution context mid-poll; retry on context swap.
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := chromedp.Run(p.ctx, chromedp.Poll[chromedp.Void](`location.pathname === "/messenger" &&
			document.fonts.status === "loaded" &&
			!!document.querySelector("#quick-start") &&
			!document.querySelector("#quick-start").hidden &&
			document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`,
			chromedp.WithPollingInterval(100*time.Millisecond), chromedp.WithPollingTimeout(time.Until(deadline))))
		if err == nil {
			break
		}
		if (!strings.Contains(err.Error(), "Cannot find context") && !strings.Contains(err.Error(), "Execution context was destroyed")) || time.Now().After(deadline) {
			t.Fatalf("waiting for messenger quick-start ready: %v", err)
		}
		pause(t.Context(), 100*time.Millisecond)
	}

	if got := p.eval("messenger url before tap 2", `location.href`); got != s.origin+"/messenger" {
		t.Errorf("messenger url = %q, want %q", got, s.origin+"/messenger")
	}

	// On 375 px mobile, the raw key paste bar stays hidden behind the secondary toggle.
	if !p.check("raw key paste hidden on mobile", `getComputedStyle(document.querySelector("#key-ask")).display === "none"`) {
		t.Error("raw #key-ask paste bar should be hidden by default on 375 px mobile")
	}
	if !p.check("quick-start visible on mobile", `!document.querySelector("#quick-start").hidden &&
		document.querySelector("#quick-start-btn").getBoundingClientRect().height >= 36`) {
		t.Error("Start Public AI Chat card is not visible or tappable at 375 px")
	}
	checkChatPage(t, p)
	p.snap("mobile-quickstart", "")

	// Tap 2: Accept & Start Chatting -> mints a 24-hour session key in memory, hides card, focuses input.
	p.click("#quick-start-btn")
	p.wait("session key active", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden`, 10*time.Second)

	if got := p.eval("url after tap 2", `location.href`); got != s.origin+"/messenger" || strings.Contains(got, "ctk_") || strings.Contains(got, "#k=") {
		t.Errorf("key leaked into location.href: %q", got)
	}
	if got := p.text("#key-held .key-badge"); got != "Session active" {
		t.Errorf("session badge = %q, want Session active", got)
	}
	if !p.check("message focused", `document.activeElement && document.activeElement.id === "message"`) {
		t.Error("message input was not focused after starting chat session")
	}

	// Visitor sends a prompt immediately with zero copy/paste and gets a streamed reply.
	p.send("Hello from mobile!", true)
	p.waitAnswered(1, 15*time.Second)
	lines := p.lines()
	if len(lines) < 2 || !strings.Contains(lines[1], "Two screens glow") {
		t.Errorf("expected streamed reply from stub box, got %q", lines)
	}

	// Verify zero browser storage and no key in any requested URL.
	if !p.check("zero browser storage", `localStorage.length === 0 && sessionStorage.length === 0 && document.cookie === ""`) {
		t.Error("browser storage or cookies were written during onboarding")
	}
	p.snap("mobile-chat-reply", "")
	checkChatPage(t, p)

	p.collectCSP()
	for _, v := range p.csp {
		p.fail("CSP violation: %s", v)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, u := range p.urls {
		if strings.Contains(u, "ctk_") || strings.Contains(u, "#k=") {
			t.Errorf("key appeared in request URL %s", u)
		}
	}
	for _, pr := range p.problems {
		t.Error(pr)
	}
}
