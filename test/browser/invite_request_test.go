package browser

// The request for an invite code (ADR 0098) in headless Chrome: the form on the landing page, the ways round it,
// and the answer on the steward's desk.
//
//	CT_BROWSER=1 go test -v -count=1 -run InviteRequest ./test/browser/

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// startRequests is a hub whose mails go out, so its landing page has the form.
func startRequests(t *testing.T) *site {
	t.Helper()
	s, _ := startDesk(t, nil)
	if err := os.WriteFile(filepath.Join(s.gw.AlertDir, "last-sent"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

// requestMails are the mails that wait in the folder. It takes them away, as the unit does.
func requestMails(t *testing.T, s *site) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(s.gw.AlertDir, "out", "*.mail"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // G304: the test's own folder
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(raw))
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func requestDir(p *tab) {
	p.t.Helper()
	p.dir = filepath.Join(p.dir, "invite")
	if err := os.MkdirAll(p.dir, 0o750); err != nil {
		p.t.Fatal(err)
	}
}

const (
	formOpen = `document.querySelector("#request-an-invite[open] #ask-form")?.checkVisibility() === true`
	// what lies in the open window past its edge, or too low for a thumb
	inWindow = `(() => { const w = document.querySelector("#request-an-invite"), b = w.getBoundingClientRect(), out = [], body = w.querySelector(".ask-in");
		if (body.scrollWidth > body.clientWidth) out.push("the window scrolls sideways");
		if (b.left < 0 || b.right > innerWidth || b.top < 0 || b.bottom > innerHeight) out.push("the window stands past the screen");
		if (innerWidth <= 700 && (b.width < innerWidth || b.height < innerHeight)) out.push("on a phone it is " + b.width + " by " + b.height);
		for (const e of w.querySelectorAll("button, .btn, input, textarea")) {
			if (!e.checkVisibility() || e.closest(".visually-hidden, .title-buttons")) continue;
			const r = e.getBoundingClientRect();
			if (r.height < 43.5) out.push((e.id || e.textContent) + " is " + r.height + " px high");
			if (r.left < b.left || r.right > b.right) out.push((e.id || e.textContent) + " runs past the window");
		}
		return out; })()`
)

func requestFaults(p *tab, where string) {
	p.t.Helper()
	for _, f := range append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "the window", inWindow)...) {
		p.t.Errorf("%s, %s: %s", p.vp.name, where, f)
	}
	checkNames(p.t, p)
}

// TestInviteRequestForm: a press in the share door opens the form over the page. It says what is missing, sends
// what was typed as one mail, and says where the code goes. Escape and Back close it.
func TestInviteRequestForm(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "request-1440", width: 1440, height: 900, scale: 1},
		{name: "request-390", width: 390, height: 844, scale: 2, mobile: true},
		{name: "request-320", width: 320, height: 568, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startRequests(t)
			p := newTab(t, vp)
			requestDir(p)
			openSteps(p, s, "/?ref=sev")
			way := `#share-your-computer .invite a[href="#request-an-invite"]`
			if vp.mobile { // the closed door has room for one button there
				behindDoor(p, "share")
				way = `#share-your-computer .ask-code a[href="#request-an-invite"]`
			}
			p.do("to the button", chromedp.ScrollIntoView(way))
			p.snap("button", "#share-your-computer")
			p.click(way)
			p.wait("the form", formOpen, 5*time.Second)
			if got := eval[string](p, "how they heard", `document.querySelector("#ask-heard").value`); got != "Invited by sev" {
				t.Errorf("the link's box stands there as %q", got)
			}
			requestFaults(p, "empty")
			p.snap("empty", "")

			p.click("#ask-send")
			p.wait("what is missing", `document.activeElement.id === "ask-name" && document.querySelector("#ask-name-message").textContent.startsWith("Tell us a name")`, 5*time.Second)
			p.fill("#ask-name", "https://evil.example")
			p.click("#ask-send")
			p.wait("the name that is a link", `document.activeElement.id === "ask-name" && document.querySelector("#ask-name-message").textContent.startsWith("A web address does not fit here")`, 5*time.Second)
			p.fill("#ask-name", "Ada")
			p.fill("#ask-email", "ada at example.org")
			p.click("#ask-send")
			p.wait("the address that does not fit", `document.activeElement.id === "ask-email" && document.querySelector("#ask-email").getAttribute("aria-invalid") === "true" && document.querySelector("#ask-name-message").textContent === ""`, 5*time.Second)
			requestFaults(p, "with a mistake")
			p.snap("mistake", "")
			if got := requestMails(t, s); len(got) != 0 {
				t.Fatalf("a request with a mistake made %q", got)
			}

			p.fill("#ask-email", "ada@example.org")
			p.fill("#ask-computer", "A Mac Studio with 64 GB")
			p.fill("#ask-model", "Gemma in Ollama")
			p.fill("#ask-box", "ada-mac")
			p.fill("#ask-message", "Hello!\nIt is on all night. My key is ctk_"+strings.Repeat("a", 32))
			if !vp.mobile && eval[bool](p, "the whole form", `(() => { const b = document.querySelector(".ask-in"); return b.scrollHeight > b.clientHeight; })()`) {
				t.Error("on a laptop the form does not fit the window")
			}
			requestFaults(p, "filled")
			p.snap("filled", "")
			p.click("#ask-send")
			p.wait("the word that it went", `document.querySelector("#ask-sent").checkVisibility() && document.activeElement.closest("#ask-sent") !== null`, 15*time.Second)
			requestFaults(p, "sent")
			p.snap("sent", "")
			if text := p.text("#ask-sent"); !strings.Contains(text, "ada@example.org") || !strings.Contains(text, "sysop team") || !strings.Contains(text, "A person reads it") {
				t.Errorf("after sending the page says %q", text)
			}
			mails := requestMails(t, s)
			if len(mails) != 1 || !strings.Contains(mails[0], "#box=ada-mac&name=Ada&email=ada%40example.org\n") || !strings.Contains(mails[0], "> Hello!\n> It is on all night. My key is [key left out]\n") {
				t.Fatalf("the mails: %q", mails)
			}
			if err := os.WriteFile(filepath.Join(p.dir, vp.name+"-mail.txt"), []byte(mails[0]), 0o600); err != nil {
				t.Fatal(err)
			}

			// An address with a mistake is corrected in the form as it was, and goes out as a request of its own.
			p.click("#ask-sent [data-ask-again]")
			p.wait("the form as it was", formOpen+` && document.activeElement.id === "ask-email" && document.querySelector("#ask-name").value === "Ada"`, 5*time.Second)
			p.fill("#ask-email", "ada@example.com")
			p.click("#ask-send")
			p.wait("the second word", `document.querySelector("#ask-sent").checkVisibility() && document.querySelector("#ask-to").textContent === "ada@example.com"`, 15*time.Second)
			if got := requestMails(t, s); len(got) != 1 || !strings.Contains(got[0], "&email=ada%40example.com\n") {
				t.Errorf("the corrected request makes %q", got)
			}

			// Closed, the window leaves the address, and opened again it is empty.
			p.do("Escape", chromedp.KeyEvent(kb.Escape))
			p.wait("the page", `!document.querySelector("#request-an-invite").open && location.hash === ""`, 5*time.Second)
			p.click(way)
			p.wait("the form again", formOpen+` && document.querySelector("#ask-email").value === ""`, 5*time.Second)
			p.do("Back", chromedp.NavigateBack())
			p.wait("the page after Back", `!document.querySelector("#request-an-invite").open`, 5*time.Second)
			for _, u := range p.urls {
				if strings.Contains(u, "ada") || strings.Contains(u, "Ada") {
					t.Errorf("an address holds what was typed: %s", u)
				}
			}
			p.finish(s)
		})
	}
}

// TestInviteRequestLeavesPage: a keyboard alone sends a request, once however often Enter is pressed. Whoever comes
// back to the page afterwards, as the next person at a shared computer may, finds none of what was typed.
func TestInviteRequestLeavesPage(t *testing.T) {
	skipWithoutBrowser(t)
	s := startRequests(t)
	p := newTab(t, viewport{name: "request-left-1440", width: 1440, height: 900, scale: 1}, chromedp.Flag("disable-features", "BackForwardCache"))
	requestDir(p)
	p.expect("/messenger", 404) // this site has no chat, and any page will do
	p.expect("/favicon.ico", 404)
	openSteps(p, s, "/#request-an-invite")
	p.wait("the form", formOpen, 5*time.Second)
	for _, stop := range []struct{ id, typed string }{{"ask-name", "Zoë"}, {"ask-email", "zoe+box@example.org"}, {"ask-computer", "A gaming PC"}} {
		for range 3 { // the button that closes the window comes first
			if eval[string](p, "the focus", `document.activeElement.id`) == stop.id {
				break
			}
			p.do("Tab", chromedp.KeyEvent(kb.Tab))
		}
		if got := eval[string](p, "the focus", `document.activeElement.id`); got != stop.id {
			t.Fatalf("Tab leads to %q, want %q", got, stop.id)
		}
		p.do("type", chromedp.KeyEvent(stop.typed))
	}
	p.do("Enter twice", chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent(kb.Enter))
	p.wait("the word that it went", `document.querySelector("#ask-sent").checkVisibility() && document.activeElement.closest("#ask-sent") !== null`, 15*time.Second)
	if got := requestMails(t, s); len(got) != 1 || !strings.Contains(got[0], "&name=Zo%C3%AB&email=zoe%2Bbox%40example.org\n") {
		t.Errorf("the mails: %q", got)
	}
	p.click(`#ask-sent a[href="/messenger"]`)
	p.wait("the chat", `location.pathname === "/messenger" && document.readyState === "complete"`, 15*time.Second)
	p.do("Back", chromedp.Evaluate[chromedp.Void](`history.back()`))
	p.wait("the form again", `document.readyState === "complete" && `+formOpen, 15*time.Second)
	const left = `[...document.querySelectorAll("#ask-form input, #ask-form textarea")].map((f) => f.value).join("") + document.querySelector("#ask-to").textContent`
	for range 5 { // the browser fills fields in once the page has loaded
		if got := eval[string](p, "what is left", left); got != "" {
			t.Fatalf("after Back the page still holds %q", got)
		}
		pause(t.Context(), 200*time.Millisecond)
	}

	// A browser may also keep the whole page as it stood. It says so with an event as somebody leaves.
	p.fill("#ask-name", "Bo")
	p.fill("#ask-email", "bo@example.org")
	p.click("#ask-send")
	p.wait("the second request", `document.querySelector("#ask-to").textContent === "bo@example.org"`, 15*time.Second)
	if got := eval[string](p, "what is left", `(() => { window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true })); return document.querySelector("#request-an-invite").open + `+left+`; })()`); got != "false" {
		t.Errorf("a page that the browser keeps holds %q", got)
	}
	p.finish(s)
}

// TestInviteRequestByEmail: when the gateway takes no request, what was typed leaves by email, and the form keeps
// it. The address opens the form at once, and leads to the share door where there is none.
func TestInviteRequestByEmail(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "request-email-1440", width: 1440, height: 900, scale: 1},
		{name: "request-email-390", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startRequests(t)
			p := newTab(t, vp)
			requestDir(p)
			p.expect("/api/invite-requests", 503)
			openSteps(p, s, "/#request-an-invite")
			p.wait("the form", formOpen, 5*time.Second)
			if err := os.Remove(filepath.Join(s.gw.AlertDir, "last-sent")); err != nil { // the mails stop
				t.Fatal(err)
			}
			p.fill("#ask-name", "Ada & Bo")
			p.fill("#ask-email", "ada@example.org")
			p.fill("#ask-message", "Is a laptop enough?\n&bcc=eve@evil.example")
			p.click("#ask-send")
			p.wait("the way by email", `document.querySelector("#ask-letter").checkVisibility()`, 15*time.Second)
			requestFaults(p, "by email")
			p.snap("by-email", "")
			if to, subject, body := mailOf(p, "#ask-letter"); to != "compute@communitytokens.org" || subject != "Community Tokens invite request" ||
				body != "Name: Ada & Bo\r\nEmail: ada@example.org\r\nMessage: Is a laptop enough?\r\n&bcc=eve@evil.example" {
				t.Errorf("the email goes to %q, about %q: %q", to, subject, body)
			}
			p.click("#ask-letter [data-ask-again]")
			p.wait("the form with its words", formOpen+` && document.querySelector("#ask-name").value === "Ada & Bo"`, 5*time.Second)
			p.finish(s)
		})
	}

	s := startSite(t) // takes no requests, as Frankfurt
	p := newTab(t, viewport{name: "request-none-1440", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/#request-an-invite")
	p.wait("the share door", `document.querySelector("#share-your-computer").classList.contains("open") && document.querySelector('#share-your-computer .ask-code a[href^="mailto:compute@"]').checkVisibility()`, 5*time.Second)
	p.finish(s)

	s = startRequests(t)
	p = newTab(t, viewport{name: "request-plain-390", width: 390, height: 844, scale: 1, mobile: true})
	p.do("no scripts", scripting(false))
	p.do("the page", chromedp.Navigate(s.origin+"/"))
	p.do("scripts for the test", scripting(true))
	if got := eval[string](p, "the ways to ask", `[...document.querySelectorAll('#share-your-computer a')].filter((a) => a.textContent === "Request an invite code").map((a) => a.protocol).join() + " " + document.querySelector("#request-an-invite").checkVisibility()`); got != "mailto:,mailto:,mailto: false" {
		t.Errorf("without scripts: %s", got)
	}
}

// TestInviteRequestDesk: the mail's link leads through the passkey to the request, one press makes the invite,
// and the answer is ready to send to the one address. A forged link shows its words as text and makes nothing.
func TestInviteRequestDesk(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "answer-390", width: 390, height: 844, scale: 2, mobile: true},
		{name: "answer-1440", width: 1440, height: 900, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startRequests(t)
			p := newTab(t, vp)
			requestDir(p)
			p.expect("/invite", 401)
			phone(p, true)
			register(p, s, deskCode(t, s, "Sev's phone"))
			p.click(".leave button")
			p.expect("/", 401)
			p.wait("the closed desk", `document.querySelector("#open") !== null`, 10*time.Second)

			openDesk(p, deskAt(s, "/invite#box=ada-mac&name=Ada+O%27Neil&email=ada%2Bbox%40example.org"))
			if text := p.text("main"); strings.Contains(text, "Ada") {
				t.Errorf("the closed door shows the request: %q", text)
			}
			p.click("#open button")
			p.wait("the request", `document.querySelector("#request")?.checkVisibility() && !document.querySelector("#make-invite button").disabled`, 15*time.Second)
			settleDesk(p)
			deskFaults(t, p, "the request")
			p.snap("before", "")
			if text := p.text("#request"); !strings.Contains(text, "Ada O'Neil") || !strings.Contains(text, "ada+box@example.org") || !strings.Contains(text, "ada-mac") {
				t.Errorf("the request reads %q", text)
			}
			p.click("#make-invite button")
			p.wait("the answer", `document.querySelector("#answer").checkVisibility()`, 10*time.Second)
			deskFaults(t, p, "the answer")
			p.snap("after", "")
			p.snap("answer", "#answer")
			if low := eval[bool](p, "the button in sight", `document.querySelector("#answer-mail").getBoundingClientRect().bottom > innerHeight`); low {
				t.Error("the button that opens the answer is not on the first screen")
			}
			answer := eval[string](p, "the answer", `document.querySelector("#answer-text").textContent`)
			code := regexp.MustCompile(`cti_[a-z2-7]{52}`).FindString(answer)
			want := "Hi Ada O'Neil,\n\nWelcome aboard! Here's your invite: " + s.origin + "/#invite=" + code + "\n\nInvite code: " + code + "\n\nLooking forward to having you on the network.\n\nCheers,\nSev"
			if code == "" || answer != want {
				t.Fatalf("the answer is %q", answer)
			}
			link := eval[string](p, "the link", `document.querySelector("#answer-mail").getAttribute("href")`)
			u, err := url.Parse(link)
			if err != nil || !strings.HasPrefix(link, "mailto:ada%2Bbox@example.org?subject=Your%20invite%20to%20Community%20Tokens&body=Hi%20Ada") || len(u.Query()) != 2 ||
				u.Query().Get("body") != strings.ReplaceAll(want, "\n", "\r\n") {
				t.Errorf("the mail link is %q, %v", link, err)
			}
			mayCopy(p, strings.TrimSuffix(deskAt(s, ""), "/"))
			p.click(`[data-copy="answer-text"]`)
			p.wait("the copy", `document.querySelector('[data-copy="answer-text"]').textContent === "Copied"`, 5*time.Second)
			if got := clipboard(p); got != want {
				t.Errorf("the clipboard holds %q", got)
			}

			// Links that somebody else made up.
			for hash, words := range map[string]string{
				`name=%3Cimg+src%3Dx+onerror%3Dalert(1)%3E&email=ada%40example.org%3Fbcc%3Deve%40evil.example`: "This is no address",
				`name=Ada&email=ada%40example.org%0ABcc%3Aeve%40evil.example`:                                  "This is no address",
				`name=Ada&email=ada%2540example.org`:                                                           "This is no address",
				`name=%E2%80%AE&email=ada%40example.org`:                                                       "This link holds no request",
				``:                                                                                             "This link holds no request",
			} {
				openDesk(p, deskAt(s, "/sign-in"))
				openDesk(p, deskAt(s, "/invite#"+hash))
				if text := p.text("main"); !strings.Contains(text, words) {
					t.Errorf("%s: the page says %q", hash, text)
				}
				if eval[bool](p, "a press", `[...document.querySelectorAll("#make-invite button")].some((b) => b.checkVisibility() && !b.disabled)`) {
					t.Errorf("%s: the page offers an invite", hash)
				}
				if eval[bool](p, "markup", `document.querySelector("main bdi *") !== null`) {
					t.Errorf("%s: the page made markup of it", hash)
				}
			}
			// The longest name and address stay on the page. A name with a link in it, which the form refuses, comes to
			// the desk in a forged link alone.
			p.expect("/invite", 400)
			long := strings.Repeat("w", 60)
			for _, c := range []struct{ name, end, want string }{
				{long, "#answer", "Hi " + long + ","},
				{"Ada, see https%3A%2F%2Fevil.example", "#request-fault", "Answer by hand"},
			} {
				openDesk(p, deskAt(s, "/sign-in"))
				openDesk(p, deskAt(s, "/invite#name="+c.name+"&email="+long+"%40"+long+".example.org"))
				p.click("#make-invite button")
				p.wait("what the press gives", `document.querySelector("`+c.end+`").checkVisibility()`, 10*time.Second)
				deskFaults(t, p, "with the name "+c.name)
				if got := p.text(c.end); !strings.Contains(got, c.want) {
					t.Errorf("with the name %s the desk says %q", c.name, got)
				}
			}
			for _, u := range p.urls {
				if strings.Contains(u, "example.org") {
					t.Errorf("a request to the server holds the address: %s", u)
				}
			}
			deskFinish(p, s)
		})
	}
}
