package preview

import (
	"bytes"
	"image"
	"image/color"
	_ "image/jpeg" // a cover is a JPEG
	_ "image/png"  // or a PNG

	"golang.org/x/image/draw"
)

// Box is what the preview of a maker's entry shows: its box on the lit shelf, and its title and
// line beside it.
type Box struct {
	Entry string // the entry's name of a to z, digits and hyphens
	Title string // in any script
	Line  string // in any script
	Cover []byte // the PNG or JPEG that the gateway made of the maker's picture, 3 by 4
	Side  color.RGBA
	Ink   color.RGBA // the letters on the side
	Pool  bool       // the steward saw community computers at work in it, so the box wears the lime strip
	Strip string     // what the strip says, such as "Written with community computers"
	Pages bool       // a book, which has pages on top where a box has its lid
}

// The box in the scenes shelf and shelf-lit, where the boxes of our own games stand on their pictures.
const (
	frontX0, frontY0, frontX1, frontY1 = 150, 76, 470, 510
	backX, backY0, backY1              = 108, 58, 453 // the far edge of its side
	lidX                               = 401          // the far end of its lid
	stripH                             = 34
	stripBackY                         = 425

	wordsX0, wordsY0, wordsX1, wordsY1 = 580, 100, 1164, 484
)

var (
	lime  = color.RGBA{0x39, 0xff, 0x14, 255}
	white = color.RGBA{255, 255, 255, 255}
	paper = color.RGBA{0xf6, 0xec, 0xd2, 255}
	sheet = color.RGBA{0xcb, 0xb8, 0x88, 255}
)

// most is the most that a picture weighs, a little under what WhatsApp takes.
const most = 290_000

// PNG draws the picture. A cover too busy for the weight is drawn in larger dots.
func (b Box) PNG() ([]byte, error) {
	cover, _, err := image.Decode(bytes.NewReader(b.Cover))
	if err != nil {
		return nil, err
	}
	for dot := 1; ; dot *= 2 {
		m, err := b.draw(cover, dot)
		if err != nil {
			return nil, err
		}
		out, err := encode(m)
		if err != nil || len(out) <= most || dot == 8 {
			return out, err
		}
	}
}

func (b Box) draw(cover image.Image, dot int) (*image.RGBA, error) {
	name := "shelf"
	if b.Pool {
		name = "shelf-lit"
	}
	to, err := scene(name)
	if err != nil {
		return nil, err
	}
	letters, err := newLettering()
	if err != nil {
		return nil, err
	}
	b.box(to, letters)
	if err := b.front(to, cover, dot); err != nil {
		return nil, err
	}
	return to, b.words(to, letters)
}

// words are the title and the line beside the box.
func (b Box) words(to *image.RGBA, letters *lettering) error {
	room := image.Rect(wordsX0, wordsY0, wordsX1, wordsY1)
	var line plain
	var lines []string
	under := 0
	for _, size := range []int{40, 34} { // a line of three rows and more is set smaller
		of, text, err := plainIn(b.Line, size)
		if err != nil {
			return err
		}
		if text == "" {
			break
		}
		line = of
		lines, _ = even(text, room.Dx()-4, line.width)
		if len(lines) < 3 {
			break
		}
	}
	if len(lines) > 0 {
		lines = shorten(lines, 4, room.Dx()-4, line.width)
		under = 34 + len(lines)*(line.size+4)
	}
	name := letters.largest(Name(b.Title, b.Entry), image.Pt(room.Dx(), min(230, room.Dy()-under)), 13)
	at := image.Pt(room.Min.X, room.Min.Y+(room.Dy()-under-name.H)/2)
	name.draw(to, at, ice)
	at.Y += name.H + 34
	for _, l := range lines {
		line.draw(to, at.Add(image.Pt(4, 0)), l, white)
		at.Y += line.size + 4
	}
	return nil
}

// box draws the lid and the side with the title on it.
func (b Box) box(to *image.RGBA, letters *lettering) {
	lid := mix(b.Side, color.RGBA{255, 225, 160, 255}, 0.34)
	for y := backY0; y < frontY0; y++ {
		part := float64(y-backY0) / (frontY0 - backY0)
		from, end := backX+int(part*(frontX0-backX)), lidX+int(part*(frontX1-lidX))
		row := lid
		if b.Pages && y >= backY0+3 && y < frontY0-2 { // the paper between the two covers, sheet by sheet
			row = [3]color.RGBA{paper, paper, sheet}[(y-backY0)%3]
		}
		for x := from; x < end; x++ {
			to.SetRGBA(x, y, row)
		}
		if y == backY0 {
			fill(to, image.Rect(from, y, end, y+1), mix(lid, ink, 0.5))
		}
	}

	side, name := mix(b.Side, color.RGBA{0, 0, 20, 255}, 0.18), b.spine(letters)
	for x := backX; x < frontX0; x++ {
		part := (float64(x-backX) + 0.5) / (frontX0 - backX)
		line := func(back, front int) float64 { return float64(back) + part*float64(front-back) }
		top, bottom, strip := line(backY0, frontY0), line(backY1, frontY1), line(stripBackY, frontY1-stripH)
		for y := int(top); y < int(bottom); y++ {
			c := side
			down := (float64(y) - top) / (bottom - top) * (frontY1 - frontY0)
			switch {
			case b.Pool && y >= int(strip)+2:
				c = mix(lime, color.RGBA{0, 0, 0, 255}, 0.18)
				if y >= int(bottom)-3 {
					c = mix(c, ink, 0.4)
				}
			case b.Pool && y >= int(strip):
				c = mix(white, lime, 0.4)
			default:
				if m := image.Pt(int(part*float64(name.Rect.Dx())), int(down)); m.In(name.Rect) && name.AlphaAt(m.X, m.Y).A > 0 {
					c = b.Ink
				}
			}
			to.SetRGBA(x, y, c)
		}
	}
}

// spine is the title as it runs down the side, which is seen at a slant: as many pixels wide as the box
// is deep, and as tall as it.
func (b Box) spine(letters *lettering) *image.Alpha {
	const deep, dot = 86, 4 // pixels in a dot
	out := image.NewAlpha(image.Rect(0, 0, deep, frontY1-frontY0))
	room := (frontY1 - frontY0 - stripH - 18 - 28) * third / dot
	lines, _ := wrap(Name(b.Title, b.Entry), room, letters.width)
	text := lines[0]
	if len(lines) > 1 {
		text = Name(b.Title, b.Entry)
		cut := []rune(text)
		for len(cut) > 0 && letters.width(string(cut)+"...") > room {
			cut = cut[:len(cut)-1]
		}
		text = string(cut) + "..."
	}
	down := 0
	for _, r := range text {
		if r == ' ' {
			down += wordGap - letterGap
			continue
		}
		g := letters.glyph(r)
		for gy := range g.h {
			for gx := range g.w {
				if g.ink[gy*g.w+gx] { // turned to the right: up is to the right
					up, along := g.top-gy-1-capital/2, down+gx
					for x := deep/2 + up*dot/third; x < deep/2+(up+1)*dot/third; x++ {
						for y := along * dot / third; y < (along+1)*dot/third; y++ {
							out.SetAlpha(x, 18+y, color.Alpha{A: 255})
						}
					}
				}
			}
		}
		down += g.w + letterGap
	}
	return out
}

// front draws the cover in dots, with the lime strip or without it, and the light on it.
func (b Box) front(to *image.RGBA, cover image.Image, dot int) error {
	face := image.Rect(frontX0, frontY0, frontX1, frontY1)
	fill(to, face, b.Side)
	size := cover.Bounds().Size()
	high := face.Dy()
	if b.Pool {
		high -= stripH
	}
	// The whole cover shows, as on the shelf: as wide as the box when it stays clear of the strip.
	at := image.Rect(0, 0, face.Dx(), size.Y*face.Dx()/size.X)
	if at.Dy() > high {
		at = image.Rect(0, 0, size.X*high/size.Y, high)
	}
	at = at.Add(face.Min).Add(image.Pt((face.Dx()-at.Dx())/2, (high-at.Dy())/2))
	few := image.NewRGBA(image.Rect(0, 0, max(1, at.Dx()/dot), max(1, at.Dy()/dot)))
	draw.CatmullRom.Scale(few, few.Rect, cover, cover.Bounds(), draw.Src, nil)
	draw.NearestNeighbor.Scale(to, at, few, few.Rect, draw.Src, nil)

	if b.Pool {
		strip := image.Rect(face.Min.X, face.Max.Y-stripH, face.Max.X, face.Max.Y)
		fill(to, strip, lime)
		fill(to, image.Rect(strip.Min.X, strip.Min.Y, strip.Max.X, strip.Min.Y+3), mix(white, lime, 0.2))
		text, words, err := plainIn(b.Strip, 18)
		if err != nil {
			return err
		}
		text.flat(to, image.Pt(strip.Min.X+(strip.Dx()-text.width(words))/2, strip.Min.Y+9), words, ink)
	}
	light(to, face)
	return nil
}

// light is what the lamp does to the front: a warm gleam from the left, dusk on the right, and bright and
// dark edges.
func light(to *image.RGBA, face image.Rectangle) {
	for y := face.Min.Y; y < face.Max.Y; y++ {
		for x := face.Min.X; x < face.Max.X; x++ {
			c := to.RGBAAt(x, y)
			across := (float64(x-face.Min.X) + float64(y-face.Min.Y)*0.25) / (float64(face.Dx()) + float64(face.Dy())*0.25)
			// In a few flat steps, which look like the site's art and pack well.
			switch {
			case across < 0.12:
				c = mix(c, color.RGBA{255, 240, 200, 255}, 0.13)
			case across < 0.24:
				c = mix(c, color.RGBA{255, 240, 200, 255}, 0.07)
			case across > 0.88:
				c = mix(c, color.RGBA{0, 0, 20, 255}, 0.14)
			}
			switch {
			case x < face.Min.X+2, y < face.Min.Y+2:
				c = mix(c, white, 0.45)
			case x >= face.Max.X-2, y >= face.Max.Y-2:
				c = mix(c, color.RGBA{0, 0, 0, 255}, 0.45)
			}
			to.SetRGBA(x, y, c)
		}
	}
}

func mix(a, b color.RGBA, part float64) color.RGBA {
	of := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*part + 0.5) }
	return color.RGBA{of(a.R, b.R), of(a.G, b.G), of(a.B, b.B), 255}
}
