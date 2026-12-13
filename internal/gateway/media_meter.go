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

// requestMedia holds factual, non-content metadata extracted from an incoming media request
// before relaying. It never stores prompts, speech text, or audio bytes.
type requestMedia struct {
	path     string
	imageN   int     // validated "n" on /v1/images/generations (1..MaxImageN)
	runes    int     // UTF-8 rune count of "input" on /v1/audio/speech
	audioSec float64 // WAV duration parsed from uploaded "file" on /v1/audio/transcriptions
}

func extractRequestMedia(path, contentType string, body []byte) requestMedia {
	rm := requestMedia{path: path}
	switch path {
	case pathImagesGenerations:
		rm.imageN = requestImageCount(body)
	case pathAudioSpeech:
		rm.runes = requestSpeechRunes(body)
	case pathAudioTranscriptions:
		if sec, ok := multipartAudioWAVSeconds(contentType, body); ok {
			rm.audioSec = sec
		}
	}
	return rm
}

func requestImageCount(body []byte) int {
	var v struct {
		N *int `json:"n"`
	}
	if json.Unmarshal(body, &v) == nil && v.N != nil && *v.N >= 1 && *v.N <= MaxImageN {
		return *v.N
	}
	return 1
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
// For PCM (format 1) and IEEE float (format 3), byte rate is derived from channels, sample rate
// and bits per sample (rejecting forged header byteRate mismatches); for compressed formats a
// plausible minimum byte rate is enforced. When totalBytes > 0, dataSize is bounded by
// totalBytes - dataOffset so a forged RIFF header cannot inflate reported duration.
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
			default:
				if hdrRate < 1000 {
					return 0, false
				}
				byteRate = hdrRate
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
