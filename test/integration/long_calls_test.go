package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestLongCallsKeepTheConnection runs what kk-macbook ran on 13 December 2026, with the heartbeat
// figures divided by 75 and the agent's 10 s send timeout as it ships: a 2-slot box with two batch
// calls in flight, an engine that sends nothing, headers included, until each answer is done, the
// gateway pinging every 200 ms and giving up after 600 ms of silence, the agent the same. Each
// answer takes 2.5 s, over four silence windows, and a streamed call passes the first-byte limit
// and is cancelled. The box keeps its one connection throughout: the relay closes nothing while
// calls wait on the engine, while an answer goes out, or when the gateway cancels a call. An
// agent whose read loop waited on the engine fails it with 503.
func TestLongCallsKeepTheConnection(t *testing.T) {
	const box, model = "longcalls", "qwen4:35b-a3b"
	beat := 200 * time.Millisecond
	s := startSite(t, time.Now, time.After, func(h *gateway.Hub) {
		h.PingEvery, h.OfflineAfter, h.FirstByte = beat, 3*beat, 1500*time.Millisecond
	})
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		model:          engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b": engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	t.Cleanup(eng.Close)
	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Max", MemoryGB: 48, OS: "macOS 26.1", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "kk-macbook" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: beat,
		Silence:   3 * beat,
	}
	key := enroll(t, s, s.url, box, model, env, out)
	eng.mu.Lock()
	eng.Think = 2500 * time.Millisecond
	eng.mu.Unlock()
	runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	call := func(stream bool) <-chan int {
		ch := make(chan int, 1)
		b, _ := json.Marshal(map[string]any{"model": model, "stream": stream,
			"messages": []map[string]string{{"role": "user", "content": "Write a long story."}}})
		go func() {
			resp, err := http.DefaultClient.Do(s.boxRequest(context.Background(), box, http.MethodPost, "/v1/chat/completions", key, b))
			if err != nil {
				ch <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			ch <- resp.StatusCode
		}()
		return ch
	}
	first := call(false)
	pause(t.Context(), 500*time.Millisecond)
	second := call(false)
	for i, ch := range []<-chan int{first, second} {
		select {
		case code := <-ch:
			if code != http.StatusOK {
				t.Fatalf("batch call %d: %d\n%s", i+1, code, out)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("batch call %d got no answer\n%s", i+1, out)
		}
	}
	select {
	case code := <-call(true):
		if code != http.StatusGatewayTimeout {
			t.Fatalf("streamed call past the first-byte limit: %d\n%s", code, out)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("streamed call got no answer\n%s", out)
	}
	pause(t.Context(), 4*beat) // a close the cancel caused would land by now

	cs, err := s.st.ListConnections(t.Context(), box)
	if err != nil || len(cs) != 1 || cs[0].DisconnectedAt != nil || !s.hub.Online(box) {
		t.Fatalf("connections %+v %v, want the one, still open\n%s", cs, err, out)
	}
	if strings.Contains(out.String(), "disconnected") || strings.Contains(out.String(), "no word from the gateway") {
		t.Fatalf("the agent lost its connection:\n%s", out)
	}
}
