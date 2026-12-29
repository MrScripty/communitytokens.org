package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestHeroFloors: one page holds the directory and the profile. The directory stands there until the script
// knows whose page this is, so a visitor without a script reads where the way on is. The floors of a profile
// wait hidden, and so do their buttons in the taskbar.
func TestHeroFloors(t *testing.T) {
	page := parsePage(t, "hero.html", read(t, "hero.html"))
	main := page.find(byID("main"))[0]
	var shown, hidden []string
	for _, f := range main.find(byClass("floor")) {
		if _, off := f.attr["hidden"]; off {
			hidden = append(hidden, f.attr["id"])
		} else {
			shown = append(shown, f.attr["id"])
		}
	}
	if want := []string{"heroes"}; !slices.Equal(shown, want) {
		t.Errorf("the page opens on %q, want %q", shown, want)
	}
	if want := []string{"profile", "deeds", "treasures", "owner"}; !slices.Equal(hidden, want) {
		t.Errorf("the floors that wait are %q, want %q", hidden, want)
	}
	most := 0
	for _, a := range page.find(func(n *node) bool { return n.tag == "nav" && n.is("task") })[0].find(byClass("parts"))[0].find(byTag("a")) {
		if a.attr["href"] != "#directory-window" { // the frame leaves the rest to the page: a profile shows all others
			most++
		}
	}
	if most != 5 {
		t.Errorf("a profile has %d parts in its taskbar, want the five that a phone has room for", most)
	}
	html := squash(read(t, "hero.html"))
	for _, want := range []string{
		`<h1 class="neon" id="hero-wordmark">Heroes</h1>`,
		`This page needs JavaScript to read who shares a computer.`,
		`<p id="hero-error" class="message" role="status"></p>`,
		`<p id="edit-status" class="message" role="status"></p>`,
		`<p id="own-result" class="message" role="status"></p>`,
		`<p id="own-share-result" class="message" role="status"></p>`,
		`<p id="own-share-until" class="hint"></p>`,
		"Wrap the badge strip in one link",
		"Change its display name, city and description here.", "it stays on this page, for this request only",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("hero.html lacks %q", want)
		}
	}
	// Other pages, other sites and ct-agent's own docs lead to these.
	for _, id := range []string{"hero-window", "hero-badges-window", "hero-embed-window", "own-window", "own-perf-window", "own-hw-window", "invite-a-friend"} {
		if len(page.find(byID(id))) != 1 {
			t.Errorf("hero.html lacks #%s", id)
		}
	}
}

// TestHeroPlaceApartFromChip (ADR 0083): the window with a hero's name and place says nothing of its chip.
// What the computer is made of stands in a window of its own.
func TestHeroPlaceApartFromChip(t *testing.T) {
	page := parsePage(t, "hero.html", read(t, "hero.html"))
	card, computer := page.find(byID("hero-window"))[0], page.find(byID("computer-window"))[0]
	if len(card.find(byID("hero-meta"))) != 1 || len(card.find(byID("hero-hardware"))) != 0 || len(computer.find(byID("hero-hardware"))) != 1 {
		t.Error("the place and the hardware stand in one window")
	}
}

// TestHeroRooms: a computer has the same room behind its window on the landing page and on its own page, so
// both scripts have one table of rooms.
func TestHeroRooms(t *testing.T) {
	rows := func(name string) []string {
		return regexp.MustCompile(`(?m)^\s*\{ did: \(u?\) => .*$`).FindAllString(read(t, name), -1)
	}
	home, hero := rows("home-heroes.js"), rows("rooms.js")
	if len(home) != 5 || !slices.Equal(home, hero) {
		t.Errorf("home-heroes.js has %d rows of rooms and rooms.js %d, or they differ", len(home), len(hero))
	}
}
