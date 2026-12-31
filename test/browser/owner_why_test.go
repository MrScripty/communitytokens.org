package browser

// The one question that the site asks an owner, "Why do you share it?" (ADR 0100): on the last step of joining, in
// "Edit profile", and the answer on the Hero Profile. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestWhy' ./test/browser/

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const (
	whyAsked = `document.querySelector("#why-form").checkVisibility()`
	whySays  = `document.querySelector("#why-message").textContent`
	whyLater = `(() => { const a = document.querySelector("#why-message a"); return a ? a.textContent + " " + a.getAttribute("href") + " " + a.target : "no link"; })()`

	// hears keeps every request that the page sends from now on, as "METHOD address body".
	hears = `(() => { window.__sent = []; const f = window.fetch;
		window.fetch = (u, o) => { window.__sent.push(((o && o.method) || "GET") + " " + u + " " + ((o && o.body) || "")); return f(u, o); }; })()`
	saves = `window.__sent.filter((s) => s.startsWith("PATCH ")).join("|")`

	hiddenPart = `((sel) => { const f = document.querySelector(sel); return f.scrollHeight - f.clientHeight; })`
)

// longSentence is a sentence of 160 wide letters, as many as the gateway keeps.
var longSentence = strings.Repeat("Мой компьютер помогает соседям. ", 5)

// joins confirms the computer that the command waits for, and waits for the last step.
func (p *tab) joins(s *site) {
	p.t.Helper()
	code := p.runs(s)
	p.stands("share 4; Step 4 of 4; #confirm-code")
	p.typeInto("#confirm-code", code)
	p.press("confirm", kb.Enter)
	p.stands("share 4; Step 4 of 4; Your computer has joined")
}

// profileOf is what the owner of a box declared: its name, its place and its sentence.
func profileOf(t *testing.T, s *site, name string) string {
	t.Helper()
	b, err := s.st.GetBox(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{b.DisplayName, b.Location, b.Description}, "|")
}

// centres brings a part of the page to the middle of the screen, where a picture of one tall part may have left it.
func (p *tab) centres(sel string) {
	p.t.Helper()
	p.do("bring "+sel, chromedp.Evaluate[chromedp.Void](`document.querySelector(`+jsString(sel)+`).scrollIntoView({ block: "center", behavior: "instant" })`))
}

// noFaults reads the page for words that are cut, small or hard to press.
func (p *tab) noFaults(what string) {
	p.t.Helper()
	for _, bad := range eval[[]string](p, what, pageFaults) {
		p.t.Errorf("%s: %s", what, bad)
	}
}

// TestWhyAtTheEnd: once a computer has joined, the page asks why its owner shares it, under the owner key, by keyboard
// and on a phone. It says ahead of Save who can read the answer. A save that does not go through keeps the words and
// leads to "Edit profile". The one that does sends the sentence alone, and the question is answered.
func TestWhyAtTheEnd(t *testing.T) {
	skipWithoutBrowser(t)
	const sentence = "The kids across the street do their homework with it."
	for _, vp := range []viewport{
		{name: "why-1440", width: 1440, height: 900, scale: 1},
		{name: "why-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			p := newTab(t, vp)
			openSteps(p, s, "/#share-your-computer")
			p.stands("share 1; Step 1 of 4; Do you have a model running?")
			if eval[bool](p, "the question", whyAsked) {
				t.Error("the page asks before a computer has joined")
			}
			p.next()
			p.fill("#invite", invited(t, s))
			p.next()
			p.fill("#box", "studio")
			p.fill("#display-name", "Studio laptop")
			p.fill("#location", "Vancouver")
			p.click("#start-button")
			p.stands("share 4; Step 4 of 4; Run one command on it")
			p.joins(s)
			settles(p, "the question", whyAsked)
			if got := eval[[]string](p, "from the top", `[...document.querySelectorAll("#live-title, #owner-key-once, #why-form, #live-hero-link")].sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top).map((e) => e.id)`); !slices.Equal(got, []string{"live-title", "owner-key-once", "why-form", "live-hero-link"}) {
				t.Errorf("from the top the last step has %q, want the owner key first", got)
			}
			if got := eval[string](p, "the question and who reads the answer", `(() => { const f = document.querySelector("#why"); return f.labels[0].textContent + "|" + document.getElementById(f.getAttribute("aria-describedby")).textContent + "|" + f.maxLength; })()`); got !=
				"Why do you share it?|One sentence, for everyone to read on your Hero Profile and your card. Up to 160 characters.|160" {
				t.Errorf("the question reads %q", got)
			}
			// "Save it now" above speaks of the owner key, so the button says what it saves.
			if got := p.text("#why-save"); got != "Save my sentence" {
				t.Errorf("the button says %q", got)
			}
			p.noFaults("as it opens")
			p.snap("opens", "")
			p.snap("step-opens", "#enroll-live")

			// By keyboard: Show and Copy of the owner key come first, then the question, Save and the way to leave it out.
			p.do("back to the title", chromedp.Evaluate[chromedp.Void](`document.querySelector("#live-title").focus()`))
			var stops []string
			for range 5 {
				p.press("Tab", kb.Tab)
				stops = append(stops, eval[string](p, "the focus", `document.activeElement.id || document.activeElement.textContent.trim()`))
			}
			if want := []string{"owner-key-show", "Copy", "why", "why-save", "why-leave"}; !slices.Equal(stops, want) {
				t.Errorf("Tab leads to %q, want %q", stops, want)
			}

			p.do("listen", chromedp.Evaluate[chromedp.Void](hears))
			p.click("#why-save")
			settles(p, "an empty sentence", whySays+` === "Write your sentence first, or press Leave it out." && document.activeElement.id === "why"`)
			p.fill("#why", longSentence)
			if got := eval[int](p, "the longest sentence", hiddenPart+`("#why")`); got > 0 {
				t.Errorf("the field hides %d px of a sentence of 160 letters", got)
			}
			p.fill("#why", "")
			p.typeInto("#why", sentence)
			p.snap("typed", "")
			p.snap("step-typed", "#enroll-live")
			p.block(true)
			p.click("#why-save")
			settles(p, "the server away", whySays+` === "Your sentence is not saved yet. Cannot reach the server. Check the connection and try again. You can also add it later: Edit profile."`)
			if got := eval[string](p, "the way to Edit profile", whyLater); got != "Edit profile /hero/studio#edit-profile _blank" {
				t.Errorf("a save that did not go through leads to %q", got)
			}
			if got := eval[string](p, "what was typed", `document.querySelector("#why").value + document.querySelector("#why-message").classList.contains("error") + document.querySelector("#why-save").disabled`); got != sentence+"truefalse" {
				t.Errorf("after a save that did not go through the step holds %q", got)
			}
			p.noFaults("with an answer that went wrong")
			p.snap("away", "")
			p.snap("step-away", "#enroll-live")

			p.block(false)
			p.do("listen from here", chromedp.Evaluate[chromedp.Void](`void (window.__sent = [])`))
			p.centres("#why-form")
			p.do("to Save", chromedp.Evaluate[chromedp.Void](`document.querySelector("#why-save").focus()`))
			p.press("Save", kb.Enter)
			settles(p, "saved", whySays+` === "Your sentence is saved. Everyone can read it now: “`+sentence+`” To change it later, have your owner key ready and press Edit profile."`)
			if got, want := eval[string](p, "what was sent", saves), `PATCH /api/boxes/studio {"description":"`+sentence+`"}`; got != want {
				t.Errorf("Save sent %q, want %q", got, want)
			}
			if got, want := profileOf(t, s, "studio"), "Studio laptop|Vancouver|"+sentence; got != want {
				t.Errorf("the box holds %q, want %q", got, want)
			}
			p.stands("share 4; Step 4 of 4; #live-hero-link")
			if eval[bool](p, "the question", whyAsked) {
				t.Error("an answered question is still asked")
			}
			p.noFaults("saved")
			p.snap("saved", "")
			p.snap("step-saved", "#enroll-live")

			// The key is there to save as before, and neither it nor the sentence is anywhere else.
			p.click("#owner-key-show")
			key := p.text("#owner-key-value")
			if !strings.HasPrefix(key, "ctk_") || strings.Contains(key, "•") {
				t.Errorf("after the answer Show shows %q", key)
			}
			for _, secret := range []string{key, "homework"} {
				if eval[bool](p, "kept elsewhere", `(location.href + document.cookie + JSON.stringify(localStorage) + JSON.stringify(sessionStorage) +
					window.__sent.filter((s) => !s.startsWith("PATCH ")).join()).includes(`+jsString(secret)+`)`) {
					t.Errorf("the address, the browser's storage or another request holds %.8s", secret)
				}
			}
			p.click(".door.open [data-shut]")
			p.click(`[data-open="share"]`)
			p.stands("share 4; Step 4 of 4; Your computer has joined")
			if eval[bool](p, "the question", whyAsked) {
				t.Error("the page asks again behind its closed door")
			}

			// The next computer is asked for itself, and one press leaves it out.
			p.click("#share-another")
			p.toCommand(invited(t, s), "porch")
			p.joins(s)
			settles(p, "the question for the next one", whyAsked+` && document.querySelector("#why").value === "" && `+whySays+` === ""`)
			p.do("listen from here", chromedp.Evaluate[chromedp.Void](`void (window.__sent = [])`))
			p.click("#why-leave")
			settles(p, "left out", `!`+whyAsked+` && `+whySays+` === "Left out. If a sentence comes to you later, have your owner key ready and press Edit profile."`)
			p.stands("share 4; Step 4 of 4; #live-hero-link")
			if got := eval[string](p, "the way to Edit profile", whyLater) + eval[string](p, "what was sent", saves); got != "Edit profile /hero/porch#edit-profile _blank" {
				t.Errorf("leaving it out leads to and sends %q", got)
			}
			if !eval[bool](p, "the owner key", `document.querySelector("#owner-key-once").checkVisibility()`) {
				t.Error("leaving the question out took the owner key along")
			}
			p.forgive()
			p.finish(s)
		})
	}
}

// TestWhyForOneThatComesBack: a computer that comes back with its owner key keeps the sentence it has and is not
// asked. One without a sentence is, and the key that its owner typed saves it. When the card cannot be read, the page
// asks nothing, since a sentence may be there.
func TestWhyForOneThatComesBack(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	owner := enrollOverHTTPAt(t, s, "cedar", "Burnaby")
	admin(t, s, "profile", "cedar", "--name", "Cedar tower", "--description", "It would only gather dust.")
	p := newTab(t, viewport{name: "why-back", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/#share-your-computer")
	comesBack := func() {
		t.Helper()
		p.next()
		if eval[bool](p, "folded", `!document.querySelector(".again").open`) {
			p.click(".again summary")
		}
		p.fill("#start-owner-key", owner)
		p.next()
		p.fill("#box", "cedar")
		p.click("#start-button")
		p.stands("share 4; Step 4 of 4; Run one command on it")
		p.do("listen", chromedp.Evaluate[chromedp.Void](hears))
		p.joins(s)
		settles(p, "the card read", `window.__sent.some((s) => s.startsWith("GET /api/boxes/cedar"))`)
		pause(t.Context(), 500*time.Millisecond)
	}
	comesBack()
	if eval[bool](p, "the question", whyAsked) {
		t.Error("a computer with a sentence is asked again")
	}

	admin(t, s, "profile", "cedar", "--description", "")
	p.click("#share-another")
	comesBack()
	settles(p, "the question", whyAsked)
	p.typeInto("#why", "My flat is warm enough without it.")
	p.click("#why-save")
	settles(p, "saved", whySays+`.startsWith("Your sentence is saved. ")`)
	if got := profileOf(t, s, "cedar"); got != "Cedar tower|Burnaby|My flat is warm enough without it." {
		t.Errorf("the box holds %q", got)
	}

	admin(t, s, "profile", "cedar", "--description", "")
	p.click("#share-another")
	p.expect("/api/boxes/cedar", 0)
	p.do("the card does not load", chromedp.Evaluate[chromedp.Void](`(() => { const f = window.fetch;
		window.fetch = (u, o) => String(u) === "/api/boxes/cedar" ? (window.__sent.push("GET " + u), Promise.reject(new TypeError("away"))) : f(u, o); })()`))
	comesBack()
	if eval[bool](p, "the question", whyAsked) {
		t.Error("the page asks although it could not read whether there is a sentence")
	}
	p.finish(s)
}

// TestWhyAnswerComesLate: an answer that comes after its owner has gone on to the next computer changes nothing there.
// Meanwhile the field waits, and an owner who has turned to the owner key keeps their place there.
func TestWhyAnswerComesLate(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "why-late", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/#share-your-computer")
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	p.toCommand(invited(t, s), "studio")
	p.joins(s)
	settles(p, "the question", whyAsked)
	p.do("a slow server", chromedp.Evaluate[chromedp.Void](`(() => { const f = window.fetch;
		window.fetch = async (u, o) => { const r = await f(u, o); if (o && o.method === "PATCH") await new Promise((go) => { window.__answer = go; }); return r; }; })()`))
	p.typeInto("#why", "First.")
	p.click("#why-save")
	settles(p, "the answer on its way", `typeof window.__answer === "function"`)
	p.click("#share-another")
	p.stands("share 1; Step 1 of 4; Do you have a model running?")
	p.do("the answer arrives", chromedp.Evaluate[chromedp.Void](`window.__answer()`))
	p.toCommand(invited(t, s), "porch")
	p.joins(s)
	settles(p, "the question for the next one", whyAsked+` && `+whySays+` === "" && !document.querySelector("#why-save").disabled && !document.querySelector("#why").disabled`)

	p.do("the next answer", chromedp.Evaluate[chromedp.Void](`void (window.__answer = null)`))
	p.typeInto("#why", "Second.")
	p.click("#why-save")
	settles(p, "the answer on its way", `typeof window.__answer === "function" && document.querySelector("#why").disabled`)
	p.do("to the owner key", chromedp.Evaluate[chromedp.Void](`document.querySelector("#owner-key-show").focus()`))
	p.do("the answer arrives", chromedp.Evaluate[chromedp.Void](`window.__answer()`))
	settles(p, "saved", whySays+`.startsWith("Your sentence is saved. ")`)
	if got := eval[string](p, "the focus", `document.activeElement.id`); got != "owner-key-show" {
		t.Errorf("the answer took the focus from the owner key to %q", got)
	}
	p.finish(s)
}

// TestWhyForTheRightComputer: a card that arrives after its owner has gone on to the next computer asks nothing, so
// the sentence goes to the computer in sight. A computer whose owner key came with "This name is taken" is asked too.
func TestWhyForTheRightComputer(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	owner := enrollOverHTTPAt(t, s, "cedar", "Burnaby")
	p := newTab(t, viewport{name: "why-right", width: 1440, height: 900, scale: 1})
	openSteps(p, s, "/#share-your-computer")
	cedarByItsName := func() {
		t.Helper()
		p.toCommand(invited(t, s), "cedar")
		p.fill("#owner-key", owner)
		p.click("#owner-button")
		settles(p, "the owner key accepted", `document.querySelector("#proved").checkVisibility()`)
	}
	cedarByItsName()
	p.do("a slow card", chromedp.Evaluate[chromedp.Void](`(() => { const f = window.fetch; window.__fetch = f;
		window.fetch = async (u, o) => { const r = await f(u, o); if (String(u) === "/api/boxes/cedar" && !(o && o.method === "PATCH")) await new Promise((go) => { window.__card = go; }); return r; }; })()`))
	p.joins(s)
	settles(p, "the card on its way", `typeof window.__card === "function"`)
	p.click("#share-another")
	p.toCommand(invited(t, s), "porch")
	p.joins(s)
	settles(p, "the question", whyAsked)
	p.do("the card arrives", chromedp.Evaluate[chromedp.Void](`window.__card()`))
	pause(t.Context(), 500*time.Millisecond)
	p.typeInto("#why", "For the porch.")
	p.click("#why-save")
	settles(p, "saved", whySays+`.startsWith("Your sentence is saved. ")`)
	if got := profileOf(t, s, "cedar") + "; " + profileOf(t, s, "porch"); got != "cedar|Burnaby|; porch|Burnaby|For the porch." { // the place stays in its field
		t.Errorf("the boxes hold %q", got)
	}

	p.do("a quick card", chromedp.Evaluate[chromedp.Void](`void (window.fetch = window.__fetch)`))
	p.click("#share-another")
	cedarByItsName()
	p.joins(s)
	settles(p, "the question for one whose name was taken", whyAsked)
	p.typeInto("#why", "Half a sen")
	p.click("#share-another")
	settles(p, "the question gone with its words", `document.querySelector("#why-form").hidden && document.querySelector("#why").value === ""`)
	p.finish(s)
}

// TestWhyKeepsTheKey: "Save it now" stands over the owner key and the question's field right under it, so somebody may
// paste the key there. The page keeps it unsent and says so, as does "Edit profile" for its three public fields.
func TestWhyKeepsTheKey(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "why-key", width: 390, height: 664, scale: 1, mobile: true})
	openSteps(p, s, "/#share-your-computer")
	p.toCommand(invited(t, s), "studio")
	p.joins(s)
	settles(p, "the question", whyAsked)
	p.click("#owner-key-show")
	key := p.text("#owner-key-value")
	if !strings.HasPrefix(key, "ctk_") {
		t.Fatalf("Show shows %.4s", key)
	}
	p.do("listen", chromedp.Evaluate[chromedp.Void](hears))
	p.fill("#why", "My key: "+key)
	p.click("#why-save")
	pause(t.Context(), 500*time.Millisecond)
	if got := profileOf(t, s, "studio"); strings.Contains(got, "ctk_") {
		t.Error("the page published the owner key as the sentence")
	}
	if got := eval[string](p, "what the page says", whySays+` + "|" + document.activeElement.id + "|" + `+saves); got !=
		"This looks like your owner key. Keep it to yourself, and write your sentence here.|why|" {
		t.Errorf("with the key in the field: %q", strings.ReplaceAll(got, key, "<owner key>"))
	}
	p.noFaults("with the key in the field")
	p.fill("#why", "")

	p.do("open Edit profile", chromedp.Navigate(s.origin+"/hero/studio#edit-profile"))
	p.wait("the page", heroReady, 10*time.Second)
	settles(p, "Edit profile open at the question", `document.activeElement.id === "edit-description"`)
	p.do("listen", chromedp.Evaluate[chromedp.Void](hears))
	p.typeInto("#edit-owner-key", key)
	for _, id := range []string{"edit-display-name", "edit-location", "edit-description"} {
		p.fill("#"+id, key)
		p.click("#edit-save")
		pause(t.Context(), 300*time.Millisecond)
		if got := eval[string](p, "what the page says", `document.querySelector("#edit-status").textContent + "|" + document.activeElement.id + "|" + `+saves); got !=
			"This looks like your owner key. Its place is the first field: everyone can read this one.|"+id+"|" {
			t.Fatalf("with the key in #%s: %q", id, strings.ReplaceAll(got, key, "<owner key>"))
		}
		if got := eval[string](p, "the field and the words in sight", overTask+`(document.activeElement) + `+overTask+`(document.querySelector("#edit-status"))`); got != "" {
			t.Errorf("with the key in #%s: %s", id, got)
		}
		p.fill("#"+id, "")
	}
	if got := profileOf(t, s, "studio"); strings.Contains(got, "ctk_") {
		t.Error("Edit profile published the owner key")
	}
	p.finish(s)
}

// TestWhyOnTheHeroProfile: the sentence stands near the name, as text and marked as its owner's words. A page without
// one has no frame for it.
func TestWhyOnTheHeroProfile(t *testing.T) {
	for _, vp := range []viewport{
		{name: "why-hero-1440", width: 1440, height: 900, scale: 1},
		{name: "why-hero-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			const sentence = "I share it <b>because</b> my neighbours & I learn together."
			p, f := heroTab(t, vp, func(f *fakeAPI) { f.cardOf["warden"]["description"] = sentence })
			p.do("open warden", chromedp.Navigate(f.origin()+"/hero/warden"))
			p.wait("the page", heroReady, 10*time.Second)
			if got := eval[string](p, "the sentence", `(() => { const w = document.querySelector("#hero-why"); return w.checkVisibility() ? w.tagName + "|" + w.querySelector("figcaption").textContent + "|" + w.querySelector("blockquote").textContent : "hidden"; })()`); got !=
				"FIGURE|In its owner's words|"+sentence {
				t.Errorf("the sentence shows as %q", got)
			}
			if got := eval[float64](p, "from the name to the sentence", `document.querySelector("#hero-why").getBoundingClientRect().top - document.querySelector("#hero-name").getBoundingClientRect().bottom`); got < 0 || got > 180 {
				t.Errorf("the sentence stands %.0f px under the name", got)
			}
			p.noFaults("with a sentence")
			p.centres("#hero-meta")
			p.snap("with", "")

			p.do("open apr", chromedp.Navigate(f.origin()+"/hero/apr"))
			p.wait("the page", heroReady, 10*time.Second)
			if eval[bool](p, "an empty frame", `document.querySelector("#hero-why").checkVisibility()`) {
				t.Error("a page without a sentence shows a frame for one")
			}
			p.centres("#hero-meta")
			p.snap("without", "")
		})
	}
}

// TestWhyInEditProfile: "Edit profile" asks the same question and holds the sentence that is there. The address
// /hero/NAME#edit-profile opens it with the question in sight and ready to write in, also on a small phone.
func TestWhyInEditProfile(t *testing.T) {
	skipWithoutBrowser(t)
	for _, vp := range []viewport{
		{name: "why-edit-1440", width: 1440, height: 900, scale: 1},
		{name: "why-edit-390", width: 390, height: 664, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			s := startSite(t)
			key := enrollOverHTTPAt(t, s, "alice", "Vancouver")
			admin(t, s, "profile", "alice", "--description", "For my street.")
			p := newTab(t, vp)
			p.do("open alice", chromedp.Navigate(s.origin+"/hero/alice"))
			p.wait("the page", heroReady, 10*time.Second)
			p.click("#hero-edit-toggle")
			const question = `(() => { const f = document.querySelector("#edit-description"); return f.labels[0].textContent + "|" + document.getElementById(f.getAttribute("aria-describedby")).textContent + "|" + f.maxLength + "|" + f.value; })()`
			if got := eval[string](p, "the question", question); got != "Why do you share it?|One sentence, for everyone to read on this page and your card. Up to 160 characters.|160|For my street." {
				t.Errorf("Edit profile asks %q", got)
			}

			// Somebody has the page open already and pastes the address from the letter.
			p.click("#edit-cancel")
			p.do("the address in the open page", chromedp.Evaluate[chromedp.Void](`void (location.hash = "#edit-profile")`))
			settles(p, "Edit profile open in the open page", `!document.querySelector("#hero-edit-panel").hidden && document.activeElement.id === "edit-description"`)

			p.do("elsewhere", chromedp.Navigate("about:blank"))
			p.do("open the way there", chromedp.Navigate(s.origin+"/hero/alice#edit-profile"))
			p.wait("the page", heroReady, 10*time.Second)
			settles(p, "Edit profile open at the question", `!document.querySelector("#hero-edit-panel").hidden && document.activeElement.id === "edit-description"`)
			if got := eval[string](p, "the question in sight", overTask+`(document.activeElement)`); got != "" {
				t.Errorf("the question's field stands from %s", got)
			}
			if got := eval[string](p, "its label in sight", overTask+`(document.querySelector("#edit-description").labels[0])`); got != "" {
				t.Errorf("the question stands from %s", got)
			}
			if got := eval[string](p, "the button", `document.querySelector("#hero-edit-toggle").getAttribute("aria-expanded")`); got != "true" {
				t.Errorf("the button says that the form is open: %s", got)
			}
			p.noFaults("Edit profile")
			p.snap("edit", "")
			p.snap("edit-form", "#hero-edit-panel")
			p.fill("#edit-description", longSentence)
			if got := eval[int](p, "the longest sentence", hiddenPart+`("#edit-description")`); got > 0 {
				t.Errorf("the field hides %d px of a sentence of 160 letters", got)
			}
			p.fill("#edit-description", "For everyone on my street.")
			p.click("#edit-save")
			settles(p, "the key is missing", `document.activeElement.id === "edit-owner-key" && [...document.querySelectorAll("#hero-edit-panel .message.error")].map((m) => m.textContent).join() === "Paste this box's owner key first."`)
			if got := eval[string](p, "the words beside the field in sight", overTask+`(document.activeElement) + `+overTask+`(document.querySelector("#hero-edit-panel .message.error"))`); got != "" {
				t.Errorf("without a key, the field or what is wrong stands from %s", got)
			}
			p.snap("no-key", "")
			p.typeInto("#edit-owner-key", key)
			p.click("#edit-save")
			p.wait("the new sentence", `document.querySelector("#hero-desc").textContent === "For everyone on my street." && document.querySelector("#hero-why").checkVisibility()`, 10*time.Second)
			if got := profileOf(t, s, "alice"); got != "alice|Vancouver|For everyone on my street." {
				t.Errorf("the box holds %q", got)
			}
			p.finish(s)
		})
	}
}
