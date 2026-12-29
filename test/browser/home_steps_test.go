package browser

// The two forms of the landing page, one step at a time, against a gateway of the test's own. Each state and
// message of the forms is pressed here or in TestLandingPage, which has an agent run the command.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestHomeSteps ./test/browser/

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
)

// stepNow is where a visitor stands: the open door, the steps in sight, the count, and what has the focus.
const stepNow = `(() => {
	const d = document.querySelector(".door.open"), f = document.activeElement;
	if (!d) return "closed; " + (f.dataset.open || f.tagName);
	return d.dataset.door + " " + [...d.querySelectorAll("[data-step]")].filter((s) => s.checkVisibility()).map((s) => s.dataset.step).join() + "; " +
		d.querySelector(".count").textContent + "; " + (f.id && !f.matches("legend, h3") ? "#" + f.id : f.textContent.trim());
})()`

// stands waits until the visitor stands at want, a stepNow, with the focus in sight above the taskbar.
func (p *tab) stands(want string) {
	p.t.Helper()
	const inSight = overTask + `(document.activeElement)`
	got := ""
	for deadline := time.Now().Add(10 * time.Second); got != want; pause(p.t.Context(), 100*time.Millisecond) {
		if time.Now().After(deadline) {
			p.snap("lost", "")
			p.t.Fatalf("the visitor stands at %q, want %q", got, want)
		}
		if got = eval[string](p, want, stepNow); got == want {
			if at := eval[string](p, "the focus", inSight); at != "" {
				got += ", with the focus from " + at
			}
		}
	}
}

// press sends keys to what has the focus.
func (p *tab) press(what string, keys ...string) {
	p.t.Helper()
	for _, k := range keys {
		p.do(what, chromedp.KeyEvent(k))
	}
}

// next presses Next in the open door.
func (p *tab) next() {
	p.t.Helper()
	p.click(".door.open [data-next]")
}

func invited(t *testing.T, s *site) string {
	t.Helper()
	var out bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, []string{"invite", "browser test"}, &out); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func admin(t *testing.T, s *site, args ...string) {
	t.Helper()
	if err := gateway.Admin(t.Context(), s.st, args, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}

// enrollCall posts to a step of the enrollment, as an agent or another page does, and returns the answer.
func enrollCall(t *testing.T, s *site, step string, body any, secret string) map[string]string {
	t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.server+"/api/enroll/"+step, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Browser-Secret", secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("enroll %s: %d %v %v", step, resp.StatusCode, got, err)
	}
	texts := map[string]string{}
	for k, v := range got {
		if s, ok := v.(string); ok {
			texts[k] = s
		}
	}
	return texts
}

// runs has a computer run the command that the page shows, and returns its confirmation code.
func (p *tab) runs(s *site) string {
	p.t.Helper()
	code := eval[string](p, "the code", `document.querySelector("#command .cmd-code").textContent`)
	return enrollCall(p.t, s, "redeem", map[string]any{"code": code, "card": proto.Card{Hostname: "studio-mbp",
		Hardware: proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"},
		Engine:   proto.EngineInfo{Name: "Ollama"}, Models: []proto.Model{{Name: model}}}}, "")["confirm_code"]
}

// toCommand goes from the first step of an open door to the command.
func (p *tab) toCommand(invite, name string) {
	p.t.Helper()
	p.next()
	p.fill("#invite", invite)
	p.next()
	p.fill("#box", name)
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")
}

func openSteps(p *tab, s *site, path string) {
	p.t.Helper()
	p.do("open "+path, chromedp.Navigate(s.origin+path))
	p.wait("the page", `document.fonts.status === "loaded" && document.querySelector("#gateway-list li") !== null`, 15*time.Second)
}

// block keeps the page from the server's API, or lets it through again.
func (p *tab) block(on bool) {
	p.t.Helper()
	p.do("block the API", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		ps := network.SetBlockedURLsParams{}
		if on {
			ps.URLPatterns = []*network.BlockPattern{{URLPattern: "*://*:*/api/*", Block: true}}
		}
		_, err := cdp.Call(ctx, tg, network.SetBlockedURLs, ps)
		return err
	}))
}

// forgive drops the failures that block asked for.
func (p *tab) forgive() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.problems = slices.DeleteFunc(p.problems, func(s string) bool {
		return strings.Contains(s, `blocked "inspector"`) || strings.Contains(s, "ERR_BLOCKED_BY_CLIENT")
	})
}

const besideField = `((id) => { const f = document.getElementById(id), m = document.getElementById(f.getAttribute("aria-describedby").split(" ")[0]);
	const a = f.getBoundingClientRect(), b = m.getBoundingClientRect();
	return f.getAttribute("aria-invalid") === "true" && b.top >= a.bottom && b.top - a.bottom < 40 && m.classList.contains("error") ? m.textContent : "not beside it"; })`

// TestHomeSteps walks through the share form by keyboard alone, on a laptop and a phone: from Begin to a live
// box, with a stop at every step for what a visitor sees, hears and keeps.
func TestHomeSteps(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "steps-1440", width: 1440, height: 900, scale: 1},
		{name: "steps-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			p := newTab(t, vp)
			openSteps(p, s, "/")
			before := eval[int](p, "the history", `history.length`)
			p.do("go to Begin", chromedp.Evaluate[chromedp.Void](`void document.querySelector('[data-open="share"]').focus()`))
			p.press("Begin", kb.Enter)
			p.stands("share 1; Step 1 of 4; Do you have a model running?")
			if got := eval[string](p, "the buttons", `[...document.querySelectorAll(".door.open .walk .btn")].filter((b) => b.checkVisibility()).map((b) => b.textContent + (b.disabled ? " off" : "")).join()`); got != "Back off,Next" {
				t.Errorf("step 1 has the buttons %q", got)
			}
			p.press("to Request an invite code and Next", kb.Tab, kb.Tab)
			if got := eval[string](p, "the focus", `document.activeElement.textContent`); got != "Next" {
				t.Errorf("two tabs from the question the focus is on %q", got)
			}
			p.press("Next", kb.Enter)
			p.stands("share 2; Step 2 of 4; Where will it join?")

			// Next without a code says so beside the field, and typing takes the words away.
			p.do("go to the invite", chromedp.Evaluate[chromedp.Void](`document.querySelector("#invite").focus()`))
			p.press("Enter", kb.Enter)
			settles(p, "the invite is missing", besideField+`("invite") === "Enter an invite code. To bring back a box of yours, enter its owner key."`)
			p.stands("share 2; Step 2 of 4; #invite")
			invite := invited(t, s)
			p.typeInto("#invite", invite)
			if got := eval[string](p, "the words", `document.querySelector("#invite-message").textContent + document.querySelector("#invite").hasAttribute("aria-invalid")`); got != "false" {
				t.Errorf("the words about the invite stay while somebody types: %q", got)
			}
			p.press("Show", kb.Tab, kb.Enter)
			if got := eval[string](p, "the invite", `document.querySelector("#invite").type`); got != "text" {
				t.Errorf("Show leaves the invite a %s", got)
			}
			p.do("back to the invite", chromedp.Evaluate[chromedp.Void](`document.querySelector("#invite").focus()`))
			p.press("Enter", kb.Enter)
			p.stands("share 3; Step 3 of 4; What is it called?")
			if got := eval[string](p, "the invite", `document.querySelector("#invite").type + " " + document.querySelector("#invite-show").textContent`); got != "password Show" {
				t.Errorf("after its step the invite is %q, want it masked", got)
			}

			// The card fills in, beside the steps on a wide screen.
			p.press("to Box name", kb.Tab)
			p.typeInto("#box", "Bad Name-")
			p.press("Enter", kb.Enter)
			settles(p, "the name breaks the rule", besideField+`("box").startsWith("A box name has 3 to 32 lowercase letters, digits and hyphens")`)
			p.stands("share 3; Step 3 of 4; #box")
			p.fill("#box", "studio")
			p.typeInto("#display-name", "Studio laptop")
			p.typeInto("#location", "Vancouver")
			const card = `[...document.querySelectorAll(".who > *")].map((e) => e.textContent.replace(/:\d+$/, "")).join("|")`
			if got := eval[string](p, "the card", card); got != "Studio laptop|studio."+domain+"|Vancouver" {
				t.Errorf("the card says %q", got)
			}
			if got := eval[bool](p, "the card in sight", `document.querySelector(".who").checkVisibility()`); got == vp.mobile {
				t.Errorf("the card in sight: %v", got)
			}

			// Back keeps what was typed.
			p.click(".door.open [data-back]")
			p.stands("share 2; Step 2 of 4; Where will it join?")
			if got := run(p, "the invite", chromedp.Value(chromedp.CSS("#invite"))); got != invite {
				t.Error("Back lost the invite")
			}
			p.next()
			p.do("go to the name", chromedp.Evaluate[chromedp.Void](`document.querySelector("#box").focus()`))
			p.press("Enter sends", kb.Enter)
			p.stands("share 4; Step 4 of 4; Run one command on it")
			settles(p, "until when the code works", `/^Checking every 2 seconds\. The code works until \d\d:\d\d:\d\d\.$/.test(document.querySelector("#waiting-status").textContent)`)
			if got := eval[string](p, "the buttons", `[...document.querySelectorAll(".door.open .walk .btn")].filter((b) => b.checkVisibility()).map((b) => b.textContent).join()`); got != "Start again" {
				t.Errorf("while the command waits the buttons are %q, want Start again alone", got)
			}

			// The wait goes on behind a closed door and while somebody reads elsewhere on the page.
			command := p.text("#command")
			p.click(".door.open [data-shut]")
			p.stands("closed; share")
			if got := p.text(`[data-open="share"]`); got != "Continue, step 4 of 4" {
				t.Errorf("the closed door's button says %q", got)
			}
			confirm := p.runs(s)
			settles(p, "a word that the computer ran it", `document.querySelector("#announce").textContent === "Your computer ran the command. Continue here to confirm it."`)
			if got := eval[string](p, "the door", stepNow); got != "closed; share" {
				t.Errorf("the answer moved the visitor to %q", got)
			}
			p.press("open it again", kb.Enter)
			p.stands("share 4; Step 4 of 4; This computer ran the command")
			if got := p.text("#command"); got != command {
				t.Errorf("behind the door the command is %q, was %q", got, command)
			}
			if facts := p.text("#machine-facts"); !strings.Contains(facts, "studio-mbp") || !strings.Contains(facts, model) {
				t.Errorf("the facts of the computer: %q", facts)
			}
			p.press("to the code", kb.Tab)
			p.press("Enter without a code", kb.Enter)
			settles(p, "the code is missing", `document.querySelector("#confirm-message").textContent === "Type the confirmation code from your terminal first."`)
			p.typeInto("#confirm-code", confirm)
			p.press("Enter confirms", kb.Enter)
			p.stands("share 4; Step 4 of 4; Your computer has joined")

			// A key that somebody showed is masked when its door closes.
			p.click("#owner-key-show")
			if got := p.text("#owner-key-value"); !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(got) {
				t.Errorf("Show shows %q", got)
			}
			p.click(".door.open [data-shut]")
			p.stands("closed; share")
			p.press("open it again", kb.Enter)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			if got := p.text("#owner-key-value") + p.text("#owner-key-show"); !regexp.MustCompile(`^ctk_\x{2022}{32}Show$`).MatchString(got) {
				t.Errorf("after its door closed the owner key is %q", got)
			}
			p.click("#share-another")
			p.stands("share 1; Step 1 of 4; Do you have a model running?")
			if got := run(p, "the invite", chromedp.Value(chromedp.CSS("#invite"))); got != "" {
				t.Error("the used invite stays for the next computer")
			}
			if got := eval[int](p, "the history", `history.length`); got != before {
				t.Errorf("the steps left %d entries in the browser's history", got-before)
			}
			p.finish(s)
		})
	}
}

// TestHomeStepsLinks: the wait goes on while somebody follows links on the page, and a link to the form comes
// back to it. The browser's Back button goes where it goes on any page.
func TestHomeStepsLinks(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "steps-links", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/")
	p.click(`.menubar a[href="#share-your-computer"]`)
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	p.toCommand(invited(t, s), "studio")
	command := p.text("#command")
	p.click(`.task a[href="#how-it-works"]`)
	settles(p, "How it works", `location.hash === "#how-it-works"`)
	p.click(`.task a[href="#get-an-api-key"]`)
	p.stands("key 1; Step 1 of 2; Read the notice")
	p.click(`.task a[href="#share-your-computer"]`)
	p.stands("share 4; Step 4 of 4; Run one command on it")
	if got := p.text("#command"); got != command {
		t.Errorf("the command is %q, was %q", got, command)
	}
	p.runs(s)
	p.stands("share 4; Step 4 of 4; #confirm-code")
	p.do("the browser's Back", chromedp.Evaluate[chromedp.Void](`history.back()`))
	settles(p, "the key's door by its address", `location.hash === "#get-an-api-key" && document.querySelector(".door.open").dataset.door === "key"`)

	// Start again leaves the wait and keeps what was typed.
	p.click(`.task a[href="#share-your-computer"]`)
	p.stands("share 4; Step 4 of 4; This computer ran the command")
	p.click("#start-again")
	p.stands("share 3; Step 3 of 4; What is it called?")
	if got := eval[string](p, "what was typed", `document.querySelector("#box").value + " " + (document.querySelector("#invite").value !== "") + " " + document.querySelector("#command").textContent`); got != "studio true " {
		t.Errorf("after Start again the form holds %q", got)
	}
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")
	if p.text("#command") == command {
		t.Error("Start again brought the old command back")
	}
	p.finish(s)
}

// TestHomeStepsInvited: an invite link opens the first step under the name of who sent it, and the name goes
// with the enrollment.
func TestHomeStepsInvited(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	enrollOverHTTP(t, s, "cedar")
	for _, vp := range []viewport{
		{name: "steps-invited-1440", width: 1440, height: 900, scale: 1},
		{name: "steps-invited-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		p := newTab(t, vp)
		openSteps(p, s, "/?ref=cedar#share-your-computer")
		p.stands("share 1; Step 1 of 4; Do you have a model running?")
		if got := eval[string](p, "the note", `document.querySelector("#referral-note").checkVisibility() ? document.querySelector("#referral-note").textContent : "hidden"`); got != "Invited by cedar: once your computer answers its first call for another key, they receive the Friend Bringer badge." {
			t.Errorf("the note says %q", got)
		}
		if got := eval[string](p, "the door's place", `(() => { const r = document.querySelector(".door.open").getBoundingClientRect(); return r.top >= -1 && r.top < 60 ? "" : "at " + r.top; })()`); got != "" {
			t.Errorf("the door stands %s", got)
		}
		p.snap("invited", "")
		p.toCommand(invited(t, s), "studio")
		sum := sha256.Sum256([]byte(eval[string](p, "the code", `document.querySelector("#command .cmd-code").textContent`)))
		if e, err := s.st.GetEnrollment(t.Context(), hex.EncodeToString(sum[:])); err != nil || e.ReferredBy != "cedar" {
			t.Errorf("the enrollment is referred by %q (%v)", e.ReferredBy, err)
		}
		p.finish(s)
	}
}

// TestHomeStepsRefused: an answer about a field opens the step that holds it, with the server's words beside
// the field and the focus in it. All that was typed stays. An answer about no field stands by the button.
func TestHomeStepsRefused(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	owner := enrollOverHTTPAt(t, s, "cedar", "")
	elm := enrollOverHTTPAt(t, s, "elm", "")
	admin(t, s, "disable-box", "elm")
	used, fresh := invited(t, s), invited(t, s)
	st := enrollCall(t, s, "start", map[string]string{"invite": used, "box": "birch"}, "")
	rd := enrollCall(t, s, "redeem", map[string]any{"code": st["code"], "card": proto.Card{Hostname: "birch"}}, "")
	enrollCall(t, s, "confirm", map[string]string{"code": st["code"], "confirm_code": rd["confirm_code"]}, st["browser_secret"])

	p := newTab(t, viewport{name: "steps-refused", width: 390, height: 844, scale: 1, mobile: true})
	openSteps(p, s, "/#share-your-computer")
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	for status := range map[int64]bool{400: true, 403: true, 409: true, 429: true} {
		p.expect("/api/enroll/start", status)
	}
	send := func(invite, key, name, place string) {
		t.Helper()
		for eval[string](p, "the step", `document.querySelector(".door.open").dataset.now`) != "1" {
			p.click(".door.open [data-back]")
		}
		p.next()
		p.fill("#invite", invite)
		if eval[bool](p, "folded", `!document.querySelector(".again").open`) {
			p.click(".again summary")
		}
		p.fill("#start-owner-key", key)
		p.next()
		p.fill("#box", name)
		p.fill("#location", place)
		p.click("#start-button")
	}
	for _, c := range []struct{ what, invite, key, name, place, field, step, words string }{
		{"an unknown invite", "cti_unknown", "", "studio", "Vancouver", "invite", "2",
			"This gateway does not know this invite code. A code works only on the gateway that made it: check the code, and which gateway sent it."},
		{"a used invite", used, "", "studio", "Vancouver", "invite", "2", "This invite code has already let a computer in. Each works once, so ask for a new one."},
		{"an owner key for a new name", "", owner, "studio", "", "invite", "2", "This name is new here, so it takes an invite code. To bring back a box of yours, check its name."},
		{"a wrong owner key", "", "ctk_wrong", "cedar", "", "start-owner-key", "2", "This owner key does not fit the box. Check the key and the name of the box, and try again."},
		{"a wrong owner key beside an invite", fresh, "ctk_wrong", "cedar", "", "start-owner-key", "2",
			"This name is taken. If the box is yours, check its owner key. Otherwise choose another name."},
		{"a reserved name", fresh, "", "admin", "", "box", "3", "The site keeps this name for itself. Choose another one."},
		{"a disabled box", "", elm, "elm", "", "box", "3", "This box is switched off on the network. Message the Sysop, and we look at it together."},
		{"a place with a digit", fresh, "", "studio", "Pier 39", "location", "3", "A place takes letters, spaces, hyphens, apostrophes and periods, 40 at most."},
	} {
		send(c.invite, c.key, c.name, c.place)
		p.stands("share " + c.step + "; Step " + c.step + " of 4; #" + c.field)
		settles(p, c.what, besideField+`("`+c.field+`") === `+jsString(c.words))
		if got, want := eval[string](p, "what was typed", `["invite", "start-owner-key", "box", "location"].map((id) => document.getElementById(id).value).join("|")`),
			strings.Join([]string{c.invite, c.key, c.name, c.place}, "|"); got != want {
			t.Errorf("%s: the form holds %q, want %q", c.what, got, want)
		}
		if got := eval[string](p, "the message by the button", `document.querySelector("#start-message").textContent`); got != "" {
			t.Errorf("%s: the button's line says %q too", c.what, got)
		}
		p.snap("refused-"+c.field, "")
	}

	// Five new starts a minute for one owner key; the sixth is refused, whatever the fields say.
	for range 5 {
		enrollCall(t, s, "start", map[string]string{"box": "cedar", "owner_key": owner}, "")
	}
	send("", owner, "cedar", "")
	settles(p, "too many starts", `document.querySelector("#start-message").textContent === "That was a lot of starts with this owner key. Try again later." && document.querySelector("#start-message").checkVisibility()`)
	if got := eval[string](p, "the step", stepNow); got != "share 3; Step 3 of 4; #start-button" {
		t.Errorf("after too many starts the visitor stands at %q", got)
	}
	p.snap("refused-limit", "")
	p.finish(s)
}

// TestHomeStepsTaken: a taken name offers its owner key beside the command, with the box's declared place,
// which the key keeps, changes or empties. The box then goes live with the owner key it had.
func TestHomeStepsTaken(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	owner := enrollOverHTTPAt(t, s, "cedar", "Burnaby")
	placeOf := func() string {
		t.Helper()
		b, err := s.st.GetBox(t.Context(), "cedar")
		if err != nil {
			t.Fatal(err)
		}
		return b.Location
	}
	p := newTab(t, viewport{name: "steps-taken", width: 1440, height: 900, scale: 1})
	p.expect("/api/enroll/start", 409)
	openSteps(p, s, "/#share-your-computer")
	goLive := func(note string) {
		t.Helper()
		code := p.runs(s)
		p.stands("share 4; Step 4 of 4; #confirm-code")
		p.typeInto("#confirm-code", code)
		p.press("confirm", kb.Enter)
		p.stands("share 4; Step 4 of 4; Your computer has joined")
		if got := eval[string](p, "the key's note", `document.querySelector("#owner-key-kept").textContent + document.querySelector("#owner-key-once").checkVisibility()`); got != note+"false" {
			t.Errorf("a box that had its key says %q", got)
		}
	}
	for _, c := range []struct{ typed, want string }{{"", "Burnaby"}, {"Richmond", "Richmond"}, {"-", ""}} {
		p.toCommand(invited(t, s), "cedar")
		settles(p, "the taken note", `document.querySelector("#taken").checkVisibility()`)
		settles(p, "the box's place", `document.querySelector("#owner-location").value === `+jsString(placeOf())+` && document.querySelector("#owner-location").checkVisibility()`)
		p.click("#owner-button")
		settles(p, "the owner key is missing", `document.querySelector("#owner-message").textContent === "Enter the box's owner key." && document.activeElement.id === "owner-key"`)
		p.typeInto("#owner-key", "ctk_wrong")
		p.press("a wrong key", kb.Enter)
		settles(p, "the wrong key", `document.querySelector("#owner-message").textContent.startsWith("This name is taken. ") && document.activeElement.id === "owner-key"`)
		if c.typed == "" {
			p.snap("wrong-key", "")
		}
		p.fill("#owner-key", owner)
		if c.typed != "" {
			p.fill("#owner-location", strings.Trim(c.typed, "-"))
		}
		p.click("#owner-button")
		settles(p, "the owner key accepted", `document.querySelector("#proved").checkVisibility() && !document.querySelector("#taken").checkVisibility()`)
		if c.typed == "" {
			p.snap("proved", "")
		}
		goLive("This box keeps its owner key: the one you have still works.")
		if got := placeOf(); got != c.want {
			t.Errorf("with %q typed the box stands in %q, want %q", c.typed, got, c.want)
		}
		p.click("#share-another")
		p.fill("#location", "")
	}

	// The card that would say the place cannot be read: the field stays away, and the box keeps its place.
	admin(t, s, "profile", "cedar", "--location", "Surrey")
	p.expect("/api/boxes/cedar", 0)
	p.do("the box's card fails", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg, network.SetBlockedURLs, network.SetBlockedURLsParams{URLPatterns: []*network.BlockPattern{{URLPattern: "*://*:*/api/boxes/cedar", Block: true}}})
		return err
	}))
	p.toCommand(invited(t, s), "cedar")
	settles(p, "the taken note", `document.querySelector("#taken").checkVisibility()`)
	if eval[bool](p, "the place", `document.querySelector("#owner-location").checkVisibility()`) {
		t.Error("the field for the place shows without the box's place")
	}
	p.fill("#owner-key", owner)
	p.click("#owner-button")
	settles(p, "the owner key accepted", `document.querySelector("#proved").checkVisibility()`)
	goLive("This box keeps its owner key: the one you have still works.")
	if got := placeOf(); got != "Surrey" {
		t.Errorf("the box moved to %q", got)
	}

	// An owner key alone brings a box back, from the second step on.
	p.click("#share-another")
	p.next()
	if eval[bool](p, "folded", `!document.querySelector(".again").open`) {
		p.click(".again summary")
	}
	p.typeInto("#start-owner-key", owner)
	p.press("Enter", kb.Enter)
	p.stands("share 3; Step 3 of 4; What is it called?")
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")
	if !eval[bool](p, "accepted at once", `document.querySelector("#proved").checkVisibility() && !document.querySelector("#taken").checkVisibility()`) {
		t.Error("an owner key typed at the second step is not accepted at the fourth")
	}
	p.click("#start-again")
	p.stands("share 2; Step 2 of 4; Where will it join?") // the key is gone from the page, and it is asked for here
	p.forgive()
	p.finish(s)
}

// TestHomeStepsExpired: the fifth wrong code and the end of its ten minutes each end the wait, say why and
// offer Start again, which keeps what was typed.
func TestHomeStepsExpired(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "steps-expired", width: 390, height: 844, scale: 1, mobile: true})
	p.expect("/api/enroll/confirm", 403)
	openSteps(p, s, "/#share-your-computer")
	p.toCommand(invited(t, s), "studio")
	confirm := p.runs(s)
	p.stands("share 4; Step 4 of 4; #confirm-code")
	wrong := "ZZZ-ZZZ"
	if wrong == confirm {
		wrong = "YYY-YYY"
	}
	for i := 1; i <= 5; i++ {
		p.fill("#confirm-code", wrong)
		p.press("a wrong code", kb.Enter)
		if i < 5 {
			settles(p, "a wrong code", `document.querySelector("#confirm-message").textContent === "This is another code than the one in your terminal. Check it there, and type it again." && !document.querySelector("#confirm-button").disabled`)
		}
	}
	p.stands("share 4; Step 4 of 4; #start-again")
	if got := p.text("#expired-message"); got != "That was the fifth code that did not match, so this command has ended. Press Start again for a new one." {
		t.Errorf("after the fifth wrong code the page says %q", got)
	}
	p.snap("fifth", "")
	p.press("Start again", kb.Enter)
	p.stands("share 3; Step 3 of 4; What is it called?")
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")

	// The code's time ends behind a closed door.
	p.click(".door.open [data-shut]")
	p.stands("closed; share")
	sum := sha256.Sum256([]byte(eval[string](p, "the code", `document.querySelector("#command .cmd-code").textContent`)))
	if err := s.st.ExpireEnrollment(t.Context(), hex.EncodeToString(sum[:]), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	settles(p, "a word that the code expired", `document.querySelector("#announce").textContent === "This code has expired. Press Start again for a new one."`)
	p.click(`[data-open="share"]`)
	p.stands("share 4; Step 4 of 4; #start-again")
	if got := p.text("#expired-message"); got != "This code has expired. Press Start again for a new one." {
		t.Errorf("after its time the page says %q", got)
	}
	p.snap("expired", "")
	p.finish(s)
}

// TestHomeStepsAway: with the server away the forms say so by their buttons, a waiting command keeps waiting,
// and both go on when the server is back.
func TestHomeStepsAway(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "steps-away", width: 1440, height: 900, scale: 1})
	const away = "Cannot reach the server. Check the connection and try again."
	openSteps(p, s, "/#share-your-computer")
	p.next()
	p.typeInto("#invite", invited(t, s))
	p.next()
	p.typeInto("#box", "studio")
	p.block(true)
	p.click("#start-button")
	settles(p, "the server away", `document.querySelector("#start-message").textContent === `+jsString(away)+` && document.querySelector("#start-message").checkVisibility() && !document.querySelector("#start-button").disabled`)
	p.snap("start", "")
	p.block(false)
	p.click("#start-button")
	p.stands("share 4; Step 4 of 4; Run one command on it")
	p.block(true)
	settles(p, "the wait without a server", `document.querySelector("#waiting-status").textContent === "Cannot reach the server. Trying again."`)
	p.snap("wait", "")
	p.block(false)
	settles(p, "the wait goes on", `document.querySelector("#waiting-status").textContent.startsWith("Checking every 2 seconds.")`)

	p.click(`.task a[href="#get-an-api-key"]`)
	p.stands("key 1; Step 1 of 2; Read the notice")
	p.click("#accept")
	p.block(true)
	p.click("#key-button")
	settles(p, "the server away", `document.querySelector("#key-message").textContent === `+jsString(away))
	p.block(false)
	p.click("#key-button")
	p.stands("key 2; Step 2 of 2; Your key")
	p.forgive()
	p.finish(s)
}

// TestHomeStepsKey: the notice comes first, then the key, once. Back leads to the notice and Next to the key
// again, masked whenever it was left. A refusal says when to try again.
func TestHomeStepsKey(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "steps-key-1440", width: 1440, height: 900, scale: 1},
		{name: "steps-key-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			p := newTab(t, vp)
			p.expect("/api/keys", 429)
			p.expect("/api/keys", 503)
			openSteps(p, s, "/")
			p.do("go to Begin", chromedp.Evaluate[chromedp.Void](`void document.querySelector('[data-open="key"]').focus()`))
			p.press("Begin", kb.Enter)
			p.stands("key 1; Step 1 of 2; Read the notice")
			const buttons = `[...document.querySelectorAll(".door.open .walk .btn")].filter((b) => b.checkVisibility()).map((b) => b.textContent + (b.disabled ? " off" : "")).join()`
			if got := eval[string](p, "the buttons", buttons); got != "Back off,Get a key" {
				t.Errorf("the notice has the buttons %q", got)
			}
			p.do("go to the note", chromedp.Evaluate[chromedp.Void](`document.querySelector("#key-label").focus()`))
			p.press("Enter sends", kb.Enter)
			settles(p, "the notice first", `document.querySelector("#key-message").textContent === "Tick the box to accept the notice first." && document.activeElement.id === "accept"`)
			p.snap("notice", "")
			p.press("accept", " ")
			settles(p, "the words go", `document.querySelector("#accept").checked && document.querySelector("#key-message").textContent === ""`)

			admin(t, s, "pause-keys", "on")
			p.click("#key-button")
			settles(p, "keys paused", `document.querySelector("#key-message").textContent === "New keys are paused for now. A key that you have already still works. Open the messenger."`)
			admin(t, s, "pause-keys", "off")
			admin(t, s, "key-rate", "1")
			p.click("#key-button")
			p.stands("key 2; Step 2 of 2; Your key")
			p.click("#key-show")
			key := p.text("#key-value")
			if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(key) || !strings.Contains(p.text("#example-curl"), key) {
				t.Errorf("Show shows %q", key)
			}
			p.snap("key", "")
			p.click(".door.open .last [data-back]")
			p.stands("key 1; Step 1 of 2; Read the notice")
			if got := eval[string](p, "the buttons", buttons); got != "Back off,Get another key,Next" {
				t.Errorf("with a key the notice has the buttons %q", got)
			}
			const masked = `document.querySelector("#key-value").textContent + document.querySelector("#key-show").textContent + document.querySelector("#example-curl").textContent.includes("ctk_your_key")`
			if got := eval[string](p, "the key", masked); !regexp.MustCompile(`^ctk_\x{2022}{32}Showtrue$`).MatchString(got) {
				t.Errorf("after its step the key is %q", got)
			}

			// The second in an hour is refused with the time of the next. The first stays.
			p.click("#key-button")
			settles(p, "the hour", `/^Your network has used its new keys for this hour\. Try again at \d\d:\d\d, or paste a key you saved\. Open the messenger\.$/.test(document.querySelector("#key-message").textContent)`)
			p.snap("hour", "")
			p.next()
			p.stands("key 2; Step 2 of 2; Your key")
			p.click("#key-show")
			if got := p.text("#key-value"); got != key {
				t.Errorf("the key is %q, was %q", got, key)
			}
			p.click(".door.open [data-shut]")
			p.stands("closed; key")
			if got := eval[string](p, "the key", masked); strings.Contains(got, key) {
				t.Error("the key stays on show behind its closed door")
			}
			p.finish(s)
		})
	}
}

// TestHomeStepsWidths: every state of the two forms fits its window at every width and at twice the size, with
// nothing cut, too small to read or too small to press, and leaves nothing to the taskbar.
func TestHomeStepsWidths(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "steps-w320", width: 320, height: 568, scale: 1, mobile: true},
		{name: "steps-w390", width: 390, height: 844, scale: 2, mobile: true},
		{name: "steps-w768", width: 768, height: 1024, scale: 1},
		{name: "steps-w1180", width: 1180, height: 800, scale: 1},
		{name: "steps-w1440", width: 1440, height: 900, scale: 1},
		{name: "steps-w2560", width: 2560, height: 1440, scale: 1},
		{name: "steps-zoom", width: 720, height: 450, scale: 2}, // 1440x900 at 200 %
	} {
		t.Run(vp.name, func(t *testing.T) {
			t.Parallel()
			s := startSite(t)
			long := strings.Repeat("w", 32) // the longest name, of the widest letter
			owner := enrollOverHTTPAt(t, s, long, "Llanfairpwllgwyngyllgogerychwyrndrobwll")
			p := newTab(t, vp)
			p.expect("/api/enroll/start", 403)
			p.expect("/api/enroll/confirm", 403)
			openSteps(p, s, "/?ref="+long+"#share-your-computer")
			look := func(name string) {
				t.Helper()
				p.do("the site's own host", chromedp.Evaluate[chromedp.Void](`(() => { `+shortHost+`;
					for (const el of document.querySelectorAll(".door.open :is([data-site-host], [data-host], #start-message, #command, #live-address, #live-api, #key-vouch-link)")) {
						const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
						while (w.nextNode()) w.currentNode.data = w.currentNode.data.replaceAll(location.host, "communitytokens.org");
					} })()`))
				for _, bad := range slices.Concat(eval[[]string](p, name, pageFaults), eval[[]string](p, name, brokenTitles)) {
					t.Errorf("%s: %s", name, bad)
				}
				p.snap(name, "")
			}
			look("1-model")
			p.next()
			look("2-where")
			p.click(".again summary")
			p.typeInto("#invite", "cti_unknown")
			p.next()
			p.typeInto("#box", long)
			p.typeInto("#display-name", strings.Repeat("Wonderful ", 6))
			p.typeInto("#location", "Llanfairpwllgwyngyllgogerychwyrndrobwll")
			look("3-name")
			if got := eval[string](p, "the card and the steps", `(() => { const [w, t] = [".who", ".todo"].map((s) => document.querySelector(".door.open " + s)); if (!w.checkVisibility()) return "";
				const a = w.getBoundingClientRect(), b = t.getBoundingClientRect(), f = w.closest(".scene").getBoundingClientRect(); return a.bottom <= b.top && b.bottom <= f.bottom ? "" : a.bottom + " " + b.top + " " + b.bottom + " " + f.bottom; })()`); got != "" {
				t.Errorf("the card of a long name stands on the steps: %s", got)
			}
			p.click("#start-button")
			settles(p, "the refusal", besideField+`("invite").startsWith("This gateway does not know this invite code. ")`)
			look("2-refused")
			p.fill("#invite", invited(t, s))
			p.next()
			p.click("#start-button")
			settles(p, "the taken note", `document.querySelector("#owner-location").checkVisibility()`)
			look("4-taken")
			p.typeInto("#owner-key", owner)
			p.click("#owner-button")
			settles(p, "the owner key accepted", `document.querySelector("#proved").checkVisibility()`)
			look("4-command")
			confirm := p.runs(s)
			p.stands("share 4; Step 4 of 4; #confirm-code")
			look("4-machine")
			p.typeInto("#confirm-code", confirm)
			p.press("confirm", kb.Enter)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			look("4-live-again")
			p.click("#share-another")
			p.toCommand(invited(t, s), "studio")
			confirm = p.runs(s)
			p.stands("share 4; Step 4 of 4; #confirm-code")
			p.typeInto("#confirm-code", confirm)
			p.press("confirm", kb.Enter)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			look("4-live")
			p.click(".door.open [data-shut]")
			look("closed")
			p.click(`[data-open="key"]`)
			look("k1-notice")
			p.click("#accept")
			p.click("#key-button")
			p.stands("key 2; Step 2 of 2; Your key")
			look("k2-key")
			p.click(".door.open .last [data-back]")
			look("k1-again")
			p.open(s, "/?ref="+long+"#invite=cti_"+strings.Repeat("w", 52))
			look("i1-model")
			p.next()
			look("i2-placed")
			p.open(s, "/?ref="+long+"#invite=cti_w")
			look("i1-broken")
			p.finish(s)
		})
	}
}
