package web

import (
	"slices"
	"strconv"
	"strings"
)

// homeMakers is how many boxes of other makers stand on the landing page: the newest of them.
const homeMakers = 4

// homeRow is how many boxes stand in a row of that shelf on a laptop.
const homeRow = 4

// HomePage is the landing page at /: our own entries in shelf order, the newest of other makers behind
// them, and the empty box where s knows of a form. Where a few boxes would begin a row that they do not fill,
// the last of ours make room for them. It has one shelf, so s.Page counts for nothing.
func HomePage(s Shelf) []byte { return homeFrame.writtenAt(s.Site, homeBody(s)) }

// homePage is HomePage without the tags of its preview, which Handler writes for each request.
func homePage(s Shelf) []byte { return homeFrame.written(homeBody(s)) }

// homeBody is what the landing page has in the frame.
func homeBody(s Shelf) []byte {
	d := homeShelves{Entries: Entries(), Makers: s.Makers[:min(homeMakers, len(s.Makers))], Add: s.Add, Founding: s.Founding}
	all := len(d.Entries) + len(d.Makers)
	if d.Add.Form() != "" {
		all++
	}
	if over := all % homeRow; all-over >= 2*homeRow {
		d.Entries = d.Entries[:len(d.Entries)-over]
	}
	d.Credits = creditsOf(slices.Concat(d.Entries, d.Makers))
	return fill("home", d)
}

// homeFrame is what the landing page says about itself. A closed window comes back from its place in the
// taskbar, and Recent Activity from a small button there.
var homeFrame = Frame{
	Path:    "/",
	Title:   "Community Tokens",
	Line:    "Producers share a computer that serves a local model. Consumers get a key and call it. A public ledger counts the calls a box answered.",
	Sheets:  []string{"/network-map.css", "/showcase.css", "/entries.css", "/home.css", "/home-heroes.css"},
	First:   []string{"/invite-link.js"},
	Scripts: []string{"/network-map.js", "/home-heroes.js", "/app.js", "/home.js"},
	Parts: []Part{
		{To: "network-window", Name: "Network", Window: true, Icon: "/img/showcase/mac-on.svg", H: 16},
		{To: "games-title", Name: "Games and apps", Brief: "Games", Icon: "/img/showcase/icon-all.svg"},
		{To: "the-heroes", Name: "Heroes", Class: "heroes-part", Icon: "/img/icons/people-star-24.png", W: 24, H: 24},
		{To: "how-it-works", Name: "How it works", Brief: "How", Window: true, Class: "how-part", Icon: "/img/showcase/icon-story.svg"},
		{To: "share-your-computer", Name: "Share your computer", Brief: "Share", Icon: "/img/showcase/pc-on.svg", W: 26},
		{To: "get-an-api-key", Name: "Get an API key", Brief: "Key", Icon: "/img/showcase/icon-app.svg"},
		{To: "home-activity", Name: "Recent Activity", Beside: "network-window", Icon: "/img/showcase/icon-activity.svg"},
	},
	Walkers:   []string{"raccoon", "robot", "frog"},
	OwnHead:   true,
	Partners:  true,
	ShortMenu: true,
}

// homeShelves is what the landing page is written from.
type homeShelves struct {
	Entries, Makers []Entry
	Add             Add
	Credits         credits
	Founding        string // as Shelf has it
}

// homeStanding is an entry in its place on the landing page, where the first box is the largest. The card
// there has no line about the computers.
func homeStanding(i int, e Entry) standing {
	e.On = ""
	switch {
	case e.Guest: // smaller on a phone, as guestSizes are
		return standing{e, "(max-width: 700px) 120px, (max-width: 1239px) 160px, (max-width: 1919px) 240px, 320px", true}
	case i == 0:
		return standing{e, "(max-width: 900px) 160px, (max-width: 1239px) 240px, 320px", true}
	}
	return standing{e, "(max-width: 1239px) 160px, (max-width: 1919px) 240px, 320px", true}
}

// credits say who made the boxes on the landing page, from the entries' own By fields. Maker made most of
// them, some With somebody else. The Others are the boxes of other makers, each credited as its By says.
type credits struct {
	Maker  string
	With   []joint
	Others []Entry
}

// joint are the boxes that somebody made together with the maker.
type joint struct {
	Who    string
	Titles []string
}

// creditsOf reads the maker from the first entry of list.
func creditsOf(list []Entry) credits {
	var c credits
	c.Maker, _, _ = strings.Cut(list[0].By, " and ")
	for _, e := range list {
		who, together := strings.CutPrefix(e.By, c.Maker+" and ")
		switch {
		case e.Guest, !together && e.By != c.Maker:
			c.Others = append(c.Others, e)
		case together:
			i := slices.IndexFunc(c.With, func(j joint) bool { return j.Who == who })
			if i < 0 {
				i = len(c.With)
				c.With = append(c.With, joint{Who: who})
			}
			c.With[i].Titles = append(c.With[i].Titles, e.Title)
		}
	}
	for _, j := range c.With { // a title with a comma reads as two in the middle of a list
		slices.SortStableFunc(j.Titles, func(a, b string) int { return strings.Count(a, ",") - strings.Count(b, ",") })
	}
	return c
}

// Rest are the makers of the Others, each once.
func (c credits) Rest() []string {
	var names []string
	for _, e := range c.Others {
		if !slices.Contains(names, e.By) {
			names = append(names, e.By)
		}
	}
	return names
}

// Many is how many boxes they made together, in words where there are few.
func (j joint) Many() string {
	words := []string{"none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	if n := len(j.Titles); n < len(words) {
		return words[n]
	}
	return strconv.Itoa(len(j.Titles))
}
