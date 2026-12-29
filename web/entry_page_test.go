package web

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// boxFightersPage is the page of one entry as a gateway writes it, with addresses that start at the
// site's root. The tests that read every page of the site read this one for web/entry.html.
func boxFightersPage(t *testing.T) string {
	t.Helper()
	e, ok := EntryNamed("box-fighters")
	if !ok {
		t.Fatal("the showcase has no box-fighters")
	}
	return string(EntryPage(e.Head("")))
}

// TestEntryPageShowsTextAsTyped: a title, a line and a name are text wherever the page puts them,
// markup, quotes and right-to-left letters included, and an address that runs a script is no link.
func TestEntryPageShowsTextAsTyped(t *testing.T) {
	odd := `</title><script>alert(1)</script>" onload="x" ${{.}} שלום`
	e := Entry{
		Name: "odd", Kind: "game", Title: odd, Line: odd, By: odd, Verb: "Play", Address: "javascript:alert(1)",
		About: []string{odd}, Made: []string{odd}, Computers: []Computer{{Kind: odd, Chip: odd, Plays: odd}}, Seen: "2026-12-27",
		Pictures: []Picture{{Src: "/img/hero.png", Alt: odd, W: 4, H: 3}},
	}
	page := string(EntryPage(EntryHead{Title: odd, Line: odd, URL: "https://example.org/showcase/odd", Image: "https://example.org/img/hero.png", ImageW: 4, ImageH: 3, Body: EntryBody(e)}))

	clean := string(EntryPage(EntryHead{Title: "plain", Line: "plain", Body: EntryBody(Entry{Name: "odd", Kind: "game", Title: "plain", Verb: "Play"})}))
	if got, want := strings.Count(page, "<script"), strings.Count(clean, "<script"); got != want {
		t.Errorf("the page has %d scripts, want the site's own %d", got, want)
	}
	if strings.Contains(page, "javascript:") {
		t.Error("the page links to a javascript: address")
	}
	text := html.EscapeString(odd)
	for _, want := range []string{
		"<title>" + text + " · Community Tokens Showcase</title>",
		`<meta property="og:title" content="` + text + `">`, `<meta property="og:description" content="` + text + `">`, `<meta name="description" content="` + text + `">`,
		"<bdi>" + text + "</bdi>", "<p>" + text + "</p>", `alt="` + text + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	// The tree the browser builds has the words, and one title, one main and one body.
	root := parsePage(t, "entry.html", page)
	for _, tag := range []string{"title", "main", "body", "h1"} {
		found := root.find(func(n *node) bool { return n.tag == tag })
		if len(found) != 1 {
			t.Errorf("the page has %d <%s>, want one", len(found), tag)
		} else if tag == "h1" && strings.TrimSpace(found[0].textContent()) != odd {
			t.Errorf("the heading reads %q, want %q", found[0].textContent(), odd)
		}
	}
	for _, n := range root.find(func(n *node) bool { return n.attr["onload"] != "" }) {
		t.Errorf("<%s> took an onload from the text", n.tag)
	}
}

// TestEntryBody: the page tells everything the entry holds, without a script: what it is, how it was
// made, the kinds of computers with the day they were read, and the way to the other entries. What an
// entry lacks leaves no empty heading behind.
func TestEntryBody(t *testing.T) {
	strip, costs := "Thinks on <br>community computers", "costs money"
	full := Entry{
		Name: "full", Kind: "app", Title: "Full", Line: "One line.", Address: "https://full.example.org/start?a=1", By: "A Maker", Verb: "Talk", Pool: true, Paid: true,
		About: []string{"First of what.", "Second of what."}, Made: []string{"How it came about."},
		Computers: []Computer{{Kind: "Mac", Chip: "Apple M5", Plays: "Repair Bear"}, {Kind: "Gaming PC", Chip: "RTX 3090"}}, Seen: "2026-12-07",
		Pictures: []Picture{{Src: "/img/hero.png", Alt: "A hero", W: 640, H: 360, Title: "Noon", Text: "The hero rests."}},
		Say:      "The lead says more.", Warn: "Read this first.", Facts: []Fact{{"Landmarks", "55, all over"}},
	}
	body, _, more := strings.Cut(squash(string(EntryBody(full))), "More boxes")
	if !more {
		t.Fatal("the page has no more boxes at its foot")
	}
	for _, want := range []string{
		"<p>App by <bdi>A Maker</bdi></p>", "<bdi>The lead says more.</bdi>", "Read this first.", "<dt>Landmarks</dt><dd>55, all over</dd>", "<figcaption><b>Noon</b> The hero rests.</figcaption>", strip, costs, "<p>First of what.</p>", "<p>Second of what.</p>", "How it was made", "<p>How it came about.</p>",
		`href="https://full.example.org/start?a=1" target="_blank" rel="noopener noreferrer"`, `>Talk<span class="visually-hidden"> <bdi>Full</bdi>, opens in a new tab</span>`, "Opens in a new tab", "It opens at full.<wbr>example.<wbr>org.",
		`<time class="dated" datetime="2026-12-07">Sharing on 7 December 2026</time>`, "<li>Mac, Apple M5</li>", "<li>Gaming PC, RTX 3090</li>",
		`<img src="/img/hero.png" width="640" height="360" alt="A hero" loading="lazy">`, `href="/showcase#collection"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	full.Cast = []Group{{Title: "Mac", Chip: "Apple M5", Wide: 2, Figures: []Figure{{"/img/hero.png", "Repair Bear", "bear"}}}}
	for _, want := range []string{`<time class="dated" datetime="2026-12-07">Read on 7 December 2026</time>`, "<h3>Mac<small>Apple M5</small></h3>", "<b>Repair Bear</b><span>bear</span>",
		`href="mailto:showcase@communitytokens.org?subject=Showcase%20entry%20full"`, `href="/security#community-rules"`} {
		if !strings.Contains(squash(string(EntryBody(full))), want) {
			t.Errorf("the page of an entry with a cast lacks %q", want)
		}
	}

	full.Seen = "" // the computers that a game asks first
	if body := squash(string(EntryBody(full))); !strings.Contains(body, `<span class="dated">Asked first</span>`) || strings.Contains(body, "<time") {
		t.Error("an entry whose computers were read on no day does not say that they are asked first")
	}

	bare, _, _ := strings.Cut(squash(string(EntryBody(Entry{Name: "bare", Kind: "game", Title: "Bare", Line: "One line.", Address: "https://bare.example.org/", By: "A Maker", Verb: "Play"}))), "More boxes")
	for _, bad := range []string{strip, costs, "How it was made", "Read on", "Sharing on", "Thinks on", "computers inside", "<figure", "What it is", "App", "Play here", "<dl"} {
		if strings.Contains(bare, bad) {
			t.Errorf("the page of an entry with none says %q", bad)
		}
	}
	for _, want := range []string{"Game", "<bdi>One line.</bdi>"} { // the line leads where an entry has no longer lead
		if !strings.Contains(bare, want) {
			t.Errorf("the page of a game with a line alone lacks %q", want)
		}
	}
}

// TestEntryPagesOfOurs: every page of ours keeps the house rules, promises only what is built, and
// leads to the next boxes on the shelf and never to itself.
func TestEntryPagesOfOurs(t *testing.T) {
	opener := regexp.MustCompile(`(^|[.!?:>] ?)\s*(No|Nothing|Never)\b[^<]*`)
	for i, e := range Entries() {
		page := string(EntryPage(e.Head("")))
		text := visible(page)
		for _, fault := range append(fileFaults(page), readerFaults(text)...) {
			t.Errorf("%s has %s", e.Name, fault)
		}
		if m := opener.FindString(page); m != "" {
			t.Errorf("%s: a sentence opens with No, Nothing or Never: %q", e.Name, m)
		}
		if m := regexp.MustCompile(`(?i)add yours|room for yours|your (game|app) here|\bsample\b|community tokens team`).FindString(text); m != "" {
			t.Errorf("%s says %q", e.Name, m)
		}
		var got, want []string
		for _, m := range regexp.MustCompile(`href="/showcase/([^"]+)"`).FindAllStringSubmatch(string(EntryBody(e)), -1) {
			got = append(got, m[1])
		}
		for j := range moreBoxes {
			want = append(want, Entries()[(i+1+j)%len(Entries())].Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s leads to %q, want %q", e.Name, got, want)
		}
	}
}

// TestEntryTemplateNotServed: the template is a part of the gateway, so the site has no such file.
func TestEntryTemplateNotServed(t *testing.T) {
	if _, err := files.Open("entry.html"); err == nil {
		t.Error("entry.html is among the files the site serves")
	}
}
