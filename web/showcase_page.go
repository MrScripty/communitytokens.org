package web

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"
)

// The pages of the showcase are templates: the shelves, the page of one entry, and what the two share.
// They stand apart from files, so the site serves the filled pages alone.
//
//go:embed showcase.html
var showcaseSource string

//go:embed entry.html
var entrySource string

//go:embed showcase-parts.html
var showcaseParts string

var showcasePages = parsePages()

func parsePages() *template.Template {
	t := template.New("parts").Funcs(template.FuncMap{
		"day":    day,
		"number": func(i int) int { return i + 1 },
		"front":  func(e Entry) standing { return standing{e, shelfSizes, false} },
		"shelf":  func(e Entry) standing { return standing{e, shelfSizes, true} },
		"more":   func(e Entry) standing { return standing{e, "(max-width: 700px) 160px, 240px", true} },
	})
	template.Must(t.Parse(showcaseParts))
	template.Must(t.New("showcase").Parse(showcaseSource))
	template.Must(t.New("entry").Parse(entrySource))
	return t
}

// fill writes one of the templates.
func fill(name string, data any) []byte {
	var b bytes.Buffer
	if err := showcasePages.ExecuteTemplate(&b, name, data); err != nil {
		panic(err) // the templates are compiled in, and the tests fill them for every entry
	}
	return b.Bytes()
}

// day writes 2026-12-27 as 27 December 2026.
func day(s string) (string, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return "", err
	}
	return d.Format("2 January 2006"), nil
}

// standing is a box in its place on a page: how wide its cover shows there, and whether its pictures
// may wait until somebody scrolls near them.
type standing struct {
	Entry
	Sizes string
	Later bool
}

const shelfSizes = "(max-width: 700px) 160px, (max-width: 1290px) 240px, 320px"

// showcasePage is /showcase with the boxes of list on its shelves, those on community computers first.
func showcasePage(list []Entry) []byte {
	slices.SortStableFunc(list, func(a, b Entry) int {
		switch {
		case a.Pool == b.Pool:
			return 0
		case a.Pool:
			return -1
		}
		return 1
	})
	apps := 0
	for _, e := range list {
		if e.Kind == "app" {
			apps++
		}
	}
	return fill("showcase", struct {
		Entries     []Entry
		Games, Apps int
		House       house
	}{list, len(list) - apps, apps, cityHouse()})
}

// house is the evening that the opening of /showcase replays: the city's house as it stood on the day
// Seen, and who thought there on which kind of computer.
type house struct {
	Seen  string
	Seats []seat
	Rooms []room
}

// seat is one of the computers over the rooms.
type seat struct {
	Computer
	Number int
	Sign   string
	First  bool // the one that thinks when the page opens
}

// room is a room of the house, in the order of its picture. Who thinks in it takes a Turn at the
// computer of that Seat, and Brings is the small picture of the thing they have at hand there. Last says
// that the city named the computer as the one that thought for them last, and had none free just then.
type room struct {
	Who, Brings string
	Turn, Seat  int
	Last        bool
	Line        string // what the window says of it
}

// cityHouse seats the characters at the computers that the city's own entry gives them.
func cityHouse() house {
	city, _ := EntryNamed("vancouver-pixels")
	h := house{Seen: city.Seen, Rooms: []room{
		{Who: "Wizard Lizard", Turn: 2, Brings: "note"}, {Who: "Hinge Henry", Turn: 4, Brings: "key", Last: true},
		{}, {},
		{Who: "Grubble", Turn: 3, Brings: "corn"}, {Who: "Typhoon Raccoon", Turn: 1, Brings: "broom"},
	}}
	for i, chip := range []string{"GTX 1080 Ti", "Apple M5", "NVIDIA RTX 3090"} {
		for _, c := range city.Computers {
			if c.Chip != chip {
				continue
			}
			s := seat{Computer: c, Number: i + 1, Sign: "pc"}
			s.Chip = strings.TrimPrefix(chip, "NVIDIA ")
			if c.Kind == "Mac" {
				s.Sign = "mac"
			}
			for r := range h.Rooms {
				if who := h.Rooms[r].Who; who != "" && slices.Contains(strings.Split(c.Plays, ", "), who) {
					h.Rooms[r].Seat = s.Number
					verb := " was thinking on "
					if h.Rooms[r].Last {
						verb = " last thought on "
					}
					h.Rooms[r].Line = who + verb + c.AKind() + "."
					s.First = s.First || h.Rooms[r].Turn == 1
				}
			}
			h.Seats = append(h.Seats, s)
		}
	}
	return h
}

// Says is the line under the rooms when the page opens.
func (h house) Says() string {
	for _, r := range h.Rooms {
		if r.Turn == 1 {
			return r.Line
		}
	}
	return ""
}

// AKind is the computer in a sentence: "a gaming PC", "a Mac".
func (c Computer) AKind() string {
	if strings.HasPrefix(c.Kind, "Mac") {
		return "a " + c.Kind
	}
	return "a " + strings.ToLower(c.Kind[:1]) + c.Kind[1:]
}

// entrySheet is /entries.css: the colours of each box, the scenery behind its cast and the pictures of
// its world. The site's policy refuses inline styles, so what differs from entry to entry stands here.
func entrySheet() []byte {
	var b bytes.Buffer
	b.WriteString("/* Written by the gateway from web/entries.json. */\n")
	for _, e := range Entries() {
		fmt.Fprintf(&b, "\n[data-entry=%q] {\n  --side-colour: %s;\n  --ink: %s;\n", e.Name, e.Side, e.Ink)
		if e.Floor != "" {
			fmt.Fprintf(&b, "  --floor: url(%q);\n", e.Floor)
		}
		b.WriteString("}\n")
		if e.Phone != "" && e.Large != "" {
			fmt.Fprintf(&b, "\n:root {\n  --%s-phone: url(%q);\n  --%s-large: url(%q);\n}\n", e.Name, e.Phone, e.Name, e.Large)
		}
		for i, s := range e.Scenes {
			fmt.Fprintf(&b, "\n[data-scene=\"%s-%d\"] {\n  --w: %d;\n  --h: %d;\n  --frames: %d;\n  --seconds: %gs;\n  --centre: %d;\n  --narrow: %d;\n  --ground: %d;\n  background-image: url(%q);\n}\n",
				e.Name, i+1, s.W, s.H/s.Frames, s.Frames, s.Seconds, s.Centre, s.Narrow, s.Ground, s.Src)
		}
	}
	return b.Bytes()
}
