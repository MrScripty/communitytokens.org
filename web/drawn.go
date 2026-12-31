package web

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"html/template"
	"image/color"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"sync"
)

// What the gateway needs of the site to draw the previews that stand for one box or one maker's entry
// (internal/preview), and the page of a Hero Profile that names its picture.

// File is an embedded file of the site by its name in this folder.
func File(name string) ([]byte, error) { return fs.ReadFile(files, name) }

// heroTitle and heroLine are what the page says of every profile (hero.go). HeroPage puts one box's in their place.
const (
	heroTitle = "<title>Heroes · Community Tokens</title>"
	heroLine  = `<meta name="description" content="The computers that people share with the community: what each one did, the badges it holds, and a page of its own to show to friends.">`
)

// heroes is the page of the heroes as the frame writes it, before the tags of its preview.
var heroes = sync.OnceValue(func() []byte {
	i := slices.IndexFunc(standingPages, func(p standingPage) bool { return p.Path == "/hero" })
	return standingPages[i].page() // compiled in, and TestHeroPage reads it
})

// HeroPage is the Hero Profile of one box as a gateway at site serves it: the page of every profile,
// with the title, the line and the preview of p in its head.
func HeroPage(p Preview, site string) []byte {
	page := heroes()
	for _, s := range [][2]string{
		{heroTitle, "<title>" + template.HTMLEscapeString(p.Title) + " · Community Tokens</title>"},
		{heroLine, `<meta name="description" content="` + template.HTMLEscapeString(p.Line) + `">`},
	} {
		if !bytes.Contains(page, []byte(s[0])) {
			panic("the page of the heroes lacks " + s[0]) // as above
		}
		page = bytes.Replace(page, []byte(s[0]), []byte(s[1]), 1)
	}
	return tagged(page, p.Tags(site))
}

var boxSideRE = regexp.MustCompile(`(?s)\[data-side="(\d+)"\] \{\s*--side-colour: #([0-9a-f]{6});\s*--ink: #([0-9a-f]{6});`)

// boxColours are the colours in showcase.css by the number of the side.
var boxColours = sync.OnceValue(func() map[int][2]color.RGBA {
	sheet, err := File("showcase.css")
	if err != nil {
		panic(err) // compiled in, and TestBoxColours reads it
	}
	out := map[int][2]color.RGBA{}
	for _, m := range boxSideRE.FindAllStringSubmatch(string(sheet), -1) {
		n, _ := strconv.Atoi(m[1])
		var pair [2]color.RGBA
		for i := range pair {
			rgb, _ := hex.DecodeString(m[2+i])
			pair[i] = color.RGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}
		}
		out[n] = pair
	}
	if len(out) != Sides {
		panic(fmt.Sprintf("showcase.css has %d sides of boxes", len(out))) // as above
	}
	return out
})

// BoxColours are the colours of the side of another maker's box and of the letters on it.
func (e Entry) BoxColours() (side, ink color.RGBA) { return SideColours(e.BoxSide()) }

// SideColours are the colours of a side by its number, 1 to Sides, and of the letters on it.
func SideColours(n int) (side, ink color.RGBA) {
	c := boxColours()[n]
	return c[0], c[1]
}
