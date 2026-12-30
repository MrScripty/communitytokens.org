package browser

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestMobileTwoTapOnboarding verifies Issue #247, Issue #255, and Issue #324 on a 375x812 mobile
// viewport:
//  1. A first-time visitor lands on / and sees the clear paths (Try Public AI, Join the Community, Share
//     your computer) with zero sideways scroll, and Developer API reachable in one tap, which opens its form.
//  2. Tap 1 ("Try Public AI") opens /messenger without any key in the URL or history, hiding the
//     raw key paste bar on mobile and showing the Start Public AI Chat card with the privacy notice,
//     default-checked remember checkbox, and shared-device warning.
//  3. Tap 2 ("Accept & Start Chatting") calls POST /api/keys with {"accept":true,"session":true},
//     remembers only the 24-hour session key in localStorage under ct.messenger.session.v1 (zero
//     sessionStorage or cookies; never in location.href), focuses the chat input, and lets the
//     visitor send a prompt to the stub box and receive a streamed reply without copying or pasting
//     any API key.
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
		.map(s => { const el = document.querySelector(s); return el ? (el.querySelector("b") || el).textContent.trim() + "@" + el.getAttribute("href") : "missing"; })
		.join("|")`)
	if want := "Try Public AI@/messenger|Join the Community@#join-the-community|Share your computer@#share-your-computer"; paths != want {
		t.Errorf("landing paths = %q, want %q", paths, want)
	}

	// Developer API section is reachable in one tap from the landing page.
	if got := p.eval("developer api link", `(() => {
		const a = document.querySelector('.begin a[href="#get-an-api-key"]');
		if (!a) return "missing";
		const r = a.getBoundingClientRect();
		return r.width > 0 && r.height > 0 ? a.textContent.trim() : "hidden";
	})()`); got != "Get an API key" {
		t.Errorf("developer api link = %q, want Get an API key", got)
	}
	p.click(`.begin a[href="#get-an-api-key"]`)
	p.wait("developer key section visible", `document.querySelector("#key-button").checkVisibility() && location.hash === "#get-an-api-key"`, 5*time.Second)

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
	if !p.check("remember checkbox checked with shared-device warning", `(() => {
		const cb = document.querySelector("#quick-start-remember");
		const warn = document.querySelector("#quick-start-warning");
		return !!cb && cb.checked && !!warn && warn.textContent.includes("Uncheck on a shared or public computer.");
	})()`) {
		t.Error("remember checkbox is not checked by default or shared-device warning is missing")
	}
	checkChatPage(t, p)
	p.snap("mobile-quickstart", "")

	// Tap 2: Accept & Start Chatting -> mints a 24-hour session key, hides card, focuses input.
	p.click("#quick-start-btn")
	p.wait("session key active", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden`, 10*time.Second)

	if got := p.eval("url after tap 2", `location.href`); got != s.origin+"/messenger" || strings.Contains(got, "ctk_") || strings.Contains(got, "#k=") {
		t.Errorf("key leaked into location.href: %q", got)
	}
	if got := p.text("#key-held .key-badge"); got != "Session active" {
		t.Errorf("session badge = %q, want Session active", got)
	}
	if got := p.text("#key-forget"); got != "Forget session" {
		t.Errorf("forget button = %q, want Forget session", got)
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

	// Verify scoped session storage (ADR 0041): only ct.messenger.session.v1 in localStorage,
	// zero sessionStorage, zero cookies, and no key in any requested URL.
	if !p.check("scoped session storage", `(() => {
		if (localStorage.length !== 1 || sessionStorage.length !== 0 || document.cookie !== "") return false;
		const raw = localStorage.getItem("ct.messenger.session.v1");
		if (!raw) return false;
		const obj = JSON.parse(raw);
		return typeof obj.key === "string" && obj.key.startsWith("ctk_") && Date.parse(obj.expires_at) > Date.now();
	})()`) {
		t.Error("expected only ct.messenger.session.v1 in localStorage with zero sessionStorage and cookies")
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

// TestRememberedSessionKey verifies Issue #324 (ADR 0041) end to end in headless Chrome:
//  1. Minting a 24-hour session key with Remember checked (default) survives a full reload of
//     /messenger, focuses #message, and sends a second prompt without minting a second key.
//  2. Clicking "Forget session" clears localStorage and returns to #quick-start.
//  3. Unchecking Remember before accepting leaves localStorage empty and does not survive reload.
//  4. Expired or malformed stored entries are purged automatically on load and show #quick-start.
//  5. Manually pasting a developer key does not write to localStorage.
//  6. A 401 refusal from the gateway clears any stored session key from localStorage.
func TestRememberedSessionKey(t *testing.T) {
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

	waitConnected := func(label string) {
		p.wait(label, `document.fonts.status === "loaded" &&
			document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`, 15*time.Second)
	}
	keyCount := func() int {
		n, err := s.st.CountEvents(t.Context(), store.EventKeyIssued, time.Unix(0, 0))
		if err != nil {
			t.Fatalf("count key_issued events: %v", err)
		}
		return n
	}

	// 1. Mint with Remember checked (default), reload /messenger, and send a second prompt
	// without minting a second key.
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready")
	if !p.check("quick-start open and remember checked", `!document.querySelector("#quick-start").hidden && document.querySelector("#quick-start-remember").checked`) {
		t.Fatal("expected #quick-start visible with #quick-start-remember checked by default")
	}
	p.click("#quick-start-btn")
	p.wait("remembered session active", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden`, 10*time.Second)
	if got := keyCount(); got != 1 {
		t.Fatalf("keys issued after first session mint = %d, want 1", got)
	}
	p.send("First remembered prompt", true)
	p.waitAnswered(1, 15*time.Second)

	// Full reload / revisit of /messenger: session restores automatically with no second key.
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready after reload")
	if !p.check("restored session active and focused", `document.querySelector("#quick-start").hidden &&
		!document.querySelector("#key-held").hidden &&
		document.querySelector("#key-badge").textContent === "Session active" &&
		document.querySelector("#key-forget").textContent === "Forget session" &&
		document.activeElement && document.activeElement.id === "message"`) {
		t.Fatal("remembered session key did not restore cleanly across reload")
	}
	p.send("Second remembered prompt after reload", true)
	p.waitAnswered(1, 15*time.Second)
	if got := keyCount(); got != 1 {
		t.Errorf("keys issued after reload and second prompt = %d, want 1 (reused remembered key)", got)
	}

	// 2. Clicking "Forget session" clears localStorage and returns to #quick-start.
	p.click(`.task a[href="#toolbar"]`) // on a phone the key lies on the sheet above the taskbar
	p.click("#key-forget")
	p.wait("session forgotten", `!document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden`, 5*time.Second)
	if !p.check("storage cleared on forget", `localStorage.length === 0 && sessionStorage.length === 0 && document.cookie === ""`) {
		t.Error("Forget session did not clear localStorage")
	}

	// 3. Unchecking Remember leaves localStorage empty and does not survive reload.
	p.click("#quick-start-remember")
	if !p.check("remember unchecked", `!document.querySelector("#quick-start-remember").checked`) {
		t.Fatal("could not uncheck #quick-start-remember")
	}
	p.click("#quick-start-btn")
	p.wait("ephemeral session active", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden`, 10*time.Second)
	if !p.check("zero storage when unchecked", `localStorage.length === 0 && sessionStorage.length === 0 && document.cookie === ""`) {
		t.Error("localStorage was written even though Remember was unchecked")
	}
	p.send("Ephemeral session prompt", true)
	p.waitAnswered(1, 15*time.Second)
	if got := keyCount(); got != 2 {
		t.Errorf("keys issued after ephemeral session mint = %d, want 2", got)
	}
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready after ephemeral reload")
	if !p.check("ephemeral session did not persist", `!document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden && localStorage.length === 0`) {
		t.Error("unchecked session unexpectedly persisted across reload")
	}

	// 4. Expired and malformed stored entries are purged automatically on load.
	p.do("seed expired session", chromedp.Evaluate[chromedp.Void](`localStorage.setItem("ct.messenger.session.v1", JSON.stringify({
		key: "ctk_" + "a".repeat(32),
		expires_at: "2020-01-01T00:00:00Z"
	}))`))
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready after expired entry")
	if !p.check("expired entry purged", `localStorage.length === 0 && !document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden`) {
		t.Error("expired stored session was not purged on load")
	}

	p.do("seed malformed session", chromedp.Evaluate[chromedp.Void](`localStorage.setItem("ct.messenger.session.v1", "{not-json")`))
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready after malformed entry")
	if !p.check("malformed entry purged", `localStorage.length === 0 && !document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden`) {
		t.Error("malformed stored session was not purged on load")
	}

	// 5. Manually pasting a developer key does not write to localStorage.
	var devKey struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true}, nil, &devKey)
	p.click("#quick-start-paste")
	p.wait("paste key field visible", `getComputedStyle(document.querySelector("#key-ask")).display !== "none"`, 5*time.Second)
	p.typeInto("#key", devKey.Key)
	p.click("#key-use")
	p.wait("developer key active", `!document.querySelector("#key-held").hidden && document.querySelector("#key-badge").textContent === "Key active"`, 5*time.Second)
	if got := p.text("#key-forget"); got != "Forget key" {
		t.Errorf("developer key forget button = %q, want Forget key", got)
	}
	if !p.check("manual developer key not stored", `localStorage.length === 0 && sessionStorage.length === 0 && document.cookie === ""`) {
		t.Error("manually pasted developer key was written to browser storage")
	}
	p.send("Developer key prompt", true)
	p.waitAnswered(1, 15*time.Second)
	if !p.check("developer key still not stored", `localStorage.length === 0`) {
		t.Error("localStorage was written while using a manual developer key")
	}

	// 6. A 401 refusal clears any stored session key from localStorage.
	p.click(`.task a[href="#toolbar"]`) // on a phone the key lies on the sheet above the taskbar
	p.click("#key-forget")
	p.open(s.origin + "/messenger")
	waitConnected("messenger ready before 401 test")
	p.click("#quick-start-btn")
	p.wait("session active before disable", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden && localStorage.length === 1`, 10*time.Second)
	label := p.eval("stored session key label", `JSON.parse(localStorage.getItem("ct.messenger.session.v1")).key.slice(4, 10)`)
	if _, err := s.st.DisableKey(t.Context(), label); err != nil {
		t.Fatalf("disable session key %s: %v", label, err)
	}
	p.expect("/v1/chat/completions", http.StatusUnauthorized)
	p.send("Prompt after 401 disable", true)
	p.wait("401 cleared session", `!document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden && localStorage.length === 0`, 10*time.Second)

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
