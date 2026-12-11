package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo is the repository root as the tests see it, from tools/cmd/badges.
var repo = os.DirFS("../../..")

// sizes are the scales the composer writes and the size of each.
var sizes = map[string]image.Point{"": {88, 31}, "@2x": {176, 62}, "@4x": {352, 124}}

// TestComposeDeterministic: composing twice gives the same bytes, and they are the committed
// files in web/img/badges, three per badge and no others; each is its size, the 2x and 4x are the
// 1x scaled by nearest neighbour, and every pixel is opaque in a colour web/style.css names.
func TestComposeDeterministic(t *testing.T) {
	first, err := compose(repo)
	if err != nil {
		t.Fatal(err)
	}
	second, err := compose(repo)
	if err != nil {
		t.Fatal(err)
	}
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.badges) != 7 || len(first) != 3*len(in.badges) {
		t.Fatalf("composed %d files for %d badges", len(first), len(in.badges))
	}
	committed := map[string]bool{}
	entries, err := fs.ReadDir(repo, outDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		committed[path.Join(outDir, e.Name())] = true
		if _, ok := first[path.Join(outDir, e.Name())]; !ok {
			t.Errorf("%s/%s is not a badge the manifest lists", outDir, e.Name())
		}
	}
	palette := paletteSet(in.palette)
	for _, b := range in.badges {
		var one *image.NRGBA
		for _, suffix := range []string{"", "@2x", "@4x"} {
			name := path.Join(outDir, b.ID+suffix+".png")
			got, ok := first[name]
			if !ok {
				t.Errorf("%s was not composed", name)
				continue
			}
			if !bytes.Equal(got, second[name]) {
				t.Errorf("%s: two runs gave different bytes", name)
			}
			disk, err := fs.ReadFile(repo, name)
			switch {
			case err != nil:
				t.Errorf("%s is not committed: %v", name, err)
			case !bytes.Equal(got, disk):
				t.Errorf("%s: the committed file differs from what the composer makes; run go run ./cmd/badges in tools/", name)
			}
			m := decode(t, name, got)
			if m.Rect.Size() != sizes[suffix] {
				t.Errorf("%s is %v, want %v", name, m.Rect.Size(), sizes[suffix])
				continue
			}
			for y := range m.Rect.Dy() {
				for x := range m.Rect.Dx() {
					c := m.NRGBAAt(x, y)
					if c.A != 255 || !palette[c] {
						t.Fatalf("%s: pixel (%d,%d) is %v, which is not opaque in a colour style.css names", name, x, y, c)
					}
				}
			}
			switch suffix {
			case "":
				one = m
			default:
				if one != nil && !nearest(one, m) {
					t.Errorf("%s is not %s scaled by nearest neighbour", name, b.ID+".png")
				}
			}
		}
	}
	for name := range first {
		if !committed[name] {
			t.Errorf("%s is composed but not committed", name)
		}
	}
}

// TestLabelCrisp: each label is set from the font's own pixels, so its mask holds no partial
// alpha, and on the 1x badge every pixel of the label's box is the theme fill or the text colour.
func TestLabelCrisp(t *testing.T) {
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range in.badges {
		l, err := in.layout(b)
		if err != nil {
			t.Fatalf("%s: %v", b.ID, err)
		}
		m, err := in.draw(b)
		if err != nil {
			t.Fatalf("%s: %v", b.ID, err)
		}
		fill, text := in.palette[b.Theme], in.palette[textColour]
		ink := 0
		for _, line := range l.lines {
			mask := line.mask
			for y := mask.Rect.Min.Y; y < mask.Rect.Max.Y; y++ {
				for x := mask.Rect.Min.X; x < mask.Rect.Max.X; x++ {
					a := mask.AlphaAt(x, y).A
					if a != 0 && a != 255 {
						t.Fatalf("%s: label mask has alpha %d at (%d,%d)", b.ID, a, x, y)
					}
					c := m.NRGBAAt(x, y)
					switch {
					case a == 255 && c != text:
						t.Errorf("%s: label pixel (%d,%d) is %v, want the text colour", b.ID, x, y, c)
					case a == 0 && c != fill:
						t.Errorf("%s: pixel (%d,%d) between the letters is %v, want the fill", b.ID, x, y, c)
					case a == 255:
						ink++
					}
				}
			}
			if !mask.Rect.In(l.inner) {
				t.Errorf("%s: line %q at %v leaves the face %v", b.ID, line.text, mask.Rect, l.inner)
			}
			if line.mask.Rect.Overlaps(l.icon) && !iconClear(in.masters[b.Icon], l.icon, line.mask.Rect) {
				t.Errorf("%s: line %q at %v runs into the icon's pixels at %v", b.ID, line.text, line.mask.Rect, l.icon)
			}
		}
		if ink == 0 {
			t.Errorf("%s: the label drew nothing", b.ID)
		}
	}
}

// TestLabelsFit: a label line wider than the room beside and below the icon is refused, with the
// line and its width named, rather than drawn over the frame.
func TestLabelsFit(t *testing.T) {
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	b := in.badges[0]
	b.Lines = []string{"Contributor Contributor"}
	_, err = in.draw(b)
	if err == nil || !strings.Contains(err.Error(), `"Contributor Contributor"`) || !strings.Contains(err.Error(), "px") {
		t.Errorf("an overlong line: %v", err)
	}
	// A second line too wide for the column, and for the face below the icon too.
	b.Lines = []string{"GPU", "Contributor Contributor"}
	if _, err := in.draw(b); err == nil || !strings.Contains(err.Error(), "neither") {
		t.Errorf("a second line too wide for the face: %v", err)
	}
	// A second line that would fit across the face, under an icon too tall to leave it room.
	b.Icon = "globe"
	b.Lines = []string{"GPU", "Contributor"}
	if _, err := in.draw(b); err == nil || !strings.Contains(err.Error(), "neither") {
		t.Errorf("a second line under a full-height icon: %v", err)
	}
	b.Lines = []string{"Contributor", "GPU"}
	if _, err := in.draw(b); err == nil || !strings.Contains(err.Error(), `"Contributor"`) {
		t.Errorf("a first line too wide for the column: %v", err)
	}
	b.Lines = []string{"Compute", "Provider", "Again"}
	if _, err := in.draw(b); err == nil {
		t.Error("three lines were drawn")
	}
	b.Lines = []string{"Café"}
	if _, err := in.draw(b); err == nil || !strings.Contains(err.Error(), "é") {
		t.Errorf("a letter the reader does not take: %v", err)
	}
}

// TestFontGrid: the label font draws each glyph the labels use as squares on one pixel grid, so
// sampling the outline at the centre of each square gives the glyph's own pixels. Every outline
// point lies within gridSlack units of a grid line, far from the sample points half a pixel away.
func TestFontGrid(t *testing.T) {
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range in.badges {
		for _, r := range strings.Join(b.Lines, "") {
			if r == ' ' {
				continue
			}
			g, err := in.font.glyph(r)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range g.contours {
				for i, p := range c {
					dx := math.Abs(math.Remainder(float64(p.x-g.xMin), gridPitch))
					dy := math.Abs(math.Remainder(float64(p.y)-gridBaseline, gridPitch))
					if dx > gridSlack || dy > gridSlack {
						t.Errorf("%q: point (%d,%d) is %.0f, %.0f units off the grid", r, p.x, p.y, dx, dy)
					}
					// Every edge runs along a grid line, so none cuts across a square.
					if q := c[(i+1)%len(c)]; p.x != q.x && p.y != q.y {
						t.Errorf("%q: the edge (%d,%d) to (%d,%d) is slanted", r, p.x, p.y, q.x, q.y)
					}
				}
			}
		}
	}
	for r, want := range map[rune][]string{
		'I': {"###", ".#.", ".#.", ".#.", ".#.", ".#.", "###"},
		'o': {".###.", "#...#", "#...#", "#...#", ".###."},
		'p': {".###.", "#...#", "#...#", "#...#", "####.", "#....", "#...."},
		'i': {"#", ".", "#", "#", "#", "#", "#"},
	} {
		bm, err := in.font.bitmap(r)
		if err != nil {
			t.Fatal(err)
		}
		if got := bm.rows(); !slices.Equal(got, want) {
			t.Errorf("%q:\n%s\nwant\n%s", r, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// TestThemes: each badge's theme is a colour style.css names; the label reads on it at 4.5:1
// (WCAG 2.2 AA), and a tenth of the icon's pixels reach 3:1 against it, the rule
// web/icons_test.go holds the masters to.
func TestThemes(t *testing.T) {
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	text := in.palette[textColour]
	for _, b := range in.badges {
		fill, ok := in.palette[b.Theme]
		if !ok {
			t.Errorf("%s: theme %q is not a colour in style.css :root", b.ID, b.Theme)
			continue
		}
		if r := contrast(text, fill); r < 4.5 {
			t.Errorf("%s: the label on %s is %.2f:1", b.ID, b.Theme, r)
		}
		m := in.masters[b.Icon]
		opaque, shows := 0, 0
		for y := range m.Rect.Dy() {
			for x := range m.Rect.Dx() {
				if c := m.NRGBAAt(x, y); c.A == 255 {
					opaque++
					if contrast(c, fill) >= 3 {
						shows++
					}
				}
			}
		}
		if opaque == 0 || float64(shows) < 0.1*float64(opaque) {
			t.Errorf("%s: %d of the icon's %d pixels reach 3:1 on %s", b.ID, shows, opaque, b.Theme)
		}
	}
}

// TestRun: the command writes the 21 files under the root it is given, and fails with a message
// when the root lacks the manifest.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{manifestPath, iconsPath, fontPath, stylePath} {
		copyFile(t, name, dir)
	}
	in, err := load(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range in.badges {
		copyFile(t, in.masterPaths[b.Icon], dir)
	}
	var out, errs bytes.Buffer
	if code := run([]string{"-root", dir}, &out, &errs); code != 0 {
		t.Fatalf("run: exit %d: %s", code, errs.String())
	}
	want, err := compose(repo)
	if err != nil {
		t.Fatal(err)
	}
	written := os.DirFS(dir)
	for name, body := range want {
		got, err := fs.ReadFile(written, name)
		if err != nil || !bytes.Equal(got, body) {
			t.Errorf("%s: written %d bytes (%v), want the %d composed", name, len(got), err, len(body))
		}
	}
	if !strings.Contains(out.String(), "21 files") {
		t.Errorf("run said %q", out.String())
	}
	errs.Reset()
	if code := run([]string{"-root", t.TempDir()}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "badges.json") {
		t.Errorf("an empty root: exit %d, %q", code, errs.String())
	}
	if code := run([]string{"-nope"}, &out, &errs); code != 2 {
		t.Errorf("an unknown flag: exit %d", code)
	}
}

func decode(t *testing.T, name string, body []byte) *image.NRGBA {
	t.Helper()
	m, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	out := image.NewNRGBA(m.Bounds())
	for y := m.Bounds().Min.Y; y < m.Bounds().Max.Y; y++ {
		for x := m.Bounds().Min.X; x < m.Bounds().Max.X; x++ {
			out.Set(x, y, m.At(x, y))
		}
	}
	return out
}

// nearest reports whether big is small scaled up by a whole factor, each pixel a square block.
func nearest(small, big *image.NRGBA) bool {
	k := big.Rect.Dx() / small.Rect.Dx()
	if k < 2 || big.Rect.Dx() != k*small.Rect.Dx() || big.Rect.Dy() != k*small.Rect.Dy() {
		return false
	}
	for y := range big.Rect.Dy() {
		for x := range big.Rect.Dx() {
			if big.NRGBAAt(x, y) != small.NRGBAAt(x/k, y/k) {
				return false
			}
		}
	}
	return true
}

func paletteSet(p map[string]color.NRGBA) map[color.NRGBA]bool {
	s := map[color.NRGBA]bool{}
	for _, c := range p {
		s[c] = true
	}
	return s
}

// contrast is the WCAG 2.2 contrast ratio of two opaque colours.
func contrast(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		ch := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
	}
	la, lb := lum(a), lum(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// iconClear reports whether the master drawn at at has no opaque pixel inside r.
func iconClear(m *image.NRGBA, at, r image.Rectangle) bool {
	o := r.Intersect(at)
	for y := o.Min.Y; y < o.Max.Y; y++ {
		for x := o.Min.X; x < o.Max.X; x++ {
			if m.NRGBAAt(x-at.Min.X, y-at.Min.Y).A != 0 {
				return false
			}
		}
	}
	return true
}

func copyFile(t *testing.T, name, dir string) {
	t.Helper()
	body, err := fs.ReadFile(repo, name)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, body, 0o600); err != nil {
		t.Fatal(err)
	}
}
