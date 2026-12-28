package gateway

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"runtime/debug"
	"time"
)

const (
	coverW, coverH = 720, 960
	maxCoverFile   = 2 << 20
	maxCoverPixels = 24_000_000
	maxCoverMemory = 400 << 20 // while decoding: the server has 2 GiB for everything
	maxCoverScans  = 64        // each scan of a JPEG is a pass over the whole picture; cameras and editors use about ten
	maxCoverOut    = 150_000
	coverWait      = 5 * time.Second
)

// The refusals. Their text is for the maker.
var (
	errCoverSize   = errors.New("the picture is over 2 MiB: save a smaller one")
	errCoverType   = errors.New("the picture must be a PNG or a JPEG")
	errCoverPixels = errors.New("the picture has more than 24 megapixels: save a smaller one")
	errCoverUnread = errors.New("the picture is cut short, damaged or saved in a way that the gateway cannot open: save it again as a plain PNG or JPEG")
	errCoverBusy   = errors.New("the gateway is busy with other pictures: try again in a moment")
)

// coverNavy is --navy in web/style.css, where a small or clear picture leaves room.
var coverNavy = color.RGBA{B: 128, A: 255}

// coverPress makes covers one at a time, since a decoded picture can take a fifth of the server's
// memory.
type coverPress struct {
	slot chan struct{}
	wait time.Duration
}

// coverDesk is the gateway's one press.
var coverDesk = newCoverPress()

func newCoverPress() *coverPress {
	return &coverPress{slot: make(chan struct{}, 1), wait: coverWait}
}

// normalCover turns the picture a maker sent into the one the gateway serves: 720x960, upright, at
// most 150 KB, a PNG or a JPEG that holds the pixels alone. The error is one of the refusals above.
func normalCover(raw []byte) (out []byte, ctype string, err error) {
	return coverDesk.normal(raw)
}

func (p *coverPress) normal(raw []byte) (out []byte, ctype string, err error) {
	pic, err := readCover(raw)
	if err != nil {
		return nil, "", err
	}
	late := time.NewTimer(p.wait)
	defer late.Stop()
	select {
	case p.slot <- struct{}{}:
	case <-late.C:
		return nil, "", errCoverBusy
	}
	defer func() { <-p.slot }()

	m, err := pic.draw(raw)
	if pic.memory > 32<<20 {
		// The decoded picture is garbage now. Hand it back before the next one is decoded.
		debug.FreeOSMemory()
	}
	if err != nil {
		return nil, "", err
	}
	return encodeCover(m, pic.png)
}

// coverPicture is what a file says about its picture before it is decoded.
type coverPicture struct {
	png    bool
	turn   int // EXIF orientation, 1 to 8
	memory int // the most bytes that decoding takes
}

// readCover judges a file by its content: its type, its end, its size in pixels and the memory it
// takes to decode. It decodes none of the picture.
func readCover(raw []byte) (coverPicture, error) {
	if len(raw) > maxCoverFile {
		return coverPicture{}, errCoverSize
	}
	pic := coverPicture{turn: 1}
	config := jpeg.DecodeConfig
	var marks jpegMarks
	switch {
	case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
		if !wholePNG(raw) {
			return coverPicture{}, errCoverUnread
		}
		pic.png, config = true, png.DecodeConfig
	case bytes.HasPrefix(raw, []byte("\xff\xd8\xff")):
		marks = readJPEGMarks(raw)
		if !marks.whole || marks.scans > maxCoverScans {
			return coverPicture{}, errCoverUnread
		}
		pic.turn = marks.turn
	default:
		return coverPicture{}, errCoverType
	}
	c, err := config(bytes.NewReader(raw))
	if err != nil || c.Width < 1 || c.Height < 1 {
		return coverPicture{}, errCoverUnread
	}
	if c.Width > maxCoverPixels/c.Height {
		return coverPicture{}, errCoverPixels
	}

	// The bytes a pixel takes in image/png and image/jpeg, at the most.
	var each int
	if pic.png {
		each = 4
		switch c.ColorModel {
		case color.Gray16Model, color.RGBA64Model, color.NRGBA64Model:
			each = 8
		}
		if raw[28] != 0 { // IHDR's last byte: interlaced, where each pass has an image of its own
			each *= 2
		}
	} else {
		each = 3
		switch c.ColorModel {
		case color.GrayModel:
			each = 1
		case color.CMYKModel:
			each = 4
		}
		if marks.progressive { // an int32 for each value until the last scan
			each *= 5
		}
		if c.ColorModel == color.CMYKModel || c.ColorModel == color.RGBAModel { // a second image
			each += 4
		}
	}
	pic.memory = c.Width * c.Height * each
	if pic.memory > maxCoverMemory {
		return coverPicture{}, errCoverUnread
	}
	return pic, nil
}

// wholePNG follows a PNG's chunks to its end.
func wholePNG(raw []byte) bool {
	for i := 8; i+12 <= len(raw); {
		n := int64(binary.BigEndian.Uint32(raw[i:]))
		if n > int64(len(raw)-i-12) {
			return false
		}
		if string(raw[i+4:i+8]) == "IEND" {
			return true
		}
		i += 12 + int(n)
	}
	return false
}

type jpegMarks struct {
	whole, progressive bool
	scans, turn        int
}

// readJPEGMarks follows a JPEG's markers to its end, the way image/jpeg does: bytes between the
// segments are passed over.
func readJPEGMarks(raw []byte) jpegMarks {
	var m jpegMarks
	for i := 2; i+1 < len(raw); {
		mark := raw[i+1]
		switch {
		case raw[i] != 0xff, mark == 0xff:
			i++
			continue
		case mark == 0, 0xd0 <= mark && mark <= 0xd7: // a plain 0xff in a scan, and restarts
			i += 2
			continue
		case mark == 0xd9: // the end
			m.whole = true
			m.turn = max(m.turn, 1)
			return m
		}
		if i+4 > len(raw) {
			break
		}
		next := i + 2 + int(binary.BigEndian.Uint16(raw[i+2:]))
		if next < i+4 || next > len(raw) {
			break
		}
		switch mark {
		case 0xc2:
			m.progressive = true
		case 0xda:
			m.scans++
		case 0xe1:
			if exif, ok := bytes.CutPrefix(raw[i+4:next], []byte("Exif\x00\x00")); ok && m.turn == 0 {
				m.turn = exifTurn(exif)
			}
		}
		i = next
	}
	return m
}

// exifTurn reads the orientation, tag 0x0112, from the first list of an EXIF block. A block that
// has none, or one that makes no sense, counts as upright.
func exifTurn(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 1
	}
	at := int64(order.Uint32(tiff[4:]))
	if at > int64(len(tiff)-2) {
		return 1
	}
	list := tiff[at+2:]
	for range order.Uint16(tiff[at:]) {
		if len(list) < 12 {
			return 1
		}
		if order.Uint16(list) == 0x0112 {
			const short = 3
			turn := int(order.Uint16(list[8:]))
			if order.Uint16(list[2:]) != short || order.Uint32(list[4:]) != 1 || turn < 1 || turn > 8 {
				return 1
			}
			return turn
		}
		list = list[12:]
	}
	return 1
}

// draw decodes the picture and draws the cover: scaled down to fill 720x960 and cut from the
// middle. A side that is too short stays as it is, with navy around it.
func (pic coverPicture) draw(raw []byte) (*image.RGBA, error) {
	decode := jpeg.Decode
	if pic.png {
		decode = png.Decode
	}
	decoded, err := decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errCoverUnread
	}
	m, ok := decoded.(image.RGBA64Image)
	if !ok {
		return nil, errCoverUnread
	}

	// Cut and shrink the picture as it is stored, then turn the small one.
	w, h := coverW, coverH
	if pic.turn >= 5 {
		w, h = h, w
	}
	size := m.Bounds().Size()
	cut := image.Pt(min(size.X, w), min(size.Y, h))
	small := cut
	if size.X >= w && size.Y >= h {
		small = image.Pt(w, h)
		if size.X*h > size.Y*w {
			cut = image.Pt((size.Y*w+h/2)/h, size.Y)
		} else {
			cut = image.Pt(size.X, (size.X*h+w/2)/w)
		}
	}
	from := m.Bounds().Min.Add(size.Sub(cut).Div(2))
	stored := shrink(m, image.Rectangle{Min: from, Max: from.Add(cut)}, small)

	out := image.NewRGBA(image.Rect(0, 0, coverW, coverH))
	draw.Draw(out, out.Rect, image.NewUniform(coverNavy), image.Point{}, draw.Src)
	upright := small
	if pic.turn >= 5 {
		upright = image.Pt(small.Y, small.X)
	}
	corner := out.Rect.Size().Sub(upright).Div(2)
	for y := range small.Y {
		for x := range small.X {
			p := corner.Add(turned(pic.turn, x, y, small))
			out.SetRGBA(p.X, p.Y, stored.RGBAAt(x, y))
		}
	}
	return out, nil
}

// turned is where a stored pixel of a picture of this size belongs in the upright one, for an EXIF
// orientation of 1 to 8.
func turned(turn, x, y int, size image.Point) image.Point {
	right, bottom := size.X-1-x, size.Y-1-y
	switch turn {
	case 2:
		return image.Pt(right, y)
	case 3:
		return image.Pt(right, bottom)
	case 4:
		return image.Pt(x, bottom)
	case 5:
		return image.Pt(y, x)
	case 6:
		return image.Pt(bottom, x)
	case 7:
		return image.Pt(bottom, right)
	case 8:
		return image.Pt(y, right)
	}
	return image.Pt(x, y)
}

// shrink scales the part of m inside cut to a size no larger than it, over navy. Each new pixel is
// the average of the ones it covers, each weighted by the share that is covered. The sums are whole
// numbers: a source pixel is size wide and a new one is cut wide, on one common scale. It holds two
// rows of sums beside the result.
func shrink(m image.RGBA64Image, cut image.Rectangle, size image.Point) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: size})
	across, down := cut.Dx(), cut.Dy()
	full := int64(across) * int64(down) * 0xffff
	row, sum := make([][3]int64, size.X), make([][3]int64, size.X)
	const navy = int64(128 * 0x101)

	outY, roomY := 0, down
	for y := range down {
		clear(row)
		outX, roomX := 0, across
		for x := range across {
			c := m.RGBA64At(cut.Min.X+x, cut.Min.Y+y) // the colours are already weighted by alpha
			r, g, b := int64(c.R), int64(c.G), int64(c.B)+navy*int64(0xffff-c.A)/0xffff
			for left := size.X; left > 0; {
				part := min(left, roomX)
				px := &row[outX]
				px[0] += r * int64(part)
				px[1] += g * int64(part)
				px[2] += b * int64(part)
				left -= part
				if roomX -= part; roomX == 0 {
					outX, roomX = outX+1, across
				}
			}
		}
		for left := size.Y; left > 0; {
			part := min(left, roomY)
			for x := range row {
				for i := range row[x] {
					sum[x][i] += row[x][i] * int64(part)
				}
			}
			left -= part
			if roomY -= part; roomY > 0 {
				continue
			}
			level := func(v int64) uint8 { return uint8(max(0, min((v*255+full/2)/full, 255))) }
			for x, v := range sum {
				out.SetRGBA(x, outY, color.RGBA{R: level(v[0]), G: level(v[1]), B: level(v[2]), A: 255})
			}
			clear(sum)
			outY, roomY = outY+1, down
		}
	}
	return out
}

// encodeCover writes the cover. A drawing sent as a PNG keeps its sharp edges when it fits as one.
// The rest become a JPEG at the best quality that fits, and a picture too busy for that is drawn in
// larger dots. In dots of eight every block of the JPEG is flat, so that one fits for certain.
func encodeCover(m *image.RGBA, asPNG bool) (out []byte, ctype string, err error) {
	var b bytes.Buffer
	if asPNG {
		if err := png.Encode(&b, m); err != nil {
			return nil, "", err
		}
		if b.Len() <= maxCoverOut {
			return b.Bytes(), "image/png", nil
		}
	}
	for _, dot := range []int{1, 2, 4, 8} {
		dotted := inDots(m, dot)
		for _, q := range []int{90, 75, 60, 45, 30} {
			b.Reset()
			if err := jpeg.Encode(&b, dotted, &jpeg.Options{Quality: q}); err != nil {
				return nil, "", err
			}
			if b.Len() <= maxCoverOut {
				return b.Bytes(), "image/jpeg", nil
			}
		}
	}
	return nil, "", errCoverUnread
}

// inDots draws a cover in squares of the average colour, dot pixels wide.
func inDots(m *image.RGBA, dot int) *image.RGBA {
	if dot == 1 {
		return m
	}
	few := shrink(m, m.Rect, m.Rect.Size().Div(dot))
	out := image.NewRGBA(m.Rect)
	for y := range m.Rect.Dy() {
		for x := range m.Rect.Dx() {
			out.SetRGBA(x, y, few.RGBAAt(x/dot, y/dot))
		}
	}
	return out
}
