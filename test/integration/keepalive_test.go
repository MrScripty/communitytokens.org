package integration

import (
	"context"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestKeepAliveRefreshEndToEnd: a consumer's chat for Qwen4 that carries a field the native chat
// drops goes through Ollama's OpenAI-compatible API. Once the answer is back, the agent asks the
// engine to keep the model loaded for its keep-alive with POST /api/generate, which carries the
// model and the keep-alive and no prompt, and prints that Ollama took it.
func TestKeepAliveRefreshEndToEnd(t *testing.T) {
	const box, model = "warmbox", "qwen4:35b-a3b"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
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
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "warm-mbp" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: time.Hour,
		Silence:   time.Hour,
		KeepAlive: agent.DefaultKeepAlive,
	}
	enroll(t, s, s.url, box, model, env, out)
	runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	key := s.issueKey(t)
	st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key,
		[]byte(`{"model":"`+model+`","user":"u1","messages":[{"role":"user","content":"Write a two-line poem about sharing a laptop."}]}`))
	if st != 200 || !strings.Contains(string(b), strings.Join(StubAnswer, "")) {
		t.Fatalf("chat: %d %s", st, b)
	}
	if reqs := eng.Requests(); len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("engine got %+v", reqs)
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(out.String(), model+": asked Ollama to keep it loaded for 30 minutes\n"); {
		if time.Now().After(deadline) {
			t.Fatalf("the agent printed no refresh:\n%s", out)
		}
		pause(t.Context(), 10*time.Millisecond)
	}
	if got, want := eng.Refreshes(), []map[string]any{{"model": model, "keep_alive": "30m0s"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("POST /api/generate %v, want %v", got, want)
	}
	if strings.Contains(out.String(), "poem") || strings.Contains(out.String(), "neighbour") {
		t.Errorf("agent output holds prompt or answer text:\n%s", out)
	}
}
