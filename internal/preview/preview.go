// Package preview draws the pictures of shared links that stand for somebody: a Hero Profile, and a game
// or an app that a maker sent to the showcase (ADR 0081). Every other page has a picture drawn ahead, in
// web/img/preview.
//
// A picture is 1200 by 630 pixels, a PNG under 300 KB, since WhatsApp leaves out a heavier one. It is
// drawn on one of the scenes in art, which tools/art/previews.py makes from the site's own art. It holds
// only what its page says of itself and what is added and seldom taken away: a site that shows a link
// keeps the picture for weeks, so a figure or a state on it would soon be wrong.
//
// Drawing one takes up to 20 MiB for less than a tenth of a second. The gateway draws one at a time and
// keeps the last ones (internal/gateway/drawn.go).
package preview

import (
	"bytes"
	"cmp"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"slices"
)

// W and H are the size of every picture, in pixels.
const (
	W = 1200
	H = 630
)

// Look counts the changes to how pictures are drawn. It is part of every picture's version, so raise it
// with each change, and the sites that keep pictures by their address fetch the new ones.
const Look = 1

//go:embed art/*.png
var art embed.FS

// scene is a copy of a scene to draw on.
func scene(name string) (*image.RGBA, error) {
	raw, err := art.ReadFile("art/" + name + ".png")
	if err != nil {
		return nil, err
	}
	m, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("the scene %s: %w", name, err)
	}
	to := image.NewRGBA(image.Rect(0, 0, W, H))
	from, ok := m.(*image.Paletted)
	if !ok || from.Rect != to.Rect {
		return nil, fmt.Errorf("the scene %s is no palette picture of %d by %d", name, W, H)
	}
	var colours [256][4]byte
	for i, c := range from.Palette {
		if c, ok := c.(color.RGBA); ok { // a PNG without clear parts gives no other kind
			colours[i] = [4]byte{c.R, c.G, c.B, c.A}
		}
	}
	for i, c := range from.Pix {
		copy(to.Pix[4*i:], colours[c][:])
	}
	return to, nil
}

// encode writes a picture in all its colours, for one with a maker's cover in it.
func encode(m *image.RGBA) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, m)
	return b.Bytes(), err
}

// encodeDrawing writes a picture in a palette of the 256 colours that it has most of, and gives any
// other pixel, on the soft edge of a letter, the nearest of them. It is half the size, and ready
// several times sooner.
func encodeDrawing(m *image.RGBA) ([]byte, error) {
	count := map[color.RGBA]int{}
	each := func(do func(i int, c color.RGBA, run int)) {
		run := 0
		for i := 0; i < len(m.Pix); i += 4 {
			run++
			if i+8 > len(m.Pix) || [4]byte(m.Pix[i:]) != [4]byte(m.Pix[i+4:]) {
				do(i/4, color.RGBA{m.Pix[i], m.Pix[i+1], m.Pix[i+2], 255}, run)
				run = 0
			}
		}
	}
	each(func(_ int, c color.RGBA, run int) { count[c] += run })
	all := slices.SortedFunc(maps.Keys(count), func(a, b color.RGBA) int {
		return cmp.Or(count[b]-count[a], int(a.R)-int(b.R), int(a.G)-int(b.G), int(a.B)-int(b.B))
	})
	palette := make(color.Palette, 0, 256)
	for _, c := range all[:min(len(all), 256)] {
		palette = append(palette, c)
	}
	index := map[color.RGBA]uint8{}
	for _, c := range all {
		index[c] = uint8(palette.Index(c)) //nolint:gosec // a palette of at most 256
	}
	out := image.NewPaletted(m.Rect, palette)
	each(func(i int, c color.RGBA, run int) {
		for at := i - run + 1; at <= i; at++ {
			out.Pix[at] = index[c]
		}
	})
	var b bytes.Buffer
	err := png.Encode(&b, out)
	return b.Bytes(), err
}
