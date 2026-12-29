package browser

// An owner's invite on the landing page: the link /?ref=<box>#invite=<code> brings its code into the form and
// out of the address (ADR 0086), against a gateway of the test's own.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestHome(Invite|Founding)' ./test/browser/

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// inviter is a box called sev, whose owner may invite.
type inviter struct {
	t   *testing.T
	s   *site
	key string
}

func newInviter(t *testing.T, s *site) inviter {
	t.Helper()
	key := enrollOverHTTPAt(t, s, "sev", "")
	performed(t, s, "sev", "qwen2.5:0.5b", time.Now(), 1, 300) // a call for another key
	return inviter{t, s, key}
}

func (o inviter) ask(method, path string, want int) (got struct{ ID, Code, Link string }) {
	o.t.Helper()
	req, err := http.NewRequestWithContext(o.t.Context(), method, o.s.server+"/api/boxes/sev/invites"+path, strings.NewReader("{}"))
	if err != nil {
		o.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+o.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		o.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != want {
		o.t.Fatalf("%s an invite: %d, want %d", method, resp.StatusCode, want)
	}
	if want == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			o.t.Fatal(err)
		}
	}
	return got
}

// open goes to a link as somebody does who clicks it in a message, in a page of its own.
func (p *tab) open(s *site, link string) {
	p.t.Helper()
	p.do("elsewhere", chromedp.Navigate("about:blank"))
	openSteps(p, s, strings.TrimPrefix(link, s.origin))
}

const (
	address = `location.pathname + location.search + location.hash`
	// lines is what the second step says and asks for, a part to a line.
	lines = `[...document.querySelectorAll('.door.open fieldset[data-step="2"] > *')].filter((e) => e.checkVisibility()).map((e) => e.textContent.trim().replace(/\s+/g, " ")).join("|")`
	// aboutLink is what the page says of the link that led to it.
	aboutLink = `(document.querySelector("#invite-lost").checkVisibility() ? document.querySelector("#invite-lost").textContent : "")`
	reloaded  = "If sev's link brought an invite code, open the link again: a reload clears the code."
	// there is what a phone says of the computer to go to.
	there  = `(document.querySelector("#invite-there").checkVisibility() ? document.querySelector("#invite-there").textContent : "")`
	broken = "A part of the invite code is missing from this link. Ask sev to send it again."
)

// TestHomeInviteLink: a friend's link opens the share door at its first step with the code in the masked field
// and out of the address before anything else on the page runs. The second step then has one line to read, and
// shows the field to who asks. The box goes live as one that sev brought.
func TestHomeInviteLink(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "invite-1440", width: 1440, height: 900, scale: 1},
		{name: "invite-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			t.Parallel()
			s := startSite(t)
			o := newInviter(t, s)
			made := o.ask("POST", "", http.StatusOK)
			p := newTab(t, vp)
			p.before(`const replace = history.replaceState; history.replaceState = function (...a) { window.__took = [document.body === null, document.scripts.length].join(); return replace.apply(this, a); };`)
			p.open(s, made.Link)
			p.stands("share 1; Step 1 of 4; Do you have a model running?")
			if got := eval[string](p, "the address", address); got != "/?ref=sev#share-your-computer" {
				t.Errorf("the address is %q", strings.ReplaceAll(got, made.Code, "CODE"))
			}
			if got := eval[string](p, "when the code left it", `window.__took`); got != "true,1" {
				t.Errorf("the code left the address with a body or another script on the page: %q", got)
			}
			if got := eval[string](p, "the field", `document.querySelector("#invite").type + (document.querySelector("#invite").value === `+jsString(made.Code)+`)`); got != "passwordtrue" {
				t.Errorf("the field: %q", got)
			}
			if eval[bool](p, "the code elsewhere", `[document.documentElement.outerHTML, document.title, JSON.stringify(history.state), JSON.stringify({ ...localStorage, ...sessionStorage }), document.referrer].some((s) => s.includes(`+jsString(made.Code)+`))`) {
				t.Error("the code stands in the page, its title, its history or the browser's storage")
			}
			if got := eval[string](p, "the first step", `document.querySelector(".pair .note p").innerText + document.querySelector(".ask-code").checkVisibility()`); got != "Then you need a few minutes in Terminal, or in PowerShell on Windows. Press Next.false" {
				t.Errorf("with an invite the first step says %q", got)
			}
			onPhone := ""
			if vp.mobile {
				onPhone = "Open sev's link on the computer you want to share: the last step is a command to paste there."
			}
			if got := eval[string](p, "the way to the computer", there); got != onPhone {
				t.Errorf("on a %d px screen the first step says %q, want %q", vp.width, got, onPhone)
			}
			p.snap("step-1", "")
			p.next()
			p.stands("share 2; Step 2 of 4; Where will it join?")
			if got := eval[string](p, "the way to the computer", there); got != "" {
				t.Errorf("the second step says %q", got)
			}
			settles(p, "the gateway's name", `/^Your computer will join Vancouver Community Gateway, /.test(document.querySelector("#enroll-gateway").textContent)`)
			if got := strings.Split(eval[string](p, "the second step", lines), "|"); len(got) != 3 || got[0] != "Where will it join?" || !strings.HasPrefix(got[1], "Your computer will join ") ||
				got[2] != "sev invited you: your invite is in place. See or change it" {
				t.Errorf("with an invite the second step has %q", got)
			}
			for _, bad := range slices.Concat(eval[[]string](p, "the page", pageFaults), eval[[]string](p, "the titles", brokenTitles)) {
				t.Error(bad)
			}
			p.snap("step-2", "")
			if !vp.mobile {
				p.press("to See or change it", kb.Tab, kb.Enter)
				p.stands("share 2; Step 2 of 4; #invite")
				if got := eval[string](p, "the field", `document.querySelector("#invite").type + document.querySelector("#gateway-list").checkVisibility() + document.querySelector("#invite-placed").checkVisibility()`); got != "passwordtruefalse" {
					t.Errorf("after See or change it: %q", got)
				}
			}
			p.next()
			p.stands("share 3; Step 3 of 4; What is it called?")
			p.fill("#box", "studio")
			p.click("#start-button")
			p.stands("share 4; Step 4 of 4; Run one command on it")

			// The link once more while the command waits: the wait stands.
			command := p.text("#command")
			p.do("the link again", chromedp.Evaluate[chromedp.Void](`void (location.hash = "#invite=`+made.Code+`")`))
			settles(p, "the address", address+` === "/?ref=sev#share-your-computer"`)
			p.stands("share 4; Step 4 of 4; Run one command on it")
			if got := p.text("#command"); got != command {
				t.Error("the link opened again took the command away")
			}
			p.typeInto("#confirm-code", p.runs(s))
			p.press("confirm", kb.Enter)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			if !eval[bool](p, "the used code", `document.querySelector("#invite").value === "" && !document.querySelector("#share-your-computer").classList.contains("placed")`) {
				t.Error("the used code stays in its field once the box is live")
			}
			in, err := s.st.ReadOwnerInvites(t.Context(), "sev", time.Now())
			if err != nil || len(in.Brought) != 1 || in.Brought[0].Box != "studio" || !in.Brought[0].WithInvite {
				t.Errorf("sev brought %+v (%v)", in.Brought, err)
			}
			p.click("#share-another")
			p.next()
			if got := eval[string](p, "the next computer", `document.querySelector("#invite").value + document.querySelector("#invite-placed").checkVisibility()`); got != "false" {
				t.Error("the used invite stays in place for the next computer")
			}
			p.finish(s)
		})
	}
}

// TestHomeInviteLinkAgain: another link in the same tab takes the place of the first, a reload says that the
// link has to be opened again, the browser's Back keeps the code on this page and says the same after another
// page, and a code of the wrong form is left out with a plain line.
func TestHomeInviteLinkAgain(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	o := newInviter(t, s)
	first, second := o.ask("POST", "", http.StatusOK), o.ask("POST", "", http.StatusOK)
	// Without the cache in which Chrome keeps a page that somebody leaves, its Back button loads the page anew.
	p := newTab(t, viewport{name: "invite-again", width: 1440, height: 900, scale: 1}, chromedp.Flag("disable-features", "BackForwardCache"))
	holds := func(what, code string) {
		t.Helper()
		settles(p, what, `document.querySelector("#invite").value === `+jsString(code)+` && `+address+` === "/?ref=sev#share-your-computer"`)
	}
	paste := func(code string) {
		t.Helper()
		p.do("paste a link", chromedp.Evaluate[chromedp.Void](`void (location.hash = "#invite=`+code+`")`))
	}

	p.open(s, "/?ref=sev")
	if got := eval[string](p, "a link without a code", `document.querySelector("#invite-lost").textContent`); got != "" {
		t.Errorf("a link without a code says %q", got)
	}
	paste(first.Code) // the page is open already, so the browser loads nothing
	holds("the first code", first.Code)
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	paste(second.Code)
	holds("the second code", second.Code)

	p.click(`.task a[href="#how-it-works"]`)
	settles(p, "How it works", `location.hash === "#how-it-works"`)
	p.do("the browser's Back", chromedp.Evaluate[chromedp.Void](`history.back()`))
	holds("the code after Back", second.Code)

	p.do("reload", chromedp.Reload())
	p.wait("the page", `document.querySelector("#gateway-list li") !== null`, 15*time.Second)
	holds("the empty field", "")
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	if got := eval[string](p, "the line", aboutLink); got != reloaded {
		t.Errorf("after a reload the first step says %q", got)
	}
	p.next()
	if got := eval[string](p, "the line", aboutLink+` + document.querySelector("#invite").checkVisibility()`); got != reloaded+"true" {
		t.Errorf("after a reload the second step says %q", got)
	}
	p.snap("reloaded", "")
	p.typeInto("#invite", "c")
	if got := eval[string](p, "the line", aboutLink); got != "" {
		t.Errorf("while somebody types a code the page says %q", got)
	}
	paste(first.Code)
	holds("the link opened again", first.Code)
	if got := eval[string](p, "the line", aboutLink+` + document.querySelector("#invite-placed").checkVisibility()`); got != "true" {
		t.Errorf("with the link opened again the second step says %q", got)
	}

	// Away and back.
	p.do("the dashboard", chromedp.Navigate(s.origin+"/dashboard"))
	p.do("the browser's Back", chromedp.Evaluate[chromedp.Void](`history.back()`))
	p.wait("the page", `location.pathname === "/" && document.querySelector("#gateway-list li") !== null`, 15*time.Second)
	holds("the empty field", "")
	if got := eval[string](p, "the line", aboutLink); got != reloaded {
		t.Errorf("after the dashboard and Back the page says %q", got)
	}

	for what, code := range map[string]string{"cut short": first.Code[:20], "empty": "", "no text": "%E0%A4%A", "another key": "ctk_" + first.Code[4:], "markup": "%3Cb%3Ex%3C/b%3E"} {
		p.open(s, "/?ref=sev#invite="+code)
		holds("a code that is "+what, "")
		p.stands("share 1; Step 1 of 4; Do you have a model running?")
		if got := eval[string](p, what, aboutLink); got != broken {
			t.Errorf("a code that is %s: the page says %q", what, got)
		}
	}
	p.snap("wrong-form", "")
	for what, link := range map[string]string{"in capitals": "/?ref=sev#invite=" + strings.ToUpper(first.Code), "with its sign encoded": "/?ref=sev#invite%3D" + first.Code} {
		p.open(s, link)
		holds("a code "+what, first.Code)
	}
	p.open(s, "/#invite="+first.Code) // somebody cut the name out
	p.next()
	settles(p, "an invite without a name", lines+`.endsWith("|Your invite is in place. See or change it")`)
	p.finish(s)
}

// TestHomeInviteRefused: each refusal of an owner's invite shows beside its code, whether Get the command or
// Confirm meets it, with the field in sight.
func TestHomeInviteRefused(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	o := newInviter(t, s)
	admin(t, s, "owner-invites", "10", "30", "50")
	used, ended, good := o.ask("POST", "", http.StatusOK), o.ask("POST", "", http.StatusOK), o.ask("POST", "", http.StatusOK)
	st := enrollCall(t, s, "start", map[string]string{"invite": used.Code, "box": "birch"}, "")
	rd := enrollCall(t, s, "redeem", map[string]any{"code": st["code"], "card": map[string]string{"hostname": "birch"}}, "")
	enrollCall(t, s, "confirm", map[string]string{"code": st["code"], "confirm_code": rd["confirm_code"]}, st["browser_secret"])
	o.ask("DELETE", "/"+ended.ID, http.StatusNoContent)

	p := newTab(t, viewport{name: "invite-refused", width: 390, height: 844, scale: 1, mobile: true})
	p.expect("/api/enroll/start", 403)
	p.expect("/api/enroll/start", 429)
	p.expect("/api/enroll/confirm", 409)
	send := func(link string) {
		t.Helper()
		p.open(s, link)
		p.next()
		p.next()
		p.fill("#box", "studio")
		p.click("#start-button")
	}
	refused := func(what, words string) {
		t.Helper()
		p.stands("share 2; Step 2 of 4; #invite")
		settles(p, what, besideField+`("invite") === `+jsString(words))
		if eval[bool](p, "the line", `document.querySelector("#invite-placed").checkVisibility()`) {
			t.Errorf("%s: the page still says that the invite is in place", what)
		}
		p.snap(what, "")
	}
	const over = "This invite has ended. Ask the person who sent it for another."
	for _, c := range []struct {
		what, link, words string
		numbers           []string
	}{
		{"used", used.Link, "This invite code has already let a computer in. Each works once, so ask for a new one.", nil},
		{"ended", ended.Link, over, nil},
		{"off", good.Link, "Invites from owners are off on this gateway for now. Try this one again later.", []string{"0"}},
		{"today", good.Link, "Invites from owners have brought as many computers today as this gateway takes in a day. Try this one again tomorrow.", []string{"10", "30", "1"}},
	} {
		if c.numbers != nil {
			admin(t, s, append([]string{"owner-invites"}, c.numbers...)...)
		}
		send(c.link)
		refused(c.what, c.words)
	}
	admin(t, s, "owner-invites", "10", "30", "50")

	send(good.Link)
	p.stands("share 4; Step 4 of 4; Run one command on it")
	confirm := p.runs(s)
	p.stands("share 4; Step 4 of 4; #confirm-code")
	o.ask("DELETE", "/"+good.ID, http.StatusNoContent)
	p.typeInto("#confirm-code", confirm)
	p.press("confirm", kb.Enter)
	refused("ended-at-confirm", over)
	if got := p.text("#command"); got != "" {
		t.Error("the command of an ended invite stays")
	}

	many := o.ask("POST", "", http.StatusOK)
	for range 10 {
		enrollCall(t, s, "start", map[string]string{"invite": many.Code, "box": "studio"}, "")
	}
	send(many.Link)
	refused("too-many", "Too many tries with this invite. Try again later.")
	p.finish(s)
}

// TestHomeInviteMail: whoever has no code reads the address to write to beside the button, and the mail
// names who invited them when the link did.
func TestHomeInviteMail(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	const seen = `[...document.querySelectorAll("#share-your-computer .mail")].filter((e) => e.checkVisibility()).map((e) => e.textContent).join()`
	const by = "\r\nInvited by: sev\r\n"
	for _, vp := range []viewport{
		{name: "invite-mail-1440", width: 1440, height: 900, scale: 1},
		{name: "invite-mail-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		p := newTab(t, vp)
		for path, want := range map[string]bool{"/": false, "/?ref=sev": true, "/?ref=Not%20a%20box%26": false} {
			openSteps(p, s, path)
			for _, href := range eval[[]string](p, "the mails", `[...document.querySelectorAll('#share-your-computer a[href^="mailto:"]')].map((a) => a.href)`) {
				u, err := url.Parse(href)
				if err != nil {
					t.Fatal(err)
				}
				q, err := url.ParseQuery(u.RawQuery)
				if err != nil {
					t.Fatal(err)
				}
				if body := q.Get("body"); !strings.HasPrefix(body, "Name:") || strings.HasSuffix(body, by) != want || strings.Contains(body, "Invited by") != want {
					t.Errorf("%s: the mail says %q", path, body)
				}
			}
		}
		openSteps(p, s, "/")
		if got := eval[string](p, "the closed door", seen); got != "compute@communitytokens.org" {
			t.Errorf("%s: beside the closed door's button stands %q", vp.name, got)
		}
		behindDoor(p, "share")
		onPhone := ""
		if vp.mobile {
			onPhone = "Take these steps on the computer you want to share: the last one is a command to paste there."
		}
		if got := eval[string](p, "the way to the computer", there); got != onPhone {
			t.Errorf("%s: without an invite the first step says %q", vp.name, got)
		}
		for _, step := range []string{"1", "2"} {
			p.stands("share " + step + "; Step " + step + " of 4; " + map[string]string{"1": "Do you have a model running?", "2": "Where will it join?"}[step])
			if got := eval[string](p, "step "+step, seen); got != "compute@communitytokens.org" {
				t.Errorf("%s: step %s shows the address %q", vp.name, step, got)
			}
			if step == "1" {
				p.next()
			}
		}
		p.finish(s)
	}
}

// TestHomeFounding: until the end of 31 December 2026 the share door says once at a time that computers which
// join are founding members, and in the new year it does not.
func TestHomeFounding(t *testing.T) {
	skipWithoutBrowser(t)
	const seen = `[...document.querySelectorAll(".founding")].filter((e) => e.checkVisibility()).map((e) => e.textContent).join("|")`
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC), "Computers that join by 31 December 2026 are founding members."},
		{time.Date(2027, 1, 2, 20, 0, 0, 0, time.UTC), ""},
	} {
		ahead := time.Until(c.at)
		s := startSiteAt(t, func() time.Time { return time.Now().Add(ahead) })
		for _, vp := range []viewport{
			{name: "founding-1440", width: 1440, height: 900, scale: 1},
			{name: "founding-390", width: 390, height: 844, scale: 1, mobile: true},
		} {
			p := newTab(t, vp)
			openSteps(p, s, "/")
			if got := eval[string](p, "the closed door", seen); got != c.want {
				t.Errorf("%s, %s: the closed door says %q", c.at.Format(time.DateOnly), vp.name, got)
			}
			p.click(`[data-open="share"]`)
			p.stands("share 1; Step 1 of 4; Do you have a model running?")
			if got := eval[string](p, "the first step", seen); got != c.want {
				t.Errorf("%s, %s: the first step says %q", c.at.Format(time.DateOnly), vp.name, got)
			}
			p.next()
			if got := eval[string](p, "the second step", seen); got != "" {
				t.Errorf("%s: the second step says %q", vp.name, got)
			}
			p.finish(s)
		}
	}
}
