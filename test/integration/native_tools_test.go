package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestNativeToolsEndToEnd: on a box that allows tools, a consumer's streamed chat for Qwen4 with
// tools goes through the gateway and the agent to Ollama's /api/chat with thinking off, the
// keep-alive and the tools. The engine's tool call, sent with no id as Ollama's API documentation
// shows it, reaches the consumer as an OpenAI tool_call delta with an id, index 0, the name and the
// arguments as a JSON string, then finish_reason "tool_calls". The consumer's follow-up, the call
// and the tool's result in the shape the messenger sends, goes to /api/chat in the native shape,
// with the tool's name, and gets the answer. Neither call needs a keep-alive refresh, and the
// agent's output holds no prompt, argument, result or answer text.
func TestNativeToolsEndToEnd(t *testing.T) {
	const box, model = "toolbox", "qwen4:35b-a3b"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		model:          engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b": engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	eng.CallTool = "get_weather"
	t.Cleanup(eng.Close)
	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:      func() string { return "tool-mbp" },
		PollEvery:     100 * time.Millisecond,
		PingEvery:     time.Hour,
		Silence:       time.Hour,
		KeepAlive:     agent.DefaultKeepAlive,
		AllowTools:    true,
		AllowToolsSet: true,
	}
	enroll(t, s, s.url, box, model, env, out)
	runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })
	key := s.issueKey(t)

	tools := []any{map[string]any{"type": "function", "function": map[string]any{"name": "get_weather",
		"description": "Get the weather in a city", "parameters": map[string]any{"type": "object",
			"properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}}
	question := map[string]any{"role": "user", "content": "What is the weather in Vancouver?"}
	first, _ := json.Marshal(map[string]any{"model": model, "stream": true, "messages": []any{question},
		"tools": tools, "tool_choice": "auto"})
	st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, first)
	if st != http.StatusOK {
		t.Fatalf("first round: %d %s", st, b)
	}
	reqs := eng.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/chat" {
		t.Fatalf("first round: the engine got %+v", reqs)
	}
	var sent struct {
		Think     *bool            `json:"think"`
		KeepAlive string           `json:"keep_alive"`
		Tools     []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil || sent.Think == nil || *sent.Think || sent.KeepAlive != "30m0s" ||
		len(sent.Tools) != 1 || sent.Tools[0]["type"] != "function" {
		t.Fatalf("first round: Ollama got %s (%v)", reqs[0].Body, err)
	}

	type call struct {
		ID       string `json:"id"`
		Index    *int   `json:"index"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	var calls []call
	finish, done := "", false
	for _, ev := range strings.Split(string(b), "\n\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(ev), "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			done = true
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []call `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("first round: chunk %q: %v", data, err)
		}
		for _, ch := range c.Choices {
			calls = append(calls, ch.Delta.ToolCalls...)
			if ch.Delta.Content != "" {
				t.Errorf("first round: content %q", ch.Delta.Content)
			}
			if ch.FinishReason != nil {
				finish = *ch.FinishReason
			}
		}
	}
	if len(calls) != 1 || !done || finish != "tool_calls" {
		t.Fatalf("first round: calls %+v, finish %q, done %v:\n%s", calls, finish, done, b)
	}
	if c := calls[0]; !strings.HasPrefix(c.ID, "call_") || c.Index == nil || *c.Index != 0 || c.Type != "function" ||
		c.Function.Name != "get_weather" || c.Function.Arguments != `{"city":"Vancouver"}` {
		t.Fatalf("first round: call %+v", c)
	}

	// The second round, as the messenger builds it: no tools, the call, and the tool's result.
	follow, _ := json.Marshal(map[string]any{"model": model, "stream": true, "messages": []any{question,
		map[string]any{"role": "assistant", "content": nil, "tool_calls": calls},
		map[string]any{"role": "tool", "tool_call_id": calls[0].ID, "content": "Rain, 7 degrees."}}})
	st, b = s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, follow)
	if st != http.StatusOK || !strings.Contains(string(b), "neighbour") || !strings.Contains(string(b), `"finish_reason":"stop"`) {
		t.Fatalf("second round: %d %s", st, b)
	}
	reqs = eng.Requests()
	if len(reqs) != 2 || reqs[1].Path != "/api/chat" {
		t.Fatalf("second round: the engine got %+v", reqs)
	}
	var msgs struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(reqs[1].Body, &msgs); err != nil || len(msgs.Messages) != 3 {
		t.Fatalf("second round: Ollama got %s (%v)", reqs[1].Body, err)
	}
	asked, _ := msgs.Messages[1]["tool_calls"].([]any)
	result := msgs.Messages[2]
	if len(asked) != 1 || !strings.Contains(string(reqs[1].Body), `"arguments":{"city":"Vancouver"}`) ||
		result["role"] != "tool" || result["tool_name"] != "get_weather" || result["tool_call_id"] != calls[0].ID ||
		result["content"] != "Rain, 7 degrees." {
		t.Fatalf("second round: Ollama got %s", reqs[1].Body)
	}

	waitFor(t, "the agent's second request line", 5*time.Second, func() bool { return strings.Contains(out.String(), "request 2 done: 200") })
	if r := eng.Refreshes(); len(r) != 0 {
		t.Errorf("native calls needed no refresh, and the agent sent %v", r)
	}
	for _, text := range []string{"Vancouver", "weather", "Rain", "neighbour", "OpenAI-compatible API"} {
		if strings.Contains(out.String(), text) {
			t.Errorf("the agent printed %q:\n%s", text, out)
		}
	}
}
