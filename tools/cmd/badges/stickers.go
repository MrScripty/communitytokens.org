package main

import (
	"fmt"
	"image"
	"image/color"
)

const stickersManifestPath = "internal/badges/stickers.json"

type sticker struct {
	ID       string   `json:"id"`
	Modality string   `json:"modality"`
	Lines    []string `json:"lines"`
}

// stickerPalette holds the 1998 web-button pixel colours used by the four modality stickers.
var stickerPalette = map[byte]color.NRGBA{
	'K': {0x00, 0x00, 0x00, 0xff}, // black outline
	'W': {0xff, 0xff, 0xff, 0xff}, // pure white
	'L': {0xdf, 0xdf, 0xdf, 0xff}, // light bevel grey
	'G': {0xc0, 0xc0, 0xc0, 0xff}, // Win98 grey
	'S': {0x80, 0x80, 0x80, 0xff}, // mid shadow grey
	'D': {0x40, 0x40, 0x40, 0xff}, // dark bevel grey
	'N': {0x00, 0x00, 0x20, 0xff}, // night CRT navy-black
	'B': {0x00, 0x33, 0xcc, 0xff}, // cobalt blue
	'V': {0x00, 0x00, 0x80, 0xff}, // deep navy
	'g': {0x39, 0xff, 0x14, 0xff}, // acid phosphor green
	'h': {0xb8, 0xff, 0xa8, 0xff}, // pale phosphor green
	'd': {0x17, 0x8a, 0x00, 0xff}, // dark green
	'e': {0x00, 0x3a, 0x00, 0xff}, // CRT phosphor shadow green
	'Y': {0xff, 0xee, 0x00, 0xff}, // bright 98 yellow
	'O': {0xf0, 0xc0, 0x00, 0xff}, // gold
	'o': {0xff, 0x77, 0x00, 0xff}, // neon orange
	'R': {0xff, 0x22, 0x22, 0xff}, // hot REC red
	'r': {0x8b, 0x00, 0x00, 0xff}, // crimson
	'M': {0xff, 0x2a, 0xaa, 0xff}, // hot 90s magenta
	'm': {0x8a, 0x1c, 0x9c, 0xff}, // deep magenta
	'P': {0x5a, 0x1f, 0xa8, 0xff}, // electric purple
	'C': {0x00, 0xe5, 0xff, 0xff}, // electric cyan
	'T': {0x00, 0x6e, 0x6e, 0xff}, // teal
	't': {0x00, 0x3d, 0x3d, 0xff}, // deep teal
	'c': {0xf5, 0xd7, 0xa1, 0xff}, // beige plastic / wood palette
	'b': {0xa8, 0x70, 0x38, 0xff}, // warm brown wood / tape
}

type stickerSpec struct {
	face      color.NRGBA
	scanline  color.NRGBA // optional subtle horizontal stripe when A != 0
	innerTop  color.NRGBA
	innerBot  color.NRGBA
	line1Col  color.NRGBA
	line2Col  color.NRGBA
	rightPad  int // extra pixels reserved at right edge (e.g. SMPTE bar)
	sprite    []string
	decorate  func(m *image.NRGBA)
	postLabel func(m *image.NRGBA, lines []placed)
}

func stickerSpecs() map[string]stickerSpec {
	return map[string]stickerSpec{
		"modality-text": {
			face:     color.NRGBA{0x00, 0x00, 0x20, 0xff},
			scanline: color.NRGBA{0x00, 0x1d, 0x0c, 0xff},
			innerTop: stickerPalette['g'],
			innerBot: stickerPalette['d'],
			line1Col: stickerPalette['g'],
			line2Col: stickerPalette['W'],
			// Weird little chattering CRT monitor with crooked antenna, staring eyes, grin & speech puff.
			sprite: []string{
				"...g........KKKKKK......",
				"....L......KWWWWWWK.....",
				".....L.....KWKWWKWK.....",
				"......L....KWWWWWWK.....",
				"..KKKKKKKKKKKWWKKK......",
				".KLLLLLLLLLLKWWK........",
				".KLKKKKKKKKKKWKK........",
				".KLKeeeeeeeeKLK.........",
				".KLKeWWKeWWKeLK.........",
				".KLKeWKKeWKKeLK.........",
				".KLKeWWKeWWKeLK.........",
				".KLKeeeeeeeeKLK.........",
				".KLKegggggggKLK.........",
				".KLKeeggggeeKLK.........",
				".KLKeeeeeeeeKLK.........",
				".KLKKKKKKKKKKLK.........",
				".KGGGGGGGGgRGSK.........",
				"..KKKKKKKKKKKK..........",
				".....KGGGSK.............",
				"...KKKKKKKKKK...........",
				"..KLLLLLLLLLSK..........",
				".KLGKGKGKGKGSSK.........",
				".KKKKKKKKKKKKKK.........",
				"........................",
			},
			postLabel: func(m *image.NRGBA, lines []placed) {
				// Tiny acid-green terminal block cursor beside line 2 ("TEXT 98").
				if len(lines) < 2 {
					return
				}
				r := lines[1].mask.Rect
				cx := r.Max.X + 2
				if cx+3 <= face.Max.X-1 {
					fillRect(m, image.Rect(cx, r.Min.Y, cx+3, r.Max.Y), stickerPalette['g'])
				}
			},
		},
		"modality-images": {
			face:     color.NRGBA{0x5a, 0x1f, 0xa8, 0xff},
			innerTop: stickerPalette['M'],
			innerBot: color.NRGBA{0x2b, 0x0a, 0x57, 0xff},
			line1Col: stickerPalette['Y'],
			line2Col: stickerPalette['W'],
			// Unhinged giant rainbow-iris pixel eyeball peeking over a paint-splattered palette + dripping brush.
			sprite: []string{
				"..Y..................Y..",
				".YMY....KKKKKK......YCY.",
				"..Y...KKWWWWWWKK.....Y..",
				".....KWWCCCCCCWWK..KK...",
				"....KWCCBBBBBBCCWKKMMK..",
				"....KWCBKKKKKKBCWKMMK...",
				"....KWCBBKWWKBBBWKMK....",
				"....KWCBKKKKKKBCWKK.....",
				"....KWCCBBBBBBCCWKcK....",
				".....KWWCCCCCCWWKcK.....",
				"......KKWWWWWWKKcK......",
				"...KKKKKKKccKKKKcK......",
				"..KcccccccKKcccKcK......",
				".KccRRccYYccggKcKK......",
				".KcRRRRcYYcgggKcK.......",
				".KccRRccccccKKcKK.......",
				".KccccMMccCCcKKcK.......",
				".KcccMMMMcCCccccK.......",
				".KccccMMcccccKKcK.......",
				"..KcccccccccK..KK.......",
				"...KKKKKKKKK..g.........",
				".............g..........",
				"........Y....M..........",
				"........................",
			},
			decorate: func(m *image.NRGBA) {
				// 1998 checkerboard dither strip down the left edge of the face.
				dither := color.NRGBA{0x6f, 0x28, 0xc7, 0xff}
				for y := face.Min.Y; y < face.Max.Y-2; y++ {
					for x := face.Min.X; x < face.Min.X+26; x++ {
						if (x+y)%2 == 0 {
							m.SetNRGBA(x, y, dither)
						}
					}
				}
				// Chunky 2px rainbow paint bar along the bottom inside the bevel.
				bar := []color.NRGBA{
					stickerPalette['R'], stickerPalette['o'], stickerPalette['Y'],
					stickerPalette['g'], stickerPalette['C'], stickerPalette['B'], stickerPalette['M'],
				}
				for x := face.Min.X; x < face.Max.X; x++ {
					c := bar[((x-face.Min.X)*len(bar))/face.Dx()]
					m.SetNRGBA(x, face.Max.Y-2, c)
					m.SetNRGBA(x, face.Max.Y-1, c)
				}
			},
		},
		"modality-audio": {
			face:     color.NRGBA{0x00, 0x52, 0x52, 0xff},
			innerTop: stickerPalette['C'],
			innerBot: color.NRGBA{0x00, 0x2e, 0x2e, 0xff},
			line1Col: stickerPalette['W'],
			line2Col: stickerPalette['h'],
			// Weird retro cassette tape with wide spinning spool-eyes + jagged neon soundwave zaps!
			sprite: []string{
				"........................",
				"...................g....",
				".................g..g...",
				"................Y..g....",
				".KKKKKKKKKKKKKKK..Y..g..",
				"KLLLLLLLLLLLLLLLK..Y..g.",
				"KLRRWWWWWWWWWWWWK...Y.g.",
				"KLWWKKKKKKKKKKWWK..Y..g.",
				"KLWKKccccccccKKWK...Y.g.",
				"KLWKcWWKccKWWcKWK..Y..g.",
				"KLWKcWKcKKcKWcKWK...Y.g.",
				"KLWKcWWKccKWWcKWK..Y..g.",
				"KLWKccccccccccKWK...Y...",
				"KLWKKbbbbbbbbKKWK..Y....",
				"KLWWKKKKKKKKKKWWK.......",
				"KGGGGGGGGGGGGGGGK.......",
				"KGGKKKKKKKKKKKGGK.......",
				"KGKDDKDDDDDKDDKGK.......",
				"KGKDDDDDDDDDDDKGK.......",
				".KKKKKKKKKKKKKKK........",
				"........................",
				"........................",
				"........................",
				"........................",
			},
			decorate: func(m *image.NRGBA) {
				// Subtle dark groove lines + glowing retro VU-meter bar along bottom right.
				stripe := color.NRGBA{0x00, 0x45, 0x45, 0xff}
				for y := face.Min.Y; y < face.Max.Y; y += 2 {
					for x := face.Min.X; x < face.Max.X; x++ {
						m.SetNRGBA(x, y, stripe)
					}
				}
				// VU meter LED ticks at bottom of text area (y=25..27, x=30..81).
				ledCols := []color.NRGBA{
					stickerPalette['g'], stickerPalette['g'], stickerPalette['g'], stickerPalette['g'],
					stickerPalette['g'], stickerPalette['g'], stickerPalette['Y'], stickerPalette['Y'],
					stickerPalette['Y'], stickerPalette['o'], stickerPalette['R'], stickerPalette['R'],
				}
				fillRect(m, image.Rect(29, 25, 82, 28), stickerPalette['K'])
				for i, c := range ledCols {
					x0 := 30 + i*4 + 1
					if x0+3 <= 81 {
						fillRect(m, image.Rect(x0, 26, x0+3, 27), c)
					}
				}
			},
		},
		"modality-video": {
			face:     color.NRGBA{0x0c, 0x0c, 0x22, 0xff},
			scanline: color.NRGBA{0x16, 0x16, 0x36, 0xff},
			innerTop: stickerPalette['L'],
			innerBot: stickerPalette['D'],
			line1Col: stickerPalette['W'],
			line2Col: stickerPalette['O'],
			rightPad: 4, // room for vertical SMPTE colour bars on right edge
			// Clunky 1998 CRT TV / VHS monitor with crooked rabbit-ear antennas, colour-bar glitch screen & red REC LED.
			sprite: []string{
				"..Y............Y........",
				"...L..........L.........",
				"....L........L..........",
				".....L......L...........",
				"......L....L............",
				".......KKKK.............",
				"..KKKKKKKKKKKKKKKKKK....",
				".KLLLLLLLLLLLLLLLLLSK...",
				".KLKKKKKKKKKKKKGGGLSK...",
				".KLKWWYYCCggMMKGGGLSK...",
				".KLKWWYYCCggMMKGRRKSK...",
				".KLKWWYYCCggMMKGRRKSK...",
				".KLKWWWWWWWWWWKGGGLSK...",
				".KLKWWYYCCggMMKGKGLSK...",
				".KLKWWYYCCggMMKGGGLSK...",
				".KLKBBKKRRKKBBKGKGLSK...",
				".KLKBBKKRRKKBBKGGGLSK...",
				".KLKKKKKKKKKKKKGGGLSK...",
				".KSSSSSSSSSSSSSSSSSSK...",
				"..KKKKKKKKKKKKKKKKKK....",
				"....KKK........KKK......",
				"........................",
				"........................",
				"........................",
			},
			decorate: func(m *image.NRGBA) {
				// Crisp 3px vertical SMPTE colour-bar column tucked inside the right edge.
				bars := []color.NRGBA{
					stickerPalette['W'], stickerPalette['Y'], stickerPalette['C'],
					stickerPalette['g'], stickerPalette['M'], stickerPalette['R'], stickerPalette['B'],
				}
				x0 := face.Max.X - 3
				fillRect(m, image.Rect(x0-1, face.Min.Y, x0, face.Max.Y), stickerPalette['K'])
				for y := face.Min.Y; y < face.Max.Y; y++ {
					idx := ((y - face.Min.Y) * len(bars)) / face.Dy()
					c := bars[idx]
					for x := x0; x < face.Max.X; x++ {
						m.SetNRGBA(x, y, c)
					}
				}
			},
			postLabel: func(m *image.NRGBA, lines []placed) {
				// Blinking-style red REC dot beside "VHS 98".
				if len(lines) == 0 {
					return
				}
				r := lines[0].mask.Rect
				dx := r.Min.X - 6
				dy := r.Min.Y + (r.Dy()-3)/2
				if dx >= iconAt.X+iconSize+1 {
					fillRect(m, image.Rect(dx-1, dy-1, dx+4, dy+4), stickerPalette['K'])
					fillRect(m, image.Rect(dx, dy, dx+3, dy+3), stickerPalette['R'])
					m.SetNRGBA(dx, dy, stickerPalette['W']) // tiny specular glint
				}
			},
		},
	}
}

func fillRect(m *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	r = r.Intersect(m.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.SetNRGBA(x, y, c)
		}
	}
}

// drawSticker renders one weird 1998 88×31 modality sticker at 1x.
func (in *inputs) drawSticker(s sticker) (*image.NRGBA, error) {
	specs := stickerSpecs()
	spec, ok := specs[s.ID]
	if !ok {
		return nil, fmt.Errorf("%s: no sticker design defined", s.ID)
	}
	if len(s.Lines) < 1 || len(s.Lines) > 2 {
		return nil, fmt.Errorf("%s: %d lines; a sticker takes one or two", s.ID, len(s.Lines))
	}
	if len(spec.sprite) != iconSize {
		return nil, fmt.Errorf("%s: sprite has %d rows, want %d", s.ID, len(spec.sprite), iconSize)
	}
	m := image.NewNRGBA(image.Rect(0, 0, badgeW, badgeH))

	// Outer raised Win98 bevel (white top/left, black bottom/right).
	fillRect(m, m.Rect, stickerPalette['K'])
	fillRect(m, image.Rect(0, 0, badgeW-1, badgeH-1), stickerPalette['W'])

	// Inner themed neon/retro bevel ring.
	innerRing := m.Rect.Inset(1)
	fillRect(m, innerRing, spec.innerBot)
	fillRect(m, image.Rect(innerRing.Min.X, innerRing.Min.Y, innerRing.Max.X-1, innerRing.Max.Y-1), spec.innerTop)

	// Face background + optional scanlines + custom decoration.
	fillRect(m, face, spec.face)
	if spec.scanline.A != 0 {
		for y := face.Min.Y; y < face.Max.Y; y += 2 {
			fillRect(m, image.Rect(face.Min.X, y, face.Max.X, y+1), spec.scanline)
		}
	}
	if spec.decorate != nil {
		spec.decorate(m)
	}

	// Draw 24×24 pixel sprite at iconAt (3, 3).
	for y, row := range spec.sprite {
		if len(row) != iconSize {
			return nil, fmt.Errorf("%s: sprite row %d is %d px wide, want %d", s.ID, y, len(row), iconSize)
		}
		for x := range iconSize {
			ch := row[x]
			if ch == '.' || ch == ' ' {
				continue
			}
			c, ok := stickerPalette[ch]
			if !ok {
				return nil, fmt.Errorf("%s: sprite (%d,%d) uses unknown colour key %q", s.ID, x, y, ch)
			}
			m.SetNRGBA(iconAt.X+x, iconAt.Y+y, c)
		}
	}

	// Place crisp Pixelify Sans lines in the right column with 1px black pixel shadow.
	col := image.Rect(iconAt.X+iconSize+1, face.Min.Y, face.Max.X-1-spec.rightPad, face.Max.Y)
	ys := baselines[len(s.Lines)]
	if s.ID == "modality-audio" || s.ID == "modality-images" {
		// Lift 1px so the bottom VU meter / rainbow paint bar has clean breathing room.
		ys = []int{11, 21}
	}
	placedLines := make([]placed, 0, len(s.Lines))
	for i, text := range s.Lines {
		mask, err := in.setLine(text)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.ID, err)
		}
		w := mask.Rect.Dx()
		if w > col.Dx() {
			return nil, fmt.Errorf("%s: line %q is %d px wide; column holds %d px", s.ID, text, w, col.Dx())
		}
		// Keep extra left room for the red REC dot on VHS 98 line 1.
		x := col.Min.X + (col.Dx()-w)/2
		if s.ID == "modality-video" && i == 0 && x < col.Min.X+6 {
			x = col.Min.X + 6
		}
		mask = at(mask, x, ys[i])
		if !mask.Rect.In(face) {
			return nil, fmt.Errorf("%s: line %q at %v leaves face %v", s.ID, text, mask.Rect, face)
		}
		placedLines = append(placedLines, placed{text: text, mask: mask})
	}

	lineCols := []color.NRGBA{spec.line1Col, spec.line2Col}
	for i, line := range placedLines {
		r := line.mask.Rect
		// 1px black drop shadow first.
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if line.mask.AlphaAt(x, y).A != 0 {
					p := image.Pt(x+1, y+1)
					if p.In(face) {
						m.SetNRGBA(p.X, p.Y, stickerPalette['K'])
					}
				}
			}
		}
		// Foreground crisp pixel glyphs.
		fg := lineCols[i]
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if line.mask.AlphaAt(x, y).A != 0 {
					m.SetNRGBA(x, y, fg)
				}
			}
		}
	}

	if spec.postLabel != nil {
		spec.postLabel(m, placedLines)
	}
	return m, nil
}
