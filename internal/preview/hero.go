package preview

import (
	"bytes"
	"cmp"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/web"
)

// Hero is what the preview of a Hero Profile shows of a box.
type Hero struct {
	Box    string   // its name of a to z, digits and hyphens
	Name   string   // the display name that its producer declared, in any script
	Place  string   // the place that its producer declared
	Badges []string // the IDs of the badges it holds
}

// HeroLine stands under the name.
const HeroLine = "Hero of the community network"

// The face of the sign in the scene roof, within its neon, and how far from it the words stay.
const (
	signX0, signY0, signX1, signY1 = 436, 48, 1156, 458
	signPad                        = 22
)

const (
	badgeW, badgeH = 176, 62 // a badge at twice its size
	badgeGap       = 14
	badgesAcross   = 3
	badgeRows      = 2

	crisp   = 50 // the size at which a dot of the font for lines is two whole pixels
	lineGap = 10 // over the line, which has air of its own above its letters
	pinned  = 2  // over the place
	overPin = 18 // over the badges
)

// shown are the badges that the sign has room for: at most so many, the ones that the site shows first.
func (h Hero) shown(most int) []string {
	var out []string
	for _, id := range h.Badges {
		if _, ok := badges.Get(id); ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(badges.ShowOrder(a), badges.ShowOrder(b)) })
	return out[:min(len(out), most)]
}

// PNG draws the picture.
func (h Hero) PNG() ([]byte, error) {
	m, err := h.draw()
	if err != nil {
		return nil, err
	}
	return encodeDrawing(m)
}

func (h Hero) draw() (*image.RGBA, error) {
	to, err := scene("roof")
	if err != nil {
		return nil, err
	}
	face := image.Rect(signX0, signY0, signX1, signY1).Inset(signPad)
	line, lineWords, err := plainIn(HeroLine, crisp)
	if err != nil {
		return nil, err
	}
	place, placeWords, err := plainIn(h.Place, crisp)
	if err != nil {
		return nil, err
	}
	letters, err := newLettering()
	if err != nil {
		return nil, err
	}

	// One row of badges fewer makes room for a long name in letters that a phone still shows.
	const legible = 6
	var held []string
	var name title
	under := 0 // what stands under the name, with the gaps between
	for rows := badgeRows; rows > 0; rows-- {
		held = h.shown(rows * badgesAcross)
		rows = min(rows, (len(held)+badgesAcross-1)/badgesAcross)
		under = lineGap + line.size
		if placeWords != "" {
			under += pinned + place.size
		}
		if rows > 0 {
			under += overPin + rows*badgeH + (rows-1)*badgeGap
		}
		name = letters.largest(Name(h.Name, h.Box), image.Pt(face.Dx(), face.Dy()-under), 14)
		if name.dot >= legible {
			break
		}
	}

	at := image.Pt(face.Min.X, face.Min.Y+(face.Dy()-under-name.H)/2)
	name.draw(to, at.Sub(image.Pt(name.edge(), 0)), gold)
	at.Y += name.H + lineGap
	line.draw(to, at, lineWords, color.RGBA{255, 255, 255, 255})
	at.Y += line.size
	if placeWords != "" {
		at.Y += pinned
		pin(to, at.Add(image.Pt(2, 13)))
		room := face.Dx() - 36
		lines, _ := wrap(placeWords, room, place.width)
		place.draw(to, at.Add(image.Pt(36, 0)), shorten(lines, 1, room, place.width)[0], color.RGBA{178, 200, 255, 255})
		at.Y += place.size
	}
	at.Y += overPin
	for i, id := range held {
		b, err := badge(id)
		if err != nil {
			return nil, err
		}
		p := at.Add(image.Pt(i%badgesAcross*(badgeW+badgeGap), i/badgesAcross*(badgeH+badgeGap)))
		draw.Draw(to, image.Rect(0, 0, badgeW, badgeH).Add(p), b, b.Bounds().Min, draw.Over)
	}
	return to, nil
}

func badge(id string) (image.Image, error) {
	raw, err := web.File("img/badges/" + id + "@2x.png")
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(raw))
}

// pin marks a place, in the site's lime.
func pin(to *image.RGBA, at image.Point) {
	const dot = 4
	for y, row := range []string{".###.", "#####", "##.##", "#####", ".###.", ".###.", "..#.."} {
		for x, c := range row {
			if c == '#' {
				fill(to, image.Rect(0, 0, dot, dot).Add(at).Add(image.Pt(x*dot, y*dot)), color.RGBA{0x39, 0xff, 0x14, 255})
			}
		}
	}
}
