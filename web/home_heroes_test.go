package web

import (
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/badges"
)

// foundingLine is what the landing page says of the badge until the end of the day in its params.
const foundingLine = "Computers that join by 31 December 2026 are founding members, and wear the Genesis Member badge."

// heroesPart is the section of the landing page with the hero of the day and the windows.
func heroesPart(t *testing.T) *node {
	t.Helper()
	found := parsePage(t, "index.html", read(t, "index.html")).find(func(n *node) bool { return n.attr["id"] == "the-heroes" })
	if len(found) != 1 || found[0].tag != "section" {
		t.Fatalf("the landing page has %d sections with the id the-heroes, want one", len(found))
	}
	return found[0]
}

// TestHomeHeroesPart: the heroes stand between the games and How it works. What stands in the page before
// the gateway answers claims nothing of any computer: the hero's card and the founding line are hidden, and
// the free window leads to the form.
func TestHomeHeroesPart(t *testing.T) {
	page := read(t, "index.html")
	var at []int
	for _, id := range []string{`id="community-showcase"`, `class="strung"`, `id="the-heroes"`, `id="how-it-works"`} {
		at = append(at, strings.Index(page, id))
	}
	if !slices.IsSorted(at) || at[0] < 0 {
		t.Errorf("the games, the bulbs, the heroes and How it works stand at %v, want them in this order", at)
	}
	s := heroesPart(t)
	byID := func(id string) *node {
		t.Helper()
		found := s.find(func(n *node) bool { return n.attr["id"] == id })
		if len(found) != 1 {
			t.Fatalf("the section has %d parts with the id %s", len(found), id)
		}
		return found[0]
	}
	for _, id := range []string{"hero-day", "founding"} {
		if _, hidden := byID(id).attr["hidden"]; !hidden {
			t.Errorf("%s shows before the gateway has said a word", id)
		}
	}
	if got := words(byID("founding")); got != foundingLine {
		t.Errorf("the founding line says %q", got)
	}
	var titles []string
	for _, h := range s.find(byTag("h2")) {
		titles = append(titles, words(h))
	}
	if want := []string{"Hero of the day", "Who is awake now?"}; !slices.Equal(titles, want) {
		t.Errorf("the section has the titles %q, want %q", titles, want)
	}
	windows := byID("windows").find(byTag("li"))
	if len(windows) != 1 || !windows[0].is("free") || windows[0].find(byTag("a"))[0].attr["href"] != "#share-your-computer" {
		t.Errorf("the page comes with %d windows, want the free one alone, which leads to the form", len(windows))
	}
	for _, img := range s.find(byTag("img")) {
		if img.attr["loading"] != "lazy" {
			t.Errorf("%s loads before anybody is near it", img.attr["src"])
		}
	}
	if note := s.find(byTag("noscript")); len(note) != 1 || !strings.Contains(words(note[0]), "JavaScript") {
		t.Error("without a script the section does not say why its windows are missing")
	}
}

// TestFoundingDay: the line about the badge goes with the day that the badge itself ends on.
func TestFoundingDay(t *testing.T) {
	b, ok := badges.Get("genesis-member")
	if !ok {
		t.Fatal("there is no badge genesis-member")
	}
	day := fmt.Sprintf("%d-%02d-%02d", b.Params["year"], b.Params["month"], b.Params["day"])
	if want := `const FOUNDING_UNTIL = "` + day + `";`; !strings.Contains(read(t, "home-heroes.js"), want) {
		t.Errorf("home-heroes.js lacks %q", want)
	}
	if !strings.Contains(foundingLine, "31 December 2026") || day != "2026-12-31" {
		t.Errorf("the line says %q and the badge ends on %s", foundingLine, day)
	}
}

// TestWallPictures: the pictures that hang on the wall of a room are WebP files of one size, so each
// fits the place that hero.css and home-heroes.css keep for it.
func TestWallPictures(t *testing.T) {
	for _, name := range []string{"img/figures/laurel.webp", "img/figures/first-light.webp"} {
		b, err := files.ReadFile(name)
		if err != nil {
			t.Error(err)
			continue
		}
		// A lossless WebP: RIFF, its length, WEBP, VP8L, a length, 0x2f, then width-1 and height-1 in 14 bits each.
		if len(b) < 25 || string(b[8:16]) != "WEBPVP8L" || b[20] != 0x2f {
			t.Errorf("%s is no lossless WebP", name)
			continue
		}
		size := binary.LittleEndian.Uint32(b[21:])
		if w, h := size&0x3fff+1, size>>14&0x3fff+1; w != 28 || h != 26 {
			t.Errorf("%s is %d by %d, want 28 by 26", name, w, h)
		}
	}
}

// TestFiguresLicensed: the artwork licence names the folder of the figures.
func TestFiguresLicensed(t *testing.T) {
	b, err := os.ReadFile("../LICENSE-ARTWORK")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "web/img/figures/") {
		t.Error("LICENSE-ARTWORK leaves out web/img/figures/")
	}
}
