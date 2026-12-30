package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestLongCallsKeepTheConnection runs the completion path kk-macbook's closes lined up with on 13
// December 2026, through the agent and gateway as they ship, at the production figures, on one
// fake clock that both sides' heartbeats and the hub's limits run on: a 2-slot box, the gateway
// and the agent each pinging every 15 s and giving up after 45 s with no frame, the agent's 10 s
// send timeout as it ships (on the wall clock). Two batch calls wait on an engine that sends nothing, headers
// included, through two minutes of pings. Then a native answer of 600 KB goes out as one body
// frame, the shape the agent makes of Ollama's /api/chat answer, with head and end around it; a
// minute later a /v1 answer of the same size goes out in 32 KiB frames, the shape the passthrough
// relays. A streamed call then passes the 5-minute first-byte limit and the gateway cancels it.
// The box keeps its one connection and the gateway logs no close. The test reproduced none of
// kk-macbook's closes: it guards the completion path and rules it out under these conditions.
func TestLongCallsKeepTheConnection(t *testing.T) {
	const box, model, answer = "longcalls", "qwen4:35b-a3b", 600 << 10
	logs := &lockedBuffer{} // the hub's lines go to the standard logger
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After, func(h *gateway.Hub) { h.AfterFunc = clock.AfterFunc })
	if h := s.hub; h.Slots != 2 || h.PingEvery != 15*time.Second || h.OfflineAfter != 45*time.Second ||
		h.FirstByte != 5*time.Minute || h.Total != 10*time.Minute || h.SendTimeout != 10*time.Second {
		t.Fatalf("hub limits are not the production figures: %d slots, ping %v, offline %v, first byte %v, total %v, send %v",
			h.Slots, h.PingEvery, h.OfflineAfter, h.FirstByte, h.Total, h.SendTimeout)
	}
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
	}
	key := enroll(t, s, s.url, box, model, env, out)
	eng.mu.Lock()
	eng.Hold, eng.Pad = make(chan struct{}), answer
	eng.mu.Unlock()
	env.Now, env.After = clock.Now, clock.After // PingEvery 15 s and Silence 45 s, as they ship
	runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	connected := func(what string) {
		t.Helper()
		cs, err := s.st.ListConnections(t.Context(), box)
		if err != nil || len(cs) != 1 || cs[0].DisconnectedAt != nil || !s.hub.Online(box) {
			t.Fatalf("%s: connections %+v %v, want the one, still open\nagent:\n%s\ngateway:\n%s", what, cs, err, out, logs)
		}
	}
	// beats moves the clock on 15 s n times, each once both heartbeats wait on it, and waits for the
	// gateway to hear from the agent at the new time. The clock stands still meanwhile, so patience is wall
	// time alone: the gateway reads the box's row between two beats, which a busy computer can hold up for
	// seconds.
	const patience = 30 * time.Second
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("%d timers are due within 15 s, and two heartbeats make 2", clock.waiting(15*time.Second))
		}
	})
	beats := func(what string, n int) {
		t.Helper()
		for range n {
			waitFor(t, "both heartbeats", patience, func() bool { return clock.waiting(15*time.Second) == 2 })
			clock.advance(15 * time.Second)
			now := clock.Now()
			waitFor(t, "a frame from the agent", patience, func() bool {
				c := s.card(t, box)
				return c.LastSeen != nil && c.LastSeen.Equal(now)
			})
		}
		connected(what)
	}
	type reply struct {
		code int
		body []byte
	}
	call := func(body map[string]any) <-chan reply {
		ch := make(chan reply, 1)
		body["model"] = model
		body["messages"] = []map[string]string{{"role": "user", "content": "Write a long story."}}
		b, _ := json.Marshal(body)
		go func() {
			resp, err := http.DefaultClient.Do(s.boxRequest(context.Background(), box, http.MethodPost, "/v1/chat/completions", key, b))
			if err != nil {
				ch <- reply{}
				return
			}
			rb, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			ch <- reply{resp.StatusCode, rb}
		}()
		return ch
	}
	answered := func(what string, ch <-chan reply) {
		t.Helper()
		select {
		case r := <-ch:
			if r.code != http.StatusOK || len(r.body) < answer || !bytes.Contains(r.body, []byte(" more more")) {
				t.Fatalf("%s: %d, %d bytes\nagent:\n%s\ngateway:\n%s", what, r.code, len(r.body), out, logs)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("%s got no answer\nagent:\n%s\ngateway:\n%s", what, out, logs)
		}
	}
	chats := func(n int) {
		t.Helper()
		waitFor(t, "the calls at the engine", 5*time.Second, func() bool { return len(eng.Requests()) == n })
	}

	native := call(map[string]any{"stream": false})
	chats(1)
	passthrough := call(map[string]any{"stream": false, "user": "u1"}) // a field the native chat cannot carry takes the /v1 passthrough
	chats(2)
	if r := eng.Requests(); r[0].Path != "/api/chat" || r[1].Path != "/v1/chat/completions" {
		t.Fatalf("engine paths %s and %s, want /api/chat and /v1/chat/completions", r[0].Path, r[1].Path)
	}
	beats("two batch calls waiting on the engine", 8)

	eng.Hold <- struct{}{} // the native answer: head, one 600 KB body frame, end
	answered("the native batch call", native)
	beats("one batch call answered, one waiting", 4)

	eng.Hold <- struct{}{} // the /v1 answer: head, 32 KiB body frames, end
	answered("the passthrough batch call", passthrough)
	beats("both batch calls answered", 4)

	streamed := call(map[string]any{"stream": true})
	chats(3)
	beats("a streamed call waiting for its first byte", 20) // 5 minutes
	select {
	case r := <-streamed:
		if r.code != http.StatusGatewayTimeout {
			t.Fatalf("streamed call past the first-byte limit: %d %s", r.code, r.body)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("streamed call got no answer\nagent:\n%s", out)
	}
	waitFor(t, "the agent's cancel", 5*time.Second, func() bool { return strings.Contains(out.String(), "request 3 cancelled") })
	beats("after the cancel", 4)

	if strings.Contains(logs.String(), "connection closed") {
		t.Fatalf("the gateway logged a close:\n%s", logs)
	}
	for _, s := range []string{"disconnected", "no word from the gateway", "sending a ping failed"} {
		if strings.Contains(out.String(), s) {
			t.Fatalf("the agent lost its connection:\n%s", out)
		}
	}
}
