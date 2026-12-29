package gateway

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

var (
	coverRed   = color.RGBA{220, 20, 20, 255}
	coverGreen = color.RGBA{20, 200, 20, 255}
	coverBlue  = color.RGBA{30, 60, 250, 255}
	coverWhite = color.RGBA{250, 250, 250, 255}
	coverGrey  = color.RGBA{90, 90, 90, 255}
	coverSea   = color.RGBA{0, 0, 128, 255} // --navy in web/style.css
)

func coverPNG(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func coverJPEG(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// coverPlain is a picture of one colour.
func coverPlain(w, h int, c color.Color) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return m
}

// coverQuarters has a colour in each corner: red, green, blue and white, clockwise from the top left.
func coverQuarters(w, h int) *image.RGBA {
	m := coverPlain(w, h, coverRed)
	draw.Draw(m, image.Rect(w/2, 0, w, h/2), image.NewUniform(coverGreen), image.Point{}, draw.Src)
	draw.Draw(m, image.Rect(w/2, h/2, w, h), image.NewUniform(coverBlue), image.Point{}, draw.Src)
	draw.Draw(m, image.Rect(0, h/2, w/2, h), image.NewUniform(coverWhite), image.Point{}, draw.Src)
	return m
}

// coverChunk is one chunk of a PNG.
func coverChunk(kind string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data))) //nolint:gosec // the tests' chunks are under 2 MiB
	b = append(append(b, kind...), data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// coverPNGHead is a PNG that states a size and holds no picture.
func coverPNGHead(w, h uint32, depth, kind, interlaced byte) []byte {
	head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	head = append(head, depth, kind, 0, 0, interlaced)
	b := append([]byte("\x89PNG\r\n\x1a\n"), coverChunk("IHDR", head)...)
	b = append(b, coverChunk("IDAT", nil)...)
	return append(b, coverChunk("IEND", nil)...)
}

// coverSegment is one segment of a JPEG.
func coverSegment(mark byte, body []byte) []byte {
	b := binary.BigEndian.AppendUint16([]byte{0xff, mark}, uint16(len(body)+2)) //nolint:gosec // the tests' segments are under 64 KiB
	return append(b, body...)
}

// coverJPEGHead is a JPEG that states a size, with scans that hold no picture.
func coverJPEGHead(w, h uint16, sof, parts byte, scans int) []byte {
	head := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{8}, h), w)
	head = append(head, parts)
	for i := range parts {
		head = append(head, i+1, 0x11, 0)
	}
	b := append([]byte{0xff, 0xd8}, coverSegment(sof, head)...)
	for range scans {
		b = append(b, coverSegment(0xda, []byte{1, 1, 0, 0, 0, 0})...)
	}
	return append(b, 0xff, 0xd9)
}

// coverExif puts an EXIF block with one entry after a JPEG's first two bytes.
func coverExif(raw []byte, order binary.AppendByteOrder, tag, kind uint16, turn uint16) []byte {
	tiff := []byte("MM\x00*")
	if order.String() == binary.LittleEndian.String() {
		tiff = []byte("II*\x00")
	}
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 2)
	// The camera's maker first, so the reader has an entry to pass over.
	tiff = order.AppendUint32(order.AppendUint16(order.AppendUint16(tiff, 0x010f), 2), 4)
	tiff = append(tiff, "Cam\x00"...)
	tiff = order.AppendUint32(order.AppendUint16(order.AppendUint16(tiff, tag), kind), 1)
	tiff = order.AppendUint16(order.AppendUint16(tiff, turn), 0)
	tiff = order.AppendUint32(tiff, 0)
	return coverInsert(raw, coverSegment(0xe1, append([]byte("Exif\x00\x00"), tiff...)))
}

// coverInsert puts a segment after a JPEG's first two bytes.
func coverInsert(raw, segment []byte) []byte {
	return append(append(append([]byte{}, raw[:2]...), segment...), raw[2:]...)
}

// coverNoise is a picture that packs badly: each channel of each pixel is black or white by a
// fixed sequence, the same one for all three when grey is set.
func coverNoise(w, h int, grey bool) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	s := uint32(2463534242)
	next := func() uint8 {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		if s&(1<<16) == 0 {
			return 0
		}
		return 255
	}
	for i := 0; i < len(m.Pix); i += 4 {
		r, g, b := next(), next(), next()
		if grey {
			g, b = r, r
		}
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = r, g, b, 255
	}
	return m
}

// pressCover runs a picture through a press of the test's own and decodes what comes out.
func pressCover(t *testing.T, raw []byte) (image.Image, []byte, string) {
	t.Helper()
	out, ctype, err := newCoverPress().normal(raw, false)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	return openCover(t, out, ctype), out, ctype
}

// openCover decodes a finished cover and holds it to its size, its weight and its type.
func openCover(t *testing.T, out []byte, ctype string) image.Image {
	t.Helper()
	if len(out) > 150_000 {
		t.Errorf("the cover is %d bytes, over 150 KB", len(out))
	}
	read := png.Decode
	switch ctype {
	case "image/png":
	case "image/jpeg":
		read = jpeg.Decode
	default:
		t.Fatalf("type %q", ctype)
	}
	m, err := read(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("the cover is no %s: %v", ctype, err)
	}
	if m.Bounds() != image.Rect(0, 0, 720, 960) {
		t.Fatalf("the cover measures %v", m.Bounds())
	}
	return m
}

// coverSoft is what the ground around a small picture makes of a colour in it.
func coverSoft(c color.RGBA) color.RGBA {
	dim := func(v uint8) uint8 { return uint8(int(v) * 55 / 100) } //nolint:gosec // it is smaller than v
	return color.RGBA{dim(c.R), dim(c.G), dim(c.B), 255}
}

// wantPixel checks one pixel, each channel within off.
func wantPixel(t *testing.T, m image.Image, x, y int, want color.RGBA, off int) {
	t.Helper()
	got, ok := color.RGBAModel.Convert(m.At(x, y)).(color.RGBA)
	if !ok {
		t.Fatal("no RGBA")
	}
	for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
		if d > off || -d > off {
			t.Errorf("pixel %d,%d is %v, want %v within %d", x, y, got, want, off)
			return
		}
	}
}

// TestCoverPixels: a cover keeps its pixels at its own size, shrinks by averaging and is cut from the
// middle. A small one stands on a soft, darker copy of itself, and clear parts show the site's navy.
func TestCoverPixels(t *testing.T) {
	t.Parallel()

	t.Run("a picture of the right size comes out as it went in", func(t *testing.T) {
		t.Parallel()
		in := coverQuarters(720, 960)
		in.SetRGBA(0, 0, coverGrey)
		in.SetRGBA(719, 959, coverGrey)
		m, _, ctype := pressCover(t, coverPNG(t, in))
		if ctype != "image/png" {
			t.Errorf("a drawing that fits became %s", ctype)
		}
		for _, p := range []image.Point{{0, 0}, {1, 0}, {359, 479}, {360, 479}, {360, 480}, {359, 480}, {718, 959}, {719, 959}} {
			wantPixel(t, m, p.X, p.Y, in.RGBAAt(p.X, p.Y), 0)
		}
	})
	t.Run("half the size averages four pixels", func(t *testing.T) {
		t.Parallel()
		in := coverPlain(1440, 1920, color.Black)
		for i := range 1920 {
			// The top left pixel covers one white pixel in four, its neighbour two in four.
			if i%2 == 0 {
				in.Set(0, i, color.White)
			}
			in.Set(2, i, color.White)
		}
		m, _, _ := pressCover(t, coverPNG(t, in))
		wantPixel(t, m, 0, 0, color.RGBA{64, 64, 64, 255}, 0)
		wantPixel(t, m, 1, 0, color.RGBA{128, 128, 128, 255}, 0)
		wantPixel(t, m, 2, 0, color.RGBA{0, 0, 0, 255}, 0)
		wantPixel(t, m, 0, 959, color.RGBA{64, 64, 64, 255}, 0)
	})
	t.Run("two thirds of the size shares the pixel between", func(t *testing.T) {
		t.Parallel()
		in := image.NewRGBA(image.Rect(0, 0, 1080, 1440))
		for y := range 1440 {
			for x := range 1080 {
				v := []uint8{30, 90, 150}[x%3]
				in.SetRGBA(x, y, color.RGBA{v, v, v, 255})
			}
		}
		m, _, _ := pressCover(t, coverPNG(t, in))
		for _, x := range []int{0, 2, 718} {
			wantPixel(t, m, x, 500, color.RGBA{50, 50, 50, 255}, 0)
			wantPixel(t, m, x+1, 500, color.RGBA{130, 130, 130, 255}, 0)
		}
	})
	t.Run("a wide picture is cut from the middle", func(t *testing.T) {
		t.Parallel()
		in := coverPlain(2000, 960, coverRed)
		draw.Draw(in, image.Rect(640, 0, 1360, 960), image.NewUniform(coverGreen), image.Point{}, draw.Src)
		m, _, _ := pressCover(t, coverPNG(t, in))
		wantPixel(t, m, 0, 0, coverGreen, 0)
		wantPixel(t, m, 719, 959, coverGreen, 0)
	})
	t.Run("a tall picture is cut from the middle", func(t *testing.T) {
		t.Parallel()
		in := coverPlain(720, 3000, coverRed)
		draw.Draw(in, image.Rect(0, 1020, 720, 1980), image.NewUniform(coverGreen), image.Point{}, draw.Src)
		m, _, _ := pressCover(t, coverPNG(t, in))
		wantPixel(t, m, 0, 0, coverGreen, 0)
		wantPixel(t, m, 719, 959, coverGreen, 0)
	})
	t.Run("a small picture keeps its size on its own colours", func(t *testing.T) {
		t.Parallel()
		m, _, _ := pressCover(t, coverPNG(t, coverPlain(100, 50, coverRed)))
		for _, p := range []image.Point{{310, 455}, {409, 504}} {
			wantPixel(t, m, p.X, p.Y, coverRed, 0)
		}
		for _, p := range []image.Point{{0, 0}, {309, 455}, {410, 504}, {310, 454}, {409, 505}, {719, 959}} {
			wantPixel(t, m, p.X, p.Y, coverSoft(coverRed), 1)
		}
	})
	t.Run("the ground is the middle of the picture, enlarged and soft", func(t *testing.T) {
		t.Parallel()
		// Grey ends that the front has no room for, and two colours between them.
		in := coverPlain(500, 200, coverGrey)
		draw.Draw(in, image.Rect(150, 0, 350, 100), image.NewUniform(coverGreen), image.Point{}, draw.Src)
		draw.Draw(in, image.Rect(150, 100, 350, 200), image.NewUniform(coverBlue), image.Point{}, draw.Src)
		m, _, _ := pressCover(t, coverPNG(t, in))
		for _, x := range []int{0, 360, 719} {
			wantPixel(t, m, x, 0, coverSoft(coverGreen), 4)
			wantPixel(t, m, x, 959, coverSoft(coverBlue), 4)
		}
		green := func(y int) int {
			_, g, _, _ := m.At(20, y).RGBA()
			return int(g >> 8)
		}
		for y := 381; y < 579; y++ {
			if d := green(y-1) - green(y); d < -2 || d > 6 {
				t.Fatalf("the ground has an edge at %d: green falls by %d", y, d)
			}
		}
	})
	t.Run("a wide and low picture is cut at the sides and has its colours above", func(t *testing.T) {
		t.Parallel()
		m, _, _ := pressCover(t, coverPNG(t, coverPlain(1000, 100, coverRed)))
		wantPixel(t, m, 0, 430, coverRed, 0)
		wantPixel(t, m, 719, 529, coverRed, 0)
		wantPixel(t, m, 0, 429, coverSoft(coverRed), 1)
		wantPixel(t, m, 719, 530, coverSoft(coverRed), 1)
	})
	t.Run("clear parts show the navy", func(t *testing.T) {
		t.Parallel()
		in := image.NewNRGBA(image.Rect(0, 0, 720, 960))
		in.SetNRGBA(5, 5, color.NRGBA{255, 255, 255, 128})
		m, _, _ := pressCover(t, coverPNG(t, in))
		wantPixel(t, m, 0, 0, coverSea, 0)
		wantPixel(t, m, 5, 5, color.RGBA{128, 128, 192, 255}, 0)

		m, _, _ = pressCover(t, coverPNG(t, image.NewNRGBA(image.Rect(0, 0, 90, 90))))
		wantPixel(t, m, 360, 480, coverSea, 0)
		wantPixel(t, m, 0, 0, coverSoft(coverSea), 1)
	})
	t.Run("a single pixel", func(t *testing.T) {
		t.Parallel()
		m, _, _ := pressCover(t, coverPNG(t, coverPlain(1, 1, coverRed)))
		wantPixel(t, m, 359, 479, coverRed, 0)
		wantPixel(t, m, 360, 479, coverSoft(coverRed), 1)
	})
	t.Run("grey, sixteen bits and a palette", func(t *testing.T) {
		t.Parallel()
		grey := image.NewGray(image.Rect(0, 0, 720, 960))
		grey.SetGray(3, 4, color.Gray{200})
		deep := image.NewNRGBA64(image.Rect(0, 0, 720, 960))
		deep.SetNRGBA64(3, 4, color.NRGBA64{200 * 257, 200 * 257, 200 * 257, 0xffff})
		few := image.NewPaletted(image.Rect(0, 0, 720, 960), color.Palette{color.Black, color.Gray{200}})
		few.SetColorIndex(3, 4, 1)
		for _, in := range []image.Image{grey, deep, few} {
			m, _, _ := pressCover(t, coverPNG(t, in))
			wantPixel(t, m, 3, 4, color.RGBA{200, 200, 200, 255}, 0)
		}
	})
}

// TestCoverTurns: a camera saves a picture as its sensor saw it and notes the turn. The cover shows
// it upright, for each of the eight turns, in both byte orders, at a small size and a large one.
func TestCoverTurns(t *testing.T) {
	t.Parallel()
	// The corners a viewer sees, clockwise from the top left, of a stored picture whose corners
	// are red, green, blue and white: from the table of tag 0x0112 in the EXIF standard.
	const r, g, b, w = 0, 1, 2, 3
	paint := []color.RGBA{coverRed, coverGreen, coverBlue, coverWhite}
	shown := map[uint16][4]int{
		1: {r, g, b, w}, 2: {g, r, w, b}, 3: {b, w, r, g}, 4: {w, b, g, r},
		5: {r, w, b, g}, 6: {w, r, g, b}, 7: {b, g, r, w}, 8: {g, b, w, r},
	}
	small, large := coverJPEG(t, coverQuarters(96, 48)), coverJPEG(t, coverQuarters(1280, 960))
	for turn, corners := range shown {
		t.Run(fmt.Sprint(turn), func(t *testing.T) {
			t.Parallel()
			at := func(m image.Image, box image.Rectangle) {
				t.Helper()
				box = box.Inset(8)
				for i, p := range []image.Point{box.Min, {box.Max.X - 1, box.Min.Y}, {box.Max.X - 1, box.Max.Y - 1}, {box.Min.X, box.Max.Y - 1}} {
					wantPixel(t, m, p.X, p.Y, paint[corners[i]], 12)
				}
			}
			m, _, _ := pressCover(t, coverExif(large, binary.LittleEndian, 0x0112, 3, turn))
			at(m, m.Bounds())

			m, _, _ = pressCover(t, coverExif(small, binary.BigEndian, 0x0112, 3, turn))
			size := image.Pt(96, 48)
			if turn >= 5 {
				size = image.Pt(48, 96)
			}
			corner := image.Pt((720-size.X)/2, (960-size.Y)/2)
			box := image.Rectangle{corner, corner.Add(size)}
			at(m, box)
			for i, p := range []image.Point{{4, 4}, {715, 4}, {715, 955}, {4, 955}} { // the ground is turned with it
				wantPixel(t, m, p.X, p.Y, coverSoft(paint[corners[i]]), 14)
			}
		})
	}
}

// TestCoverOddExif: a note that makes no sense leaves the picture as it is stored.
func TestCoverOddExif(t *testing.T) {
	t.Parallel()
	plain := coverJPEG(t, coverQuarters(96, 48))
	exif := func(tiff string) []byte { return coverInsert(plain, coverSegment(0xe1, []byte("Exif\x00\x00"+tiff))) }
	for name, raw := range map[string][]byte{
		"no note":            plain,
		"turn 0":             coverExif(plain, binary.LittleEndian, 0x0112, 3, 0),
		"turn 9":             coverExif(plain, binary.LittleEndian, 0x0112, 3, 9),
		"another kind":       coverExif(plain, binary.LittleEndian, 0x0112, 2, 6),
		"another tag":        coverExif(plain, binary.LittleEndian, 0x0113, 3, 6),
		"empty":              exif(""),
		"no byte order":      exif("XX*\x00\x08\x00\x00\x00\x00\x00"),
		"a list far away":    exif("II*\x00\xff\xff\xff\xff\x01\x00"),
		"a list at the end":  exif("II*\x00\x09\x00\x00\x00\x01"),
		"a list cut short":   exif("II*\x00\x08\x00\x00\x00\xff\xff\x12\x01\x03\x00"),
		"a page of XMP":      coverInsert(plain, coverSegment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x/>"))),
		"the first one wins": coverExif(coverExif(plain, binary.LittleEndian, 0x0112, 3, 1), binary.LittleEndian, 0x0112, 3, 6),
	} {
		want := 1
		if name == "the first one wins" {
			want = 6
		}
		if pic, err := readCover(raw); err != nil || pic.turn != want {
			t.Errorf("%s: turn %d, %v; want %d", name, pic.turn, err, want)
		}
	}
}

// TestCoverRefusals: what the gateway will not open is refused by its reason while another picture
// holds the press, so the answer comes before any decoding.
func TestCoverRefusals(t *testing.T) {
	t.Parallel()
	held := newCoverPress()
	held.wait = time.Millisecond
	held.slot <- struct{}{}

	photo, drawing := coverJPEG(t, coverQuarters(96, 48)), coverPNG(t, coverQuarters(96, 48))
	var moving bytes.Buffer
	if err := gif.Encode(&moving, coverQuarters(9, 9), nil); err != nil {
		t.Fatal(err)
	}
	// A PNG of exactly 2 MiB: a chunk of zeros fills it.
	end := len(drawing) - 12
	fill := coverChunk("teSt", make([]byte, 2<<20-len(drawing)-12))
	full := append(append(append([]byte{}, drawing[:end]...), fill...), drawing[end:]...)

	for _, tt := range []struct {
		name string
		raw  []byte
		want error
	}{
		{"a small PNG", drawing, errCoverBusy},
		{"a small JPEG", photo, errCoverBusy},
		{"2 MiB", full, errCoverBusy},
		{"a byte over 2 MiB", append(full, 0), errCoverSize},
		{"empty", nil, errCoverType},
		{"a GIF", moving.Bytes(), errCoverType},
		{"a WebP", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), errCoverType},
		{"an SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), errCoverType},
		{"a page", []byte("<!doctype html>"), errCoverType},
		{"half a PNG", drawing[:len(drawing)/2], errCoverUnread},
		{"a PNG without its end", drawing[:len(drawing)-1], errCoverUnread},
		{"half a JPEG", photo[:len(photo)/2], errCoverUnread},
		{"a JPEG without its end", photo[:len(photo)-1], errCoverUnread},
		{"the first bytes of a PNG", drawing[:8], errCoverUnread},
		{"the first bytes of a JPEG", photo[:3], errCoverUnread},
		{"a PNG of 24 megapixels", coverPNGHead(6000, 4000, 8, 2, 0), errCoverBusy},
		{"a PNG just over", coverPNGHead(6001, 4000, 8, 2, 0), errCoverPixels},
		{"a PNG far over", coverPNGHead(1<<20, 1<<20, 8, 2, 0), errCoverPixels},
		{"a PNG with no width", coverPNGHead(0, 4000, 8, 2, 0), errCoverUnread},
		{"a JPEG of 24 megapixels", coverJPEGHead(6000, 4000, 0xc0, 3, 1), errCoverBusy},
		{"a JPEG just over", coverJPEGHead(6001, 4000, 0xc0, 3, 1), errCoverPixels},
		{"a JPEG with no height", coverJPEGHead(6000, 0, 0xc0, 3, 1), errCoverUnread},
		{"a progressive JPEG of 24 megapixels", coverJPEGHead(6000, 4000, 0xc2, 3, 10), errCoverBusy},
		{"one with four inks", coverJPEGHead(6000, 4000, 0xc2, 4, 10), errCoverUnread},
		{"a JPEG in 64 scans", coverJPEGHead(100, 100, 0xc2, 3, 64), errCoverBusy},
		{"a JPEG in 65 scans", coverJPEGHead(100, 100, 0xc2, 3, 65), errCoverUnread},
	} {
		out, ctype, err := held.normal(tt.raw, false)
		if !errors.Is(err, tt.want) || out != nil || ctype != "" {
			t.Errorf("%s: %d bytes of %q, %v; want %v", tt.name, len(out), ctype, err, tt.want)
		}
	}

	// Damage inside a whole file shows when it is decoded.
	for name, raw := range map[string][]byte{"PNG": coverPNGHead(10, 10, 8, 2, 0), "JPEG": coverJPEGHead(10, 10, 0xc0, 3, 1)} {
		if _, _, err := newCoverPress().normal(raw, false); !errors.Is(err, errCoverUnread) {
			t.Errorf("a damaged %s: %v", name, err)
		}
	}
}

// TestCoverMemory: a picture of any kind that passes takes at most 400 MiB while it is decoded.
func TestCoverMemory(t *testing.T) {
	t.Parallel()
	const px = 24_000_000
	for _, tt := range []struct {
		name string
		raw  []byte
		want int
	}{
		{"a PNG", coverPNGHead(6000, 4000, 8, 6, 0), 4 * px},
		{"a PNG in passes", coverPNGHead(6000, 4000, 8, 6, 1), 8 * px},
		{"a deep PNG", coverPNGHead(6000, 4000, 16, 6, 0), 8 * px},
		{"a deep PNG in passes", coverPNGHead(6000, 4000, 16, 6, 1), 16 * px},
		{"a JPEG", coverJPEGHead(6000, 4000, 0xc0, 3, 1), 3 * px},
		{"a grey JPEG", coverJPEGHead(6000, 4000, 0xc0, 1, 1), px},
		{"a progressive JPEG", coverJPEGHead(6000, 4000, 0xc2, 3, 1), 15 * px},
		{"four inks", coverJPEGHead(6000, 4000, 0xc0, 4, 1), 8 * px},
	} {
		p, err := readCover(tt.raw)
		if err != nil || p.memory != tt.want {
			t.Errorf("%s: %d bytes, %v; want %d", tt.name, p.memory, err, tt.want)
		}
		if tt.want > maxCoverMemory {
			t.Errorf("%s: over the limit", tt.name)
		}
	}
}

// TestCoverWeight: the picture that packs worst still comes out under 150 KB, as a JPEG.
func TestCoverWeight(t *testing.T) {
	t.Parallel()
	for name, grey := range map[string]bool{"colours": false, "black and white": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw := coverPNG(t, coverNoise(720, 960, grey))
			if _, out, ctype := pressCover(t, raw); ctype != "image/jpeg" {
				t.Errorf("%d bytes of %s", len(out), ctype)
			}
		})
	}
}

// TestCoverHoldsNoMetadata: words hidden in the maker's file stay out of the one served.
func TestCoverHoldsNoMetadata(t *testing.T) {
	t.Parallel()
	const place = "49.2827N 123.1207W"
	photo := coverJPEG(t, coverQuarters(96, 48))
	photo = coverInsert(photo, coverSegment(0xfe, []byte(place)))
	photo = coverInsert(photo, coverSegment(0xe1, []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x00\x00"+place)))
	drawing := coverPNG(t, coverQuarters(96, 48))
	end := len(drawing) - 12
	drawing = append(append(append([]byte{}, drawing[:end]...), coverChunk("tEXt", []byte("Place\x00"+place))...), drawing[end:]...)
	drawing = append(drawing, place...)

	_, out, ctype := pressCover(t, photo)
	if ctype != "image/jpeg" || bytes.Contains(out, []byte(place)) || bytes.Contains(out, []byte("Exif")) {
		t.Errorf("the photo became %s and may hold its hidden words", ctype)
	}
	_, out, ctype = pressCover(t, drawing)
	if ctype != "image/png" || bytes.Contains(out, []byte(place)) {
		t.Fatalf("the drawing became %s and may hold its hidden words", ctype)
	}
	var kinds []string
	for i := 8; i < len(out); i += 12 + int(binary.BigEndian.Uint32(out[i:])) {
		kinds = append(kinds, string(out[i+4:i+8]))
	}
	if got := strings.Join(slices.Compact(kinds), " "); got != "IHDR IDAT IEND" {
		t.Errorf("the PNG holds the chunks %s", got)
	}
}

// The tests run side by side and share the gateway's one press. On a busy computer a turn there can come
// after its five seconds, so in the tests it waits as long as it takes. TestCoverPress has a press of its
// own for the five.
func init() { coverDesk.wait = time.Hour }

// TestCoverPress: one picture is decoded at a time. The next waits up to five seconds, and then the
// answer is that the gateway is busy.
func TestCoverPress(t *testing.T) {
	t.Parallel()
	raw := coverPNG(t, coverPlain(10, 10, coverRed))
	synctest.Test(t, func(t *testing.T) {
		p := newCoverPress()
		p.slot <- struct{}{}
		time.AfterFunc(4900*time.Millisecond, func() { <-p.slot })
		if _, _, err := p.normal(raw, false); err != nil {
			t.Errorf("a turn that came after 4.9 s: %v", err)
		}
		if len(p.slot) != 0 {
			t.Fatal("the press was left taken")
		}

		p.slot <- struct{}{}
		start := time.Now()
		if _, _, err := p.normal(raw, false); !errors.Is(err, errCoverBusy) {
			t.Errorf("a press held for good: %v", err)
		}
		if d := time.Since(start); d != 5*time.Second {
			t.Errorf("waited %v", d)
		}
		<-p.slot

		if _, _, err := p.normal(coverPNGHead(10, 10, 8, 2, 0), false); !errors.Is(err, errCoverUnread) {
			t.Errorf("a damaged picture: %v", err)
		}
		if len(p.slot) != 0 {
			t.Error("a damaged picture left the press taken")
		}
	})

	if p := newCoverPress(); cap(p.slot) != 1 || cap(coverDesk.slot) != 1 || p.wait != 5*time.Second {
		t.Errorf("a press takes %d at a time and waits %v", cap(p.slot), p.wait)
	}
	out, ctype, err := normalCover(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	wantPixel(t, openCover(t, out, ctype), 360, 480, coverRed, 0)
}

// FuzzNormalCover: whatever bytes a maker sends, the answer is a cover of the fixed size and weight
// or one of the refusals.
//
//	go test ./internal/gateway/ -run '^$' -fuzz FuzzNormalCover -fuzztime 20s
func FuzzNormalCover(f *testing.F) {
	photo, drawing := coverJPEG(f, coverQuarters(24, 16)), coverPNG(f, coverQuarters(24, 16))
	for _, b := range [][]byte{
		nil, photo, drawing, photo[:len(photo)/2], drawing[:len(drawing)/2],
		coverExif(photo, binary.LittleEndian, 0x0112, 3, 6), coverExif(photo, binary.BigEndian, 0x0112, 3, 7),
		coverInsert(photo, coverSegment(0xe1, []byte("Exif\x00\x00II*\x00\xff\xff\xff\xff"))),
		coverJPEGHead(16, 16, 0xc2, 3, 3), coverJPEGHead(16, 16, 0xc0, 4, 1), coverPNGHead(16, 16, 16, 6, 1),
		{0xff, 0xd8, 0xff}, {0xff, 0xd8, 0xff, 0xe1, 0, 0}, {0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff},
	} {
		f.Add(b)
	}
	press := newCoverPress()
	f.Fuzz(func(t *testing.T, raw []byte) {
		if p, err := readCover(raw); err == nil && p.memory > 4<<20 {
			t.Skip("a large picture takes the fuzzer's time and the same path")
		}
		out, ctype, err := press.normal(raw, false)
		if err == nil {
			openCover(t, out, ctype)
			return
		}
		if out != nil || ctype != "" {
			t.Errorf("a refusal with %d bytes of %q", len(out), ctype)
		}
		for _, known := range []error{errCoverSize, errCoverType, errCoverPixels, errCoverUnread, errCoverBusy} {
			if errors.Is(err, known) {
				return
			}
		}
		t.Errorf("an unknown refusal: %v", err)
	})
}
