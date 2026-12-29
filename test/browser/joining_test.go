package browser

// The badges for the day a computer joined (ADR 0097), on every page that offers one or shows one, on a day of
// December, of January and of April by the gateway's clock. With CT_JOINING_SHOTS=<dir> the pictures go there.
//
//	CT_BROWSER=1 go test -v -count=1 -run 'TestJoining' ./test/browser/

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/store"
)

// joiningSite is a gateway on that day with a founding member and, from January on, a computer that joined on 2
// January. Its sweep has given each the badge of its day.
func joiningSite(t *testing.T, at time.Time) *site {
	t.Helper()
	boxes := []store.Box{{Name: "harbour", DisplayName: "Harbour Node", Location: "Vancouver", CreatedAt: time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)}}
	if joined := inJanuary.Add(-time.Hour); at.After(joined) {
		boxes = append(boxes, store.Box{Name: "bright", DisplayName: "Bright Harbour", Location: "Burnaby", CreatedAt: joined})
	}
	return siteWith(t, at, boxes)
}

// siteWith is a gateway on that day with those boxes. Its sweep has given each a badge.
func siteWith(t *testing.T, at time.Time, boxes []store.Box) *site {
	t.Helper()
	s := startSiteOn(t, at)
	for _, b := range boxes {
		b.OwnerKeyID = "owner-" + b.Name
		b.CardJSON = `{"hostname":"` + b.Name + `","hardware":{"chip":"Apple M4 Pro","memory_gb":48,"os":"macOS 15.7.4","arch":"arm64"},"engine":{"name":"Ollama"},"models":[{"name":"` + model + `"}]}`
		if err := s.st.InsertBox(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
	s.hub.StartBadgeSweep(t.Context())
	for deadline := time.Now().Add(10 * time.Second); slices.ContainsFunc(boxes, func(b store.Box) bool { return len(awardIDs(t, s, b.Name)) == 0 }); pause(t.Context(), 50*time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the start sweep gave no badge")
		}
	}
	return s
}

// TestJoiningDays: the day beside a badge is the day in Vancouver that its sentence names, for every reader. The last
// second of December is the morning of 1 January in Tokyo and London, and the first one of January is the evening
// before in Honolulu.
func TestJoiningDays(t *testing.T) {
	skipWithoutBrowser(t)
	newYear := time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC) // midnight in Vancouver, UTC-7 all year since 2026
	s := siteWith(t, inJanuary, []store.Box{{Name: "harbour", Location: "Vancouver", CreatedAt: newYear.Add(-time.Second)},
		{Name: "bright", Location: "Burnaby", CreatedAt: newYear}})
	boxes := []struct{ name, label, day string }{{"harbour", "Genesis Member", "31 December 2026"}, {"bright", "First Light", "1 January 2027"}}
	for _, zone := range []string{"Asia/Tokyo", "Europe/London", "Pacific/Honolulu"} {
		t.Run(zone, func(t *testing.T) {
			p := newTab(t, viewport{name: "joining-days", width: 1440, height: 900, scale: 1})
			p.do("the time zone", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, err := cdp.Call(ctx, tg, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: zone})
				return err
			}))
			is := func(what, js, want string) {
				t.Helper()
				if got := eval[string](p, what, js); got != want {
					t.Errorf("%s: %q, want %q", what, got, want)
				}
			}
			for _, b := range boxes {
				openShowcase(p, s.origin+"/hero/"+b.name)
				p.wait("the profile", heroReady, 10*time.Second)
				is("the zone", `Intl.DateTimeFormat().resolvedOptions().timeZone`, zone)
				is("the days of "+b.name, `document.querySelector("#hero-days").textContent`, b.day+" Joined the network. Received the "+b.label+" badge.")
				is("the badge of "+b.name, `document.querySelector("#hero-badges-list .badge-kind .nowrap").textContent`, "Awarded "+b.day)
			}
			openShowcase(p, s.origin+"/dashboard")
			for _, b := range boxes {
				p.pick(b.name)
				p.wait("the card", `document.querySelector("#box-`+b.name+` .badge-row a")`, 10*time.Second)
				is("the card of "+b.name, `document.querySelector("#box-`+b.name+` .badge-row a").title.split(" Awarded ")[1]`, b.day+".")
			}
			p.finish(s)
		})
	}
}

// TestJoiningPages: each page offers the badge of the day, in the words of that badge, and from April on none, with no
// deploy between them. The founding players keep their hall, and whoever joined in January is met with a sign and a
// badge of their own.
func TestJoiningPages(t *testing.T) {
	skipWithoutBrowser(t)
	const (
		inFront = `[...document.querySelectorAll("#first-day .badge-entry")].map((e) => e.id + (e.querySelector(".dated") ? " " + e.querySelector(".dated").textContent : "")).join(" | ")`
		onShelf = `[...document.querySelectorAll("#badges-window .badge-entry")].filter((e) => e.querySelector(".dated")).map((e) => e.id + " " + e.querySelector(".dated").textContent).join(" | ")`
		hall    = `[document.querySelector("#lb-status").textContent, document.querySelector("#next-player p").textContent, document.querySelector("#next-player a").textContent,
			[...document.querySelectorAll("#hall-rows .lb-name")].map((e) => e.textContent).join(" ")].join(" / ")`
		inDoor = `[...document.querySelectorAll(".joining")].filter((e) => e.checkVisibility()).map((e) => e.textContent).join("|")`
		plaque = `(document.querySelector("#joining")?.checkVisibility() ? document.querySelector("#joining").textContent : "")`
		signs  = `[...document.querySelectorAll("#windows > li[data-box]")].map((li) => { const i = li.querySelector(".laurel"); return li.dataset.box + " " + (i.hidden ? "" : i.getAttribute("src").split("/").pop()); }).join(" | ")`
	)
	for _, c := range []struct {
		name                                        string
		at                                          time.Time
		front, shelf, hall, door, plaque, signs, me string
	}{
		{name: "december", at: inDecember,
			front:  "genesis-member Until 31 December 2026 | compute-provider | gpu-contributor",
			hall:   "Founding players: 1 | Join by 31 December 2026 to be one of them / Place 2 is free. Is it yours? / Take place 2 / Harbour Node --- --- --- --- --- ---",
			door:   "Computers that join by 31 December 2026 are founding members.",
			plaque: "Computers that join by 31 December 2026 are founding members, and wear the Genesis Member badge.",
			signs:  "harbour laurel.webp"},
		{name: "january", at: inJanuary,
			front:  "first-light Until 31 March 2027 | compute-provider | gpu-contributor",
			shelf:  "genesis-member Its last day was 31 December 2026",
			hall:   "Founding players: 1 | Join by 31 March 2027 for the First Light badge / Join by 31 March 2027, and your computer wears the First Light badge. / Share yours / Harbour Node",
			door:   "Computers that join by 31 March 2027 wear the First Light badge.",
			plaque: "Computers that join by 31 March 2027 wear the First Light badge from their first day.",
			signs:  "harbour laurel.webp | bright first-light.webp",
			me:     "@bright · First Light Hero · Burnaby"},
		{name: "april", at: inApril,
			front: "compute-provider | gpu-contributor",
			shelf: "genesis-member Its last day was 31 December 2026 | first-light Its last day was 31 March 2027",
			hall:  "Founding players: 1 | New computers welcome / There is room for your computer. / Share yours / Harbour Node",
			signs: "harbour laurel.webp | bright first-light.webp",
			me:    "@bright · First Light Hero · Burnaby"},
	} {
		s := joiningSite(t, c.at)
		for _, vp := range []viewport{{name: "1440", width: 1440, height: 900, scale: 1}, {name: "390", width: 390, height: 844, scale: 2, mobile: true}} {
			vp.name = "joining-" + c.name + "-" + vp.name
			t.Run(vp.name, func(t *testing.T) {
				p := newTab(t, vp)
				if dir := os.Getenv("CT_JOINING_SHOTS"); dir != "" {
					p.dir = dir
				}
				is := func(what, js, want string) {
					t.Helper()
					if got := eval[string](p, what, js); got != want {
						t.Errorf("%s: %q, want %q", what, got, want)
					}
				}
				openShowcase(p, s.origin+"/badges")
				p.wait("the badges", `document.querySelectorAll(".badge-entry").length > 20 && [...document.querySelectorAll("#first-day img")].every((i) => i.complete)`, 10*time.Second)
				is("the case in front", inFront, c.front)
				is("the badges with a day on the shelves", onShelf, c.shelf)
				p.snap("badges", "")
				p.do("to the case", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#first-day").scrollIntoView({ block: "start", behavior: "instant" })`))
				p.snap("badges-case", "")

				openSteps(p, s, "/")
				is("the closed door", inDoor, c.door)
				p.do("to the door", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#share-your-computer").scrollIntoView({ block: "start", behavior: "instant" })`))
				p.snap("door", "")
				p.wait("the heroes", heroesReady, 15*time.Second)
				p.toHeroes()
				is("the plaque", plaque, c.plaque)
				is("the signs on the walls", signs, c.signs)
				if c.name != "december" {
					if text := p.text("body"); strings.Contains(text, "Genesis") || strings.Contains(strings.ToLower(text), "founding") {
						t.Error("the landing page tells a newcomer of the badge that is over")
					}
				}
				p.do("to the plaque", chromedp.Evaluate[chromedp.Void](`void document.querySelector(".plinth").scrollIntoView({ block: "end", behavior: "instant" })`))
				p.snap("plaque", "")
				for _, f := range eval[[]string](p, "faults", pageFaults) {
					t.Error(f)
				}
				p.click(`[data-open="share"]`)
				is("the first step", inDoor, c.door)
				p.next()
				is("the second step", inDoor, "")

				openShowcase(p, s.origin+"/leaderboard")
				p.wait("the rows", `document.querySelectorAll("#hall-rows tr").length > 0 && document.querySelectorAll("#machines > li").length > 1`, 10*time.Second)
				is("the hall", hall, c.hall)
				p.snap("leaderboard", "")
				for _, f := range eval[[]string](p, "faults", pageFaults) {
					t.Error(f)
				}
				if c.me != "" {
					openShowcase(p, s.origin+"/hero/bright")
					p.wait("the profile", heroReady, 10*time.Second)
					is("the facts", `document.querySelector("#hero-meta").textContent`, c.me)
					is("the sign in the room", `document.querySelector("#room .laurel").getAttribute("src")`, "/img/figures/first-light.webp")
					is("the badges held", `[...document.querySelectorAll("#hero-badges-list .pinned")].map((e) => e.id).join()`, "held-first-light")
					p.wait("the room's pictures", `[...document.querySelectorAll("#room img")].every((i) => !i.checkVisibility() || i.complete)`, 10*time.Second)
					p.snap("hero", "")
					p.do("to the badges", chromedp.Evaluate[chromedp.Void](`void document.querySelector("#treasures-sign").scrollIntoView({ block: "start", behavior: "instant" })`))
					p.wait("the badge", `[...document.querySelectorAll("#hero-badges-list img")].every((i) => i.complete && i.naturalWidth > 0)`, 10*time.Second)
					p.snap("hero-badges", "")
				}
				p.finish(s)
			})
		}
	}
}
