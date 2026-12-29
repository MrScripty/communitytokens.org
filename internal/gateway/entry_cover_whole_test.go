package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// edged is a red picture with a green edge, eight pixels wide in a cover that shows all of it.
func edged(w, h, edge int) *image.RGBA {
	m := coverPlain(w, h, coverGreen)
	draw.Draw(m, m.Rect.Inset(edge), image.NewUniform(coverRed), image.Point{}, draw.Src)
	return m
}

// TestCoverWhole: the cover of a book, a record, a film or a picture shows all of what its maker sent, edge to
// edge, on a soft copy of itself. One that is close to the shape of the front fills it.
func TestCoverWhole(t *testing.T) {
	t.Parallel()
	exif := func(raw []byte) []byte { return coverExif(raw, binary.BigEndian, 0x0112, 3, 6) }
	for name, c := range map[string]struct {
		raw  []byte
		want image.Rectangle // where the picture stands on the front
		off  int
	}{
		"a book cover of 1 by 1.6": {coverPNG(t, edged(1600, 2560, 22)), image.Rect(60, 0, 660, 960), 0},
		"a square record":          {coverPNG(t, edged(1500, 1500, 17)), image.Rect(0, 120, 720, 840), 0},
		"a wide painting":          {coverPNG(t, edged(2160, 1080, 24)), image.Rect(0, 300, 720, 660), 0},
		"a wide one that is low":   {coverPNG(t, edged(1440, 720, 16)), image.Rect(0, 300, 720, 660), 0},
		"a tall one, turned":       {exif(coverJPEG(t, edged(2560, 1600, 24))), image.Rect(60, 0, 660, 960), 12},
		"a small one":              {coverPNG(t, edged(300, 200, 8)), image.Rect(210, 380, 510, 580), 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, ctype, err := newCoverPress().normal(c.raw, true)
			if err != nil {
				t.Fatal(err)
			}
			m, r := openCover(t, out, ctype), c.want
			mid := image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2)
			off := max(c.off, map[bool]int{true: 12, false: 0}[ctype == "image/jpeg"])
			for _, p := range []image.Point{{r.Min.X + 3, mid.Y}, {r.Max.X - 4, mid.Y}, {mid.X, r.Min.Y + 3}, {mid.X, r.Max.Y - 4}} {
				wantPixel(t, m, p.X, p.Y, coverGreen, off)
			}
			wantPixel(t, m, mid.X, mid.Y, coverRed, off)
			for _, p := range []image.Point{{r.Min.X - 6, mid.Y}, {r.Max.X + 5, mid.Y}, {mid.X, r.Min.Y - 6}, {mid.X, r.Max.Y + 5}} {
				if !p.In(image.Rect(0, 0, coverW, coverH)) {
					continue
				}
				if got, ok := color.RGBAModel.Convert(m.At(p.X, p.Y)).(color.RGBA); !ok || int(got.R)+int(got.G)+int(got.B) > 200 {
					t.Errorf("beside the picture, at %v, stands %v, which is no darker copy", p, got)
				}
			}
		})
	}
	out, ctype, err := newCoverPress().normal(coverPNG(t, edged(1200, 1560, 40)), true)
	if err != nil {
		t.Fatal(err)
	}
	m := openCover(t, out, ctype)
	for _, p := range []image.Point{{1, 1}, {718, 1}, {360, 1}, {1, 958}, {718, 958}} {
		wantPixel(t, m, p.X, p.Y, coverGreen, 0) // no thin bar beside it
	}
	for _, size := range []image.Point{{10_000, 3}, {3, 10_000}} { // a line stays a line
		out, ctype, err := newCoverPress().normal(coverPNG(t, coverPlain(size.X, size.Y, coverRed)), true)
		if err != nil {
			t.Fatalf("%v: %v", size, err)
		}
		openCover(t, out, ctype)
	}
}

// TestEntryCoverByCategory: the gateway shows all of the cover of a book, and fills the front of a game's box.
func TestEntryCoverByCategory(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	cover := base64.StdEncoding.EncodeToString(coverPNG(t, edged(1600, 2560, 200)))
	for name, c := range map[string]struct {
		sent map[string]any
		want color.RGBA
	}{
		"ada": {book(map[string]any{"cover": cover}), coverSoft(coverRed)},
		"bo":  {map[string]any{"cover": cover, "title": "Tide"}, coverGreen},
	} {
		sent := e.send(e.maker(name), c.sent)
		v, err := e.st.ShowcaseEntryAt(t.Context(), sent.Revision)
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := image.Decode(bytes.NewReader(v.Cover))
		if err != nil {
			t.Fatal(err)
		}
		r, g, _, _ := m.At(20, 480).RGBA()
		if green := g>>8 > 150; green != (c.want == coverGreen) {
			t.Errorf("the edge of the cover of a %s is %d, %d", sent.Kind, r>>8, g>>8)
		}
	}
}
