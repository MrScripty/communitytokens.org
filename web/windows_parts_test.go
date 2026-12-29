package web

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// cssRule finds the rules of a sheet: the selectors, and what stands between the braces.
var cssRule = regexp.MustCompile(`(?s)([^{};]+)\{([^{}]*)\}`)

// TestWindowsParts: the interface has one set of parts (ADR 0094), and frame.css draws it. Every title bar has
// the picture of its window, which the window's button in the taskbar has too. A page's own sheet sizes a button, a window or a title bar, and leaves the bevel and
// the blue to the frame. Lime light under a thing belongs to the boxes on the shelf.
func TestWindowsParts(t *testing.T) {
	for file, page := range inFrame(t) {
		for _, bar := range page.find(func(n *node) bool { return n.is("titlebar") || n.is("bar") }) {
			if first := bar.elements(); len(first) == 0 || !first[0].is("pc") && (first[0].tag != "img" || first[0].attr["alt"] != "") {
				t.Errorf("%s: the title bar %q does not begin with a picture", file, strings.Join(strings.Fields(bar.textContent()), " "))
			}
		}
		for _, part := range page.find(func(n *node) bool { return n.is("btn") && n.attr["data-window"] != "" }) {
			win := page.find(byID(part.attr["data-window"]))
			icon := part.find(byTag("img"))
			if len(win) != 1 || len(icon) != 1 {
				t.Errorf("%s: the taskbar's button for #%s has %d pictures and %d windows", file, part.attr["data-window"], len(icon), len(win))
			} else if got := win[0].find(byTag("img")); len(got) == 0 || got[0].attr["src"] != icon[0].attr["src"] {
				t.Errorf("%s: #%s has another picture than its button in the taskbar, %s", file, part.attr["data-window"], icon[0].attr["src"])
			}
		}
		for _, b := range page.find(byClass("btn")) {
			if b.is("lit") {
				t.Errorf("%s: the button %q has the lime foot of the boxes", file, strings.TrimSpace(b.textContent()))
			}
		}
	}
	part := regexp.MustCompile(`(\.btn|\.win|\.window|\.bar|\.titlebar|\.title-buttons button)(\.[\w-]+|:[\w-]+(\([^)]*\))?|\[[^\]]*\])*$`)
	drawn := regexp.MustCompile(`(?m)^\s*(border|border-color|border-image|background-image):|gradient\(|var\(--lime\)`)
	comment := regexp.MustCompile(`(?s)/\*.*?\*/`)
	// An edge in two tones of grey is one that a sheet draws for itself: the sunken ones take --sunk, and the
	// raised ones have a picture of the frame's over them.
	own := regexp.MustCompile(`border-color: #(404040|606060|808080) #fff|\bgroove\b|\bridge\b|accent-color`)
	raised := regexp.MustCompile(`border-color: #fff #(404040|606060|808080)`)
	seen := 0
	sheets := map[string]string{"desk.css": string(deskStyle), "chat/messenger.css": readChat(t, "messenger.css")} // the site serves neither
	for _, name := range lookSheets() {
		sheets[name] = read(t, name)
	}
	delete(sheets, "frame.css")
	for name, sheet := range sheets {
		for _, r := range cssRule.FindAllStringSubmatch(comment.ReplaceAllString(sheet, ""), -1) {
			pictured := strings.Contains(r[2], "border-image")
			if m := own.FindString(r[2]); m != "" && !pictured && !strings.Contains(r[1], "range") || // the frame has no slider
				raised.MatchString(r[2]) && !pictured {
				t.Errorf("%s: %s draws an edge of its own %s", name, strings.TrimSpace(r[1]), m)
			}
			for _, sel := range strings.Split(r[1], ",") {
				if !part.MatchString(strings.TrimSpace(sel)) {
					continue
				}
				seen++
				if m := drawn.FindString(r[2]); m != "" && !strings.Contains(sel, ".soft") { // the shelf's own button lights up with its box
					t.Errorf("%s: %s draws %q, which is the frame's to draw", name, strings.TrimSpace(sel), strings.TrimSpace(m))
				}
			}
		}
	}
	if seen < 10 {
		t.Errorf("the sheets of the pages have %d rules for the parts, so the check looks past them", seen)
	}
}

// TestWindowsEdges: each edge that frame.css names is a file of the site, small, and drawn in the tones of the
// palette. An edge and the same one pressed are turned round, so they have the same tones.
func TestWindowsEdges(t *testing.T) {
	css := read(t, "frame.css")
	tone := regexp.MustCompile(`fill="(#[0-9a-f]+)"`)
	tones := func(name string) []string {
		b, err := fs.ReadFile(files, "img/"+name)
		if err != nil {
			t.Errorf("frame.css names %s: %v", name, err)
			return nil
		}
		if len(b) > 500 {
			t.Errorf("%s has %d bytes", name, len(b))
		}
		var out []string
		for _, m := range tone.FindAllStringSubmatch(string(b), -1) {
			out = append(out, m[1])
		}
		slices.Sort(out)
		return out
	}
	for name, want := range map[string]string{
		"edge-raised.svg": "#0a0a0a #808080 #dfdfdf #fff",
		"edge-thin.svg":   "#0a0a0a #808080 #dfdfdf #fff",
		"edge-go.svg":     "#0a0a0a #178a00 #a6ff92 #f1ffed",
	} {
		down := strings.TrimSuffix(name, path.Ext(name)) + "-down.svg"
		for _, n := range []string{name, down} {
			if !strings.Contains(css, `url("/img/`+n+`")`) {
				t.Errorf("frame.css does not use %s", n)
			}
			if got := strings.Join(tones(n), " "); got != want {
				t.Errorf("%s has the tones %s, want %s", n, got, want)
			}
		}
	}
	if got := strings.Join(tones("edge-etched.svg"), " "); got != "#808080 #fff" {
		t.Errorf("the etched line has the tones %s", got)
	}
}
