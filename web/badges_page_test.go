package web

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/badges"
)

// quoted are the words between double quotes in s.
func quoted(s string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// TestBadgeShelves: every rule badge has one place on a shelf of the page, and the page names no badge that the
// library lacks. The badges in front are those that a computer can hold on the day it joins, each with what to do.
func TestBadgeShelves(t *testing.T) {
	js := read(t, "badges.js")
	part := func(from, to string) string {
		t.Helper()
		_, after, ok := strings.Cut(js, from)
		body, _, end := strings.Cut(after, to)
		if !ok || !end {
			t.Fatalf("badges.js has no %q", from)
		}
		return body
	}
	var placed []string
	for _, m := range regexp.MustCompile(`badges: \[([^\]]*)\]`).FindAllStringSubmatch(part("const SHELVES = [", "\n  ];"), -1) {
		placed = append(placed, quoted(m[1])...)
	}
	var first []string
	for _, m := range regexp.MustCompile(`(?m)^    \["([a-z-]+)", `).FindAllStringSubmatch(part("const FIRST_DAY = new Map([", "\n  ]);"), -1) {
		first = append(first, m[1])
	}
	if want := []string{"genesis-member", "first-light", "compute-provider", "gpu-contributor"}; !slices.Equal(first, want) {
		t.Errorf("in front stand %q, want %q", first, want)
	}
	var want []string
	for _, b := range badges.All() {
		// A badge for the day of joining leaves its place in front when its last day is over, so it has a shelf as well.
		if b.Kind == badges.KindRule && (b.Params["year"] > 0 || !slices.Contains(first, b.ID)) {
			want = append(want, b.ID)
		}
	}
	slices.Sort(placed)
	slices.Sort(want)
	if !slices.Equal(placed, want) {
		t.Errorf("the shelves hold %q, want each of the other rule badges once: %q", placed, want)
	}
}

// TestBadgesPageWithoutScript: the page says why its cases are empty, and its way to join still works.
func TestBadgesPageWithoutScript(t *testing.T) {
	page := parsePage(t, "badges.html", read(t, "badges.html"))
	if note := page.find(byTag("noscript")); len(note) != 1 || words(note[0]) != "The badges, the stickers and the icons need JavaScript." {
		t.Error("without a script the page does not say why its cases are empty")
	}
	join := page.find(byID("first-day"))[0].find(func(n *node) bool { return n.tag == "a" && n.is("go") })
	if len(join) != 1 || join[0].attr["href"] != "/#share-your-computer" || words(join[0]) != "Share your computer" {
		t.Errorf("%d lime buttons in the first window, want the one that leads to the form", len(join))
	}
	for _, id := range []string{"badges-window", "group-admin", "stickers-window", "icons-window", "holder"} {
		if n := page.find(byID(id)); len(n) != 1 || !n[0].is("window") {
			t.Errorf("the page has no window #%s", id)
		}
	}
}

// TestBadgesPromises: the lines in front promise what the rules give. On Linux and Windows ct-agent finds NVIDIA cards
// alone (internal/hw), and a badge can be taken back, so the page says neither "a graphics chip" nor "for good".
func TestBadgesPromises(t *testing.T) {
	js := read(t, "badges.js")
	for _, want := range []string{"Join in time. A computer that joins later cannot get it.", "Join by the day on its tag, and it is yours from the first minute.", "Leave your computer on. The first question from somebody else brings it.",
		"Join with a Mac, or with a computer that has an NVIDIA graphics card."} {
		if !strings.Contains(js, `"`+want+`"`) {
			t.Errorf("badges.js lacks %q", want)
		}
	}
	page := parsePage(t, "badges.html", read(t, "badges.html"))
	// "A key other than its own" stands on the labels of this window, so the window says what a box's own key is.
	rules := page.find(byID("badges-window"))[0]
	if !strings.Contains(words(rules), "A box's own key is the owner key its producer got at enrollment.") {
		t.Error("the rule badges do not say what a box's own key is")
	}
	if len(rules.find(byID("group-rule"))) != 1 {
		t.Error("the address /badges#group-rule of the older page leads nowhere")
	}
}

// TestCasesLicensed: the artwork licence names the folder of the cases.
func TestCasesLicensed(t *testing.T) {
	b, err := os.ReadFile("../LICENSE-ARTWORK")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "web/img/cases/") {
		t.Error("LICENSE-ARTWORK leaves out web/img/cases/")
	}
}
