package preview

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/web"
)

// painted is a cover in one colour, with a second one in a part of it.
func painted(c color.RGBA, part image.Rectangle, d color.RGBA) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, CoverW, CoverH))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	draw.Draw(m, part, image.NewUniform(d), image.Point{}, draw.Src)
	return m
}

// striped has rows of black and white, as busy as a picture gets.
func striped(m *image.RGBA, part image.Rectangle) *image.RGBA {
	for y := part.Min.Y; y < part.Max.Y; y++ {
		if y/16%2 == 0 {
			draw.Draw(m, image.Rect(part.Min.X, y, part.Max.X, y+1), image.NewUniform(color.White), image.Point{}, draw.Src)
		}
	}
	return m
}

var (
	teal  = color.RGBA{R: 20, G: 120, B: 124, A: 255}
	cream = color.RGBA{R: 250, G: 249, B: 246, A: 255}
	coal  = color.RGBA{R: 5, G: 6, B: 9, A: 255}
)

// TestAutomaticDress: the title goes to the calmer end, in letters unlike what is behind it, and the side
// takes the picture's own colour. A title that the letters lack stays off the front.
func TestAutomaticDress(t *testing.T) {
	t.Parallel()
	calm := painted(teal, image.Rectangle{}, teal)
	busyTop := striped(painted(teal, image.Rectangle{}, teal), image.Rect(0, 0, CoverW, 330))
	busyFoot := striped(painted(teal, image.Rectangle{}, teal), image.Rect(0, CoverH-330, CoverW, CoverH))
	for _, c := range []struct {
		name, title string
		cover       image.Image
		place       string
		none        bool
	}{
		{"calm", "Moss", calm, Top, false},
		{"busy at the top", "Moss", busyTop, Foot, false},
		{"busy at the foot", "Moss", busyFoot, Top, false},
		{"Russian", "Снежный двор", calm, Top, false},
		{"Chinese", "月の庭", calm, Top, true},
		{"white", "Moss", painted(cream, image.Rectangle{}, cream), Top, false},
		{"black", "Moss", painted(coal, image.Rectangle{}, coal), Top, false},
	} {
		d := Automatic(c.cover, c.title)
		if !d.Valid() || d.Place != c.place || (d.Letters == None) != c.none || d.Closer != 100 {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
	for c, not := range map[color.RGBA]string{{R: 255, G: 160, B: 40, A: 255}: "sunset", {R: 90, G: 180, B: 240, A: 255}: "steel", {R: 100, G: 200, B: 80, A: 255}: "leaf"} {
		if d := Automatic(painted(c, image.Rectangle{}, c), "Moss"); d.Letters == not {
			t.Errorf("on %v the title is in %s, much the same colours", c, not)
		}
	}
	for want, c := range map[int]color.RGBA{11: {R: 200, G: 40, B: 40, A: 255}, 29: {R: 40, G: 160, B: 40, A: 255}} {
		cover := painted(cream, image.Rect(0, 400, CoverW, CoverH), c)
		if near := SidesNear(cover); near[0] != want {
			t.Errorf("on %v the best side is %d of %v, want %d", c, near[0], near, want)
		}
	}
}

// TestSidesNear: there are four different sides to choose from on any picture.
func TestSidesNear(t *testing.T) {
	t.Parallel()
	for i, m := range []image.Image{painted(cream, image.Rectangle{}, cream), painted(coal, image.Rectangle{}, coal),
		painted(teal, image.Rect(0, 0, 300, 900), cream), striped(painted(coal, image.Rectangle{}, coal), image.Rect(0, 0, CoverW, CoverH))} {
		near := SidesNear(m)
		seen := slices.Clone(near)
		slices.Sort(seen)
		if len(slices.Compact(seen)) != 4 || seen[0] < 1 || seen[len(seen)-1] > web.Sides {
			t.Errorf("picture %d: %v", i, near)
		}
		for j, a := range near {
			for _, b := range near[:j] {
				x, _ := web.SideColours(a)
				y, _ := web.SideColours(b)
				if apart(lab(x), lab(y)) < sideStep {
					t.Errorf("picture %d: sides %d and %d look the same", i, a, b)
				}
			}
		}
	}
	// Each side stands off the navy of the shop's wall.
	wall := lab(color.RGBA{R: 11, G: 26, B: 111, A: 255})
	for n := 13; n <= web.Sides; n++ { // the first twelve stood on the shelf before
		if side, _ := web.SideColours(n); apart(lab(side), wall) < 23 {
			t.Errorf("side %d is %v, much like the wall", n, side)
		}
	}
}

// TestFront: a title of any length stays in its room and between the edges, the rest of the picture shows
// as it was, and a front without letters is the maker's picture.
func TestFront(t *testing.T) {
	t.Parallel()
	base := striped(painted(teal, image.Rectangle{}, teal), image.Rect(0, 0, CoverW, CoverH)) // the dusk comes with busy ones
	const reach = titleRoomH + titleEdge + 96
	titles := []string{"M", "Moss", "Bear, Bunny & Lizard", strings.Repeat("W", 60), strings.TrimSpace(strings.Repeat("WM ", 20)),
		"Ёлка на Солнечногорской улице", "Αθηνά", "The extraordinarily long-winded title of a very small game"}
	for i, title := range titles {
		for _, place := range []string{Top, Foot} {
			d := Dress{Letters: Letterings()[i%5], Place: place, Side: 1 + i, Closer: 100, X: 50, Y: 50}
			m, err := d.Front(base, title)
			if err != nil {
				t.Fatal(err)
			}
			if m.Rect != image.Rect(0, 0, CoverW, CoverH) {
				t.Fatalf("the front is %v", m.Rect)
			}
			room, rest := image.Rect(0, 0, CoverW, reach), image.Rect(0, reach, CoverW, CoverH)
			if place == Foot {
				room, rest = image.Rect(0, CoverH-reach, CoverW, CoverH), image.Rect(0, 0, CoverW, CoverH-reach)
			}
			if differs(m, base, rest) {
				t.Errorf("%q at the %s: the picture changed outside %v", title, place, room)
			}
			if !differs(m, base, room) {
				t.Errorf("%q at the %s: no title", title, place)
			}
		}
	}
	// The letters keep to their room, whatever their number and at both ends.
	bare := painted(teal, image.Rectangle{}, teal)
	for n := 1; n <= 24; n++ { // some length fills the room
		for _, place := range []string{Top, Foot} {
			m, err := (Dress{Letters: "gold", Place: place, Side: 1, Closer: 100, X: 50, Y: 50}).Front(bare, strings.Repeat("W", n))
			if err != nil {
				t.Fatal(err)
			}
			for _, out := range []image.Rectangle{image.Rect(0, 0, letterRoom.Min.X, CoverH), image.Rect(letterRoom.Max.X, 0, CoverW, CoverH), image.Rect(0, 0, CoverW, letterRoom.Min.Y), image.Rect(0, letterRoom.Max.Y, CoverW, CoverH)} {
				if differs(m, bare, out) {
					t.Errorf("a title of %d letters at the %s leaves its room, in %v", n, place, out)
				}
			}
		}
	}
	calm := painted(teal, image.Rectangle{}, teal)
	d := Dress{Letters: "moonlight", Place: Top, Side: 1, Closer: 100, X: 50, Y: 50}
	m, err := d.Front(calm, "Moss")
	if err != nil {
		t.Fatal(err)
	}
	if differs(m, calm, image.Rect(0, 0, (CoverW-titleRoomW)/2, CoverH)) || differs(m, calm, image.Rect(0, 0, CoverW, titleEdge)) {
		t.Error("a calm picture changed beside its title")
	}
	for name, d := range map[string]Dress{"none": {Letters: None, Place: Top, Side: 1, Closer: 100}, "a title in Chinese": {Letters: "gold", Place: Top, Side: 1, Closer: 100}} {
		if m, err := d.Front(base, "月の庭"); err != nil || differs(m, base, m.Rect) {
			t.Errorf("%s: the front is another picture than the maker's (%v)", name, err)
		}
	}
	if !(Dress{Letters: None, Closer: 100}).Plain() || (Dress{Letters: None, Closer: 120}).Plain() || (Dress{Letters: "gold", Closer: 100}).Plain() {
		t.Error("Plain is wrong")
	}
}

// differs compares row by row: the race detector watches each pixel that is read by itself.
func differs(a, b *image.RGBA, in image.Rectangle) bool {
	for y := in.Min.Y; y < in.Max.Y; y++ {
		if !bytes.Equal(a.Pix[a.PixOffset(in.Min.X, y):][:4*in.Dx()], b.Pix[b.PixOffset(in.Min.X, y):][:4*in.Dx()]) {
			return true
		}
	}
	return false
}

// TestCut: a closer picture keeps the shape of a cover and stays inside the maker's.
func TestCut(t *testing.T) {
	t.Parallel()
	whole := image.Rect(0, 0, CoverW, CoverH)
	for closer := 100; closer <= MaxCloser; closer += 7 {
		for _, at := range [][2]int{{0, 0}, {50, 50}, {100, 100}, {0, 100}, {73, 12}} {
			cut := (Dress{Closer: closer, X: at[0], Y: at[1]}).Cut(whole)
			if !cut.In(whole) || cut.Dx() != CoverW*100/closer || cut.Dy() != CoverH*100/closer {
				t.Errorf("%d per cent at %v shows %v", closer, at, cut)
			}
		}
	}
	if cut := (Dress{Closer: MaxCloser, X: 100, Y: 0}).Cut(whole); cut != image.Rect(270, 0, 720, 600) {
		t.Errorf("the upper right corner is %v", cut)
	}
}

func TestDressValid(t *testing.T) {
	t.Parallel()
	good := Dress{Letters: "gold", Place: Foot, Side: 48, Closer: 160, X: 0, Y: 100}
	if !good.Valid() {
		t.Errorf("%+v is refused", good)
	}
	for _, change := range []func(d *Dress){
		func(d *Dress) { d.Letters = "" }, func(d *Dress) { d.Letters = "comic" }, func(d *Dress) { d.Place = "middle" }, func(d *Dress) { d.Side = 0 },
		func(d *Dress) { d.Side = 49 }, func(d *Dress) { d.Closer = 99 }, func(d *Dress) { d.Closer = 161 }, func(d *Dress) { d.X = -1 }, func(d *Dress) { d.Y = 101 },
	} {
		d := good
		change(&d)
		if d.Valid() {
			t.Errorf("%+v passes", d)
		}
	}
}

// TestLettersInSight: the front of every box on the site shows all of the letters, with the strip and without
// it. The sizes of the boxes are those of the style sheets.
func TestLettersInSight(t *testing.T) {
	t.Parallel()
	number := func(rule, name string) int {
		m := regexp.MustCompile(`--` + name + `: (\d+)px`).FindStringSubmatch(rule)
		if m == nil {
			return 0
		}
		n, _ := strconv.Atoi(m[1]) // digits
		return n
	}
	faces := map[image.Point]bool{}
	for _, name := range []string{"showcase.css", "home.css", "entry.css"} {
		css, err := os.ReadFile("../../web/" + name) //nolint:gosec // G304: the site's own files
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range regexp.MustCompile(`\{[^{}]*--art-h[^{}]*\}`).FindAllString(string(css), -1) {
			w, h, strip := number(rule, "box-w"), number(rule, "art-h"), number(rule, "strip-h")
			if strip == 0 {
				strip = 40 // the rule leaves it to another one: the highest there is
			}
			if w == 0 {
				continue // a rule that sets the height by the width
			}
			faces[image.Pt(w, h)], faces[image.Pt(w, h+strip)] = true, true
		}
	}
	if len(faces) < 10 {
		t.Fatalf("the style sheets have %d faces", len(faces))
	}
	for f := range faces {
		if seen := Shown(image.Rect(0, 0, CoverW, CoverH), f); !letterRoom.In(seen) {
			t.Errorf("a face of %v shows %v of the cover and cuts the letters in %v", f, seen, letterRoom)
		}
	}
}

// TestShown: a face is filled, and what stands over is cut from both sides alike.
func TestShown(t *testing.T) {
	t.Parallel()
	cover := image.Rect(0, 0, 720, 960)
	for face, want := range map[image.Point]image.Rectangle{{X: 300, Y: 400}: cover, {X: 320, Y: 400}: image.Rect(0, 30, 720, 930), {X: 160, Y: 240}: image.Rect(40, 0, 680, 960)} {
		if got := Shown(cover, face); got != want {
			t.Errorf("a face of %v shows %v, want %v", face, got, want)
		}
	}
}
