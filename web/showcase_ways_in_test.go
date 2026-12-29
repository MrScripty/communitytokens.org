package web

import (
	"slices"
	"testing"
)

// TestAddWaysIn: where makers can send, the opening, the shelf and the taskbar each lead to the window
// for makers. The empty box follows the note about the strip and stands before the boxes of other makers,
// and the empty book stands with the books.
// The hub without the form has none of them, and its taskbar leads next door.
func TestAddWaysIn(t *testing.T) {
	guest := Entry{Guest: true, Name: "moss", Kind: "game", Title: "Moss", Line: "Grow moss.", Address: "https://moss.example.org/", Verb: "Play", Cover: "/api/showcase/entries/moss/cover?v=rev_1"}
	for name, c := range map[string]struct {
		add  Add
		want bool
	}{"takes entries": {Add{Takes: true}, true}, "names the hub": {Add{Hub: hubShowcase}, true}, "neither": {Add{}, false}} {
		root := parsePage(t, "showcase.html", string(ShowcasePage(Shelf{Add: c.add, Makers: []Entry{guest}})))
		var got []string
		for _, where := range []string{"hero", "shelf", "parts"} {
			for _, part := range root.find(byClass(where)) {
				for _, a := range part.find(func(n *node) bool { return n.tag == "a" && n.attr["href"] == "#add" }) {
					got = append(got, where+": "+words(a))
				}
			}
		}
		var want []string
		if c.want {
			want = []string{"hero: Add yours", "shelf: Create living worlds, and add yours here", "shelf: Room for yours, add your book", "parts: Add yoursAdd"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("a gateway that %s: the ways in are %q, want %q", name, got, want)
		}
		var kinds []string
		for _, b := range root.find(func(n *node) bool { return n.attr["id"] == "play" })[0].elements() {
			if b.attr["data-entry"] == "" || b.is("guest") {
				kinds = append(kinds, b.attr["data-kind"])
			}
		}
		if want := []string{"note", "room", "game"}; c.want && !slices.Equal(kinds, want) || !c.want && !slices.Equal(kinds, []string{"note", "game"}) {
			t.Errorf("a gateway that %s: after our boxes stand %q", name, kinds)
		}
		next := root.find(func(n *node) bool { return n.tag == "a" && n.attr["href"] == "#next" })
		if (len(next) == 0) != c.want {
			t.Errorf("a gateway that %s: %d links in the taskbar lead next door", name, len(next))
		}
	}
}

// TestAddPlace: the window for makers is the last on the page before the street, as the drawing has it.
func TestAddPlace(t *testing.T) {
	root := parsePage(t, "showcase.html", addPage(Add{Takes: true}))
	var got []string
	for _, n := range root.find(func(n *node) bool {
		return n.attr["id"] == "stories" || n.attr["id"] == "next" || n.attr["id"] == "add" || n.is("ground")
	}) {
		got = append(got, n.attr["id"]+n.attr["class"])
	}
	if want := []string{"storiesrack", "nextdesk next", "addwindow add", "ground"}; !slices.Equal(got, want) {
		t.Errorf("the page has %q, want %q", got, want)
	}
}
