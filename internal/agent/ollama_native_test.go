package agent

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// nativeRun starts the agent sharing Qwen4, whose card turns thinking off, and qwen2.5, whose
// does not. It returns the engine, the gateway's side of the connection and the agent's output.
func nativeRun(t *testing.T) (*stubEngine, *gwConn, *syncBuf) {
	t.Helper()
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	startRun(t, env)
	c := gw.next(t)
	ms := c.hello.Card.Models
	if len(ms) != 2 || string(ms[0].ThinkOff) != `{"think":false}` || len(ms[1].ThinkOff) != 0 {
		t.Fatalf("card models %+v", ms)
	}
	return eng, c, out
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
	// Every field the translation drops, among them Ollama's own (options, keep_alive, format),
	// the caller's thinking fields and a case variant of max_tokens, which Ollama would fold.
	body := `{"model":"qwen4:35b-a3b","stream":true,"messages":[
{"role":"user","content":"first words","name":"sev"},
{"role":"assistant","content":null,"tool_calls":[]},
{"role":"user","content":[{"type":"text","text":"line one"},{"type":"text","text":"line two"}]}],
"max_tokens":64,"max_completion_tokens":200,"temperature":0.2,"top_p":0.9,"seed":1,"stop":"END",
"stream_options":{"include_usage":true},"think":true,"reasoning_effort":"high","n":1,"tools":[{"type":"function"}],
"response_format":{"type":"json_object"},"frequency_penalty":0.5,"logprobs":true,"user":"u1",
"options":{"num_ctx":999999,"num_predict":99999},"keep_alive":-1,"format":"json","MAX_TOKENS":5000}`
	a := c.do(1, "POST", "/v1/chat/completions", body)

	if after := eng.hitList()[len(before):]; !reflect.DeepEqual(after, []string{"POST /api/chat"}) {
		t.Fatalf("the engine saw %q", after)
	}
	want := map[string]any{"model": "qwen4:35b-a3b", "stream": true, "think": false,
		"messages": []any{
			map[string]any{"role": "user", "content": "first words"},
			map[string]any{"role": "assistant", "content": ""},
			map[string]any{"role": "user", "content": "line one\nline two"}},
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
// max_tokens the answer is held to 1024 tokens. Thinking that comes back anyway goes in
// reasoning, as Ollama's /v1 writes it.
func TestNativeNotStreamed(t *testing.T) {
	eng, c, _ := nativeRun(t)
	for i, tc := range []struct{ first, content, reasoning string }{
		{"hi", "tok0 tok1 tok2 ", ""},
		{"tagged", "Hello there", ""},
		{"ponder", "tok0 tok1 tok2 ", "Hmm."},
	} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"`+tc.first+`"}]}`)
		got := eng.lastBody(t)
		if got["stream"] != false || got["think"] != false || numPredict(got) != 1024.0 {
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
		`{"model":"qwen4:35b-a3b","max_tokens":-1,"max_completion_tokens":0,"messages":[{"role":"user","content":"hi"}]}`:     1024,
		`{"model":"qwen4:35b-a3b","max_tokens":12.5,"max_completion_tokens":"8","messages":[{"role":"user","content":"hi"}]}`: 1024,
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
		{`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":[{"type":"text","text":"look"},` +
			`{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`, "this model takes text only: send content as text or text parts"},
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
	if after := eng.hitList()[len(before):]; len(after) != 0 {
		t.Fatalf("the engine saw %q", after)
	}
	// The gateway cannot reach /api/chat itself: the path filter still answers 404.
	if a := c.do(50, "POST", "/api/chat", `{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"hi"}]}`); a.head.Status != 404 {
		t.Fatalf("POST /api/chat: %+v", a.head)
	}
	// null where a value may be left out is left out; a list of stops goes as it is.
	c.do(51, "POST", "/v1/chat/completions", `{"model":"qwen4:35b-a3b","temperature":null,"stream":null,"stop":["a","b"],"messages":[{"role":"user","content":"hi"}]}`)
	if got := eng.lastBody(t); got["stream"] != false || !reflect.DeepEqual(got["options"], map[string]any{"num_predict": 1024.0, "stop": []any{"a", "b"}}) {
		t.Fatalf("Ollama got %v", got)
	}
}

// TestPassthroughWithoutThinkOff: a model whose card leaves thinking alone keeps the /v1
// passthrough, its body unchanged.
func TestPassthroughWithoutThinkOff(t *testing.T) {
	eng, c, _ := nativeRun(t)
	before := eng.hitList()
	body := `{"model":"qwen2.5:0.5b","stream":true,"messages":[{"role":"user","content":"hi"}],"max_tokens":64,"tools":[]}`
	a := c.do(1, "POST", "/v1/chat/completions", body)
	if after := eng.hitList()[len(before):]; !slices.Equal(after, []string{"POST /v1/chat/completions"}) {
		t.Fatalf("the engine saw %q", after)
	}
	eng.mu.Lock()
	got := string(eng.bodies[len(eng.bodies)-1])
	eng.mu.Unlock()
	if got != body || !strings.Contains(a.body(), "tok2") {
		t.Fatalf("engine got %s; answer %q", got, a.body())
	}
}

// TestNativeStripsLeadingThinkTags: "</think>" tags at the start of an answer, whole or in
// pieces, never reach the caller, and neither does the space after them.
func TestNativeStripsLeadingThinkTags(t *testing.T) {
	_, c, _ := nativeRun(t)
	for i, tc := range []struct{ first, want string }{{"tagged", "Hello there"}, {"split", "Hi"}} {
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
func TestNativeOnlyForOllama(t *testing.T) {
	rl := &relay{native: map[string]bool{}}
	for _, tc := range []struct {
		engine string
		off    string
		want   bool
	}{{"Ollama", `{"think":false}`, true}, {"Ollama", ``, false}, {"LM Studio", `{"think":false}`, false}} {
		rl.native = nativeModels(proto.EngineInfo{Name: tc.engine}, []proto.Model{{Name: "m", ThinkOff: json.RawMessage(tc.off)}})
		if rl.native["m"] != tc.want {
			t.Errorf("%s %s: native %v", tc.engine, tc.off, rl.native["m"])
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
	if got := eng.hitList(); got[len(got)-1] != "POST /api/chat" {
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
	before := eng2.hitList()
	a := c2.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", true))
	if after := eng2.hitList()[len(before):]; !slices.Equal(after, []string{"POST /v1/chat/completions"}) || a.head.Status != 200 {
		t.Fatalf("the engine saw %q; head %+v", after, a.head)
	}
	if strings.Contains(out2.String(), "thinking off") {
		t.Fatalf("output:\n%s", out2)
	}
}
