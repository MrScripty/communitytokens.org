package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestMediaRelay verifies ct-agent relays /v1/images/generations, /v1/audio/speech, and
// /v1/audio/transcriptions for shared models on a standard OpenAI-compatible engine, preserves
// binary payloads and multipart uploads (including clips larger than 4 MiB), refuses unshared
// models or disallowed paths, and never prints prompt, TTS input, audio, or transcript text.
func TestMediaRelay(t *testing.T) {
	var (
		mu       sync.Mutex
		hits     []string
		gotAudio []byte
	)
	pngReply := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x42, 0x00, 0xff}, 20000)...)
	wavReply := append([]byte("RIFF\x24\x00\x00\x00WAVE"), bytes.Repeat([]byte{0x10, 0x80, 0x00, 0xfe}, 20000)...)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[
{"id":"z-image-turbo","object":"model"},
{"id":"kokoro-82m","object":"model"},
{"id":"whisper-large-v3","object":"model"},
{"id":"private-model","object":"model"}]}`)
	})
	mux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"response_format":"png"`) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngReply)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":1,"data":[{"b64_json":"aW1hZ2U="}]}`)
	})
	mux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wavReply)
	})
	mux.HandleFunc("POST /v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var b []byte
		for {
			p, perr := mr.NextPart()
			if perr == io.EOF {
				break
			}
			if perr != nil {
				http.Error(w, perr.Error(), http.StatusBadRequest)
				return
			}
			if p.FormName() == "file" {
				b, _ = io.ReadAll(io.LimitReader(p, 16<<20))
			}
			_ = p.Close()
		}
		mu.Lock()
		gotAudio = b
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"SECRET_TRANSCRIPT_TEXT"}`)
	})

	eng := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.URL.Path)
		mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(eng.Close)

	gw := newFakeGateway(t)
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.URL, "z-image-turbo", "kokoro-82m", "whisper-large-v3")
	startRun(t, env)
	c := gw.next(t)

	// 1. Image generation (JSON and binary PNG over multiple 32 KiB chunks).
	a := c.do(1, http.MethodPost, "/v1/images/generations",
		`{"model":"z-image-turbo","prompt":"SECRET_IMAGE_PROMPT","n":2}`)
	if a.head.Status != 200 || a.last.T != "end" || !strings.Contains(a.body(), `"b64_json":"aW1hZ2U="`) {
		t.Fatalf("images json: head %+v body %q last %+v", a.head, a.body(), a.last)
	}

	a = c.do(2, http.MethodPost, "/v1/images/generations",
		`{"model":"z-image-turbo","prompt":"SECRET_IMAGE_PROMPT_2","response_format":"png"}`)
	if a.head.Status != 200 || a.head.Header["Content-Type"] != "image/png" || !bytes.Equal(bytes.Join(a.bodies, nil), pngReply) {
		t.Fatalf("images png: head %+v len %d want %d", a.head, len(bytes.Join(a.bodies, nil)), len(pngReply))
	}

	// 2. Text-to-speech (binary WAV > 32 KiB).
	a = c.do(3, http.MethodPost, "/v1/audio/speech",
		`{"model":"kokoro-82m","input":"SECRET_SPEECH_INPUT","voice":"af_heart"}`)
	if a.head.Status != 200 || a.head.Header["Content-Type"] != "audio/wav" || !bytes.Equal(bytes.Join(a.bodies, nil), wavReply) {
		t.Fatalf("speech wav: head %+v len %d want %d", a.head, len(bytes.Join(a.bodies, nil)), len(wavReply))
	}

	// 3. Audio transcription (multipart upload > 4 MiB so readLimit is exercised).
	largeClip := bytes.Repeat([]byte{0x55, 0xaa, 0x00, 0x7f}, (5<<20)/4) // 5 MiB raw (~6.7 MiB base64 JSON frame)
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	if err := mw.WriteField("model", "whisper-large-v3"); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("file", "meetup.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(largeClip); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	c.send(proto.Frame{
		T:      "req",
		ID:     4,
		Method: http.MethodPost,
		Path:   "/v1/audio/transcriptions",
		Header: map[string]string{"Content-Type": mw.FormDataContentType()},
		Body:   formBuf.Bytes(),
	})
	a = c.collect(4)
	if a.head.Status != 200 || a.last.T != "end" || !strings.Contains(a.body(), "SECRET_TRANSCRIPT_TEXT") {
		t.Fatalf("transcription: head %+v body %q last %+v", a.head, a.body(), a.last)
	}
	mu.Lock()
	received := gotAudio
	mu.Unlock()
	if !bytes.Equal(received, largeClip) {
		t.Fatalf("engine got %d audio bytes, want %d", len(received), len(largeClip))
	}

	// 4. Defense in depth: unshared model, duplicate model key, missing file, and wrong methods
	// are refused by the agent without hitting the engine.
	mu.Lock()
	hitsBefore := len(hits)
	mu.Unlock()

	for i, tc := range []struct {
		method, path, ct string
		body             []byte
		status           int
		msg              string
	}{
		{http.MethodPost, "/v1/images/generations", "application/json", []byte(`{"model":"private-model","prompt":"x"}`), 400, "model not shared: private-model"},
		{http.MethodPost, "/v1/images/generations", "application/json", []byte(`{"model":"z-image-turbo","Model":"private-model"}`), 400, `request must name the model once, as "model"`},
		{http.MethodPost, "/v1/audio/speech", "application/json", []byte(`{"model":"private-model","input":"x"}`), 400, "model not shared: private-model"},
		{http.MethodPost, "/v1/audio/transcriptions", "application/json", []byte(`{"model":"whisper-large-v3"}`), 400, "multipart/form-data"},
		{http.MethodGet, "/v1/images/generations", "application/json", nil, 404, "not found"},
		{http.MethodGet, "/v1/audio/speech", "application/json", nil, 404, "not found"},
		{http.MethodGet, "/v1/audio/transcriptions", "application/json", nil, 404, "not found"},
		{http.MethodPost, "/v1/images/generations/../../api/pull", "application/json", []byte(`{"model":"z-image-turbo"}`), 404, "not found"},
		{http.MethodPost, "/v1/audio/translations", "application/json", []byte(`{"model":"whisper-large-v3"}`), 404, "not found"},
	} {
		id := uint64(10 + i)
		c.send(proto.Frame{
			T:      "req",
			ID:     id,
			Method: tc.method,
			Path:   tc.path,
			Header: map[string]string{"Content-Type": tc.ct},
			Body:   tc.body,
		})
		ans := c.collect(id)
		if ans.head.Status != tc.status || ans.last.T != "end" {
			t.Errorf("%s %s: status %d last %+v, want %d", tc.method, tc.path, ans.head.Status, ans.last, tc.status)
		}
		var e struct {
			Error struct{ Message string }
		}
		if err := json.Unmarshal([]byte(ans.body()), &e); err != nil || !strings.Contains(e.Error.Message, tc.msg) {
			t.Errorf("%s %s: body %q, want %q", tc.method, tc.path, ans.body(), tc.msg)
		}
	}

	mu.Lock()
	extraHits := hits[hitsBefore:]
	mu.Unlock()
	if len(extraHits) != 0 {
		t.Fatalf("refused calls reached the engine: %v", extraHits)
	}

	// 5. Privacy invariant: none of the prompts, TTS input, or transcript text appear in agent logs.
	logs := out.String()
	for _, secret := range []string{"SECRET_IMAGE_PROMPT", "SECRET_SPEECH_INPUT", "SECRET_TRANSCRIPT_TEXT"} {
		if strings.Contains(logs, secret) {
			t.Errorf("agent output leaked %q:\n%s", secret, logs)
		}
	}
}
