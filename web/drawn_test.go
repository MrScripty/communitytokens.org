package web

import (
	"fmt"
	"html"
	"strings"
	"testing"
)

// TestHeroPage: the page of one box has its own title, line and preview in place of the ones that every
// profile shares, escaped, and is the same page below its head.
func TestHeroPage(t *testing.T) {
	p, _ := PreviewOf("/hero")
	p.Path, p.Title, p.Line, p.Picture, p.Alt = "/hero/sev", `Sev </title><script>alert(1)</script>`, `"Vancouver": a computer`, "/hero/sev/preview.png?v=1", "A sign"
	page := string(HeroPage(p, "https://communitytokens.org"))
	checkTags(t, "/hero/sev", page, p, "https://communitytokens.org", "https://communitytokens.org/hero/sev")
	if n := strings.Count(page, "<title>"); n != 1 || !strings.Contains(page, "<title>"+html.EscapeString(p.Title)+" · Community Tokens</title>") {
		t.Errorf("the page has %d titles, or another one", n)
	}
	if strings.Count(page, `<meta name="description"`) != 1 || !strings.Contains(page, `content="`+html.EscapeString(p.Line)+`">`) {
		t.Error("the page has another line")
	}
	if strings.Contains(page, "<script>alert") {
		t.Error("a name breaks out of the title")
	}
	_, all, _ := strings.Cut(read(t, "hero.html"), "</head>")
	if _, own, _ := strings.Cut(page, "</head>"); own != all {
		t.Error("the page differs from hero.html below its head")
	}
}

// TestBoxColours: a maker's box is drawn in the colours that the style sheet gives it on the shelf.
func TestBoxColours(t *testing.T) {
	css := served(t, "/showcase.css")
	for _, e := range guests(40) {
		side, ink := e.BoxColours()
		want := fmt.Sprintf("[data-side=\"%d\"] {\n  --side-colour: #%02x%02x%02x;\n  --ink: #%02x%02x%02x;", e.BoxSide(), side.R, side.G, side.B, ink.R, ink.G, ink.B)
		if !strings.Contains(css, want) {
			t.Errorf("%s: the sheet lacks %s", e.Name, want)
		}
	}
}
