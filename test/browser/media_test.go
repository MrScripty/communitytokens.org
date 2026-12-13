// End-to-end headless Chrome test of the Public AI Messenger's image generation (/image),
// answer speech synthesis (Speak button and /speak), and audio transcription (#audio-file)
// against a real gateway, real agent and stub OpenAI-compatible media server under the live CSP.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestChatMedia ./test/browser/
package browser

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
)

// tinyPNG is a valid 1x1 PNG image so Chrome decodes it with naturalWidth === 1.
var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x60, 0x60, 0xf8, 0x0f,
	0x00, 0x01, 0x04, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb4, 0x00, 0x00, 0x00,
	0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

// tinyWAV is a valid 46-byte PCM WAV clip (1 silent sample at 8 kHz, mono, 16-bit).
var tinyWAV = []byte{
	'R', 'I', 'F', 'F', 38, 0, 0, 0, 'W', 'A', 'V', 'E',
	'f', 'm', 't', ' ', 16, 0, 0, 0, 1, 0, 1, 0,
	0x40, 0x1f, 0, 0, 0x80, 0x3e, 0, 0, 2, 0, 16, 0,
	'd', 'a', 't', 'a', 2, 0, 0, 0, 0, 0,
}

func TestChatMedia(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startChatSite(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen4:35b-a3b","object":"model"}]}`)
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello from Vancouver.\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	sseStep := make(chan struct{})
	mux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if strings.Contains(string(b), "sse-progress") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			f, _ := w.(http.Flusher)
			send := func(line string) {
				_, _ = io.WriteString(w, "data: "+line+"\n\n")
				if f != nil {
					f.Flush()
				}
			}
			send(`{"type":"image_generation.progress","step":1,"total_steps":3}`)
			send(`{"type":"image_generation.progress","step":2,"total_steps":3}`)
			<-sseStep
			send(`{"type":"image_generation.progress","step":3,"total_steps":3,"stage":"decoding"}`)
			send(fmt.Sprintf(`{"type":"image_generation.completed","b64_json":%q}`, base64.StdEncoding.EncodeToString(tinyPNG)))
			send(`[DONE]`)
			return
		}
		if strings.Contains(string(b), "raw-png") {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyPNG)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"created":1,"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(tinyPNG))
	})
	mux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(tinyWAV)
	})
	mux.HandleFunc("POST /v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for {
			p, perr := mr.NextPart()
			if perr == io.EOF {
				break
			}
			if perr != nil {
				http.Error(w, perr.Error(), http.StatusBadRequest)
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(p, 1<<20))
			_ = p.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"Transcribed from audio clip"}`)
	})
	eng := httptest.NewServer(mux)
	t.Cleanup(eng.Close)

	out := &chatBuffer{}
	env := chatEnroll(t, s, eng.URL, out)
	runCtx, stopAgent := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		if err := agent.Run(runCtx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() {
		stopAgent()
		<-ran
	})

	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true, "label": "media-test"}, nil, &k)

	vp := chatViewport{name: "media-1920x1080", width: 1920, height: 1080, scale: 1}
	p := newChatTab(t, vp)
	p.open(s.boxOrigin + "/#k=" + k.Key)
	p.wait("connected", `document.fonts.status === "loaded" && document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`,
		10*time.Second)

	// 1. /image renders a decoded blob: image under the live boxPageCSP (both b64_json and raw image/png)
	// with a community compute attribution caption naming the box, model and gateway.
	p.send("/image Sunset over Burrard Inlet", true)
	p.wait("generated image loaded with attribution (b64_json)", `(() => {
		const fig = document.querySelector(".convo:not([hidden]) .media-figure");
		const img = fig && fig.querySelector(".media-img");
		const cap = fig && fig.querySelector("figcaption.media-credit");
		return !!img && img.src.startsWith("blob:") && img.complete && img.naturalWidth === 1 &&
			!!cap && cap.textContent.includes("Powered by Community Compute") &&
			cap.textContent.includes("Vancouver Community Gateway") &&
			cap.textContent.includes("qwen4:35b-a3b") && cap.textContent.includes("Provider:");
	})()`, 10*time.Second)

	p.send("/image raw-png meetup background", true)
	p.wait("generated image loaded (raw PNG)", `(() => {
		const imgs = document.querySelectorAll(".convo:not([hidden]) .media-img");
		const img = imgs[1];
		return imgs.length === 2 && !!img && img.src.startsWith("blob:") && img.complete && img.naturalWidth === 1;
	})()`, 10*time.Second)

	// 1b. SSE streaming image progress updates <progress> across steps then displays final PNG.
	p.send("/image sse-progress Vancouver", true)
	p.wait("SSE progress step 2 of 3", `(() => {
		const bar = document.querySelector(".convo:not([hidden]) progress.media-progress");
		const label = document.querySelector(".convo:not([hidden]) .progress-wrap .meta");
		return !!bar && bar.max === 3 && bar.value === 2 && !!label && label.textContent.includes("step 2 of 3");
	})()`, 10*time.Second)
	close(sseStep)
	p.wait("SSE completed image loaded", `(() => {
		const imgs = document.querySelectorAll(".convo:not([hidden]) .media-img");
		const img = imgs[2];
		return imgs.length === 3 && !!img && img.src.startsWith("blob:") && img.complete && img.naturalWidth === 1;
	})()`, 10*time.Second)

	// 2. Chat answer gets a Speak button; clicking it mounts a blob: <audio> control.
	p.send("Say hello", true)
	p.waitAnswered(1, 10*time.Second)
	p.wait("speak button", `!!document.querySelector(".convo:not([hidden]) .answer-actions button")`, 5*time.Second)
	p.click(".convo:not([hidden]) .answer-actions button")
	p.wait("answer audio player", `(() => {
		const a = document.querySelector(".convo:not([hidden]) .answer-actions audio.media-audio");
		return !!a && a.src.startsWith("blob:");
	})()`, 10*time.Second)

	// 3. /speak renders a standalone blob: <audio> control with attribution in the transcript.
	p.send("/speak Good evening Vancouver", true)
	p.wait("/speak audio player with attribution", `(() => {
		const a = document.querySelector(".convo:not([hidden]) .line.media audio.media-audio");
		const fig = a && a.closest(".media-figure");
		const cap = fig && fig.querySelector("figcaption.media-credit");
		return !!a && a.src.startsWith("blob:") && !!cap && cap.textContent.includes("Powered by Community Compute") &&
			cap.textContent.includes("qwen4:35b-a3b");
	})()`, 10*time.Second)

	// 4. Audio file upload calls /v1/audio/transcriptions and puts the transcript in #message.
	wavPath := filepath.Join(t.TempDir(), "clip.wav")
	if err := os.WriteFile(wavPath, tinyWAV, 0o600); err != nil {
		t.Fatal(err)
	}
	p.do("upload audio clip", chromedp.SetUploadFiles(chromedp.CSS("#audio-file"), []string{wavPath}))
	p.wait("transcript in message box", `document.querySelector("#message").value === "Transcribed from audio clip"`, 10*time.Second)
	if !strings.Contains(strings.Join(p.metas(), "\n"), "Transcribed in ") {
		t.Errorf("missing transcription meta line: %q", p.metas())
	}
}
