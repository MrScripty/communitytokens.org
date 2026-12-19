package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// nativeRun starts the agent sharing Qwen4, whose card turns thinking off, and qwen2.5, whose
// does not, with the default keep-alive. It returns the engine, the gateway's side of the
// connection and the agent's output.
func nativeRun(t *testing.T) (*stubEngine, *gwConn, *syncBuf) {
	t.Helper()
	return nativeRunWith(t, nil)
}

func nativeRunWith(t *testing.T, tweak func(*Env)) (*stubEngine, *gwConn, *syncBuf) {
	t.Helper()
	eng, c, out, _ := nativeRunStop(t, tweak)
	return eng, c, out
}

// nativeRunStop is nativeRunWith, and returns stop as well, which ends the run and returns once
// every call the agent started has returned.
func nativeRunStop(t *testing.T, tweak func(*Env)) (*stubEngine, *gwConn, *syncBuf, func() error) {
	t.Helper()
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.KeepAlive = DefaultKeepAlive
	if tweak != nil {
		tweak(&env)
	}
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	stop := startRun(t, env)
	c := gw.next(t)
	ms := c.hello.Card.Models
	if len(ms) != 2 || string(ms[0].ThinkOff) != `{"think":false}` || len(ms[1].ThinkOff) != 0 {
		t.Fatalf("card models %+v", ms)
	}
	return eng, c, out, stop
}

// lastBody is the body of the engine's latest chat request, decoded.
func (e *stubEngine) lastBody(t *testing.T) map[string]any {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bodies) == 0 {
		t.Fatal("the engine got no chat")
	}
	var m map[string]any
	if err := json.Unmarshal(e.bodies[len(e.bodies)-1], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// numPredict is options.num_predict in a body Ollama got, or nil.
func numPredict(body map[string]any) any {
	opts, _ := body["options"].(map[string]any)
	return opts["num_predict"]
}

type oaChunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int               `json:"index"`
		Delta        map[string]string `json:"delta"`
		FinishReason *string           `json:"finish_reason"`
	} `json:"choices"`
	Usage *oaUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

type oaUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// sseData splits a relayed event stream into its data payloads, checking each event's framing.
func sseData(t *testing.T, s string) []string {
	t.Helper()
	if !strings.HasSuffix(s, "\n\n") {
		t.Fatalf("stream does not end an event: %q", s)
	}
	var out []string
	for _, ev := range strings.Split(strings.TrimSuffix(s, "\n\n"), "\n\n") {
		d, ok := strings.CutPrefix(ev, "data: ")
		if !ok || strings.Contains(d, "\n") {
			t.Fatalf("event %q", ev)
		}
		out = append(out, d)
	}
	return out
}

// streamed decodes a relayed stream's chunks, the [DONE] marker excluded, and the joined content.
func streamed(t *testing.T, s string) (chunks []oaChunk, content string, done bool) {
	t.Helper()
	for _, d := range sseData(t, s) {
		if d == "[DONE]" {
			done = true
			continue
		}
		var c oaChunk
		if err := json.Unmarshal([]byte(d), &c); err != nil {
			t.Fatalf("chunk %q: %v", d, err)
		}
		for _, ch := range c.Choices {
			content += ch.Delta["content"]
		}
		chunks = append(chunks, c)
	}
	return chunks, content, done
}

// TestNativeStreamed: a streamed chat for a model with thinking off reaches Ollama's /api/chat
// with "think": false and only the translated fields, and comes back as OpenAI's chunks: the role
// and the first words, the rest of the words, a finish reason, the usage report and [DONE].
func TestNativeStreamed(t *testing.T) {
	eng, c, out := nativeRun(t)
	before := eng.hitList()
	// Every field the translation carries, in each form it takes, and the fields the gateway adds:
	// stream_options asking for usage, n of 1 and the card's "think": false. A null is left out.
	body := `{"model":"qwen4:35b-a3b","stream":true,"messages":[
{"role":"user","content":"first words"},
{"role":"assistant","content":null,"tool_calls":null},
{"role":"user","content":[{"type":"text","text":"line one"},{"type":"text","text":"line two"}]}],
"max_tokens":64,"max_completion_tokens":200,"temperature":0.2,"top_p":0.9,"seed":1,"stop":"END",
"stream_options":{"include_usage":true},"think":false,"n":1,"tools":null}`
	a := c.do(1, "POST", "/v1/chat/completions", body)

	if after := withoutLoadedReads(eng.hitList()[len(before):]); !reflect.DeepEqual(after, []string{"POST /api/chat"}) {
		t.Fatalf("the engine saw %q", after)
	}
	want := map[string]any{"model": "qwen4:35b-a3b", "stream": true, "think": false, "keep_alive": "30m0s",
		"messages": []any{
			map[string]any{"role": "user", "content": "first words"},
			map[string]any{"role": "assistant", "content": ""},
			map[string]any{"role": "user", "content": "line one\nline two"}},
		// No num_ctx: Qwen4's Modelfile sets none, so Ollama serves the context it chooses itself.
		"options": map[string]any{"num_predict": 64.0, "temperature": 0.2, "top_p": 0.9, "seed": 1.0, "stop": []any{"END"}}}
	if got := eng.lastBody(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("Ollama got %v\nwant %v", got, want)
	}

	if a.head.Status != 200 || a.head.Header["Content-Type"] != "text/event-stream" || a.last.T != "end" {
		t.Fatalf("head %+v last %+v", a.head, a.last)
	}
	chunks, content, done := streamed(t, a.body())
	if content != "tok0 tok1 tok2 " || !done || len(chunks) != 5 {
		t.Fatalf("content %q, done %v, %d chunks: %s", content, done, len(chunks), a.body())
	}
	for i, ch := range chunks {
		if !strings.HasPrefix(ch.ID, "chatcmpl-") || ch.ID != chunks[0].ID || ch.Object != "chat.completion.chunk" ||
			ch.Model != "qwen4:35b-a3b" {
			t.Errorf("chunk %d: %+v", i, ch)
		}
	}
	if d := chunks[0].Choices[0].Delta; d["role"] != "assistant" || d["content"] != "tok0 " || chunks[0].Choices[0].FinishReason != nil {
		t.Errorf("first chunk %+v", chunks[0])
	}
	if _, role := chunks[1].Choices[0].Delta["role"]; role {
		t.Errorf("role sent twice: %+v", chunks[1])
	}
	if f := chunks[3].Choices; len(f) != 1 || f[0].FinishReason == nil || *f[0].FinishReason != "stop" || len(f[0].Delta) != 0 {
		t.Errorf("finish chunk %s", a.body())
	}
	if u := chunks[4]; len(u.Choices) != 0 || u.Usage == nil || *u.Usage != (oaUsage{7, 3, 10}) {
		t.Errorf("usage chunk %+v", u)
	}
	if !strings.Contains(a.body(), `"choices":[],`) {
		t.Errorf("the usage chunk's choices is not an empty list: %s", a.body())
	}
	waitOut(t, out, "request 1: qwen4:35b-a3b")
	waitOut(t, out, "request 1 done: 200, 7 prompt + 3 completion tokens")
	for _, text := range []string{"first words", "line one", "tok0"} {
		if strings.Contains(out.String(), text) {
			t.Errorf("the agent printed %q:\n%s", text, out)
		}
	}
}

// TestNativeNotStreamed: without stream, Ollama is asked not to stream (its own default is to
// stream) and the answer is one OpenAI chat.completion body with the usage report; with no
// max_tokens the answer is held to 4096 tokens. Thinking that comes back anyway goes in
// reasoning, as Ollama's /v1 writes it.
func TestNativeNotStreamed(t *testing.T) {
	eng, c, _ := nativeRun(t)
	for i, tc := range []struct{ first, content, reasoning string }{
		{"hi", "tok0 tok1 tok2 ", ""},
		{"tagged", "Hello there", ""},
		{"blank", "Hello", ""},
		{"ponder", "tok0 tok1 tok2 ", "Hmm."},
	} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"`+tc.first+`"}]}`)
		got := eng.lastBody(t)
		if got["stream"] != false || got["think"] != false || numPredict(got) != 4096.0 {
			t.Fatalf("%s: Ollama got %v", tc.first, got)
		}
		if a.head.Status != 200 || !strings.HasPrefix(a.head.Header["Content-Type"], "application/json") || a.last.T != "end" {
			t.Fatalf("%s: head %+v last %+v", tc.first, a.head, a.last)
		}
		var r struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Model   string `json:"model"`
			Choices []struct {
				Message      map[string]string `json:"message"`
				FinishReason string            `json:"finish_reason"`
			} `json:"choices"`
			Usage oaUsage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(a.body()), &r); err != nil {
			t.Fatalf("%s: %q: %v", tc.first, a.body(), err)
		}
		wantMsg := map[string]string{"role": "assistant", "content": tc.content}
		if tc.reasoning != "" {
			wantMsg["reasoning"] = tc.reasoning
		}
		if !strings.HasPrefix(r.ID, "chatcmpl-") || r.Object != "chat.completion" || r.Model != "qwen4:35b-a3b" ||
			len(r.Choices) != 1 || !reflect.DeepEqual(r.Choices[0].Message, wantMsg) || r.Choices[0].FinishReason != "stop" ||
			r.Usage != (oaUsage{7, 3, 10}) && tc.first == "hi" {
			t.Errorf("%s: %s", tc.first, a.body())
		}
	}
}

// TestNativeLengthStop: max_tokens becomes options.num_predict, and an answer cut there finishes
// with "length".
func TestNativeLengthStop(t *testing.T) {
	eng, c, _ := nativeRun(t)
	a := c.do(1, "POST", "/v1/chat/completions", `{"model":"qwen4:35b-a3b","stream":true,"max_tokens":5,"messages":[{"role":"user","content":"long"}]}`)
	if n := numPredict(eng.lastBody(t)); n != 5.0 {
		t.Fatalf("num_predict %v", n)
	}
	chunks, content, done := streamed(t, a.body())
	if content != "w0 w1 w2 w3 w4 " || !done {
		t.Fatalf("content %q done %v", content, done)
	}
	var finish string
	var usage *oaUsage
	for _, ch := range chunks {
		for _, x := range ch.Choices {
			if x.FinishReason != nil {
				finish = *x.FinishReason
			}
		}
		if ch.Usage != nil {
			usage = ch.Usage
		}
	}
	if finish != "length" || usage == nil || usage.CompletionTokens != 5 {
		t.Fatalf("finish %q usage %+v", finish, usage)
	}
	// max_completion_tokens alone, and the smaller of the two when both are set.
	for body, want := range map[string]float64{
		`{"model":"qwen4:35b-a3b","max_completion_tokens":7,"messages":[{"role":"user","content":"hi"}]}`:                     7,
		`{"model":"qwen4:35b-a3b","max_tokens":9,"max_completion_tokens":30,"messages":[{"role":"user","content":"hi"}]}`:     9,
		`{"model":"qwen4:35b-a3b","max_tokens":-1,"max_completion_tokens":0,"messages":[{"role":"user","content":"hi"}]}`:     4096,
		`{"model":"qwen4:35b-a3b","max_tokens":12.5,"max_completion_tokens":"8","messages":[{"role":"user","content":"hi"}]}`: 4096,
	} {
		c.do(2, "POST", "/v1/chat/completions", body)
		if n := numPredict(eng.lastBody(t)); n != want {
			t.Errorf("%s: num_predict %v, want %v", body, n, want)
		}
	}
}

// TestNativeEngineErrors: an engine that refuses the call gives the caller an OpenAI-style error
// with the engine's status; one that fails mid-answer ends the stream with an error event, and
// one that stops without its done line ends the request with the relay's error.
func TestNativeEngineErrors(t *testing.T) {
	_, c, out := nativeRun(t)
	for i, tc := range []struct {
		first, msg, typ string
		status          int
	}{
		{"missing", "model 'qwen4:35b-a3b' not found", "not_found_error", 404},
		{"crash", "llama runner process has terminated", "api_error", 500},
		{"garbled", "engine answered 502", "api_error", 502},
	} {
		for _, stream := range []bool{true, false} {
			a := c.do(uint64(10*i+1), "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", tc.first, stream))
			var e oaChunk
			if a.head.Status != tc.status || a.head.Header["Content-Type"] != "application/json" || a.last.T != "end" ||
				json.Unmarshal([]byte(a.body()), &e) != nil || e.Error == nil || e.Error.Message != tc.msg || e.Error.Type != tc.typ {
				t.Errorf("%s (stream %v): head %+v body %q last %+v", tc.first, stream, a.head, a.body(), a.last)
			}
		}
	}
	waitOut(t, out, "done: 404, ")

	a := c.do(40, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "midfail", true))
	d := sseData(t, a.body())
	var e oaChunk
	if a.head.Status != 200 || a.last.T != "end" || len(d) != 2 || json.Unmarshal([]byte(d[1]), &e) != nil || e.Error == nil ||
		e.Error.Message != "an error was encountered while running the model" || strings.Contains(a.body(), "[DONE]") {
		t.Errorf("midfail: head %+v body %q last %+v", a.head, a.body(), a.last)
	}
	waitOut(t, out, "the engine stopped with an error")

	a = c.do(41, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "cut", true))
	if a.head.Status != 200 || a.last.T != "error" || a.last.Err != "engine stopped mid-answer" || strings.Contains(a.body(), "[DONE]") {
		t.Errorf("cut: head %+v body %q last %+v", a.head, a.body(), a.last)
	}
}

// TestNativeRefusals: the agent's checks run before translation, and a request the translation
// cannot carry gets 400; none of them reaches the engine.
func TestNativeRefusals(t *testing.T) {
	eng, c, _ := nativeRun(t)
	before := eng.hitList()
	for i, tc := range []struct{ body, msg string }{
		{`{"model":"qwen4:35b-a3b","Model":"qwen2.5:0.5b","messages":[{"role":"user","content":"hi"}]}`, onceMsg},
		{`{"model":"llama3.2:3b","messages":[{"role":"user","content":"hi"}]}`, "model not shared: llama3.2:3b"},
		{`{"model":"qwen4:35b-a3b"}`, "messages must be a list of messages"},
		{`{"model":"qwen4:35b-a3b","messages":[]}`, "messages must be a list of messages"},
		{`{"model":"qwen4:35b-a3b","messages":"hi"}`, "messages must be a list of messages"},
		{`{"model":"qwen4:35b-a3b","messages":[{"content":"hi"}]}`, "each message needs a role"},
		{`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":7}]}`, "message content must be text or a list of text parts"},
		{`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":[{"type":"text"}]}]}`, "this model takes text only: send content as text or text parts"},
		{`{"model":"qwen4:35b-a3b","stop":5,"messages":[{"role":"user","content":"hi"}]}`, "stop must be a string or a list of strings"},
		{`{"model":"qwen4:35b-a3b","stream":"yes","messages":[{"role":"user","content":"hi"}]}`, "stream must be true or false"},
	} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions", tc.body)
		var e struct{ Error struct{ Message string } }
		if a.head.Status != 400 || a.last.T != "end" || json.Unmarshal([]byte(a.body()), &e) != nil || e.Error.Message != tc.msg {
			t.Errorf("%s: head %+v body %q", tc.body, a.head, a.body())
		}
	}
	if after := withoutLoadedReads(eng.hitList()[len(before):]); len(after) != 0 {
		t.Fatalf("the engine saw %q", after)
	}
	// The gateway cannot reach /api/chat itself: the path filter still answers 404.
	if a := c.do(50, "POST", "/api/chat", `{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"hi"}]}`); a.head.Status != 404 {
		t.Fatalf("POST /api/chat: %+v", a.head)
	}
	// null where a value may be left out is left out; a list of stops goes as it is.
	c.do(51, "POST", "/v1/chat/completions", `{"model":"qwen4:35b-a3b","temperature":null,"stream":null,"stop":["a","b"],"messages":[{"role":"user","content":"hi"}]}`)
	if got := eng.lastBody(t); got["stream"] != false || got["keep_alive"] != "30m0s" ||
		!reflect.DeepEqual(got["options"], map[string]any{"num_predict": 4096.0, "stop": []any{"a", "b"}}) {
		t.Fatalf("Ollama got %v", got)
	}
}

// TestNativeKeepAlive: every native chat asks Ollama to keep the model loaded for the keep-alive,
// in the form Ollama's /api/chat reads (a Go duration string), and the start lines say for how
// long. A keep-alive of 0 sends none, which leaves Ollama's own setting. A call for a model on the
// /v1 path goes to Ollama as it came, with no keep-alive in it; after its answer the agent asks
// Ollama for the same keep-alive in a call of its own, and with 0 sends no such call. The start
// lines say the same for both models.
func TestNativeKeepAlive(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keepAlive time.Duration
		want      any // keep_alive in the body; nil when absent
		line      string
	}{
		{"default", DefaultKeepAlive, "30m0s", "Ollama keeps it loaded for 30 minutes after each call"},
		{"two hours", 2 * time.Hour, "2h0m0s", "Ollama keeps it loaded for 2 hours after each call"},
		{"ninety seconds", 90 * time.Second, "1m30s", "Ollama keeps it loaded for 90 seconds after each call"},
		{"zero", 0, nil, "Ollama's own setting decides how long it stays loaded after each call"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive = tc.keepAlive
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
			stop := startRun(t, env)
			c := gw.next(t)
			waitOut(t, out, "qwen4:35b-a3b: "+tc.line+"\n")
			waitOut(t, out, "qwen2.5:0.5b: "+tc.line+"\n")
			for i, stream := range []bool{true, false} {
				c.do(uint64(i+1), "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", stream))
				got, ok := eng.lastBody(t)["keep_alive"]
				if got != tc.want || ok != (tc.want != nil) {
					t.Errorf("stream %v: keep_alive %#v (present %v), want %#v", stream, got, ok, tc.want)
				}
			}
			c.do(3, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", true))
			if _, ok := eng.lastBody(t)["keep_alive"]; ok {
				t.Errorf("the /v1 passthrough gained a keep_alive")
			}
			if tc.want != nil {
				if gens := eng.waitGens(t, 1); gens[0]["keep_alive"] != tc.want {
					t.Errorf("POST /api/generate %v, want keep_alive %#v", gens[0], tc.want)
				}
			}
			waitOut(t, out, "request 3 done: 200")
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			wantGens := 1
			if tc.want == nil {
				wantGens = 0
			}
			if gens := eng.genList(t); len(gens) != wantGens {
				t.Errorf("POST /api/generate %v, want %d of them", gens, wantGens)
			}
		})
	}
}

// TestNativeHandsOffWhatItCannotCarry: a request for a model served natively that carries a field
// the native translation does not carry goes through the /v1 passthrough with its body unchanged,
// so a response format, a tool_choice that asks for a call, the legacy function fields, the
// caller's thinking choice and log probabilities work as they do for any other model on the box.
// The request's status line names what the native chat cannot carry: a field the OpenAI or Ollama
// API defines by its name, any other as unknown, so no caller's text reaches the output. "think":
// false is what the native chat sends, and stays native, and so do tools (TestNativeToolsGoNative).
func TestNativeHandsOffWhatItCannotCarry(t *testing.T) {
	eng, c, out := nativeRunWith(t, func(e *Env) { e.AllowTools = true })
	msg := `"messages":[{"role":"user","content":"hi"}]`
	tools := `"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}]`
	via := "qwen4:35b-a3b, through Ollama's OpenAI-compatible API: the native chat cannot carry "
	n := 0 // the agent's number for the latest request
	for i, tc := range []struct{ extra, why string }{
		{tools + `,"tool_choice":"required"`, `"tool_choice"`},
		{tools + `,"tool_choice":{"type":"function","function":{"name":"weather"}}`, `"tool_choice"`},
		{tools + `,"parallel_tool_calls":false`, `"parallel_tool_calls"`},
		{`"tools":[{"type":"web_search"}]`, `"tools"`},
		{`"tools":[{"type":"function","function":{"parameters":{"type":"object"}}}]`, `"tools"`},
		{`"tools":{"type":"function"}`, `"tools"`},
		{`"functions":[{"name":"weather"}]`, `"functions"`},
		{`"function_call":"auto"`, `"function_call"`},
		{`"response_format":{"type":"json_object"}`, `"response_format"`},
		{`"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object"}}}`, `"response_format"`},
		{`"think":true`, `"think"`},
		{`"reasoning_effort":"high"`, `"reasoning_effort"`},
		{`"logprobs":true`, `"logprobs"`},
		{`"top_logprobs":3`, `"top_logprobs"`},
		{`"frequency_penalty":0.5`, `"frequency_penalty"`},
		{`"presence_penalty":0.5`, `"presence_penalty"`},
		{`"user":"u1"`, `"user"`},
		{`"n":2`, `"n"`},
		{`"stream_options":{"include_usage":true,"include_obfuscation":false}`, `"stream_options"`},
		{`"options":{"num_ctx":4096}`, `"options"`},
		{`"keep_alive":"1h"`, `"keep_alive"`},
		{`"format":"json"`, `"format"`},
		{`"num_predict":32`, "an unknown field"},
		{`"my secret plan":1`, "an unknown field"},
	} {
		body := `{"model":"qwen4:35b-a3b","stream":true,` + msg + `,` + tc.extra + `}`
		before := eng.hitList()
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions", body)
		n++
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /v1/chat/completions"}) || a.head.Status != 200 {
			t.Errorf("%s: the engine saw %q; head %+v", tc.extra, after, a.head)
			continue
		}
		eng.mu.Lock()
		got := string(eng.bodies[len(eng.bodies)-1])
		eng.mu.Unlock()
		if got != body {
			t.Errorf("%s: the engine got %s", tc.extra, got)
		}
		waitOut(t, out, fmt.Sprintf("request %d: %s%s\n", n, via, tc.why))
	}
	// Messages too: a name on a turn other than a tool's, reasoning, tool calls in a shape Ollama
	// does not take or on a turn other than the assistant's, a part other than text, and a remote
	// image URL all go to /v1.
	for i, tc := range []struct{ m, why string }{
		{`{"role":"user","content":"hi","name":"wren"}`, `a message's "name"`},
		{`{"role":"assistant","content":"hi","reasoning":"Hmm."}`, `a message's "reasoning"`},
		{`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"custom","custom":{"name":"weather","input":"x"}}]}`, `a message's "tool_calls"`},
		{`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"weather","arguments":"{}","strict":true}}]}`, `a message's "tool_calls"`},
		{`{"role":"user","content":"hi","tool_calls":[{"id":"c1","type":"function","function":{"name":"weather","arguments":"{}"}}]}`, `a message's "tool_calls"`},
		{`{"role":"user","content":"hi","tool_call_id":"c1"}`, `a message's "tool_call_id"`},
		{`{"role":"user","content":"hi","my secret":"x"}`, "an unknown message field"},
		{`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]}`, "a content part"},
		{`{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://example.com/pic.png"}}]}`, "an image_url part"},
		{`{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA","detail":"high"}}]}`, "an image_url part"},
	} {
		body := `{"model":"qwen4:35b-a3b","stream":false,"messages":[` + tc.m + `]}`
		before := eng.hitList()
		c.do(uint64(100+i), "POST", "/v1/chat/completions", body)
		n++
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /v1/chat/completions"}) {
			t.Errorf("%s: the engine saw %q", tc.m, after)
		}
		waitOut(t, out, fmt.Sprintf("request %d: %s%s\n", n, via, tc.why))
	}
	for _, text := range []string{"secret", "wren"} {
		if strings.Contains(out.String(), text) {
			t.Errorf("the agent printed %q:\n%s", text, out)
		}
	}

	// What the native chat carries stays native.
	for i, extra := range []string{`"think":false`, `"n":1`, `"stream_options":{"include_usage":true}`, `"tools":null`} {
		before := eng.hitList()
		c.do(uint64(200+i), "POST", "/v1/chat/completions", `{"model":"qwen4:35b-a3b","stream":true,`+msg+`,`+extra+`}`)
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) {
			t.Errorf("%s: the engine saw %q", extra, after)
		}
	}
}

// TestNativeCarriesDataURIImages verifies base64 data-URI image_url parts are translated into
// Ollama's native /api/chat messages[].images array so vision calls keep think: false.
func TestNativeCarriesDataURIImages(t *testing.T) {
	eng, c, _ := nativeRun(t)
	body := `{"model":"qwen4:35b-a3b","stream":false,"max_tokens":350,"messages":[{"role":"user","content":[{"type":"text","text":"describe both"},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,AAAA"}},{"type":"image_url","image_url":{"url":"data:image/png;base64,BBBB","detail":"auto"}}]}]}`
	before := eng.hitList()
	a := c.do(1, "POST", "/v1/chat/completions", body)
	if a.head.Status != 200 {
		t.Fatalf("status %d: %s", a.head.Status, a.body())
	}
	if after := withoutLoadedReads(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) {
		t.Fatalf("expected POST /api/chat, got %q", after)
	}
	eng.mu.Lock()
	raw := eng.bodies[len(eng.bodies)-1]
	eng.mu.Unlock()
	var got struct {
		Model    string `json:"model"`
		Think    bool   `json:"think"`
		Messages []struct {
			Role    string   `json:"role"`
			Content string   `json:"content"`
			Images  []string `json:"images"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode native body: %v (%s)", err, raw)
	}
	if got.Model != "qwen4:35b-a3b" || got.Think {
		t.Fatalf("got model=%q think=%v, want qwen4:35b-a3b think=false", got.Model, got.Think)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "describe both" || !slices.Equal(got.Messages[0].Images, []string{"AAAA", "BBBB"}) {
		t.Fatalf("unexpected native messages: %+v", got.Messages)
	}
}

// TestPassthroughWithoutThinkOff: a model whose card leaves thinking alone keeps the /v1
// passthrough, its body unchanged.
func TestPassthroughWithoutThinkOff(t *testing.T) {
	eng, c, _ := nativeRunWith(t, func(e *Env) { e.AllowTools = true })
	before := eng.hitList()
	body := `{"model":"qwen2.5:0.5b","stream":true,"messages":[{"role":"user","content":"hi"}],"max_tokens":64,"tools":[]}`
	a := c.do(1, "POST", "/v1/chat/completions", body)
	if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /v1/chat/completions"}) {
		t.Fatalf("the engine saw %q", after)
	}
	eng.mu.Lock()
	got := string(eng.bodies[len(eng.bodies)-1])
	eng.mu.Unlock()
	if got != body || !strings.Contains(a.body(), "tok2") {
		t.Fatalf("engine got %s; answer %q", got, a.body())
	}
}

// TestNativeStripsLeadingThinkTags: "</think>" tags and empty "<think></think>" blocks at the
// start of an answer, whole or in pieces, never reach the caller, and neither does the space
// after them.
func TestNativeStripsLeadingThinkTags(t *testing.T) {
	_, c, _ := nativeRun(t)
	for i, tc := range []struct{ first, want string }{{"tagged", "Hello there"}, {"split", "Hi"}, {"blank", "Hello"}} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", tc.first, true))
		chunks, content, done := streamed(t, a.body())
		if content != tc.want || !done || chunks[0].Choices[0].Delta["role"] != "assistant" {
			t.Errorf("%s: content %q done %v: %s", tc.first, content, done, a.body())
		}
	}
}

// TestAnswerStart: the start of an answer loses its "</think>" tags and nothing else, and text
// goes out as soon as it cannot be a tag.
func TestAnswerStart(t *testing.T) {
	for _, tc := range []struct {
		pieces []string
		want   []string // what each piece lets out; the last entry is the flush
	}{
		{[]string{"Hello", " there"}, []string{"Hello", " there", ""}},
		{[]string{"</think>", "</think>", "\n\n", "Hello"}, []string{"", "", "", "Hello", ""}},
		{[]string{"</think>hello from Vancouver"}, []string{"hello from Vancouver", ""}},
		{[]string{"</", "think", ">", " Hi"}, []string{"", "", "", "Hi", ""}},
		{[]string{"\n", "Hi"}, []string{"", "\nHi", ""}},               // leading space without a tag stays
		{[]string{"<", "b>Bold</b>"}, []string{"", "<b>Bold</b>", ""}}, // held only while it could be a tag
		{[]string{"Hi </think>", " there"}, []string{"Hi </think>", " there", ""}},
		{[]string{"</th"}, []string{"", "</th"}}, // the answer ends on a piece of a tag: it goes out
		{[]string{"</think>"}, []string{"", ""}},
		// An empty thinking block, whole or in pieces, goes too, with the space after it.
		{[]string{"<think>\n\n</think>\n\nHello"}, []string{"Hello", ""}},
		{[]string{"<think>", "\n\n", "</think>", "\n\n", "Hello"}, []string{"", "", "", "", "Hello", ""}},
		{[]string{"<thi", "nk></th", "ink>Hi"}, []string{"", "", "Hi", ""}},
		{[]string{"<think></think><think>\n</think></think> Hi"}, []string{"Hi", ""}},
		{[]string{"<think>Let me see.</think>Hi"}, []string{"<think>Let me see.</think>Hi", ""}}, // a block with words stays
		{[]string{"<think>", "\nOK"}, []string{"", "<think>\nOK", ""}},
		{[]string{"<think>"}, []string{"", "<think>"}},
	} {
		var a answerStart
		var got []string
		for _, p := range tc.pieces {
			got = append(got, a.next(p))
		}
		got = append(got, a.flush())
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.pieces, got, tc.want)
		}
	}
}

// TestNativeOnlyForOllama: ThinkOff on a card from another engine does not switch to /api/chat.
// A native model's calls ask for the num_ctx its Modelfile sets, and for none when it sets none.
func TestNativeOnlyForOllama(t *testing.T) {
	for _, tc := range []struct {
		engine string
		off    string
		numCtx int
		native bool
		want   int // the num_ctx its calls ask for; 0 asks for none
	}{
		{"Ollama", `{"think":false}`, 0, true, 0}, {"Ollama", `{"think":false}`, 8192, true, 8192},
		{"Ollama", ``, 8192, false, 0}, {"LM Studio", `{"think":false}`, 0, false, 0},
	} {
		got := nativeModels(proto.EngineInfo{Name: tc.engine}, []proto.Model{{Name: "m", ThinkOff: json.RawMessage(tc.off)}},
			map[string]int{"m": tc.numCtx})
		if n, ok := got["m"]; n != tc.want || ok != tc.native {
			t.Errorf("%s %s num_ctx %d: %v", tc.engine, tc.off, tc.numCtx, got)
		}
	}
}

// TestNativeNeedsNativeChat: run asks the engine once, with no model, whether it serves Ollama's
// native chat. Ollama answers {"error":"model is required"} and loads nothing; a server without
// /api/chat answers 404, and then the model keeps the /v1 passthrough, with thinking on, and says
// so.
func TestNativeNeedsNativeChat(t *testing.T) {
	eng, c, out := nativeRun(t)
	waitOut(t, out, "qwen4:35b-a3b: thinking off, through Ollama's native chat")
	eng.mu.Lock()
	probes := slices.Clone(eng.hits)
	eng.mu.Unlock()
	if n := slices.Index(probes, "POST /api/chat"); n < 0 || len(eng.bodies) != 0 {
		t.Fatalf("hits %q, chats recorded %d", probes, len(eng.bodies))
	}
	c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", true))
	if got := withoutLoadedReads(eng.hitList()); got[len(got)-1] != "POST /api/chat" {
		t.Fatalf("hits %q", got)
	}

	eng2, gw := newStubEngine(t), newFakeGateway(t)
	eng2.plain.Store(true)
	env, out2 := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng2.srv.URL, "qwen4:35b-a3b")
	startRun(t, env)
	c2 := gw.next(t)
	if ms := c2.hello.Card.Models; len(ms) != 1 || string(ms[0].ThinkOff) != `{"think":false}` {
		t.Fatalf("card models %+v", ms)
	}
	waitOut(t, out2, "qwen4:35b-a3b: Ollama at "+eng2.srv.URL+" does not serve its native chat, so thinking stays on")
	if m := c2.hello.Card.Models[0]; m.ContextLength != 1048576 || m.ContextLabel != "model maximum" {
		t.Fatalf("a model that falls back keeps its detected context: %+v", m)
	}
	before := eng2.hitList()
	a := c2.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", true))
	if after := withoutLoadedReads(eng2.hitList()[len(before):]); !slices.Equal(after, []string{"POST /v1/chat/completions"}) || a.head.Status != 200 {
		t.Fatalf("the engine saw %q; head %+v", after, a.head)
	}
	if strings.Contains(out2.String(), "thinking off") {
		t.Fatalf("output:\n%s", out2)
	}
}

// TestNativeServedContext: on the native path the agent never asks for a context larger than the
// engine would use on its own. It sends num_ctx only when the model's Modelfile sets one, which
// is the context Ollama serves the model with anyway. The card reports what the engine serves:
// the Modelfile's num_ctx, else the context /api/ps reports for the loaded model, both "served";
// a model not loaded shows its maximum, labelled so.
func TestNativeServedContext(t *testing.T) {
	for _, tc := range []struct {
		name          string
		numCtx, psCtx int32
		ctx           int
		label         string
		sent          any // options.num_ctx in the native chat; nil when absent
	}{
		{"no num_ctx, not loaded", 0, 0, 1048576, "model maximum", nil},
		{"no num_ctx, loaded", 0, 32768, 32768, "served", nil},
		{"no num_ctx, loaded at another size", 0, 4096, 4096, "served", nil},
		{"num_ctx set", 8192, 0, 8192, "served", 8192.0},
		{"num_ctx set, loaded at another size", 8192, 4096, 8192, "served", 8192.0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			eng.numCtx.Store(tc.numCtx)
			eng.psCtx.Store(tc.psCtx)
			env, out := newTestEnv(t, "")
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
			startRun(t, env)
			c := gw.next(t)
			ms := c.hello.Card.Models
			if len(ms) != 2 || ms[0].ContextLength != tc.ctx || ms[0].ContextLabel != tc.label {
				t.Fatalf("Qwen4 on the card: %+v", ms)
			}
			if ms[1].ContextLength != 4096 || ms[1].ContextLabel != "served" { // qwen2.5: detected from /api/ps
				t.Fatalf("qwen2.5 on the card: %+v", ms[1])
			}
			waitOut(t, out, fmt.Sprintf("qwen4:35b-a3b: thinking off, through Ollama's native chat, context %d (%s)\n", tc.ctx, tc.label))
			c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", true))
			opts, _ := eng.lastBody(t)["options"].(map[string]any)
			if n, ok := opts["num_ctx"]; n != tc.sent || ok != (tc.sent != nil) {
				t.Fatalf("num_ctx %v (sent %v), want %v", n, ok, tc.sent)
			}
		})
	}
}

// TestNativeCheckRetries: a start check that gets no answer is asked again once, after a pause;
// a second failure keeps thinking on and says why, in words that match what happened.
func TestNativeCheckRetries(t *testing.T) {
	for _, tc := range []struct {
		name         string
		drops, slow  int32
		native       bool
		lines        []string
		checksWanted int32
	}{
		{"dropped once", 1, 0, true, []string{"the native chat check got no answer from Ollama at ", "; asking again in 1s",
			"qwen4:35b-a3b: thinking off, through Ollama's native chat"}, 2},
		{"slow twice", 0, 2, false, []string{"the native chat check got no answer from Ollama at ",
			"qwen4:35b-a3b: Ollama at %s did not answer the native chat check within 200ms, so thinking stays on"}, 2},
		{"dropped twice", 2, 0, false, []string{
			"qwen4:35b-a3b: Ollama at %s did not answer the native chat check (", "), so thinking stays on"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			eng.checkDrops.Store(tc.drops)
			eng.checkSlow.Store(tc.slow)
			env, out := newTestEnv(t, "")
			env.ShowWait = 200 * time.Millisecond
			var waits []time.Duration
			var mu sync.Mutex
			env.Sleep = func(ctx context.Context, d time.Duration) error {
				mu.Lock()
				waits = append(waits, d)
				mu.Unlock()
				return ctx.Err()
			}
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
			startRun(t, env)
			c := gw.next(t)
			for _, l := range tc.lines {
				if strings.Contains(l, "%s") {
					l = fmt.Sprintf(l, eng.srv.URL)
				}
				waitOut(t, out, l)
			}
			if n := eng.checks.Load(); n != tc.checksWanted {
				t.Fatalf("%d checks", n)
			}
			mu.Lock()
			if len(waits) == 0 || waits[0] != time.Second {
				t.Errorf("waits %v", waits)
			}
			mu.Unlock()
			// Either way the card keeps the context detection read: Qwen4 is not loaded here.
			if m := c.hello.Card.Models[0]; m.ContextLength != 1048576 || m.ContextLabel != "model maximum" {
				t.Fatalf("card %+v", m)
			}
			before := eng.hitList()
			c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", true))
			want := "POST /v1/chat/completions"
			if tc.native {
				want = "POST /api/chat"
			}
			if after := withoutLoadedReads(eng.hitList()[len(before):]); !slices.Equal(after, []string{want}) {
				t.Fatalf("the engine saw %q", after)
			}
		})
	}
}

// TestNativeNoCounts: a done line without its token counts gives no usage report, so the gateway
// stores none, rather than zero.
func TestNativeNoCounts(t *testing.T) {
	_, c, out := nativeRun(t)
	a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "nocounts", true))
	chunks, content, done := streamed(t, a.body())
	if content != "tok0 tok1 tok2 " || !done || a.last.T != "end" {
		t.Fatalf("content %q done %v last %+v", content, done, a.last)
	}
	for _, ch := range chunks {
		if ch.Usage != nil || strings.Contains(a.body(), `"usage"`) {
			t.Fatalf("a usage report the engine never gave: %s", a.body())
		}
	}
	if f := chunks[len(chunks)-1].Choices; len(f) != 1 || f[0].FinishReason == nil || *f[0].FinishReason != "stop" {
		t.Fatalf("last chunk %s", a.body())
	}
	a = c.do(2, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "nocounts", false))
	var r map[string]json.RawMessage
	if json.Unmarshal([]byte(a.body()), &r) != nil || r["choices"] == nil {
		t.Fatalf("%s", a.body())
	}
	if _, ok := r["usage"]; ok {
		t.Fatalf("a usage report the engine never gave: %s", a.body())
	}
	waitOut(t, out, "request 2 done: 200, ")
	if strings.Contains(out.String(), "prompt +") {
		t.Fatalf("counts printed that the engine never gave:\n%s", out)
	}
}

// TestNativeLines: answer lines cut across writes, inside a character too, and a line longer
// than the 32 KiB read buffer arrive whole; text beyond ASCII passes both ways unchanged.
func TestNativeLines(t *testing.T) {
	eng, c, _ := nativeRun(t)
	const text = "Café 日本語 🌲 <b>&</b>"
	for i, first := range []string{"unicode", "halves"} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","stream":true,"messages":[{"role":"user","content":"`+first+`"},{"role":"user","content":"`+text+` \u2028"}]}`)
		_, content, done := streamed(t, a.body())
		if content != text || !done {
			t.Errorf("%s: content %q done %v", first, content, done)
		}
		msgs, _ := eng.lastBody(t)["messages"].([]any)
		second, _ := msgs[1].(map[string]any)
		if got := second["content"]; got != text+" \u2028" {
			t.Errorf("%s: the engine got %q", first, got)
		}
	}
	a := c.do(3, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "wide", true))
	if _, content, done := streamed(t, a.body()); content != strings.Repeat("wide ", 8<<10)+"end" || !done {
		t.Errorf("wide: %d characters, done %v", len(content), done)
	}
}

// TestReadLine: one line at a time, whole however the reads cut it, up to the limit.
func TestReadLine(t *testing.T) {
	long := strings.Repeat("x", 40<<10)
	for _, tc := range []struct {
		name  string
		r     io.Reader
		limit int
		want  []string
		err   error
	}{
		{"one byte per read", iotest.OneByteReader(strings.NewReader("ab\r\ncd\nef")), 100, []string{"ab", "cd", "ef"}, io.EOF},
		{"half per read", iotest.HalfReader(strings.NewReader("Café 日本語\n🌲\n")), 100, []string{"Café 日本語", "🌲"}, io.EOF},
		{"longer than the buffer", strings.NewReader(long + "\nnext\n"), 64 << 10, []string{long, "next"}, io.EOF},
		{"over the limit", strings.NewReader(long + "\n"), 32 << 10, nil, errLineTooLong},
	} {
		rd := bufio.NewReaderSize(tc.r, chunkSize)
		var got []string
		var err error
		for {
			var line []byte
			line, err = readLine(rd, tc.limit)
			if len(line) > 0 {
				got = append(got, string(line))
			}
			if err != nil {
				break
			}
		}
		if !slices.Equal(got, tc.want) || !errors.Is(err, tc.err) {
			t.Errorf("%s: %d lines of %d bytes in all, err %v; want %d lines", tc.name, len(got), len(strings.Join(got, "")), err, len(tc.want))
		}
	}
}
