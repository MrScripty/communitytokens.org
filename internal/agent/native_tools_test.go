package agent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The tools in the tests below, in the shape the OpenAI API and Ollama's /api/chat both take
// (Ollama's docs/api.md, "Chat request (with tools)").
const weatherTools = `[{"type":"function","function":{"name":"get_weather","description":"Get the weather in a given city",` +
	`"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}},` +
	`{"type":"function","function":{"name":"get_time","parameters":{"type":"object","properties":{}}}}]`

func allowTools(e *Env) { e.AllowTools = true }

// decoded is a JSON text decoded into Go values, for comparisons.
func decoded(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return v
}

// lastRaw is the raw body of the engine's latest chat request.
func (e *stubEngine) lastRaw(t *testing.T) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bodies) == 0 {
		t.Fatal("the engine got no chat")
	}
	return string(e.bodies[len(e.bodies)-1])
}

// chunkMaps decodes a relayed stream's chunks, [DONE] left out, with the fields that differ from
// one answer to the next (id and created) taken out.
func chunkMaps(t *testing.T, s string) (chunks []map[string]any, done bool) {
	t.Helper()
	for _, d := range sseData(t, s) {
		if d == "[DONE]" {
			done = true
			continue
		}
		m, ok := decoded(t, d).(map[string]any)
		if !ok {
			t.Fatalf("chunk %q", d)
		}
		delete(m, "id")
		delete(m, "created")
		chunks = append(chunks, m)
	}
	return chunks, done
}

// oaToolCall is one tool call in an OpenAI answer.
type oaToolCall struct {
	ID       string `json:"id"`
	Index    *int   `json:"index"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// streamedCalls reads a relayed stream as the messenger does (collectToolCalls in
// web/chat/messenger.js): each tool_calls delta lands at its index, and its name and arguments
// add to what that index holds. It returns the calls, the content and the last finish reason.
func streamedCalls(t *testing.T, s string) (calls []oaToolCall, content, finish string) {
	t.Helper()
	for _, d := range sseData(t, s) {
		if d == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content   string       `json:"content"`
					ToolCalls []oaToolCall `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(d), &c); err != nil {
			t.Fatalf("chunk %q: %v", d, err)
		}
		for _, ch := range c.Choices {
			content += ch.Delta.Content
			if ch.FinishReason != nil {
				finish = *ch.FinishReason
			}
			for k, tc := range ch.Delta.ToolCalls {
				i := k
				if tc.Index != nil {
					i = *tc.Index
				}
				for len(calls) <= i {
					calls = append(calls, oaToolCall{Type: "function"})
				}
				if tc.ID != "" {
					calls[i].ID = tc.ID
				}
				calls[i].Function.Name += tc.Function.Name
				calls[i].Function.Arguments += tc.Function.Arguments
			}
		}
	}
	return calls, content, finish
}

// TestNativeToolsGoNative: a chat for a model served natively that carries tools goes to
// Ollama's /api/chat with the tools as Ollama's API takes them, thinking off and the keep-alive,
// as any native chat does. tool_choice "auto" is what Ollama does with tools anyway; "none" sends
// no tools, so the model cannot call one; an empty list sends none either.
func TestNativeToolsGoNative(t *testing.T) {
	eng, c, out := nativeRunWith(t, allowTools)
	for i, tc := range []struct {
		extra string
		tools bool // the native body carries the tools
	}{
		{`"tools":` + weatherTools, true},
		{`"tools":` + weatherTools + `,"tool_choice":"auto"`, true},
		{`"tools":` + weatherTools + `,"tool_choice":null`, true},
		{`"tools":` + weatherTools + `,"tool_choice":"none"`, false},
		{`"tools":[],"tool_choice":"auto"`, false},
	} {
		body := `{"model":"qwen4:35b-a3b","stream":true,"stream_options":{"include_usage":true},"think":false,"max_tokens":256,` +
			`"messages":[{"role":"user","content":"weather?"}],` + tc.extra + `}`
		before := eng.hitList()
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions", body)
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) || a.head.Status != 200 {
			t.Errorf("%s: the engine saw %q; head %+v", tc.extra, after, a.head)
			continue
		}
		want := map[string]any{"model": "qwen4:35b-a3b", "stream": true, "think": false, "keep_alive": "30m0s",
			"messages": []any{map[string]any{"role": "user", "content": "weather?"}},
			"options":  map[string]any{"num_predict": 256.0}}
		if tc.tools {
			want["tools"] = decoded(t, weatherTools)
		}
		if got := eng.lastBody(t); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Ollama got %v\nwant %v", tc.extra, got, want)
		}
	}
	waitOut(t, out, "request 5 done: 200")
	if strings.Contains(out.String(), "OpenAI-compatible API") {
		t.Errorf("a tools chat went through /v1:\n%s", out)
	}
}

// TestNativeToolCallAnswer: Ollama's native tool call comes back in the OpenAI shape that Ollama's
// own /v1 gives for the same answer (openai.ToChatCompletion, ToStreamChunks and FinishChunk):
// message.tool_calls with the id, index, type "function", the name and the arguments as a JSON
// string with their keys in the model's order, and finish_reason "tool_calls"; streamed, a chunk
// with the role, empty content and the call, then the finish chunk, the usage and [DONE]. The
// stub's /v1 answers as Ollama's /v1 does, so the passthrough model's answer is the reference.
func TestNativeToolCallAnswer(t *testing.T) {
	eng, c, out := nativeRunWith(t, allowTools)
	body := func(model string, stream bool) string {
		return fmt.Sprintf(`{"model":%q,"stream":%v,"messages":[{"role":"user","content":"toolcall"}],"tools":%s,"tool_choice":"auto"}`,
			model, stream, weatherTools)
	}
	for i, stream := range []bool{false, true} {
		before := eng.hitList()
		native := c.do(uint64(10*i+1), "POST", "/v1/chat/completions", body("qwen4:35b-a3b", stream))
		// The first pass's /v1 call sends its keep-alive refresh after its end frame, and Ollama reads /api/ps and preloads.
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) {
			t.Fatalf("stream %v: the engine saw %q", stream, after)
		}
		v1 := c.do(uint64(10*i+2), "POST", "/v1/chat/completions", body("qwen2.5:0.5b", stream))
		if native.head.Status != 200 || native.last.T != "end" || v1.head.Status != 200 {
			t.Fatalf("stream %v: native %+v %q; /v1 %+v", stream, native.head, native.body(), v1.head)
		}
		if !stream {
			var got, want map[string]any
			if json.Unmarshal([]byte(native.body()), &got) != nil || json.Unmarshal([]byte(v1.body()), &want) != nil {
				t.Fatalf("native %q, /v1 %q", native.body(), v1.body())
			}
			want["model"] = "qwen4:35b-a3b"
			for _, m := range []map[string]any{got, want} {
				delete(m, "id")
				delete(m, "created")
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("not streamed: native %v\n/v1 %v", got, want)
			}
			var r struct {
				Choices []struct {
					Message struct {
						Content   *string      `json:"content"`
						ToolCalls []oaToolCall `json:"tool_calls"`
					} `json:"message"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(native.body()), &r); err != nil || len(r.Choices) != 1 {
				t.Fatalf("%q: %v", native.body(), err)
			}
			ch := r.Choices[0]
			if len(ch.Message.ToolCalls) != 1 || ch.FinishReason != "tool_calls" || ch.Message.Content == nil || *ch.Message.Content != "" {
				t.Fatalf("not streamed: %s", native.body())
			}
			if tc := ch.Message.ToolCalls[0]; tc.ID != "call_abc" || tc.Index == nil || *tc.Index != 0 || tc.Type != "function" ||
				tc.Function.Name != "get_weather" || tc.Function.Arguments != `{"units":"celsius","city":"Tokyo"}` {
				t.Errorf("not streamed: tool call %+v", tc)
			}
			continue
		}
		got, gotDone := chunkMaps(t, native.body())
		want, wantDone := chunkMaps(t, v1.body())
		for _, m := range want {
			m["model"] = "qwen4:35b-a3b"
		}
		if !gotDone || !wantDone || !reflect.DeepEqual(got, want) {
			t.Errorf("streamed: native %v (done %v)\n/v1 %v (done %v)", got, gotDone, want, wantDone)
		}
		calls, content, finish := streamedCalls(t, native.body())
		if len(calls) != 1 || calls[0].ID != "call_abc" || calls[0].Function.Name != "get_weather" ||
			calls[0].Function.Arguments != `{"units":"celsius","city":"Tokyo"}` || content != "" || finish != "tool_calls" {
			t.Errorf("streamed: calls %+v content %q finish %q", calls, content, finish)
		}
	}
	waitOut(t, out, "request 3 done: 200, 7 prompt + 3 completion tokens") // the streamed native call
	for _, text := range []string{"Tokyo", "celsius", "get_weather"} {
		if strings.Contains(out.String(), text) {
			t.Errorf("the agent printed %q:\n%s", text, out)
		}
	}
}

// TestNativeToolCallsWithoutIDs: Ollama's API documentation shows tool calls with no id and no
// index. Each call still comes back with an id of its own and its place in the answer as its
// index, counted across the lines of a stream, so a client that gathers deltas by index (as the
// messenger does) keeps two calls apart; arguments of {} come back as "{}".
func TestNativeToolCallsWithoutIDs(t *testing.T) {
	_, c, _ := nativeRunWith(t, allowTools)
	check := func(stream bool, calls []oaToolCall) {
		t.Helper()
		if len(calls) != 2 || calls[0].Function.Name != "get_weather" || calls[0].Function.Arguments != `{"city":"Paris, FR"}` ||
			calls[1].Function.Name != "get_time" || calls[1].Function.Arguments != "{}" {
			t.Fatalf("stream %v: calls %+v", stream, calls)
		}
		for i, tc := range calls {
			if !strings.HasPrefix(tc.ID, "call_") || len(tc.ID) < len("call_")+8 || tc.Type != "function" ||
				(tc.Index != nil && *tc.Index != i) {
				t.Errorf("stream %v: call %d %+v", stream, i, tc)
			}
		}
		if calls[0].ID == calls[1].ID {
			t.Errorf("stream %v: both calls have the id %q", stream, calls[0].ID)
		}
	}
	for i, stream := range []bool{false, true} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			fmt.Sprintf(`{"model":"qwen4:35b-a3b","stream":%v,"messages":[{"role":"user","content":"toolcalls"}],"tools":%s}`, stream, weatherTools))
		if !stream {
			var r struct {
				Choices []struct {
					Message struct {
						ToolCalls []oaToolCall `json:"tool_calls"`
					} `json:"message"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(a.body()), &r); err != nil || len(r.Choices) != 1 || r.Choices[0].FinishReason != "tool_calls" {
				t.Fatalf("%q: %v", a.body(), err)
			}
			for i, tc := range r.Choices[0].Message.ToolCalls {
				if tc.Index == nil || *tc.Index != i {
					t.Errorf("call %d has index %v", i, tc.Index)
				}
			}
			check(stream, r.Choices[0].Message.ToolCalls)
			continue
		}
		calls, _, finish := streamedCalls(t, a.body())
		if finish != "tool_calls" {
			t.Errorf("finish %q", finish)
		}
		for _, d := range sseData(t, a.body()) {
			if strings.Contains(d, `"tool_calls"`) && !strings.Contains(d, `"index"`) {
				t.Errorf("a tool call delta without its index: %s", d)
			}
		}
		check(stream, calls)
	}
}

// TestNativeToolCallCut: an answer Ollama cut at the token limit after a tool call finishes with
// "length", as Ollama's /v1 gives it: it turns only "stop" into "tool_calls" (openai.ToChatCompletion
// and FinishChunk).
func TestNativeToolCallCut(t *testing.T) {
	_, c, _ := nativeRunWith(t, allowTools)
	for i, stream := range []bool{false, true} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			fmt.Sprintf(`{"model":"qwen4:35b-a3b","stream":%v,"messages":[{"role":"user","content":"toolcut"}],"tools":%s}`, stream, weatherTools))
		if a.head.Status != 200 {
			t.Fatalf("stream %v: head %+v %s", stream, a.head, a.body())
		}
		var calls []oaToolCall
		var finish string
		if stream {
			calls, _, finish = streamedCalls(t, a.body())
		} else {
			var r struct {
				Choices []struct {
					Message struct {
						ToolCalls []oaToolCall `json:"tool_calls"`
					} `json:"message"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(a.body()), &r); err != nil || len(r.Choices) != 1 {
				t.Fatalf("%q: %v", a.body(), err)
			}
			calls, finish = r.Choices[0].Message.ToolCalls, r.Choices[0].FinishReason
		}
		if len(calls) != 1 || calls[0].Function.Name != "get_weather" || finish != "length" {
			t.Errorf("stream %v: calls %+v finish %q", stream, calls, finish)
		}
	}
}

// TestNativeToolRolesAnyCase: Ollama finds a tool's message by its role in any case
// (openai.FromChatRequest lower-cases it), so a follow-up whose roles are "Assistant" and "Tool"
// goes to /api/chat with its tool call and the tool's name, its roles as sent.
func TestNativeToolRolesAnyCase(t *testing.T) {
	eng, c, _ := nativeRunWith(t, allowTools)
	before := eng.hitList()
	a := c.do(1, "POST", "/v1/chat/completions", `{"model":"qwen4:35b-a3b","stream":false,"messages":[{"role":"user","content":"toolcall"},`+
		`{"role":"Assistant","content":null,"tool_calls":[{"id":"call_abc","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Tokyo\"}"}}]},`+
		`{"role":"Tool","tool_call_id":"call_abc","content":"11 degrees"}]}`)
	if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) || a.head.Status != 200 {
		t.Fatalf("the engine saw %q; head %+v %s", after, a.head, a.body())
	}
	want := []any{
		map[string]any{"role": "user", "content": "toolcall"},
		map[string]any{"role": "Assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_abc",
			"function": map[string]any{"name": "get_weather", "arguments": map[string]any{"city": "Tokyo"}}}}},
		map[string]any{"role": "Tool", "content": "11 degrees", "tool_name": "get_weather", "tool_call_id": "call_abc"},
	}
	if got := eng.lastBody(t)["messages"]; !reflect.DeepEqual(got, want) {
		t.Errorf("Ollama got messages %v\nwant %v", got, want)
	}
}

// TestNativeToolFollowUp: a turn that answers a tool call goes to /api/chat in Ollama's native
// message shape (docs/api.md, "Chat request (With history, with tools)"): the assistant's
// tool_calls with the arguments as an object, keys in the order sent, and the tool's answer with
// role "tool" and tool_name, which comes from the message's name or from the call its
// tool_call_id names, as Ollama's /v1 finds it (openai.FromChatRequest). The tool's text parts go
// merged with nothing between them, and when an image is among them, a message a part, each with
// the tool's name and call, as Ollama's /v1 builds them. Arguments that are not a JSON object get
// Ollama's 400 and never reach the engine.
func TestNativeToolFollowUp(t *testing.T) {
	eng, c, _ := nativeRunWith(t, allowTools)
	call := `{"role":"assistant","content":null,"tool_calls":[{"id":"call_abc","type":"function","function":{"name":"get_weather","arguments":"{\"units\":\"celsius\",\"city\":\"Tokyo\"}"}}]}`
	nativeCall := map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_abc",
		"function": map[string]any{"name": "get_weather", "arguments": map[string]any{"units": "celsius", "city": "Tokyo"}}}}}
	for i, tc := range []struct {
		result string
		want   []any // the tool's messages as Ollama gets them
	}{
		{`{"role":"tool","tool_call_id":"call_abc","content":"11 degrees"}`,
			[]any{map[string]any{"role": "tool", "content": "11 degrees", "tool_name": "get_weather", "tool_call_id": "call_abc"}}},
		{`{"role":"tool","name":"get_weather","content":[{"type":"text","text":"11"},{"type":"text","text":" degrees"}]}`,
			[]any{map[string]any{"role": "tool", "content": "11 degrees", "tool_name": "get_weather"}}},
		{`{"role":"tool","tool_call_id":"call_other","content":"11 degrees"}`,
			[]any{map[string]any{"role": "tool", "content": "11 degrees", "tool_call_id": "call_other"}}},
		{`{"role":"tool","tool_call_id":"call_abc","content":[{"type":"text","text":"A map: "},` +
			`{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}},{"type":"text","text":"11 degrees"}]}`,
			[]any{
				map[string]any{"role": "tool", "content": "A map: ", "tool_name": "get_weather", "tool_call_id": "call_abc"},
				map[string]any{"role": "tool", "content": "", "images": []any{"iVBORw0KGgo="}, "tool_name": "get_weather", "tool_call_id": "call_abc"},
				map[string]any{"role": "tool", "content": "11 degrees", "tool_name": "get_weather", "tool_call_id": "call_abc"},
			}},
	} {
		body := `{"model":"qwen4:35b-a3b","stream":false,"messages":[{"role":"user","content":"toolcall"},` + call + `,` + tc.result +
			`],"tools":` + weatherTools + `,"tool_choice":"auto"}`
		before := eng.hitList()
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions", body)
		if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) || a.head.Status != 200 {
			t.Errorf("%s: the engine saw %q; head %+v %s", tc.result, after, a.head, a.body())
			continue
		}
		want := append([]any{map[string]any{"role": "user", "content": "toolcall"}, nativeCall}, tc.want...)
		if got := eng.lastBody(t)["messages"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Ollama got messages %v\nwant %v", tc.result, got, want)
		}
		if raw := eng.lastRaw(t); !strings.Contains(raw, `"arguments":{"units":"celsius","city":"Tokyo"}`) {
			t.Errorf("the arguments lost their order: %s", raw)
		}
		var r struct {
			Choices []struct {
				Message struct{ Content string } `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(a.body()), &r) != nil || len(r.Choices) != 1 || r.Choices[0].Message.Content != "It is 11 degrees." {
			t.Errorf("%s: answer %s", tc.result, a.body())
		}
	}

	before := eng.hitList()
	for i, args := range []string{`not json`, `[1,2]`, ``, `\"Tokyo\"`} {
		bad := strings.Replace(call, `{\"units\":\"celsius\",\"city\":\"Tokyo\"}`, args, 1)
		a := c.do(uint64(20+i), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"toolcall"},`+bad+`]}`)
		var e struct{ Error struct{ Message string } }
		if a.head.Status != 400 || json.Unmarshal([]byte(a.body()), &e) != nil || e.Error.Message != "invalid tool call arguments" {
			t.Errorf("arguments %q: head %+v body %s", args, a.head, a.body())
		}
	}
	if after := withoutOwnCalls(eng.hitList()[len(before):]); len(after) != 0 {
		t.Fatalf("the engine saw %q", after)
	}
}

// TestNativeToolRoundTrip: the messenger's two rounds. The first carries tools and gets a tool
// call back; the second sends the call and its result, with no tools, as the messenger builds it
// (sendChatRound in web/chat/messenger.js), and gets the answer text. Both go to /api/chat.
func TestNativeToolRoundTrip(t *testing.T) {
	eng, c, out := nativeRunWith(t, allowTools)
	first := `{"model":"qwen4:35b-a3b","stream":true,"stream_options":{"include_usage":true},"think":false,` +
		`"messages":[{"role":"user","content":"toolcall"}],"tools":` + weatherTools + `,"tool_choice":"auto"}`
	a := c.do(1, "POST", "/v1/chat/completions", first)
	calls, _, finish := streamedCalls(t, a.body())
	if len(calls) != 1 || finish != "tool_calls" {
		t.Fatalf("first round: calls %+v finish %q: %s", calls, finish, a.body())
	}
	called, _ := json.Marshal(calls)
	follow := `{"model":"qwen4:35b-a3b","stream":true,"stream_options":{"include_usage":true},"think":false,"messages":[` +
		`{"role":"user","content":"toolcall"},{"role":"assistant","content":null,"tool_calls":` + string(called) + `},` +
		`{"role":"tool","tool_call_id":"` + calls[0].ID + `","content":"11 degrees"}]}`
	before := eng.hitList()
	b := c.do(2, "POST", "/v1/chat/completions", follow)
	if after := withoutOwnCalls(eng.hitList()[len(before):]); !slices.Equal(after, []string{"POST /api/chat"}) {
		t.Fatalf("second round: the engine saw %q", after)
	}
	got := eng.lastBody(t)
	msgs, _ := got["messages"].([]any)
	if got["think"] != false || got["keep_alive"] != "30m0s" || len(msgs) != 3 || got["tools"] != nil {
		t.Fatalf("second round: Ollama got %v", got)
	}
	if m, _ := msgs[2].(map[string]any); m["role"] != "tool" || m["tool_name"] != "get_weather" || m["tool_call_id"] != calls[0].ID {
		t.Errorf("second round: the tool's answer went as %v", m)
	}
	if _, content, done := streamed(t, b.body()); content != "It is 11 degrees." || !done {
		t.Errorf("second round: content %q done %v", content, done)
	}
	waitOut(t, out, "request 2 done: 200")
	if strings.Contains(out.String(), "11 degrees") {
		t.Errorf("the agent printed the tool's answer:\n%s", out)
	}
}

// TestNativeToolsRefusedWithoutAllowTools: on a box that does not allow tools, a chat with tools
// for a model served natively is refused before any translation, as for every model, and never
// reaches the engine. Server-side integrations stay refused on a box that allows tools.
func TestNativeToolsRefusedWithoutAllowTools(t *testing.T) {
	eng, c, out := nativeRun(t)
	before := eng.hitList()
	for i, extra := range []string{
		`"tools":` + weatherTools,
		`"tools":` + weatherTools + `,"tool_choice":"none"`,
		`"tool_choice":"auto"`,
		`"tools":[]`,
	} {
		a := c.do(uint64(i+1), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","stream":true,"messages":[{"role":"user","content":"toolcall"}],`+extra+`}`)
		var e struct{ Error struct{ Message string } }
		if a.head.Status != 400 || json.Unmarshal([]byte(a.body()), &e) != nil || e.Error.Message != "tool calls are disabled on this box" {
			t.Errorf("%s: head %+v body %s", extra, a.head, a.body())
		}
	}
	if after := withoutOwnCalls(eng.hitList()[len(before):]); len(after) != 0 {
		t.Fatalf("the engine saw %q", after)
	}
	waitOut(t, out, "refused chat for qwen4:35b-a3b: tool calls are disabled on this box")

	eng2, c2, _ := nativeRunWith(t, allowTools)
	before = eng2.hitList()
	for i, extra := range []string{`"integrations":[]`, `"mcp_servers":[{"url":"http://127.0.0.1:9999"}]`} {
		a := c2.do(uint64(i+1), "POST", "/v1/chat/completions",
			`{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"hi"}],"tools":`+weatherTools+`,`+extra+`}`)
		if a.head.Status != 400 || !strings.Contains(a.body(), "server-side tool integrations are not permitted on this box") {
			t.Errorf("%s: head %+v body %s", extra, a.head, a.body())
		}
	}
	if after := withoutOwnCalls(eng2.hitList()[len(before):]); len(after) != 0 {
		t.Fatalf("the engine saw %q", after)
	}
}
