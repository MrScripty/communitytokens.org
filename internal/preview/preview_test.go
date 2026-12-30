package preview

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/web"
)

const maxBytes = 300_000

// open reads a drawn picture and holds it to the size and the weight that a shared link takes.
func open(t *testing.T, name string, body []byte, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(body) >= maxBytes {
		t.Errorf("%s weighs %d bytes, want under %d", name, len(body), maxBytes)
	}
	m, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if m.Bounds() != image.Rect(0, 0, W, H) {
		t.Errorf("%s is %v", name, m.Bounds())
	}
}

// changed is the rectangle in which a picture differs from its scene.
func changed(t *testing.T, m *image.RGBA, name string) image.Rectangle {
	t.Helper()
	base := baseOf(t, name)
	out := image.Rectangle{}
	for y := range H {
		row, was := m.Pix[y*m.Stride:(y+1)*m.Stride], base.Pix[y*base.Stride:(y+1)*base.Stride]
		if bytes.Equal(row, was) {
			continue
		}
		for x := range W {
			if [4]byte(row[4*x:]) != [4]byte(was[4*x:]) {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out
}

func baseOf(t *testing.T, name string) *image.RGBA {
	t.Helper()
	m, err := scene(name)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// names are what other people may call a box or a game, with what the site's letters make of them. An
// empty want stands for the name of a to z that every box and entry has.
var names = []struct{ name, want string }{
	{"Sev's MacBook", "Sev's MacBook"},
	{"M", "M"},
	{"Ёлка на Солнечногорской", "Ёлка на Солнечногорской"},
	{"Αθηνά", "Αθηνά"},
	{"Zoe\u0308 Cafe\u0301", "Zoë Café"},
	{"Studio 🚀 Mac 👩‍🚀", "Studio Mac"},
	{"\uff33\uff45\uff56 \U0001d4dc\U0001d4ea\U0001d4ec", "Sev Mac"},
	{"\u202eevil\u202c", "evil"},
	{"🚀🚀🚀", ""},
	{"", ""},
	{"   ", ""},
	{"月の庭", ""},
	{"حاسوب المجتمع", ""},
	{"מחשב Mac", ""},
	{"सामुदायिक", ""},
	{strings.Repeat("W", 64), strings.Repeat("W", 64)},
	{strings.Repeat("WM ", 21) + "W", strings.Repeat("WM ", 21) + "W"},
	{"The extraordinarily long-winded basement workstation of Montréal", "The extraordinarily long-winded basement workstation of Montréal"},
}

func TestWords(t *testing.T) {
	t.Parallel()
	for _, n := range names {
		want := n.want
		if want == "" {
			want = "moon-garden"
		}
		if got := Name(n.name, "moon-garden"); got != want {
			t.Errorf("%q is lettered %q, want %q", n.name, got, want)
		}
	}
}

// inside is the sign's face, within its neon.
var inside = image.Rect(signX0, signY0, signX1, signY1)

func TestHeroNames(t *testing.T) {
	t.Parallel()
	all := []string{}
	for _, b := range badges.All() {
		all = append(all, b.ID)
	}
	for i, n := range names {
		h := []Hero{
			{Box: "moon-garden", Name: n.name},
			{Box: strings.Repeat("w", 32), Name: n.name, Place: strings.Repeat("Wide place ", 6), Badges: all},
			{Box: "moon-garden", Name: n.name, Place: n.name, Badges: all[:2]},
			{Box: "moon-garden", Name: n.name, Place: "Vancouver", Badges: all[:5]},
		}[i%4]
		m, err := h.draw()
		if err != nil {
			t.Fatal(err)
		}
		if got := changed(t, m, "roof"); got.Empty() || !got.In(inside) {
			t.Errorf("%q with %d badges is drawn in %v, outside the sign %v", n.name, len(h.Badges), got, inside)
		}
	}
}

func TestHeroDiffers(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for what, h := range map[string]Hero{
		"plain":       {Box: "sev", Name: "Sev"},
		"other name":  {Box: "sev", Name: "Seva"},
		"place":       {Box: "sev", Name: "Sev", Place: "Vancouver"},
		"badge":       {Box: "sev", Name: "Sev", Badges: []string{"genesis-member"}},
		"two badges":  {Box: "sev", Name: "Sev", Badges: []string{"genesis-member", "clean-streak"}},
		"other place": {Box: "sev", Name: "Sev", Place: "Солнечногорск"},
	} {
		m, err := h.draw()
		if err != nil {
			t.Fatal(err)
		}
		if other, dup := seen[string(m.Pix)]; dup {
			t.Errorf("%s and %s give one picture", what, other)
		}
		seen[string(m.Pix)] = what
	}
	// A place that the letters lack leaves the plain picture, and so does a badge the library lacks.
	for _, h := range []Hero{{Box: "sev", Name: "Sev", Place: "東京"}, {Box: "sev", Name: "Sev", Badges: []string{"no-such-badge"}}} {
		if m, err := h.draw(); err != nil || seen[string(m.Pix)] != "plain" {
			t.Errorf("%+v is not the plain picture: %v", h, err)
		}
	}
}

// noise is a cover of 720 by 960 that no format packs well.
func noise(t *testing.T) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a picture for a test, the same on each run
	m := image.NewRGBA(image.Rect(0, 0, 720, 960))
	for i := range m.Pix {
		m.Pix[i] = uint8(r.UintN(256)) //nolint:gosec // under 256
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestWeight: the heaviest pictures, with every badge and with a cover of noise, stay under what
// WhatsApp takes.
func TestWeight(t *testing.T) {
	t.Parallel()
	all := []string{}
	for _, b := range badges.All() {
		all = append(all, b.ID)
	}
	body, err := Hero{Box: "sev", Name: "Sev", Place: "Vancouver", Badges: all}.PNG()
	open(t, "a hero", body, err)
	body, err = Box{Entry: "noise", Title: strings.Repeat("WM ", 21), Line: strings.Repeat("Wide line. ", 12), Cover: noise(t)}.PNG()
	open(t, "a cover of noise", body, err)
	if _, err := (Box{Entry: "moon-garden", Cover: []byte("no picture")}).PNG(); err == nil {
		t.Error("a cover that is no picture is drawn")
	}
}

// TestStripFits: what the strip says of each category stands within the front of the box.
func TestStripFits(t *testing.T) {
	t.Parallel()
	for _, k := range web.Kinds() {
		of, text, err := plainIn(k.Strip+" community computers", 18)
		if err != nil {
			t.Fatal(err)
		}
		if w := of.width(text); w > frontX1-frontX0-12 {
			t.Errorf("%q is %d pixels wide on a front of %d", text, w, frontX1-frontX0)
		}
	}
}

// TestBookHasPages: on the picture of its link a book has pages between its covers, where a box has a lid.
func TestBookHasPages(t *testing.T) {
	t.Parallel()
	cover := image.NewRGBA(image.Rect(0, 0, 72, 96))
	for _, pages := range []bool{true, false} {
		m, err := Box{Entry: "salt", Title: "The Salt Road", Pages: pages, Side: color.RGBA{R: 0x1b, G: 0x3f, B: 0x73, A: 255}}.draw(cover, 1)
		if err != nil {
			t.Fatal(err)
		}
		light, middle := 0, (backX+lidX)/2
		for y := backY0; y < frontY0; y++ {
			if c := m.RGBAAt(middle, y); c.R > 190 && c.G > 170 {
				light++
			}
		}
		if high := frontY0 - backY0; pages && light < high/2 || !pages && light > 0 {
			t.Errorf("with pages %v, %d of the %d rows on top are paper", pages, light, high)
		}
		if c := m.RGBAAt(middle, backY0+1); c.R > 190 {
			t.Errorf("the paper reaches the edge of the cover: %v", c)
		}
	}
}

// TestMakerBoxes: whatever a maker writes stays in its place: the title and the line beside the box, and
// the title on its side.
func TestMakerBoxes(t *testing.T) {
	t.Parallel()
	cover := image.NewRGBA(image.Rect(0, 0, 72, 96)) // the shape of a cover, and quick to scale
	box, beside := image.Rect(backX, backY0, frontX1, frontY1), image.Rect(wordsX0, wordsY0, wordsX1, wordsY1)
	for i, n := range names {
		b := Box{Entry: "moon-garden", Title: n.name, Line: strings.Repeat("Wide line. ", 12), Pool: i%2 == 0, Strip: "Play with community computers",
			Side: color.RGBA{R: 0x1b, G: 0x3f, B: 0x73, A: 255}, Ink: color.RGBA{R: 0xbf, G: 0xe9, B: 0xf0, A: 255}}
		if i%3 == 1 {
			b.Line = n.name
		}
		name := "shelf"
		if b.Pool {
			name = "shelf-lit"
		}
		m, err := b.draw(cover, 1)
		if err != nil {
			t.Fatal(err)
		}
		base := baseOf(t, name)
		draw.Draw(m, box, base, box.Min, draw.Src) // the box itself aside
		if got := changed(t, m, name); got.Empty() || !got.In(beside) {
			t.Errorf("%q is drawn in %v, outside %v", n.name, got, beside)
		}
	}
}

// TestCoverFillsTheFront: on the picture of a link the cover fills the front as it does on the shelf, with the
// strip and without it. A picture in a frame shows whole there, on its mat.
func TestCoverFillsTheFront(t *testing.T) {
	t.Parallel()
	cover := image.NewRGBA(image.Rect(0, 0, 72, 96))
	draw.Draw(cover, cover.Rect, image.NewUniform(color.RGBA{G: 200, A: 255}), image.Point{}, draw.Src)
	for _, pool := range []bool{false, true} {
		for _, framed := range []bool{false, true} {
			m, err := Box{Entry: "moss", Title: "Moss", Pool: pool, Strip: "Made with community computers", Framed: framed, Side: color.RGBA{R: 200, A: 255}}.draw(cover, 1)
			if err != nil {
				t.Fatal(err)
			}
			bottom := frontY1 - 4
			if pool {
				bottom -= stripH
			}
			mat := 0
			for x := frontX0 + 3; x < frontX1-3; x++ {
				for _, y := range []int{frontY0 + 3, (frontY0 + bottom) / 2, bottom} {
					switch c := m.RGBAAt(x, y); {
					case c.R > 150 && c.B > 120:
						mat++
					case c.G < 120:
						t.Fatalf("strip %v, frame %v: at %d,%d the front is bare: %v", pool, framed, x, y, c)
					}
				}
			}
			if (mat > 0) != framed {
				t.Errorf("strip %v, frame %v: %d dots of a mat", pool, framed, mat)
			}
		}
	}
}
