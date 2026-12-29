package browser

// The ways to the window for makers on /showcase, and one entry's whole way in headless Chrome, on a
// gateway of the test's own: a maker sends it, the steward answers with the admin commands, the box stands
// on the shelf with a page of its own, and the maker takes it down.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestAddYours ./test/browser/

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/gateway"
)

// TestAddYoursWaysIn: the opening, the empty box and the taskbar each lead to the window for makers, from
// every tab, by pointer and by keyboard. The empty box stands on each tab of boxes and says what the tab is
// about, and no tab counts it.
func TestAddYoursWaysIn(t *testing.T) {
	skipWithoutBrowser(t)
	s := startAdd(t)
	for _, vp := range []viewport{
		{name: "ways-in-1440", width: 1440, height: 900, scale: 1},
		{name: "ways-in-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			for _, sel := range []string{".hero .own", ".room-for h3 a", `.task a[href="#add"]`} {
				p.do("leave the page", chromedp.Navigate("about:blank"))
				openShowcase(p, s.origin+"/showcase")
				if eval[bool](p, "at the window", atAdd) {
					t.Fatal("the page opens at the window for makers")
				}
				p.click(sel)
				p.wait("the form after "+sel, `location.hash === "#add" && document.getElementById("add-form").checkVisibility({ visibilityProperty: true }) && `+atAdd, 10*time.Second)
			}
			// The taskbar says where one is.
			if got := eval[[]string](p, "the marks", `[...document.querySelectorAll('.task [aria-current="true"]')].map((a) => a.getAttribute("href"))`); !slices.Equal(got, []string{"#add"}) {
				t.Errorf("at the window the taskbar marks %q", got)
			}

			const room = `document.querySelector(".room-for")`
			for _, c := range []struct{ tab, front string }{{"games", "Your game here"}, {"apps", "Your app here"}, {"media", "Your creation here"}, {"all", "Your creation here"}} {
				count := eval[string](p, "the count", `document.querySelector('[data-show="`+c.tab+`"] span').textContent`)
				p.click(`[data-show="` + c.tab + `"]`)
				got := eval[[]string](p, "the empty box", `[String(`+room+`.checkVisibility()), `+room+`.querySelector(".blank").textContent.trim(), String([...document.querySelectorAll("#games .slot[data-entry]")].filter((b) => b.checkVisibility()).length)]`)
				if c.tab == "all" { // it counts the stories too
					count = fmt.Sprint(len(entryNames()))
				}
				if want := []string{"true", c.front, count}; !slices.Equal(got, want) {
					t.Errorf("%s: the empty box is there, says and stands beside %q, want %q", c.tab, got, want)
				}
			}
			p.click(`[data-show="books"]`)
			if eval[bool](p, "the empty box", room+`.checkVisibility()`) || !eval[bool](p, "the empty book", `document.querySelector("#books .room-for").checkVisibility()`) {
				t.Error("among the books the empty box stands in place of the empty book")
			}
			p.click(`.task a[href="#add"]`)
			p.wait("the window from the books", atAdd, 5*time.Second)

			// By keyboard it lifts from the shelf like any other box, and Enter goes to the window.
			p.click(`[data-show="all"]`)
			eval[bool](p, "the button before", `([...document.querySelectorAll('#play .slot[data-entry] .btn')].at(-1).focus(), true)`)
			p.do("Tab", chromedp.KeyEvent("\t"))
			p.wait("the empty box under the focus", `document.activeElement === `+room+`.querySelector("h3 a") && getComputedStyle(`+room+`.querySelector(".cube")).transform !== "none"`, 5*time.Second)
			p.snap("room", "#games")
			p.do("Enter", chromedp.KeyEvent("\r"))
			p.wait("the window", atAdd, 5*time.Second)
			p.finish(s)
		})
	}
}

// TestAddYoursWholeWay follows one entry from the first press on Add yours to its end.
func TestAddYoursWholeWay(t *testing.T) {
	skipWithoutBrowser(t)
	s := startAdd(t)
	admin := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := gateway.Admin(t.Context(), s.st, args, &out); err != nil {
			t.Fatalf("admin %q: %v", args, err)
		}
		return out.String()
	}
	// waits is the revision of the one entry in the steward's queue.
	revision := regexp.MustCompile(`\brev_[a-zA-Z0-9]+`)
	waits := func(title string) string {
		t.Helper()
		queue := admin("showcase-queue")
		revs := slices.Compact(revision.FindAllString(queue, -1))
		if len(revs) != 1 || !strings.Contains(queue, title) || !strings.Contains(queue, "https://moss.example.org/play") {
			t.Fatalf("the queue is\n%s", queue)
		}
		return revs[0]
	}
	// public is what somebody without a browser gets at path.
	public := func(path string) (int, string) {
		t.Helper()
		res, err := http.Get(s.server + path) //nolint:noctx // the test's own gateway
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	hidden := func(when string) {
		t.Helper()
		if _, shelf := public("/showcase"); strings.Contains(shelf, "Moss G") {
			t.Errorf("%s the shelf shows the entry", when)
		}
		for _, name := range []string{"moss-garden", "moss-grove"} {
			if code, _ := public("/showcase/" + name); code != http.StatusNotFound {
				t.Errorf("%s /showcase/%s answers %d, want 404", when, name, code)
			}
		}
	}
	p := newTab(t, viewport{name: "whole-way", width: 1440, height: 900, scale: 1})
	cover := pictureFile(t, "moss.png", 720, 960)
	thanks := func() {
		t.Helper()
		p.wait("the thanks", `document.getElementById("yours-title").textContent === "Thank you, it is here" && document.getElementById("yours").checkVisibility()`, 20*time.Second)
	}
	// comeBack opens the page anew and asks what became of the entry.
	comeBack := func() []string {
		t.Helper()
		openAdd(p, s)
		p.click("#add-sent")
		p.wait("the field for the key", `document.getElementById("yours-key").checkVisibility()`, 5*time.Second)
		p.typeInto("#yours-key", makerKey+"\r")
		p.wait("the answer", `document.querySelectorAll("#yours-list > li").length === 1`, 10*time.Second)
		return yoursList(p)
	}

	// Sent from the opening's button, it waits, and only its maker and the steward see it.
	openShowcase(p, s.origin+"/showcase")
	p.click(".hero .own")
	p.wait("the form", `document.getElementById("add-form").checkVisibility({ visibilityProperty: true }) && !document.querySelector("#add .window-body").inert`, 10*time.Second)
	typeEntry(p, "Moss Garden", cover)
	p.fill("#add-key", makerKey)
	p.click("#add-accept")
	p.click("#add-next")
	thanks()
	first := waits("Moss Garden")
	hidden("while it waits")
	if got, want := comeBack(), []string{"Moss Garden | Waiting: We have your link and will open it. | Change it, Take it down"}; !slices.Equal(got, want) {
		t.Errorf("the maker reads %q, want %q", got, want)
	}

	// The steward asks for a change, and the maker reads the reason and makes it.
	admin("showcase-ask", first, "Give it a name of its own.")
	hidden("after the steward asked for a change")
	if got, want := comeBack(), []string{"Moss Garden | To change: Give it a name of its own. | Change it, Take it down"}; !slices.Equal(got, want) {
		t.Errorf("the maker reads %q, want %q", got, want)
	}
	p.click(`[data-do="change"]`)
	p.onStep(1)
	p.click("#add-next")
	p.onStep(2)
	p.fill("#add-name", "Moss Grove")
	p.fill("#add-slug", "moss-grove")
	p.choosePicture(cover)
	p.click("#add-next")
	p.onStep(3)
	p.click("#add-accept")
	p.click("#add-next")
	thanks()
	second := waits("Moss Grove")
	if second == first {
		t.Fatal("the changed entry has the revision of the first")
	}

	// Approved, its box stands after ours and ahead of the empty one, with the strip that the steward gave, and leads to its page.
	admin("showcase-approve", second, "--pool")
	openShowcase(p, s.origin+"/showcase")
	loadAll(p)
	if got, want := eval[[]string](p, "the shelf", `[...document.querySelectorAll("#play .slot")].map((b) => b.dataset.entry || b.dataset.kind)`), append(entryNames(), "moss-grove", "note", "room"); !slices.Equal(got, want) {
		t.Errorf("the shelf holds %q, want %q", got, want)
	}
	if got := eval[[]string](p, "the box", `(() => { const b = document.querySelector('[data-entry="moss-grove"]'); return [b.querySelector("h3").textContent, b.querySelector(".cover img").naturalWidth > 0, b.querySelector(".cover .lime").checkVisibility(), b.querySelector(".btn").href].map(String); })()`); !slices.Equal(got, []string{"Moss Grove", "true", "true", "https://moss.example.org/play"}) {
		t.Errorf("the box is %q", got)
	}
	p.click(`[data-entry="moss-grove"] h3 a`)
	p.wait("its page", `location.pathname === "/showcase/moss-grove" && document.querySelector("h1").textContent === "Moss Grove"`, 10*time.Second)
	p.snap("page", "")
	if code, page := public("/showcase/moss-grove"); code != http.StatusOK || !strings.Contains(page, `<meta property="og:title" content="Moss Grove`) {
		t.Errorf("a link to the page gets %d and no title of its own", code)
	}

	// The maker takes it down, and the box and the page are gone at the next request.
	if got := comeBack(); len(got) != 1 || !strings.HasPrefix(got[0], "Moss Grove | On the shelf:") {
		t.Errorf("the maker reads %q", got)
	}
	p.click(`[data-do="remove"]`)
	p.click(`[data-do="yes"]`)
	p.wait("the end", `document.getElementById("yours-title").textContent === "Taken down"`, 10*time.Second)
	hidden("once taken down")
	if queue := admin("showcase-queue"); strings.Contains(queue, "Moss") {
		t.Errorf("the queue still has it:\n%s", queue)
	}
	openShowcase(p, s.origin+"/showcase")
	if eval[bool](p, "the box", `!!document.querySelector('[data-entry="moss-grove"]')`) {
		t.Error("the box still stands on the shelf")
	}
	p.finish(s)
}
