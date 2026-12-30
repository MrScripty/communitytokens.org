package web

import (
	_ "embed"
	"html/template"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The premiere of a creation that stands in front on the showcase (ADR 0101): a cinema on the street of the landing
// page, which opens for it in five seconds.
//
//go:embed premiere.html
var premiereSource string

var premierePages = sync.OnceValue(func() *template.Template {
	return template.Must(parsePages().New("premiere").Parse(premiereSource))
})

// Premiere is what the page of a premiere shows. The words are the maker's own.
type Premiere struct {
	Name                             string // the entry's, of a to z, digits and hyphens
	Title, Line, MadeBy, CreatedWith string // the last one may be empty
	Kind                             Kind
	Address                          string // of the creation, on its maker's own site
	Paid                             bool
	Cover                            string // the path of the dressed cover
	CoverW, CoverH                   int
	Page                             string // of the entry: /showcase/NAME
	Self                             string // the whole address of the premiere
	Card                             string // the whole address of the picture that a shared link shows, 1200 by 630
}

// premierePage is a premiere with what its page works out from it.
type premierePage struct {
	Premiere
	Frame Frame
}

// PremierePage is the whole page. What it shows without its script is the last picture of the opening.
func PremierePage(p Premiere) []byte {
	for _, s := range []*string{&p.Title, &p.Line, &p.MadeBy, &p.CreatedWith} {
		*s = undirected(*s)
	}
	d := premierePage{Premiere: p}
	d.Frame = Frame{
		Path:  "/showcase/",
		Title: p.Title + ": the premiere · Community Tokens Showcase",
		Line:  p.Line,
		Name:  "Showcase",
		Tags: Preview{Title: p.Title + ": the premiere", Line: p.Line, Address: p.Self, Picture: p.Card,
			Alt: "A cinema at night, whose board says: " + p.Title + ", " + strings.ToLower(p.Kind.Billed()) + " " + p.MadeBy}.Tags(""),
		Sheets:   []string{"/premiere.css"},
		First:    []string{"/premiere.js"},
		Class:    "premiere",
		OwnHead:  true,
		NoStreet: true, // the page has one of its own, and the footer below it
		Parts:    []Part{{To: "main", Name: "Premiere", Icon: d.Sign(), W: 24, H: 20}},
	}
	return d.Frame.written(fillFrom(premierePages(), "premiere", d))
}

// undirected is s without the marks that turn the direction of the letters after them. The gateway takes them out
// of what a maker sends, and the names of pictures and the tags of a shared link have no other guard.
func undirected(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

// Sign is the picture that the parade carries and that stands on the poster and in the taskbar. tools/art/premiere.py
// draws one for each category.
func (p premierePage) Sign() string { return "/img/showcase/premiere-sign-" + p.Kind.Word + ".webp" }

// Host is the name of the site that the button opens, in its parts.
func (p premierePage) Host() []string { return Entry{Address: p.Address}.Site() }

// neighbour is a shop beside the cinema, with a computer in its window.
type neighbour struct{ At, Computer, Room string }

// Shops are the ones on both sides. premiere.css knows their places and their rooms.
func (p premierePage) Shops() []neighbour {
	return []neighbour{{"c", "pc", "sounds-1"}, {"a", "mac", "books-1"}, {"b", "pc", "pictures-1"}, {"d", "mac", "plain-2"}}
}

// The sizes of the words, which premiere.css sets by these numbers.

// TitleStep is the size of the title, from 1 for the largest to 5.
func (p premierePage) TitleStep() int { return premiereStep(p.Title) }

// ByStep is 2 for a maker whose name takes smaller letters on the dark board.
func (p premierePage) ByStep() int {
	if n, _ := measure(p.MadeBy); n > 30 {
		return 2
	}
	return 1
}

// WordsStep is 2 where the poster is full.
func (p premierePage) WordsStep() int {
	line, _ := measure(p.Line)
	made, _ := measure(p.CreatedWith)
	if line+made > 120 {
		return 2
	}
	return 1
}

// premiereStep sizes a title by its length and by its longest word, which may have to fit on one line.
func premiereStep(title string) int {
	n, word := measure(title)
	for i, most := range [][2]int{{12, 12}, {24, 14}, {32, 17}, {48, 21}} {
		if n <= most[0] && word <= most[1] {
			return i + 1
		}
	}
	return 5
}

// measure is how many letters wide s is, and its longest word. A Chinese, Japanese or Korean letter is as wide as
// two of ours, and a line may end after any of the first two kinds.
func measure(s string) (all, word int) {
	now := 0
	for _, r := range s {
		w := 1
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana):
			w, now = 2, 0
		case unicode.Is(unicode.Hangul, r):
			w = 2
		case unicode.IsSpace(r):
			now = 0
			all++
			continue
		case unicode.In(r, unicode.M, unicode.Cf), !utf8.ValidRune(r):
			continue
		}
		all += w
		now += w
		word = max(word, now)
	}
	return all, word
}
