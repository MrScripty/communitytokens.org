package gateway

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// makeTestWAV builds a valid PCM WAV byte slice of the requested duration in milliseconds.
func makeTestWAV(sampleRate uint32, channels, bitsPerSample uint16, durationMS uint32) []byte {
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample/8)
	dataBytes := (byteRate * durationMS) / 1000
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+dataBytes))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&b, binary.LittleEndian, channels)
	_ = binary.Write(&b, binary.LittleEndian, sampleRate)
	_ = binary.Write(&b, binary.LittleEndian, byteRate)
	_ = binary.Write(&b, binary.LittleEndian, channels*(bitsPerSample/8))
	_ = binary.Write(&b, binary.LittleEndian, bitsPerSample)
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, dataBytes)
	b.Write(make([]byte, dataBytes))
	return b.Bytes()
}

func TestWAVDurationSeconds(t *testing.T) {
	wav := makeTestWAV(24000, 1, 16, 2500) // 2.5 seconds
	sec, ok := wavDurationSeconds(wav[:min(len(wav), wavHeaderLimit)], int64(len(wav)))
	if !ok || store.RoundTenth(sec) != 2.5 {
		t.Fatalf("valid WAV: got (%v, %v), want (2.5, true)", sec, ok)
	}

	// Streamed WAV (0xFFFFFFFF or 0 data size) computes duration from totalBytes.
	for _, sentinel := range []uint32{0xFFFFFFFF, 0} {
		streamed := append([]byte(nil), wav...)
		binary.LittleEndian.PutUint32(streamed[40:44], sentinel)
		sec, ok = wavDurationSeconds(streamed[:min(len(streamed), wavHeaderLimit)], int64(len(streamed)))
		if !ok || store.RoundTenth(sec) != 2.5 {
			t.Fatalf("streamed WAV (%#x): got (%v, %v), want (2.5, true)", sentinel, sec, ok)
		}
	}

	// Odd-byte RIFF chunk before fmt/data (e.g. 5-byte JUNK chunk padded to 6 bytes).
	var padded bytes.Buffer
	padded.WriteString("RIFF")
	_ = binary.Write(&padded, binary.LittleEndian, binary.LittleEndian.Uint32(wav[4:8])+14)
	padded.WriteString("WAVE")
	padded.WriteString("JUNK")
	_ = binary.Write(&padded, binary.LittleEndian, uint32(5))
	padded.Write([]byte("12345\x00"))
	padded.Write(wav[12:])
	pb := padded.Bytes()
	sec, ok = wavDurationSeconds(pb[:min(len(pb), wavHeaderLimit)], int64(len(pb)))
	if !ok || store.RoundTenth(sec) != 2.5 {
		t.Fatalf("odd-padded RIFF WAV: got (%v, %v), want (2.5, true)", sec, ok)
	}

	// Forged WAV header claiming 1000 seconds on a tiny payload is clamped to actual delivered bytes.
	forged := append([]byte(nil), wav[:100]...)
	binary.LittleEndian.PutUint32(forged[40:44], 24000*2*1000)
	sec, ok = wavDurationSeconds(forged, int64(len(forged)))
	if !ok || sec > 0.01 {
		t.Fatalf("forged WAV dataSize was not clamped: got (%v, %v)", sec, ok)
	}

	// Forged PCM byteRate=1 (mismatched with sampleRate*channels*bps/8) is rejected so a tiny WAV
	// cannot claim 2 hours of audio.
	forgedRate := append([]byte(nil), wav[:min(len(wav), 7244)]...)
	binary.LittleEndian.PutUint32(forgedRate[28:32], 1)
	if sec, ok := wavDurationSeconds(forgedRate[:min(len(forgedRate), wavHeaderLimit)], int64(len(forgedRate))); ok {
		t.Fatalf("forged PCM byteRate=1 should be rejected, got %v s", sec)
	}

	// Non-WAV returns false.
	if _, ok := wavDurationSeconds([]byte("ID3\x04\x00mp3data"), 1024); ok {
		t.Fatal("MP3 bytes should not parse as WAV")
	}
}

// TestMediaAccountingEndToEnd exercises real image, Kokoro speech (WAV + MP3 fallback), and
// Whisper transcription (SRT + verbose_json) calls through the Proxy and verifies SQLite rows,
// /api/ledger rows + totals + disclosed equivalent_formula, edge cases, and raw token separation.
func TestMediaAccountingEndToEnd(t *testing.T) {
	e := newGatewayEnv(t, nil)
	card := testCard("media-host")
	card.Models = []proto.Model{
		{Name: "z-image-turbo"},
		{Name: "kokoro-82m"},
		{Name: "whisper-large-v3"},
	}
	en := e.enroll("media", card, "Media Rig")
	conn := e.connectCard("media", en.token, true, &card)
	defer func() { _ = conn.ws.CloseNow() }()
	e.addKey("key_m1", "ctk_media_caller", "", false)

	doCall := func(path, reqCT string, reqBody []byte, respStatus int, respCT string, respBody []byte) result {
		t.Helper()
		ch := make(chan result, 1)
		go func() {
			r, _ := e.postPath("media", path, "ctk_media_caller", reqCT, reqBody)
			ch <- r
		}()
		f := conn.nextReq()
		frames := []proto.Frame{
			{T: "head", ID: f.ID, Status: respStatus, Header: map[string]string{"Content-Type": respCT}},
		}
		if len(respBody) > 0 {
			frames = append(frames, proto.Frame{T: "body", ID: f.ID, Body: respBody})
		}
		frames = append(frames, proto.Frame{T: "end", ID: f.ID})
		conn.send(frames...)
		return recv(t, ch)
	}

	// 1. Image generation (2 images in JSON, no engine tokens -> 2 images, 3000 eq tokens).
	if res := doCall("/v1/images/generations", "application/json",
		[]byte(`{"model":"z-image-turbo","prompt":"sunset","n":2}`),
		200, "application/json", []byte(`{"created":1,"data":[{"b64_json":"AA=="},{"b64_json":"BB=="}]}`)); res.status != 200 {
		t.Fatalf("image call failed: %d %s", res.status, res.body)
	}

	// 2. Large base64 JSON image response > MaxBody (1 MiB) triggers meter.skip and falls back to validated n=1.
	largeImg := append([]byte(`{"created":1,"data":[{"b64_json":"`), bytes.Repeat([]byte("A"), MaxBody+64)...)
	largeImg = append(largeImg, []byte(`"}]}`)...)
	if res := doCall("/v1/images/generations", "application/json",
		[]byte(`{"model":"z-image-turbo","prompt":"large"}`),
		200, "application/json", largeImg); res.status != 200 {
		t.Fatalf("large image call failed: %d", res.status)
	}

	// 3. Empty data:[] JSON image response within MaxBody credits 0 images (does not fall back to n).
	if res := doCall("/v1/images/generations", "application/json",
		[]byte(`{"model":"z-image-turbo","prompt":"empty","n":3}`),
		200, "application/json", []byte(`{"created":1,"data":[]}`)); res.status != 200 {
		t.Fatalf("empty data image call failed: %d", res.status)
	}

	// 4. Failed 500 and empty-body 200 image calls record no media units or equivalent tokens.
	if res := doCall("/v1/images/generations", "application/json",
		[]byte(`{"model":"z-image-turbo","prompt":"fail","n":2}`),
		500, "application/json", []byte(`{"error":{"message":"oom"}}`)); res.status != 500 {
		t.Fatalf("500 image call: %d", res.status)
	}
	if res := doCall("/v1/images/generations", "application/json",
		[]byte(`{"model":"z-image-turbo","prompt":"zero"}`),
		200, "image/png", nil); res.status != 200 {
		t.Fatalf("empty 200 image call: %d", res.status)
	}

	// 5. Kokoro speech returning 2.0 s WAV -> 2.0 s audio, 60 eq tokens.
	wav2s := makeTestWAV(24000, 1, 16, 2000)
	if res := doCall("/v1/audio/speech", "application/json",
		[]byte(`{"model":"kokoro-82m","input":"Hello Vancouver!"}`),
		200, "audio/wav", wav2s); res.status != 200 {
		t.Fatalf("wav speech failed: %d", res.status)
	}

	// 6. Speech returning non-WAV MP3 -> fallback to 16 UTF-8 characters, 4 eq tokens.
	if res := doCall("/v1/audio/speech", "application/json",
		[]byte(`{"model":"kokoro-82m","input":"Hello Vancouver!","response_format":"mp3"}`),
		200, "audio/mpeg", []byte("ID3\x04\x00fake-mp3-audio")); res.status != 200 {
		t.Fatalf("mp3 speech failed: %d", res.status)
	}

	// 7. Whisper transcription of a 3.0 s WAV upload returning SRT plain text -> 3.0 s audio, 90 eq tokens.
	wav3s := makeTestWAV(16000, 1, 16, 3000)
	formCT, formBody := makeTranscriptionForm(t, "whisper-large-v3", wav3s)
	if res := doCall("/v1/audio/transcriptions", formCT, formBody,
		200, "application/x-subrip", []byte("1\n00:00:00,000 --> 00:00:03,000\nHello world\n")); res.status != 200 {
		t.Fatalf("whisper srt failed: %d %s", res.status, res.body)
	}

	// 8. Whisper returning JSON with explicit engine usage -> stores real engine tokens, keeps equivalent_tokens nil.
	if res := doCall("/v1/audio/transcriptions", formCT, formBody,
		200, "application/json", []byte(`{"text":"hello","duration":4.5,"usage":{"input_tokens":120,"output_tokens":15}}`)); res.status != 200 {
		t.Fatalf("whisper json with usage failed: %d %s", res.status, res.body)
	}

	// Inspect /api/ledger for disclosed formula, per-row measurements, and totals.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/ledger?limit=20", nil)
	r.Host = "communitytokens.org"
	var resp struct {
		EquivalentFormula store.EquivalentFormula `json:"equivalent_formula"`
		Rows              []ledgerRowView         `json:"rows"`
		Totals            struct {
			All   totalsView   `json:"all"`
			Boxes []totalsView `json:"boxes"`
		} `json:"totals"`
	}
	e.serve(r).want(t, 200).decode(t, &resp)

	if resp.EquivalentFormula.Version != store.EquivalentFormulaVersion ||
		resp.EquivalentFormula.ImageTokens != store.EqTokensPerImage ||
		resp.EquivalentFormula.AudioSecondTokens != store.EqTokensPerAudioSecond ||
		resp.EquivalentFormula.SpeechCharsPerToken != store.EqCharsPerToken {
		t.Fatalf("unexpected equivalent_formula: %+v", resp.EquivalentFormula)
	}
	if len(resp.Rows) != 9 {
		t.Fatalf("got %d ledger rows, want 9", len(resp.Rows))
	}

	// Newest row is #8 (whisper with real engine usage).
	r8 := resp.Rows[0]
	if r8.PromptTokens == nil || *r8.PromptTokens != 120 || r8.CompletionTokens == nil || *r8.CompletionTokens != 15 {
		t.Fatalf("whisper with engine usage tokens: %+v", r8)
	}
	if r8.EquivalentTokens != nil {
		t.Fatalf("whisper with engine usage must not also set equivalent_tokens: %d", *r8.EquivalentTokens)
	}
	if r8.MediaQty == nil || *r8.MediaQty != 4.5 || r8.MediaUnit != store.MediaUnitSecond {
		t.Fatalf("whisper json duration: %+v", r8)
	}

	// Check totals: 8 2xx requests, 120 prompt, 15 completion, 3 images (2 + 1 large; 0 for empty data/500/empty body),
	// 9.5 audio seconds (2.0 + 3.0 + 4.5), equivalent tokens = 3000 + 1500 + 60 + 4 + 90 = 4654.
	all := resp.Totals.All
	if all.Requests != 8 || all.PromptTokens != 120 || all.CompletionTokens != 15 || all.Tokens != 135 ||
		all.Images != 3 || all.AudioSeconds != 9.5 || all.EquivalentTokens != 4654 {
		t.Fatalf("unexpected ledger totals.all: %+v", all)
	}

	// Verify zero prompt/speech/transcript text leaked anywhere in the ledger JSON.
	raw := e.serve(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://communitytokens.org/api/ledger?limit=20", nil)).body
	for _, secret := range []string{"sunset", "Hello Vancouver", "Hello world"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("ledger leaked content %q", secret)
		}
	}
}
