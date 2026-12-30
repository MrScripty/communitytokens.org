package gateway

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"unicode/utf8"
)

const (
	wavHeaderLimit  = 4096 // bytes of binary audio buffered in memory solely to parse RIFF/WAVE headers
	maxAudioSeconds = 7200 // 2-hour plausibility ceiling for audio duration
)

// requestMedia holds factual, non-content metadata extracted from an incoming request
// before relaying. It never stores prompts, speech text, or audio bytes.
type requestMedia struct {
	path     string
	runes    int       // UTF-8 rune count of "input" on /v1/audio/speech
	audioSec float64   // WAV duration parsed from uploaded "file" on /v1/audio/transcriptions
	judged   judged    // whether a chat was judged to think
	stamp    cardStamp // and what the card then said of its model
}

func extractRequestMedia(path, contentType string, body []byte) requestMedia {
	rm := requestMedia{path: path}
	switch path {
	case pathAudioSpeech:
		rm.runes = requestSpeechRunes(body)
	case pathAudioTranscriptions:
		if sec, ok := multipartAudioWAVSeconds(contentType, body); ok {
			rm.audioSec = sec
		}
	}
	return rm
}

// imageKeys counts the "b64_json" keys of an image answer that hold an image as it streams, so an
// answer past the meter's buffer, or a stream, still gives the number of images it delivered.
// Base64 holds no quote character, so the quoted name appears only as a key or as a short string
// value, and the colon after it tells the key. A key counts when its value is a string with at
// least one byte: null, an empty string or any other value delivered no image. On a stream, a line
// that names a partial image adds none: it previews an image the stream delivers later. State
// carries across frames, so a key cut between two frames counts once.
type imageKeys struct {
	key         int  // bytes of imageKeyName matched so far
	after       int  // how far past a matched imageKeyName the value has come: afterNone to afterQuote
	partial     int  // bytes of partialImageName matched so far
	linePartial bool // the current stream line names a partial image
	line        int  // images on the current stream line, or in the whole answer when it is not a stream
	n           int  // images on finished stream lines that name no partial image
}

const (
	imageKeyName     = `"b64_json"`
	partialImageName = "partial_image" // image_generation.partial_image and partial_image_index
)

// The steps from a matched imageKeyName to the first byte of its string value.
const (
	afterNone  = iota
	afterKey   // imageKeyName matched; a colon makes it a key
	afterColon // the key's colon; a quote opens a string value
	afterQuote // the value's opening quote; any byte but a closing quote makes it an image
)

// nextAfter is the step after c when the step is at and wants want: the next step on want, the
// same step on JSON whitespace, and afterNone on any other byte.
func nextAfter(at int, c, want byte) int {
	switch c {
	case want:
		return at + 1
	case ' ', '\t', '\r', '\n': // a stream's line end clears the step in feed
		return at
	}
	return afterNone
}

// nextMatch advances a match of pat by c. On a mismatch it restarts at pat[0], which is exact for
// the two names matched here: neither repeats its first byte except as its last.
func nextMatch(pat string, i int, c byte) int {
	if c == pat[i] {
		return i + 1
	}
	if c == pat[0] {
		return 1
	}
	return 0
}

func (k *imageKeys) feed(b []byte, sse bool) {
	for i := 0; i < len(b); i++ {
		if k.key == 0 && k.partial == 0 && k.after == afterNone {
			// While idle, only a byte that starts a name, or a stream's line end, changes the
			// state: jump to the next one, past the base64 that makes up most of an image answer.
			j := nextStart(b[i:], sse)
			if j < 0 {
				return
			}
			i += j
		}
		c := b[i]
		switch k.after {
		case afterKey:
			k.after = nextAfter(afterKey, c, ':')
		case afterColon:
			k.after = nextAfter(afterColon, c, '"')
		case afterQuote:
			if c != '"' {
				k.line++
			}
			k.after = afterNone
		}
		if k.key = nextMatch(imageKeyName, k.key, c); k.key == len(imageKeyName) {
			k.key, k.after = 0, afterKey
		}
		if !sse {
			continue
		}
		if k.partial = nextMatch(partialImageName, k.partial, c); k.partial == len(partialImageName) {
			k.partial, k.linePartial = 0, true
		}
		if c == '\n' {
			if !k.linePartial {
				k.n += k.line
			}
			k.line, k.linePartial, k.key, k.partial, k.after = 0, false, 0, 0, afterNone
		}
	}
}

// nextStart is the index in b of the next byte that starts imageKeyName, or on a stream also
// partialImageName or a line end; -1 when there is none. It searches up to the next 'p' first, so
// the work stays in proportion to the bytes it passes.
func nextStart(b []byte, sse bool) int {
	if !sse {
		return bytes.IndexByte(b, imageKeyName[0])
	}
	w := b
	p := bytes.IndexByte(b, partialImageName[0])
	if p >= 0 {
		w = b[:p]
	}
	first := p
	for _, c := range []byte{imageKeyName[0], '\n'} {
		if j := bytes.IndexByte(w, c); j >= 0 && (first < 0 || j < first) {
			first = j
		}
	}
	return first
}

// count is the number of images the answer delivered as far as it was read.
func (k *imageKeys) count() int {
	if k.linePartial {
		return k.n
	}
	return k.n + k.line
}

// deliveredImages counts the items of a buffered JSON image answer's data array that hold an
// image: a non-empty b64_json or url string. An empty object, an error item, a null image or an
// item that is no object delivered no image.
func deliveredImages(body []byte) int {
	var v struct {
		Data []json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &v) != nil {
		return 0
	}
	n := 0
	for _, raw := range v.Data {
		var item struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		}
		if json.Unmarshal(raw, &item) == nil && (item.B64JSON != "" || item.URL != "") {
			n++
		}
	}
	return n
}

func requestSpeechRunes(body []byte) int {
	var v struct {
		Input string `json:"input"`
	}
	if json.Unmarshal(body, &v) != nil {
		return 0
	}
	n := utf8.RuneCountInString(v.Input)
	if n < 0 {
		return 0
	}
	if n > MaxBody {
		return MaxBody
	}
	return n
}

// multipartAudioWAVSeconds inspects the uploaded "file" part of a multipart transcription request
// and returns its exact WAV duration in seconds when the upload is a valid RIFF/WAVE container.
func multipartAudioWAVSeconds(contentType string, body []byte) (float64, bool) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
		return 0, false
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return 0, false
		}
		if err != nil {
			return 0, false
		}
		if p.FormName() != "file" {
			_ = p.Close()
			continue
		}
		head, err := io.ReadAll(io.LimitReader(p, wavHeaderLimit))
		if err != nil {
			_ = p.Close()
			return 0, false
		}
		rest, err := io.Copy(io.Discard, p)
		_ = p.Close()
		if err != nil {
			return 0, false
		}
		return wavDurationSeconds(head, int64(len(head))+rest)
	}
}

// wavDurationSeconds parses a RIFF/WAVE header (head) and returns the audio duration in seconds.
// Only PCM (format 1) and IEEE float (format 3) give one: their byte rate is derived from
// channels, sample rate and bits per sample, and a header byte rate that differs is refused.
// Every other format tag gives none. When totalBytes > 0, dataSize is bounded by
// totalBytes - dataOffset, so the duration is at most the delivered bytes at the declared rate.
// A header can still declare a lower rate than its audio holds, down to 4,000 bytes per second
// (8-bit mono at 4 kHz), so the result is bounded by the bytes delivered and maxAudioSeconds.
func wavDurationSeconds(head []byte, totalBytes int64) (float64, bool) {
	if len(head) < 12 || string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0, false
	}
	var (
		byteRate   uint64
		haveFmt    bool
		haveData   bool
		dataOffset int64
		dataSize   int64
	)
	for pos := 12; pos+8 <= len(head); {
		id := string(head[pos : pos+4])
		sz := binary.LittleEndian.Uint32(head[pos+4 : pos+8])
		dataStart := pos + 8
		switch id {
		case "fmt ":
			if sz < 16 || dataStart+16 > len(head) {
				return 0, false
			}
			audioFmt := binary.LittleEndian.Uint16(head[dataStart : dataStart+2])
			ch := uint64(binary.LittleEndian.Uint16(head[dataStart+2 : dataStart+4]))
			sr := uint64(binary.LittleEndian.Uint32(head[dataStart+4 : dataStart+8]))
			hdrRate := uint64(binary.LittleEndian.Uint32(head[dataStart+8 : dataStart+12]))
			bps := uint64(binary.LittleEndian.Uint16(head[dataStart+14 : dataStart+16]))
			switch audioFmt {
			case 1, 3: // PCM or IEEE float
				if ch < 1 || ch > 16 || sr < 4000 || sr > 384000 {
					return 0, false
				}
				validBPS := (audioFmt == 1 && (bps == 8 || bps == 16 || bps == 24 || bps == 32)) ||
					(audioFmt == 3 && (bps == 32 || bps == 64))
				if !validBPS {
					return 0, false
				}
				expected := sr * ch * (bps / 8)
				if hdrRate != 0 && hdrRate != expected {
					return 0, false
				}
				byteRate = expected
			default: // compressed or extensible: only the header's byte rate states a rate
				return 0, false
			}
			haveFmt = true
		case "data":
			haveData = true
			dataOffset = int64(dataStart)
			if sz == 0 || sz == 0xFFFFFFFF {
				if totalBytes > dataOffset {
					dataSize = totalBytes - dataOffset
				}
			} else {
				dataSize = int64(sz)
				if totalBytes > 0 && dataOffset+dataSize > totalBytes {
					if totalBytes > dataOffset {
						dataSize = totalBytes - dataOffset
					} else {
						dataSize = 0
					}
				}
			}
		}
		if haveFmt && haveData {
			break
		}
		step := int64(sz)
		if step%2 == 1 {
			step++
		}
		next := int64(dataStart) + step
		if next <= int64(pos) || next > int64(len(head)) {
			break
		}
		pos = int(next)
	}
	if !haveFmt || byteRate == 0 || !haveData || dataSize <= 0 {
		return 0, false
	}
	sec := float64(dataSize) / float64(byteRate)
	if !plausibleDuration(sec) {
		return 0, false
	}
	return sec, true
}

func plausibleDuration(sec float64) bool {
	return sec > 0 && sec <= maxAudioSeconds
}
