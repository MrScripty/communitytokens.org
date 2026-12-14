// End-to-end headless Chrome test of the Public AI Messenger's image generation (/image),
// answer speech synthesis (Speak button and /speak), and audio transcription (#audio-file)
// against a real gateway, real agent and stub OpenAI-compatible media server under the live CSP.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestChatMedia ./test/browser/
package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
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

	// 0. Capability badges are dynamically probed and displayed for all four endpoints.
	p.wait("capability badges", `(() => {
		const badges = Array.from(document.querySelectorAll("#chat-caps .cap-badge")).map((b) => b.textContent);
		return badges.join(",") === "Chat,Images,Speech,Transcribe";
	})()`, 10*time.Second)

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

func chatEnrollNamed(t *testing.T, s *chatSite, boxName, displayName, engineURL, model string) agent.Env {
	t.Helper()
	var inv bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, []string{"invite", "routing test"}, &inv); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Code          string `json:"code"`
		BrowserSecret string `json:"browser_secret"`
	}
	chatPost(t, s, "/api/enroll/start", map[string]string{
		"invite": strings.TrimSpace(inv.String()), "box": boxName,
		"display_name": displayName, "location": "Vancouver",
	}, nil, &st)
	out := &chatBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), boxName+".json"),
		Out:        out,
		EngineURL:  engineURL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return boxName + "-host" },
		PollEvery: 500 * time.Millisecond,
		PingEvery: time.Second,
		Silence:   5 * time.Second,
	}
	enrolled := make(chan error, 1)
	go func() { enrolled <- agent.Enroll(context.Background(), env, st.Code, s.server, model) }()
	confirmRE := regexp.MustCompile(`Confirmation code: ([0-9A-HJKMNP-TV-Z]{3}-[0-9A-HJKMNP-TV-Z]{3})`)
	var confirm string
	for deadline := time.Now().Add(10 * time.Second); confirm == ""; pause(t.Context(), 100*time.Millisecond) {
		if m := confirmRE.FindStringSubmatch(out.String()); m != nil {
			confirm = m[1]
		} else if time.Now().After(deadline) {
			t.Fatalf("no confirmation code for %s:\n%s", boxName, out.String())
		}
	}
	var cf map[string]any
	chatPost(t, s, "/api/enroll/confirm", map[string]string{"code": st.Code, "confirm_code": confirm},
		map[string]string{"X-Browser-Secret": st.BrowserSecret}, &cf)
	if err := <-enrolled; err != nil {
		t.Fatalf("enroll %s: %v", boxName, err)
	}
	return env
}

// TestChatCapabilityRouting verifies /messenger prefers a chat-capable box over an alphabetically
// earlier image-only box, routes /image to the online image-capable box, and keeps chat contacts
// paired with the chat-capable box even when the image-only box is selected in the picker.
func TestChatCapabilityRouting(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startChatSite(t)

	// Image-only engine (serves POST /v1/images/generations only).
	imgMux := http.NewServeMux()
	imgMux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"z-image-turbo","object":"model"}]}`)
	})
	imgMux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"created":1,"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(tinyPNG))
	})
	imgEng := httptest.NewServer(imgMux)
	t.Cleanup(imgEng.Close)

	// Chat-only engine (serves POST /v1/chat/completions only).
	chatMux := http.NewServeMux()
	chatMux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen4:35b-a3b","object":"model"}]}`)
	})
	chatMux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Routed to chat box.\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":4}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	chatEng := httptest.NewServer(chatMux)
	t.Cleanup(chatEng.Close)

	startBox := func(boxName, displayName, url, model string) {
		env := chatEnrollNamed(t, s, boxName, displayName, url, model)
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := agent.Run(ctx, env); err != nil {
				t.Errorf("run %s: %v", boxName, err)
			}
		}()
		t.Cleanup(func() {
			stop()
			<-done
		})
	}
	startBox("aaa-img", "Image Node", imgEng.URL, "z-image-turbo")
	startBox("zzz-chat", "Chat Node", chatEng.URL, "qwen4:35b-a3b")

	// Wait until both boxes are online on /api/boxes so initial listBoxes sees both.
	for deadline := time.Now().Add(10 * time.Second); ; pause(t.Context(), 100*time.Millisecond) {
		req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, s.server+"/api/boxes", nil)
		if rerr == nil {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if strings.Contains(string(b), `"aaa-img"`) && strings.Contains(string(b), `"zzz-chat"`) &&
					strings.Count(string(b), `"status":"online"`) >= 2 {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for both boxes online")
		}
	}

	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true, "label": "routing-test"}, nil, &k)

	vp := chatViewport{name: "routing-1920x1080", width: 1920, height: 1080, scale: 1}
	p := newChatTab(t, vp)
	p.open(s.origin + "/messenger#k=" + k.Key)

	// 1. Auto-selects zzz-chat (chat-capable) even though aaa-img sorts first alphabetically.
	p.wait("auto-picked chat box", `(() => {
		const pick = document.querySelector("#box-pick");
		const caps = Array.from(document.querySelectorAll("#chat-caps .cap-badge")).map((b) => b.textContent);
		return !!pick && pick.value === "zzz-chat" && caps.join(",") === "Chat";
	})()`, 10*time.Second)

	// 2. /image automatically routes from zzz-chat to aaa-img and renders a blob PNG.
	p.send("/image Burrard Inlet sunset", true)
	p.wait("routed image loaded", `(() => {
		const img = document.querySelector(".convo:not([hidden]) .media-img");
		return !!img && img.src.startsWith("blob:") && img.complete && img.naturalWidth === 1;
	})()`, 10*time.Second)

	// 3. Selecting aaa-img keeps Coding Assistant paired with zzz-chat and routes plain chat there.
	p.eval("select aaa-img", `(() => {
		const pick = document.querySelector("#box-pick");
		pick.value = "aaa-img";
		pick.dispatchEvent(new Event("change"));
		return pick.value;
	})()`)
	p.wait("aaa-img selected with chat fallback on contacts", `(() => {
		const caps = Array.from(document.querySelectorAll("#chat-caps .cap-badge")).map((b) => b.textContent);
		const coding = document.querySelector('.contact[data-preset="coding"] [data-f="runs"]');
		const creative = document.querySelector('.contact[data-preset="creative"] [data-f="runs"]');
		return caps.join(",") === "Images" &&
			!!coding && coding.textContent.includes("zzz-chat") && !coding.textContent.includes("z-image-turbo") &&
			!!creative && creative.textContent.includes("zzz-chat") && creative.textContent.includes("/image on aaa-img");
	})()`, 10*time.Second)

	p.send("Hello from image selection", true)
	p.waitAnswered(1, 10*time.Second)
	p.wait("chat routed to zzz-chat", `(() => {
		const t = document.querySelector(".convo:not([hidden]) .line.them .text");
		return !!t && t.textContent.includes("Routed to chat box.");
	})()`, 10*time.Second)
}

// TestChatDualModelAudioRouting verifies that a dual-model audio box advertising both TTS and STT
// (for example kokoro first, whisper second) routes /v1/audio/transcriptions to whisper and
// /v1/audio/speech to kokoro, both when auto-routed from a chat box and when selected directly.
func TestChatDualModelAudioRouting(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startChatSite(t)

	audioMux := http.NewServeMux()
	audioMux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"kokoro","object":"model"},{"id":"whisper","object":"model"}]}`)
	})
	audioMux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if !strings.Contains(string(b), `"kokoro"`) {
			http.Error(w, `{"error":{"message":"expected kokoro for speech"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(tinyWAV)
	})
	audioMux.HandleFunc("POST /v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var gotModel string
		for {
			part, perr := mr.NextPart()
			if perr == io.EOF {
				break
			}
			if perr != nil {
				http.Error(w, perr.Error(), http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(io.LimitReader(part, 1<<20))
			if part.FormName() == "model" {
				gotModel = strings.TrimSpace(string(data))
			}
			_ = part.Close()
		}
		if gotModel != "whisper" {
			http.Error(w, `{"error":{"message":"Audio request could not be completed"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"Whisper heard you loud and clear"}`)
	})
	audioEng := httptest.NewServer(audioMux)
	t.Cleanup(audioEng.Close)

	chatMux := http.NewServeMux()
	chatMux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen4:35b-a3b","object":"model"}]}`)
	})
	chatMux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Chat online.\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	chatEng := httptest.NewServer(chatMux)
	t.Cleanup(chatEng.Close)

	startBox := func(boxName, displayName, url, model string) {
		env := chatEnrollNamed(t, s, boxName, displayName, url, model)
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := agent.Run(ctx, env); err != nil {
				t.Errorf("run %s: %v", boxName, err)
			}
		}()
		t.Cleanup(func() {
			stop()
			<-done
		})
	}
	startBox("kk-audio", "Audio M2", audioEng.URL, "kokoro,whisper")
	startBox("zzz-chat", "Chat Node", chatEng.URL, "qwen4:35b-a3b")

	for deadline := time.Now().Add(10 * time.Second); ; pause(t.Context(), 100*time.Millisecond) {
		req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, s.server+"/api/boxes", nil)
		if rerr == nil {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if strings.Contains(string(b), `"kk-audio"`) && strings.Contains(string(b), `"whisper"`) &&
					strings.Contains(string(b), `"zzz-chat"`) && strings.Count(string(b), `"status":"online"`) >= 2 {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for dual-model audio and chat boxes online")
		}
	}

	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true, "label": "audio-routing"}, nil, &k)

	vp := chatViewport{name: "audio-1920x1080", width: 1920, height: 1080, scale: 1}
	p := newChatTab(t, vp)
	p.open(s.origin + "/messenger#k=" + k.Key)
	p.wait("auto-picked chat box", `document.querySelector("#box-pick").value === "zzz-chat"`, 10*time.Second)

	wavPath := filepath.Join(t.TempDir(), "clip.wav")
	if err := os.WriteFile(wavPath, tinyWAV, 0o600); err != nil {
		t.Fatal(err)
	}
	// 1. Auto-routed from zzz-chat -> kk-audio picks whisper (not kokoro).
	p.do("upload audio clip from chat box", chromedp.SetUploadFiles(chromedp.CSS("#audio-file"), []string{wavPath}))
	p.wait("whisper transcript filled", `document.querySelector("#message").value === "Whisper heard you loud and clear"`, 10*time.Second)

	// 2. /speak auto-routed from zzz-chat -> kk-audio picks kokoro.
	p.eval("clear message input", `document.querySelector("#message").value = ""`)
	p.send("/speak Testing kokoro speech", true)
	p.wait("kokoro speech audio loaded", `(() => {
		const a = document.querySelector(".convo:not([hidden]) .line.media audio.media-audio");
		const cap = a && a.closest(".media-figure") && a.closest(".media-figure").querySelector("figcaption.media-credit");
		return !!a && a.src.startsWith("blob:") && !!cap && cap.textContent.includes("kokoro");
	})()`, 10*time.Second)

	// 3. Even when kk-audio is directly selected (with kokoro active in #model-pick), transcription still picks whisper.
	p.eval("select kk-audio", `(() => {
		const pick = document.querySelector("#box-pick");
		pick.value = "kk-audio";
		pick.dispatchEvent(new Event("change"));
		return pick.value;
	})()`)
	p.wait("kk-audio selected with kokoro default", `document.querySelector("#box-pick").value === "kk-audio" && document.querySelector("#model-pick").value === "kokoro"`, 10*time.Second)
	p.eval("clear message input again", `document.querySelector("#message").value = ""`)
	p.do("upload audio clip on kk-audio", chromedp.SetUploadFiles(chromedp.CSS("#audio-file"), []string{wavPath}))
	p.wait("whisper transcript filled on kk-audio", `document.querySelector("#message").value === "Whisper heard you loud and clear"`, 10*time.Second)
}
