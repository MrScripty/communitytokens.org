package preview

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"slices"

	"golang.org/x/image/draw"

	"github.com/past5/communitytokens.org/web"
)

// The front of a maker's box, dressed as ours are (ADR 0090): the maker's picture, cut closer where the
// steward wants it, with the title set on it in the site's pixel letters over a band of dusk.

// CoverW and CoverH are the size of a cover, the maker's own and the dressed one.
const (
	CoverW = 720
	CoverH = 960
)

// The values of a Dress. MaxCloser keeps 450 pixels of the picture across, and the widest box on the shelf
// shows 320.
const (
	Top       = "top"
	Foot      = "foot"
	None      = "none"
	MaxCloser = 160
)

// Dress is how the front and the side of a box look.
type Dress struct {
	Letters string // the name of a lettering, or None for a picture that has its title in it
	Place   string // Top or Foot, where the title stands
	Side    int    // the number of the side's colour (web.SideColours)
	Closer  int    // per cent: 100 is the whole picture
	X, Y    int    // the middle of the cut in hundredths of the picture; at 100 per cent they count for nothing
}

// letterings are the colours that a title may have, in the order in which the desk offers them.
var letterings = []struct {
	name string
	ramp ramp
}{
	{"moonlight", ice},
	{"sunset", ramp{color.RGBA{255, 255, 255, 255}, color.RGBA{255, 214, 70, 255}, color.RGBA{255, 98, 48, 255}, color.RGBA{110, 20, 40, 255}}},
	{"steel", ramp{color.RGBA{255, 255, 255, 255}, color.RGBA{112, 206, 240, 255}, color.RGBA{38, 128, 214, 255}, color.RGBA{10, 40, 92, 255}}},
	{"gold", ramp{color.RGBA{255, 246, 196, 255}, color.RGBA{244, 188, 84, 255}, color.RGBA{190, 110, 36, 255}, color.RGBA{84, 38, 12, 255}}},
	{"leaf", ramp{color.RGBA{255, 252, 214, 255}, color.RGBA{190, 240, 84, 255}, color.RGBA{58, 176, 72, 255}, color.RGBA{14, 66, 34, 255}}},
}

// Letterings are the names of the letterings, None left out.
func Letterings() []string {
	names := make([]string, len(letterings))
	for i, l := range letterings {
		names[i] = l.name
	}
	return names
}

// Lettered reports whether the pixel letters can write the title. A title in another script stays off the
// front, where a name of a to z would say something else than the maker did.
func Lettered(title string) bool { return words(pixelFont, title) != "" }

// Valid reports whether the box can be dressed so.
func (d Dress) Valid() bool {
	known := d.Letters == None || slices.Contains(Letterings(), d.Letters)
	return known && (d.Place == Top || d.Place == Foot) && d.Side >= 1 && d.Side <= web.Sides &&
		d.Closer >= 100 && d.Closer <= MaxCloser && d.X >= 0 && d.X <= 100 && d.Y >= 0 && d.Y <= 100
}

// Plain reports whether the front is the maker's picture as it is.
func (d Dress) Plain() bool { return d.Letters == None && d.Closer == 100 }

// Automatic is the dress that a box gets when the steward chooses none: the whole picture, the title where
// it is calmer, in the letters that differ most from what is behind them, and a side in the picture's own colour.
func Automatic(cover image.Image, title string) Dress {
	few := fewOf(cover)
	d := Dress{Letters: None, Place: Top, Side: SidesNear(cover)[0], Closer: 100, X: 50, Y: 50}
	const room = fewH * 3 / 10
	if busy(few, fewH-room, fewH) < busy(few, 0, room)*0.7 { // ours have it at the top, so the foot has to win clearly
		d.Place = Foot
	}
	if !Lettered(title) {
		return d
	}
	at := 0
	if d.Place == Foot {
		at = fewH - room
	}
	var behind [3]float64
	for y := at; y < at+room; y++ {
		for x := range fewW {
			l := lab(few.RGBAAt(x, y))
			for i := range behind {
				behind[i] += l[i] / float64(room*fewW)
			}
		}
	}
	most := -1.0
	for _, l := range letterings {
		// The middle and the lower colour carry the letters. The white at their top is much the same in all.
		if far := math.Min(apart(lab(l.ramp.middle), behind), apart(lab(l.ramp.bottom), behind)); far > most {
			most, d.Letters = far, l.name
		}
	}
	return d
}

// few is the picture small, to judge it by.
const fewW, fewH = 90, 120

func fewOf(cover image.Image) *image.RGBA {
	few := image.NewRGBA(image.Rect(0, 0, fewW, fewH))
	draw.ApproxBiLinear.Scale(few, few.Rect, cover, cover.Bounds(), draw.Src, nil)
	return few
}

// busy is how much the brightness changes from dot to dot in the rows from up to to.
func busy(few *image.RGBA, from, to int) float64 {
	bright := func(x, y int) float64 {
		c := few.RGBAAt(x, y)
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}
	sum := 0.0
	for y := from; y < to; y++ {
		for x := range fewW - 1 {
			sum += math.Abs(bright(x, y)-bright(x+1, y)) + math.Abs(bright(x, y)-bright(x, min(y+1, fewH-1)))
		}
	}
	return sum / float64(to-from) / (fewW - 1)
}

// swatch is one of the few colours of a picture, and how many of its dots have it.
type swatch struct {
	c color.RGBA
	n int
}

// swatches brings the picture to n colours by median cut, as Android's Palette library does.
func swatches(px []color.RGBA, n int) []swatch {
	part := func(c color.RGBA, i int) uint8 { return [3]uint8{c.R, c.G, c.B}[i] }
	groups := [][]color.RGBA{px}
	for len(groups) < n {
		best, axis, widest := -1, 0, 0.0
		for i, g := range groups {
			for a := range 3 {
				lo, hi := uint8(255), uint8(0)
				for _, c := range g {
					lo, hi = min(lo, part(c, a)), max(hi, part(c, a))
				}
				if wide := float64(hi) - float64(lo); hi > lo && wide*math.Sqrt(float64(len(g))) > widest {
					best, axis, widest = i, a, wide*math.Sqrt(float64(len(g)))
				}
			}
		}
		if best < 0 {
			break // fewer colours than asked for
		}
		g := groups[best]
		slices.SortFunc(g, func(a, b color.RGBA) int { return cmp.Compare(part(a, axis), part(b, axis)) })
		groups[best] = g[:len(g)/2]
		groups = append(groups, g[len(g)/2:])
	}
	out := make([]swatch, len(groups))
	for i, g := range groups {
		var r, gr, b int
		for _, c := range g {
			r, gr, b = r+int(c.R), gr+int(c.G), b+int(c.B)
		}
		k := len(g)
		out[i] = swatch{color.RGBA{uint8(r / k), uint8(gr / k), uint8(b / k), 255}, k} //nolint:gosec // G115: an average of values under 256
	}
	return out
}

// SidesNear are four colours for the side that stand nearest to the picture's own, the best first. They are
// chosen as Android's Palette library does it: its dark, vibrant colours before the muted ones, each by its
// saturation, by a lightness near 0.26 and by its share of the picture, with weights of 0.24, 0.52 and 0.24.
func SidesNear(cover image.Image) []int {
	few := fewOf(cover)
	px := make([]color.RGBA, 0, fewW*fewH)
	for y := range fewH {
		for x := range fewW {
			px = append(px, few.RGBAAt(x, y))
		}
	}
	all := swatches(px, 16)
	most := 0
	for _, s := range all {
		most = max(most, s.n)
	}
	score := func(s swatch) float64 {
		_, sat, light := hsl(s.c)
		if light < 0.05 || light > 0.95 { // the library leaves near black and near white out
			return -1
		}
		points := 0.24*sat + 0.52*(1-math.Abs(light-0.26)) + 0.24*float64(s.n)/float64(most)
		if sat >= 0.35 && light <= 0.45 { // the library's bounds for a dark, vibrant colour
			points++
		}
		return points
	}
	slices.SortStableFunc(all, func(a, b swatch) int { return cmp.Compare(score(b), score(a)) })
	var near []int
	add := func(n int) { // unless one that looks much the same is there
		side, _ := web.SideColours(n)
		if !slices.ContainsFunc(near, func(o int) bool { other, _ := web.SideColours(o); return apart(lab(side), lab(other)) < sideStep }) {
			near = append(near, n)
		}
	}
	for _, s := range all {
		add(nearestSide(s.c))
	}
	for n := 12; len(near) < 4; n-- { // a picture of one colour: quiet ones beside it
		add(n)
	}
	return near[:4]
}

// sideStep is how far apart two colours are that the steward chooses from.
const sideStep = 12

// nearestSide is the side whose colour looks most like c, once c is as dark as a side is.
func nearestSide(c color.RGBA) int {
	hue, sat, light := hsl(c)
	want := lab(ofHSL(hue, min(sat, 0.7), min(max(light, 0.18), 0.36)))
	best, least := 1, math.Inf(1)
	for n := 1; n <= web.Sides; n++ {
		side, _ := web.SideColours(n)
		if far := apart(lab(side), want); far < least {
			best, least = n, far
		}
	}
	return best
}

func hsl(c color.RGBA) (hue, sat, light float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := max(r, g, b), min(r, g, b)
	light = (hi + lo) / 2
	if hi == lo {
		return 0, 0, light
	}
	d := hi - lo
	switch hi {
	case r:
		hue = math.Mod((g-b)/d+6, 6)
	case g:
		hue = (b-r)/d + 2
	default:
		hue = (r-g)/d + 4
	}
	return hue * 60, d / (1 - math.Abs(2*light-1)), light
}

func ofHSL(hue, sat, light float64) color.RGBA {
	a := sat * min(light, 1-light)
	part := func(n float64) uint8 {
		k := math.Mod(n+hue/30, 12)
		return uint8(math.Round(255 * (light - a*max(-1, min(k-3, 9-k, 1)))))
	}
	return color.RGBA{part(0), part(8), part(4), 255}
}

// lab is a colour in CIELAB, where distances are much as the eye has them.
func lab(c color.RGBA) [3]float64 {
	line := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	r, g, b := line(c.R), line(c.G), line(c.B)
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116
	}
	x, y, z := f((0.4124*r+0.3576*g+0.1805*b)/0.95047), f(0.2126*r+0.7152*g+0.0722*b), f((0.0193*r+0.1192*g+0.9505*b)/1.08883)
	return [3]float64{116*y - 16, 500 * (x - y), 200 * (y - z)}
}

func apart(a, b [3]float64) float64 {
	return math.Hypot(math.Hypot(a[0]-b[0], a[1]-b[1]), a[2]-b[2])
}

// Cut is the part of a cover that shows, in the shape of a cover.
func (d Dress) Cut(cover image.Rectangle) image.Rectangle {
	w, h := cover.Dx()*100/d.Closer, cover.Dy()*100/d.Closer
	x := min(max(cover.Dx()*d.X/100-w/2, 0), cover.Dx()-w)
	y := min(max(cover.Dy()*d.Y/100-h/2, 0), cover.Dy()-h)
	return image.Rect(x, y, x+w, y+h).Add(cover.Min)
}

// letterRoom is where the letters of a title may stand. The fronts on the site have several shapes, and every
// one of them shows all of it (Shown).
var letterRoom = image.Rect((CoverW-titleRoomW)/2, titleEdge, (CoverW+titleRoomW)/2, CoverH-titleEdge)

// Shown is the part of a cover that a front of that size shows. The one rule, for the dressed cover and the
// maker's own, with the strip and without it, on a phone and a laptop: the cover fills the front, and what
// stands over is cut from both sides alike. showcase.css says the same with object-fit. A picture in a frame
// alone shows whole, on a mat.
func Shown(cover image.Rectangle, front image.Point) image.Rectangle {
	size := cover.Size()
	if wide := size.X*front.Y - size.Y*front.X; wide > 0 {
		size.X = size.Y * front.X / front.Y
	} else {
		size.Y = size.X * front.Y / front.X
	}
	at := cover.Min.Add(cover.Size().Sub(size).Div(2))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

const (
	titleRoomW = 600
	titleRoomH = 270
	calm, full = 3.0, 12.0 // how busy a picture is where the dusk begins, and where it is as dark as it gets
	titleEdge  = 48        // from the end of the cover to the letters
	mostDot    = 21        // pixels in a dot of a short title
)

// Front draws the front of the box from the maker's cover.
func (d Dress) Front(cover image.Image, title string) (*image.RGBA, error) {
	out := image.NewRGBA(image.Rect(0, 0, CoverW, CoverH))
	draw.CatmullRom.Scale(out, out.Rect, cover, d.Cut(cover.Bounds()), draw.Src, nil)
	at := slices.IndexFunc(letterings, func(l struct {
		name string
		ramp ramp
	}) bool {
		return l.name == d.Letters
	})
	if at < 0 || !Lettered(title) {
		return out, nil
	}
	letters, err := newLettering()
	if err != nil {
		return nil, err
	}
	letters.heavy = 2
	t := letters.largest(words(pixelFont, title), image.Pt(titleRoomW, titleRoomH), mostDot)
	side, _ := web.SideColours(max(1, d.Side))
	dusk(out, t.H+titleEdge+96, d.Place == Foot, mix(side, ink, 0.72))
	y := letterRoom.Min.Y
	if d.Place == Foot {
		y = letterRoom.Max.Y - t.H
	}
	t.middle = titleRoomW
	t.draw(out, image.Pt(letterRoom.Min.X, y), letterings[at].ramp)
	return out, nil
}

// dusk darkens the top or the foot of the picture over so many rows, in the grains that the sky has on our
// own covers, so that a title reads on a busy picture. A calm sky stays as it is, since the letters have a
// dark edge of their own.
func dusk(to *image.RGBA, high int, foot bool, c color.RGBA) {
	const grain, steps = 4, 7
	few := fewOf(to)
	from, end := 0, high*fewH/CoverH
	if foot {
		from, end = fewH-end, fewH
	}
	most := 0.84 * min(1, max(0, (busy(few, from, end)-calm)/(full-calm)))
	for row := range high {
		y := row
		if foot {
			y = CoverH - 1 - row
		}
		part := min(1, 1.9*(1-float64(row)/float64(high)))
		for x := range CoverW {
			at := bayer[y/grain&3][x/grain&3]
			to.SetRGBA(x, y, mix(to.RGBAAt(x, y), c, most*math.Floor(part*steps+at)/steps))
		}
	}
}
