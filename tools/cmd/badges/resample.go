package main

import (
	"image"
	"image/color"
	"math"
)

// lanczosA is the Lanczos filter's reach in source pixels at a scale of 1; it is wider when the
// image shrinks.
const lanczosA = 3

// one is 1.0 in the filter's fixed-point weights.
const one = 1 << 16

// tap is one source pixel's weight toward a destination pixel.
type tap struct {
	from    int
	weights []int64
}

// resample scales m to w×h with a Lanczos filter, the whole image stretched to the new size. Colour
// is averaged weighted by alpha, so a part-clear edge keeps its colour. The weights are fixed-point
// integers and every sum is an integer, so the same input gives the same bytes on every machine.
func resample(m *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := m.Rect.Dx(), m.Rect.Dy()
	xs, ys := taps(sw, w), taps(sh, h)
	// Premultiply: each pixel is (r*a, g*a, b*a, a) in four planes.
	type px [4]int64
	src := make([]px, sw*sh)
	for y := range sh {
		for x := range sw {
			c := m.NRGBAAt(m.Rect.Min.X+x, m.Rect.Min.Y+y)
			a := int64(c.A)
			src[y*sw+x] = px{int64(c.R) * a, int64(c.G) * a, int64(c.B) * a, a}
		}
	}
	// Across, then down. The first pass leaves values scaled by one.
	mid := make([]px, w*sh)
	for y := range sh {
		for x := range w {
			var sum px
			for i, wt := range xs[x].weights {
				p := src[y*sw+xs[x].from+i]
				for k := range sum {
					sum[k] += wt * p[k]
				}
			}
			mid[y*w+x] = sum
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			var sum px
			for i, wt := range ys[y].weights {
				p := mid[(ys[y].from+i)*w+x]
				for k := range sum {
					sum[k] += wt * p[k]
				}
			}
			// sum[3] is alpha scaled by one*one; the colours are alpha-weighted at the same scale.
			a := roundDiv(sum[3], one*one)
			if a <= 0 || sum[3] <= 0 {
				continue
			}
			ch := func(v int64) uint8 { return clamp(roundDiv(v, sum[3])) }
			out.SetNRGBA(x, y, color.NRGBA{ch(sum[0]), ch(sum[1]), ch(sum[2]), clamp(a)})
		}
	}
	return out
}

// taps are the weights of the source pixels each of n destination pixels takes from a row of src
// pixels, each set summing to one. Source pixels past the ends take the end pixel's place.
func taps(src, dst int) []tap {
	ratio := float64(src) / float64(dst)
	reach := lanczosA * math.Max(ratio, 1)
	out := make([]tap, dst)
	for d := range dst {
		centre := (float64(d) + 0.5) * ratio
		from, to := int(math.Floor(centre-reach)), int(math.Ceil(centre+reach))
		raw := make([]float64, 0, to-from+1)
		var total float64
		for s := from; s <= to; s++ {
			wt := lanczos((float64(s) + 0.5 - centre) / math.Max(ratio, 1))
			raw = append(raw, wt)
			total += wt
		}
		ws := make([]int64, len(raw))
		var sum int64
		for i, wt := range raw {
			ws[i] = int64(math.Round(wt / total * one))
			sum += ws[i]
		}
		// Fold the taps off the ends of the row onto its end pixels, then make the set sum to one
		// by adjusting the heaviest.
		lo, hi := max(from, 0), min(to, src-1)
		folded := make([]int64, hi-lo+1)
		for i, wt := range ws {
			s := min(max(from+i, 0), src-1)
			folded[s-lo] += wt
		}
		heavy := 0
		for i, wt := range folded {
			if wt > folded[heavy] {
				heavy = i
			}
		}
		folded[heavy] += one - sum
		out[d] = tap{from: lo, weights: folded}
	}
	return out
}

func lanczos(t float64) float64 {
	if t == 0 {
		return 1
	}
	if math.Abs(t) >= lanczosA {
		return 0
	}
	pt := math.Pi * t
	return lanczosA * math.Sin(pt) * math.Sin(pt/lanczosA) / (pt * pt)
}

func roundDiv(a, b int64) int64 {
	if a < 0 {
		return -((-a + b/2) / b)
	}
	return (a + b/2) / b
}

func clamp(v int64) uint8 {
	return uint8(min(max(v, 0), 255))
}
