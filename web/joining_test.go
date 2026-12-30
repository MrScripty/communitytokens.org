package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
)

// genesisJoining and lightJoining are what the gateway hands to the landing page before the new year and after it
// (TestHomeJoiningLine in internal/gateway).
var (
	genesisJoining = &Joining{ID: "genesis-member", Label: "Genesis Member", LastDay: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), Founding: true}
	lightJoining   = &Joining{ID: "first-light", Label: "First Light", LastDay: time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)}
)

// TestJoiningLine: while a computer that joins receives a badge for it, the share door says so and until when, on
// its closed face and at its first step. With no such badge the page has no such line, and the first of these
// badges alone makes a founding member.
func TestJoiningLine(t *testing.T) {
	for _, c := range []struct {
		joining *Joining
		line    string
	}{
		{genesisJoining, "Computers that join by 31 December 2026 are founding members."},
		{lightJoining, "Computers that join by 31 March 2027 wear the First Light badge."},
	} {
		var got []string
		for _, n := range shareDoor(t, string(HomePage(Shelf{Joining: c.joining}))).find(byClass("joining")) {
			got = append(got, words(n)+" "+n.attr["data-until"])
		}
		if want := c.line + " " + c.joining.LastDay.Format(time.DateOnly); !slices.Equal(got, []string{want, want}) {
			t.Errorf("the door says %q, want %q twice", got, want)
		}
	}
	if got := shareDoor(t, string(HomePage(Shelf{}))).find(byClass("joining")); len(got) > 0 {
		t.Error("the door offers a badge with no day to join by")
	}
}

// TestJoiningPlaque: the plaque under the windows offers the badge of the day in the words of each, with its picture
// and the last day, after which the script takes it away. With no badge to offer there is no plaque.
func TestJoiningPlaque(t *testing.T) {
	for _, c := range []struct {
		joining            *Joining
		says, until, image string
	}{
		{genesisJoining, "Computers that join by 31 December 2026 are founding members, and wear the Genesis Member badge.", "2026-12-31", "/img/badges/genesis-member@2x.png"},
		{lightJoining, "Computers that join by 31 March 2027 wear the First Light badge from their first day.", "2027-03-31", "/img/badges/first-light@2x.png"},
	} {
		p := heroesPart(t, c.joining).find(byID("joining"))
		if len(p) != 1 {
			t.Fatalf("%d plaques for %s", len(p), c.joining.Label)
		}
		if got := words(p[0]); got != c.says || p[0].attr["data-until"] != c.until {
			t.Errorf("until %s the plaque says %q, want until %s %q", p[0].attr["data-until"], got, c.until, c.says)
		}
		if img := p[0].find(byTag("img")); len(img) != 1 || img[0].attr["src"] != c.image {
			t.Errorf("the plaque of %s shows another picture", c.joining.Label)
		}
	}
	if p := heroesPart(t, nil).find(byID("joining")); len(p) != 0 {
		t.Error("with no badge to offer the plaque stands there")
	}
}

// TestJoiningWords: what the site says to whoever joins from January on stands alone. It compares the badge with no
// other one, and tells nobody that something is over.
func TestJoiningWords(t *testing.T) {
	light, _ := badges.Get("first-light")
	said := []string{light.Label, light.HowEarned}
	page := string(HomePage(Shelf{Joining: lightJoining}))
	for _, n := range parsePage(t, "index.html", page).find(func(n *node) bool { return n.attr["data-until"] != "" }) {
		said = append(said, words(n))
	}
	if len(said) != 5 {
		t.Fatalf("the page says %q", said)
	}
	todo := regexp.MustCompile(`\["first-light", "([^"]+)"\]`).FindStringSubmatch(read(t, "badges.js"))
	if len(todo) != 2 {
		t.Fatal("badges.js does not say what to do for the badge")
	}
	cold := regexp.MustCompile(`(?i)\b(second|silver|junior|late|later|runner|genesis|founding|founders?|miss(ed)?|still|after|over|too)\b`)
	for _, s := range append(said, todo[1]) {
		if m := cold.FindString(s); m != "" || s == "" {
			t.Errorf("%q has the word %q", s, m)
		}
	}
}

// TestWallOfJoining: every badge for the day a computer joined has a picture for the wall of its room, and no other
// badge has one.
func TestWallOfJoining(t *testing.T) {
	_, wall, _ := strings.Cut(read(t, "common.js"), "const WALL = new Map([")
	wall, _, ok := strings.Cut(wall, "]);")
	if !ok {
		t.Fatal("common.js has no map WALL")
	}
	var want, got []string
	for _, b := range badges.All() {
		if b.Params["year"] > 0 { // as the gateway knows them (tellsOfJoining)
			want = append(want, b.ID)
		}
	}
	for i, q := range quoted(wall) {
		if i%2 == 0 { // each id stands before its picture
			got = append(got, q)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the wall has a picture for %q, want %q", got, want)
	}
}
