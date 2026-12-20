package agent

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// withoutLoadedReads is hits without the agent's reads of Ollama's loaded models, GET /api/ps,
// which reach the engine once connected and after each call, at times the test does not pick.
func withoutLoadedReads(hits []string) []string {
	return slices.DeleteFunc(slices.Clone(hits), func(h string) bool { return h == "GET /api/ps" })
}

// withoutOwnCalls is hits without the agent's own calls to Ollama, which reach the engine beside
// the relayed ones at times the test does not pick: the reads of the loaded models and the
// keep-alive refreshes after a /v1 call's answer.
func withoutOwnCalls(hits []string) []string {
	return slices.DeleteFunc(withoutLoadedReads(hits), func(h string) bool { return h == "POST /api/generate" })
}

// qwen4ViaV1 is a chat for Qwen4, a native model, that goes through /v1: it carries "user", a field
// the native chat drops.
const qwen4ViaV1 = `{"model":"qwen4:35b-a3b","stream":false,"user":"u1","messages":[{"role":"user","content":"hi"}]}`

// refreshModels is the model each POST /api/generate named, in order.
func refreshModels(t *testing.T, eng *stubEngine) []any {
	t.Helper()
	var models []any
	for _, g := range eng.genList(t) {
		models = append(models, g["model"])
	}
	return models
}

// TestKeepAliveRefreshAfterPassthrough: once a call through Ollama's OpenAI-compatible API has
// its whole answer, the agent sends Ollama one POST /api/generate naming the model and the
// keep-alive, with no prompt and no messages, which keeps the loaded model for the keep-alive. The
// answer goes out first: the caller has all of it while the refresh still waits on Ollama, and the
// refresh reaches Ollama only after Ollama's answer to the call has ended. A call to another /v1
// endpoint, /v1/images/generations, gets a refresh too.
func TestKeepAliveRefreshAfterPassthrough(t *testing.T) {
	eng, c, out := nativeRun(t)
	hold := make(chan struct{})
	eng.mu.Lock()
	eng.genHold = hold
	eng.mu.Unlock()

	a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "a cedar by the sea", true))
	if a.head.Status != 200 || a.last.T != "end" || !strings.HasSuffix(a.body(), "data: [DONE]\n\n") {
		t.Fatalf("head %+v last %+v body %q", a.head, a.last, a.body())
	}
	gens := eng.waitGens(t, 1)
	close(hold)
	if want := map[string]any{"model": "qwen2.5:0.5b", "keep_alive": "30m0s"}; !reflect.DeepEqual(gens[0], want) {
		t.Fatalf("POST /api/generate %v, want %v", gens[0], want)
	}
	eng.mu.Lock()
	open := eng.genOpen[0]
	eng.mu.Unlock()
	if open != 0 {
		t.Fatalf("the refresh reached Ollama while %d chat answers were still coming", open)
	}
	waitOut(t, out, "qwen2.5:0.5b: asked Ollama to keep it loaded for 30 minutes\n")

	a = c.do(2, "POST", "/v1/images/generations", `{"model":"qwen4:35b-a3b","prompt":"a cedar by the sea"}`)
	if a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("images: head %+v last %+v", a.head, a.last)
	}
	gens = eng.waitGens(t, 2)
	if want := map[string]any{"model": "qwen4:35b-a3b", "keep_alive": "30m0s"}; !reflect.DeepEqual(gens[1], want) {
		t.Fatalf("POST /api/generate %v, want %v", gens[1], want)
	}
	waitOut(t, out, "qwen4:35b-a3b: asked Ollama to keep it loaded for 30 minutes\n")
	if strings.Contains(out.String(), "cedar") {
		t.Fatalf("the agent printed the prompt:\n%s", out)
	}
}

// TestKeepAliveRefreshWindow: the agent sends at most one refresh per model in half the
// keep-alive, counted from the model's last refresh or from its last native chat, which carries
// the keep-alive itself and needs none. Half the keep-alive later, a call through /v1 gets one.
func TestKeepAliveRefreshWindow(t *testing.T) {
	clock := &testClock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	eng, c, out, stop := nativeRunStop(t, func(e *Env) {
		e.Now = clock.Now
		e.Silence = 24 * time.Hour // the clock jumps; the heartbeat must not take that for a silent gateway
	})
	call := func(id uint64, body string) {
		t.Helper()
		if a := c.do(id, "POST", "/v1/chat/completions", body); a.head.Status != 200 || a.last.T != "end" {
			t.Fatalf("request %d: head %+v last %+v", id, a.head, a.last)
		}
		waitOut(t, out, fmt.Sprintf("request %d done: 200", id))
	}

	call(1, chatJSON("qwen4:35b-a3b", "hi", true)) // native: it carries the keep-alive
	call(2, chatJSON("qwen2.5:0.5b", "hi", false)) // the first call through /v1: a refresh
	eng.waitGens(t, 1)

	clock.Advance(DefaultKeepAlive/2 - time.Second)
	call(3, chatJSON("qwen2.5:0.5b", "hi", false)) // inside the window of its refresh
	call(4, qwen4ViaV1)                            // inside the window of its native chat

	clock.Advance(time.Second)
	call(5, chatJSON("qwen2.5:0.5b", "hi", false)) // half the keep-alive after its refresh
	eng.waitGens(t, 2)
	call(6, qwen4ViaV1) // half the keep-alive after its native chat
	eng.waitGens(t, 3)

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if models, want := refreshModels(t, eng), []any{"qwen2.5:0.5b", "qwen2.5:0.5b", "qwen4:35b-a3b"}; !reflect.DeepEqual(models, want) {
		t.Fatalf("refreshes for %v, want %v", models, want)
	}
	if n := eng.count("POST /v1/chat/completions"); n != 5 {
		t.Fatalf("%d calls through /v1, want 5", n)
	}
}

// TestKeepAliveRefreshOllamaOnly: an engine other than Ollama gets no refresh: vLLM, llama-server
// and Strata see the chats and nothing else.
func TestKeepAliveRefreshOllamaOnly(t *testing.T) {
	for _, tc := range []struct{ kind, model string }{
		{"vllm", "qwen2.5-7b"}, {"llama", "llama-3.1-8b"}, {"strata", "qwen4-35b-a3b-unlocked"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			eng, gw := newOpenAIEngine(t, tc.kind), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive = DefaultKeepAlive
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, tc.model)
			stop := startRun(t, env)
			c := gw.next(t)
			for id := uint64(1); id <= 2; id++ {
				if a := c.do(id, "POST", "/v1/chat/completions", chatJSON(tc.model, "hi", false)); a.head.Status != 200 {
					t.Fatalf("request %d: head %+v body %q", id, a.head, a.body())
				}
				waitOut(t, out, fmt.Sprintf("request %d done: 200", id))
			}
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if eng.seen("POST /api/generate") || strings.Contains(out.String(), "keep it loaded") {
				eng.mu.Lock()
				defer eng.mu.Unlock()
				t.Fatalf("hits %q\n%s", eng.hits, out)
			}
		})
	}
}

// TestKeepAliveRefreshFails: a refresh Ollama answers with 500 leaves the call's answer as the
// engine sent it, prints one status line with no prompt or answer text, and changes nothing else:
// the next call in the window gets the same answer and no second refresh.
func TestKeepAliveRefreshFails(t *testing.T) {
	eng, c, out, stop := nativeRunStop(t, nil)
	eng.genStatus.Store(500)
	want := fmt.Sprintf(stubChatAnswer, "qwen2.5:0.5b")
	const failed = "qwen2.5:0.5b: asking Ollama to keep it loaded failed: Ollama answered 500\n"
	for id := uint64(1); id <= 2; id++ {
		a := c.do(id, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "a cedar by the sea", false))
		if a.head.Status != 200 || a.head.Header["Content-Type"] != "application/json" || a.body() != want || a.last.T != "end" {
			t.Fatalf("request %d: head %+v last %+v body %q", id, a.head, a.last, a.body())
		}
		waitOut(t, out, fmt.Sprintf("request %d done: 200", id))
		if id == 1 {
			waitOut(t, out, failed)
		}
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	for f := range len(c.frames) {
		if fr := <-c.frames; fr.ID == 1 || fr.ID == 2 {
			t.Errorf("frame %d after the answers: %+v", f, fr)
		}
	}
	o := out.String()
	if n := strings.Count(o, failed); n != 1 || len(eng.genList(t)) != 1 {
		t.Fatalf("%d failure lines, %d refreshes:\n%s", n, len(eng.genList(t)), o)
	}
	for _, text := range []string{"cedar", "hello from the stub"} {
		if strings.Contains(o, text) {
			t.Errorf("the agent printed %q:\n%s", text, o)
		}
	}
}

// TestKeepAliveNoRefreshAfterFailedCall: only a call through /v1 whose answer went out whole with
// a 2xx status gets a refresh. A call Ollama answered with 500, and a streamed call the gateway
// cancelled mid-answer, get none: after a failed load a refresh would make Ollama load the model
// again.
func TestKeepAliveNoRefreshAfterFailedCall(t *testing.T) {
	eng, c, out, stop := nativeRunStop(t, nil)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "crash", false)); a.head.Status != 500 || a.last.T != "end" {
		t.Fatalf("crash: head %+v last %+v body %q", a.head, a.last, a.body())
	}
	waitOut(t, out, "request 1 done: 500")

	c.send(proto.Frame{T: "req", ID: 2, Method: "POST", Path: "/v1/chat/completions",
		Header: map[string]string{"Content-Type": "application/json"}, Body: []byte(chatJSON("qwen2.5:0.5b", "endless", true))})
	c.waitHead(2)
	eng.waitStarted(t, "endless")
	c.send(proto.Frame{T: "cancel", ID: 2})
	eng.waitAborted(t, "endless")
	waitOut(t, out, "request 2 cancelled")

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if gens := eng.genList(t); len(gens) != 0 || strings.Contains(out.String(), "keep it loaded") {
		t.Fatalf("POST /api/generate %v after a failed and a cancelled call:\n%s", gens, out)
	}
}

// TestKeepAliveRefreshAfterRefusedNativeChat: a native chat starts the window only when Ollama
// answered it with 200, so took its keep-alive. After a native chat Ollama refused with 500, a call
// for the same model through /v1 gets a refresh.
func TestKeepAliveRefreshAfterRefusedNativeChat(t *testing.T) {
	eng, c, out, stop := nativeRunStop(t, nil)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "crash", false)); a.head.Status != 500 || a.last.T != "end" {
		t.Fatalf("native crash: head %+v last %+v body %q", a.head, a.last, a.body())
	}
	waitOut(t, out, "request 1 done: 500")
	if a := c.do(2, "POST", "/v1/chat/completions", qwen4ViaV1); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("through /v1: head %+v last %+v body %q", a.head, a.last, a.body())
	}
	waitOut(t, out, "qwen4:35b-a3b: asked Ollama to keep it loaded for 30 minutes\n")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if hits := withoutOwnCalls(eng.hitList()); !slices.Contains(hits, "POST /api/chat") || eng.count("POST /v1/chat/completions") != 1 {
		t.Fatalf("the calls took the wrong paths: %q", hits)
	}
	if models, want := refreshModels(t, eng), []any{"qwen4:35b-a3b"}; !reflect.DeepEqual(models, want) {
		t.Fatalf("refreshes for %v, want %v\n%s", models, want, out)
	}
}

// TestKeepAliveRefreshCutShort: a refresh that a stop cuts short prints no line. Ollama holds the
// refresh, the producer stops the agent, and the refresh ends with nothing to report.
func TestKeepAliveRefreshCutShort(t *testing.T) {
	eng, c, out, stop := nativeRunStop(t, nil)
	eng.mu.Lock()
	eng.genHold = make(chan struct{}) // never closed: Ollama holds the refresh until the agent goes away
	eng.mu.Unlock()
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("head %+v last %+v body %q", a.head, a.last, a.body())
	}
	eng.waitGens(t, 1)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "keep it loaded") {
		t.Fatalf("a refresh the stop cut short printed a line:\n%s", out)
	}
}

// TestKeepAliveRefreshAfterTranscription: a transcription through /v1, a multipart upload, gets a
// refresh for the model its form names, and the agent prints no transcript text.
func TestKeepAliveRefreshAfterTranscription(t *testing.T) {
	eng, c, out, stop := nativeRunStop(t, nil)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	if err := mw.WriteField("model", "qwen2.5:0.5b"); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("file", "clip.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("RIFF\x24\x00\x00\x00WAVE")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	c.send(proto.Frame{T: "req", ID: 1, Method: http.MethodPost, Path: "/v1/audio/transcriptions",
		Header: map[string]string{"Content-Type": mw.FormDataContentType()}, Body: form.Bytes()})
	if a := c.collect(1); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("head %+v last %+v body %q", a.head, a.last, a.body())
	}
	waitOut(t, out, "qwen2.5:0.5b: asked Ollama to keep it loaded for 30 minutes\n")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	gens := eng.genList(t)
	if want := []map[string]any{{"model": "qwen2.5:0.5b", "keep_alive": "30m0s"}}; !reflect.DeepEqual(gens, want) {
		t.Fatalf("POST /api/generate %v, want %v\n%s", gens, want, out)
	}
	if strings.Contains(out.String(), "cedar") {
		t.Fatalf("the agent printed the transcript:\n%s", out)
	}
}
