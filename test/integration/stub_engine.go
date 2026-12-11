// Package integration runs the gateway, the agent and an engine together in one process: the
// stub engine below, always, and the laptop's Ollama when CT_REAL_ENGINE=1.
package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// StubEngine is an OpenAI-compatible engine for tests only: it answers Ollama's detection calls
// with replies captured from Ollama 0.40.21 and streams a fixed answer in Ollama's chunk shape.
// The product never uses it.
type StubEngine struct {
	URL string

	// Reasoning is streamed before the answer, as Qwen4 on Ollama does whatever the request asks.
	Reasoning []string

	srv      *httptest.Server
	tags     []byte
	show     map[string][]byte
	mu       sync.Mutex
	requests []StubRequest
}

// StubRequest is one chat completion as the engine received it.
type StubRequest struct {
	Header http.Header
	Body   []byte
}

// StubAnswer is what the stub says, one word per chunk.
var StubAnswer = []string{"Two ", "screens ", "glow ", "on ", "one ", "street, ", "a ", "neighbour's ", "laptop ", "answers ", "mine."}

// StubPromptTokens is the prompt size the stub reports for every request.
const StubPromptTokens = 21

// NewStubEngine serves tags at /api/tags and show[model] at /api/show; a model without a show
// reply gets 404 there, as a model Ollama cannot read would.
func NewStubEngine(tags []byte, show map[string][]byte) *StubEngine {
	e := &StubEngine{tags: tags, show: show}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"version":"0.40.21"}`)
	})
	m.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) { w.Write(e.tags) })
	m.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		json.NewDecoder(r.Body).Decode(&req)
		b, ok := e.show[req.Model]
		if !ok {
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
			return
		}
		w.Write(b)
	})
	m.HandleFunc("POST /v1/chat/completions", e.chat)
	e.srv = httptest.NewServer(m)
	e.URL = e.srv.URL
	return e
}

// Close stops the engine.
func (e *StubEngine) Close() {
	e.srv.CloseClientConnections()
	e.srv.Close()
}

// Requests returns the chat completions received so far.
func (e *StubEngine) Requests() []StubRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]StubRequest(nil), e.requests...)
}

func (e *StubEngine) chat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.requests = append(e.requests, StubRequest{Header: r.Header.Clone(), Body: body})
	reasoning := e.Reasoning
	e.mu.Unlock()
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, `{"error":{"message":"invalid body"}}`, http.StatusBadRequest)
		return
	}
	completion := len(reasoning) + len(StubAnswer)
	usage := map[string]int{"prompt_tokens": StubPromptTokens, "completion_tokens": completion, "total_tokens": StubPromptTokens + completion}
	if !req.Stream {
		w.Header().Set("Content-Type", "application/json")
		msg := map[string]string{"role": "assistant", "content": strings.Join(StubAnswer, "")}
		if len(reasoning) > 0 {
			msg["reasoning"] = strings.Join(reasoning, "")
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-stub", "object": "chat.completion", "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "stop"}}, "usage": usage})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	f, _ := w.(http.Flusher)
	chunk := func(choices []any, extra map[string]any) bool {
		c := map[string]any{"id": "chatcmpl-stub", "object": "chat.completion.chunk", "created": time.Now().Unix(),
			"model": req.Model, "system_fingerprint": "fp_ollama", "choices": choices}
		for k, v := range extra {
			c[k] = v
		}
		b, _ := json.Marshal(c)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		if f != nil {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			return false
		case <-time.After(5 * time.Millisecond):
			return true
		}
	}
	delta := func(d map[string]string) []any {
		return []any{map[string]any{"index": 0, "delta": d, "finish_reason": nil}}
	}
	if !chunk(delta(map[string]string{"role": "assistant", "content": ""}), nil) {
		return
	}
	for _, s := range reasoning {
		if !chunk(delta(map[string]string{"content": "", "reasoning": s}), nil) {
			return
		}
	}
	for _, s := range StubAnswer {
		if !chunk(delta(map[string]string{"content": s}), nil) {
			return
		}
	}
	if !chunk([]any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}}, nil) {
		return
	}
	if !chunk([]any{}, map[string]any{"usage": usage}) {
		return
	}
	io.WriteString(w, "data: [DONE]\n\n")
}
