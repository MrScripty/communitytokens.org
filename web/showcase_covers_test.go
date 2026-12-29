package web

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// TestShowcaseCovers: nine published stories have a cover drawn for them and a line of their own. Each
// cover comes in the four widths that showcase.js writes, three wide to four high, and the side of each
// book has a colour in the style sheet, or the blue that the others have.
func TestShowcaseCovers(t *testing.T) {
	js, css := read(t, "showcase.js"), read(t, "showcase.css")
	if want := "const WIDTHS = [120, 180, 240, 360];"; !strings.Contains(js, want) {
		t.Errorf("showcase.js lacks %q", want)
	}
	covers := []struct{ id, file, line, side string }{
		{"echo-thousand-lights", "echo", "A picture story from the Salish Sea.", "#0a1440"},
		{"pnw-field-guide", "fieldguide", "Public art in six Vancouver neighbourhoods.", "#1c4a2c"},
		{"resilience-kit", "resilience", "Emergency posters to print for the fridge.", "#8e1515"},
		{"civic-brief", "civicbrief", "How Vancouver council voted, item by item.", ""},
		{"community-portfolio", "chronicles", "A photo archive of community events.", "#6e4320"},
		{"photo-archive-200", "photos", "Computers side by side describe 200 photos.", "#05051a"},
		{"warden", "warden", "The horned knight watches the box.", "#120a2c"},
		{"warden-qwen-image-demo", "painted", "Three sample pictures made on the box warden.", "#143e36"},
		{"icon-library", "icons", "Pixel icons in the style of a 1990s desktop.", "#046a72"},
	}
	if n := len(regexp.MustCompile(`: \["/img/showcase/book-`).FindAllString(js, -1)); n != len(covers) {
		t.Errorf("showcase.js gives %d stories a cover, want %d", n, len(covers))
	}
	for _, c := range covers {
		if want := fmt.Sprintf("%q: [%q, %q],\n", c.id, "/img/showcase/book-"+c.file+"-180.webp", c.line); !strings.Contains(js, want) {
			t.Errorf("showcase.js lacks %s", want)
		}
		for _, w := range []int{120, 180, 240, 360} {
			src := fmt.Sprintf("/img/showcase/book-%s-%d.webp", c.file, w)
			if gotW, gotH := pictureSize(t, src); gotW != w || gotH != w*4/3 {
				t.Errorf("%s is %d by %d, want %d by %d", src, gotW, gotH, w, w*4/3)
			}
		}
		if want := `.books [data-book="` + c.id + "\"] {\n  --side-colour: " + c.side + ";"; c.side != "" && !strings.Contains(css, want) {
			t.Errorf("showcase.css has no side for %s in %s", c.id, c.side)
		}
	}
}
