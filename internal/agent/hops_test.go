package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// headFirstEngine stands in front of the stub engine. Once armed, a chat's answer head goes back
// as soon as the engine sends it and the body follows delay later, as an engine that answers with
// its head before the first token does. Every other call passes straight through.
type headFirstEngine struct {
	srv   *httptest.Server
	armed atomic.Bool
}

func newHeadFirstEngine(t *testing.T, eng *stubEngine, delay time.Duration) *headFirstEngine {
	target, err := url.Parse(eng.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h := &headFirstEngine{}
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.FlushInterval = -1
	rp.ModifyResponse = func(resp *http.Response) error {
		if p := resp.Request.URL.Path; h.armed.Load() && (p == "/v1/chat/completions" || p == "/api/chat") {
			resp.Body = &lateBody{ReadCloser: resp.Body, done: resp.Request.Context().Done(), delay: delay}
		}
		return nil
	}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rp.ServeHTTP(headFlusher{w}, r)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// headFlusher sends the answer's head as soon as it is written.
type headFlusher struct{ http.ResponseWriter }

func (f headFlusher) WriteHeader(code int) {
	f.ResponseWriter.WriteHeader(code)
	_ = http.NewResponseController(f.ResponseWriter).Flush()
}

func (f headFlusher) Unwrap() http.ResponseWriter { return f.ResponseWriter }

// lateBody holds back the first read of an answer body for delay.
type lateBody struct {
	io.ReadCloser
	done   <-chan struct{}
	delay  time.Duration
	waited bool
}

func (b *lateBody) Read(p []byte) (int, error) {
	if !b.waited {
		b.waited = true
		select {
		case <-time.After(b.delay):
		case <-b.done:
			return 0, io.ErrUnexpectedEOF
		}
	}
	return b.ReadCloser.Read(p)
}

// endTiming is the timing an end frame carries, read through JSON so that a frame type without the
// field reads as none.
func endTiming(t *testing.T, a answer) map[string]*int {
	t.Helper()
	b, err := json.Marshal(a.last)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Timing map[string]*int `json:"timing"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v.Timing
}

// TestAgentReportsEngineTiming: the end frame carries the agent's own marks, durations from the
// req frame's arrival on the agent's clock: when it sent the request to the engine and when the
// engine's first answer byte came. The first byte is the body's, so an engine whose head comes
// 300 ms before its body shows the 300 ms. Through the /v1 passthrough and Ollama's native chat,
// streamed and not. A request the agent refuses never reaches the engine and carries none.
func TestAgentReportsEngineTiming(t *testing.T) {
	const delay = 300 * time.Millisecond
	eng, gw := newStubEngine(t), newFakeGateway(t)
	front := newHeadFirstEngine(t, eng, delay)
	env, _ := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, front.srv.URL, "qwen2.5:0.5b", "qwen4:35b-a3b")
	startRun(t, env)
	c := gw.next(t)
	front.armed.Store(true)

	id := uint64(0)
	for _, tc := range []struct {
		name, model string
		stream      bool
	}{
		{"/v1 streamed", "qwen2.5:0.5b", true},
		{"/v1 not streamed", "qwen2.5:0.5b", false},
		{"native streamed", "qwen4:35b-a3b", true},
		{"native not streamed", "qwen4:35b-a3b", false},
	} {
		id++
		a := c.do(id, "POST", "/v1/chat/completions", chatJSON(tc.model, "hi", tc.stream))
		if a.head.Status != 200 || a.last.T != "end" {
			t.Fatalf("%s: head %+v last %+v", tc.name, a.head, a.last)
		}
		tm := endTiming(t, a)
		sent, first := tm["engine_sent_ms"], tm["engine_first_byte_ms"]
		if sent == nil || first == nil {
			t.Errorf("%s: the end frame carries timing %v, want engine_sent_ms and engine_first_byte_ms", tc.name, tm)
			continue
		}
		if *sent < 0 || *first-*sent < int(delay.Milliseconds())-1 || *first > 5000 {
			t.Errorf("%s: engine sent at %d ms and first byte at %d ms, want the first byte %v or more after the send",
				tc.name, *sent, *first, delay)
		}
	}

	id++
	a := c.do(id, "POST", "/v1/chat/completions", chatJSON("llama3.2:3b", "hi", true))
	if a.head.Status != 400 || a.last.T != "end" {
		t.Fatalf("unshared model: head %+v last %+v", a.head, a.last)
	}
	if tm := endTiming(t, a); tm != nil {
		t.Errorf("a refused request's end frame carries timing %v", tm)
	}
}
