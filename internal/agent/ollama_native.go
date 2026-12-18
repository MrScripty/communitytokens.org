package agent

// Ollama's native chat, for a shared model whose thinking the agent turns off.
//
// Ollama 0.40.21's /v1/chat/completions ignores {"think":false}: Qwen4 reasons on every call, which
// keeps the first answer word 1.5 to 10.5 s away and can spend the whole max_tokens on reasoning.
// Its native /api/chat honours "think": false. So for a model whose card carries ThinkOff, the
// agent serves POST /v1/chat/completions by calling /api/chat with thinking off, translating the
// request and the answer. Probed on 2026-12-11 with Qwen4 warm (Task 8b): 39 runs of seven demo
// prompts, with and without the messenger's system lines, gave no reasoning in the answers and
// the first answer word in 0.21 s (median; at most 0.58 s). A prompt about the reply's own form
// ("Reply with exactly three words: ...") still drew reasoning into the answer in 1 run of 5, and
// Task 8 saw stray "</think>" tags open an answer, so the agent strips those, and empty
// "<think></think>" blocks, which Qwen-family models also open an answer with (answerStart).

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// nativeMaxTokens is the answer length when a request carries no usable max_tokens. The gateway
// always sets one, at most its answer cap (4096 until admin max-tokens sets another, up to 32768);
// this keeps an unshaped request from running unbounded.
const nativeMaxTokens = 4096

// nativeRequest is the body of Ollama's POST /api/chat. The agent writes every key itself, so no
// key a caller sent reaches the engine, in any spelling.
type nativeRequest struct {
	Model    string                     `json:"model"`
	Messages []nativeMessage            `json:"messages"`
	Stream   bool                       `json:"stream"`
	Think    bool                       `json:"think"`
	Options  map[string]json.RawMessage `json:"options"`
	// KeepAlive is how long Ollama keeps the model loaded after this call, as a Go duration
	// string, which /api/chat parses with time.ParseDuration; "" leaves Ollama's own setting.
	KeepAlive string `json:"keep_alive,omitempty"`
}

type nativeMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

// carriedNatively reports whether toNative carries every field of a chat completion body. It
// carries model, messages, max_tokens, max_completion_tokens, temperature, top_p, seed, stop and
// stream, and three fields only in the form the native chat gives anyway: stream_options asking
// for usage alone (the native answer always reports it), n of 1, and "think": false (the gateway
// adds it from the card when the caller sets neither think nor reasoning_effort). A message
// carries a role and content: text, text parts, or base64 data-URI image_url parts (which Ollama's
// /api/chat takes in messages[].images so vision models keep thinking off). A null counts as left
// out. Any other field, tools, response_format, the caller's think or reasoning_effort and
// logprobs among them, or a remote image URL or non-auto detail, is one the translation would
// drop, so relay.chat sends such a request through the /v1 passthrough unchanged. A body toNative
// refuses as malformed counts as carried, so the caller gets toNative's 400.
func carriedNatively(body map[string]json.RawMessage) bool {
	for k, v := range body {
		if isNull(v) {
			continue
		}
		switch k {
		case "model", "messages", "max_tokens", "max_completion_tokens", "temperature", "top_p", "seed", "stop", "stream":
		case "stream_options":
			var o map[string]json.RawMessage
			if json.Unmarshal(v, &o) != nil {
				return false
			}
			for ok := range o {
				if ok != "include_usage" {
					return false
				}
			}
		case "n":
			var n float64
			if json.Unmarshal(v, &n) != nil || n != 1 {
				return false
			}
		case "think":
			var on bool
			if json.Unmarshal(v, &on) != nil || on {
				return false
			}
		default:
			return false
		}
	}
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(body["messages"], &msgs) != nil {
		return true
	}
	for _, m := range msgs {
		for k, v := range m {
			switch {
			case isNull(v), k == "role":
			case k == "content":
				var parts []map[string]json.RawMessage
				if json.Unmarshal(v, &parts) != nil {
					continue // text, or content toNative refuses
				}
				for _, p := range parts {
					var typ string
					_ = json.Unmarshal(p["type"], &typ)
					switch typ {
					case "text":
						for pk := range p {
							if pk != "type" && pk != "text" {
								return false
							}
						}
					case "image_url":
						if _, ok := parseNativeImagePart(p); !ok {
							return false
						}
					default:
						return false
					}
				}
			default:
				return false
			}
		}
	}
	return true
}

// toNative translates an OpenAI chat completion body, already checked for a shared model named
// once and for fields it does not carry (carriedNatively), into Ollama's native chat with
// thinking off and options.num_ctx set to numCtx when it is above 0. It keeps the messages' roles
// and text (a content array's text parts joined with newlines), max_tokens or
// max_completion_tokens as options.num_predict (the smaller when both are set), temperature,
// top_p, seed and stop as options, and stream. The error is a message for a 400.
func toNative(body map[string]json.RawMessage, model string, numCtx int) (nativeRequest, error) {
	nr := nativeRequest{Model: model, Messages: []nativeMessage{}, Options: map[string]json.RawMessage{}}
	var msgs []map[string]json.RawMessage
	if err := json.Unmarshal(body["messages"], &msgs); err != nil || len(msgs) == 0 {
		return nr, errors.New("messages must be a list of messages")
	}
	for _, m := range msgs {
		var role string
		if json.Unmarshal(m["role"], &role) != nil || role == "" {
			return nr, errors.New("each message needs a role")
		}
		text, images, err := messageParts(m["content"])
		if err != nil {
			return nr, err
		}
		nr.Messages = append(nr.Messages, nativeMessage{Role: role, Content: text, Images: images})
	}
	n := 0
	for _, k := range []string{"max_tokens", "max_completion_tokens"} {
		if v, ok := wholeTokens(body[k]); ok && (n == 0 || v < n) {
			n = v
		}
	}
	if n == 0 {
		n = nativeMaxTokens
	}
	nr.Options["num_predict"] = json.RawMessage(fmt.Sprint(n))
	if numCtx > 0 {
		nr.Options["num_ctx"] = json.RawMessage(fmt.Sprint(numCtx))
	}
	for _, k := range []string{"temperature", "top_p", "seed"} {
		if v, ok := body[k]; ok && !isNull(v) {
			nr.Options[k] = v
		}
	}
	if v, ok := body["stop"]; ok && !isNull(v) {
		var one string
		var many []string
		switch {
		case json.Unmarshal(v, &one) == nil:
			nr.Options["stop"], _ = json.Marshal([]string{one})
		case json.Unmarshal(v, &many) == nil:
			nr.Options["stop"], _ = json.Marshal(many)
		default:
			return nr, errors.New("stop must be a string or a list of strings")
		}
	}
	if v, ok := body["stream"]; ok && !isNull(v) && json.Unmarshal(v, &nr.Stream) != nil {
		return nr, errors.New("stream must be true or false")
	}
	return nr, nil
}

// parseNativeImagePart checks whether an OpenAI content part is an image_url carrying a base64
// data URI (`data:image/...;base64,<payload>`) with no unsupported options, returning the raw
// base64 payload Ollama's /api/chat expects in messages[].images.
func parseNativeImagePart(p map[string]json.RawMessage) (string, bool) {
	for pk, pv := range p {
		if pk != "type" && pk != "image_url" && !isNull(pv) {
			return "", false
		}
	}
	var img map[string]json.RawMessage
	if json.Unmarshal(p["image_url"], &img) != nil {
		return "", false
	}
	for ik, iv := range img {
		if isNull(iv) || ik == "url" {
			continue
		}
		if ik == "detail" {
			var detail string
			if json.Unmarshal(iv, &detail) == nil && (detail == "" || detail == "auto") {
				continue
			}
		}
		return "", false
	}
	var rawURL string
	if json.Unmarshal(img["url"], &rawURL) != nil {
		return "", false
	}
	comma := strings.IndexByte(rawURL, ',')
	if comma < 0 {
		return "", false
	}
	header := strings.ToLower(strings.TrimSpace(rawURL[:comma]))
	if !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return "", false
	}
	payload := strings.TrimSpace(rawURL[comma+1:])
	if payload == "" {
		return "", false
	}
	return payload, true
}

// messageParts extracts a message's text (joined with newlines) and optional base64 images from
// content: a string, nothing (null or absent), or a list of text and base64 data-URI image_url
// parts. Any other part is refused rather than dropped.
func messageParts(raw json.RawMessage) (string, []string, error) {
	if len(raw) == 0 || isNull(raw) {
		return "", nil, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil, nil
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return "", nil, errors.New("message content must be text or a list of text parts")
	}
	texts := make([]string, 0, len(parts))
	var images []string
	for _, p := range parts {
		var typ string
		_ = json.Unmarshal(p["type"], &typ)
		switch typ {
		case "text":
			var text string
			if json.Unmarshal(p["text"], &text) != nil {
				return "", nil, errors.New("this model takes text only: send content as text or text parts")
			}
			texts = append(texts, text)
		case "image_url":
			b64, ok := parseNativeImagePart(p)
			if !ok {
				return "", nil, errors.New("image_url part must be a base64 data:image/... URI")
			}
			images = append(images, b64)
		default:
			return "", nil, errors.New("this model takes text only: send content as text or text parts")
		}
	}
	return strings.Join(texts, "\n"), images, nil
}

// wholeTokens reads a token count: a whole number of at least 1.
func wholeTokens(raw json.RawMessage) (int, bool) {
	var f float64
	if json.Unmarshal(raw, &f) != nil || f < 1 || f != math.Trunc(f) || f > math.MaxInt32 {
		return 0, false
	}
	return int(f), true
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// nativeChunk is one line of /api/chat's answer, or the whole answer when not streamed.
type nativeChunk struct {
	Message struct {
		Content  string `json:"content"`
		Thinking string `json:"thinking"`
	} `json:"message"`
	Done       bool   `json:"done"`
	DoneReason string `json:"done_reason"`
	// The token counts, nil when the done line leaves them out: then the answer carries no usage
	// report and the ledger stores none.
	PromptEvalCount *int            `json:"prompt_eval_count"`
	EvalCount       *int            `json:"eval_count"`
	Error           json.RawMessage `json:"error"`
}

// usage is the OpenAI usage report from the done line's counts, nil without both.
func (c *nativeChunk) usage() map[string]int {
	if c.PromptEvalCount == nil || c.EvalCount == nil {
		return nil
	}
	p, n := *c.PromptEvalCount, *c.EvalCount
	return map[string]int{"prompt_tokens": p, "completion_tokens": n, "total_tokens": p + n}
}

// errorText is Ollama's error: a string, or an object with a message.
func errorText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &o)
	return o.Message
}

// finishReason maps Ollama's done_reason to OpenAI's finish_reason.
func finishReason(r string) string {
	if r == "length" {
		return "length"
	}
	return "stop"
}

// openAIError is an OpenAI-style error body, typed by status as Ollama's own /v1 types them.
func openAIError(status int, msg string) []byte {
	typ := "api_error"
	switch {
	case status == http.StatusNotFound:
		typ = "not_found_error"
	case status >= 400 && status < 500:
		typ = "invalid_request_error"
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "type": typ}})
	return b
}

// What Qwen-family models sometimes write at the start of an answer with thinking off: a stray
// closing tag (Qwen4, Task 8), or an empty thinking block, "<think>" and then "</think>" with
// only space between.
const (
	thinkTag  = "</think>"
	thinkOpen = "<think>"
)

// answerStart strips "</think>" tags and empty "<think></think>" blocks, and the space after
// them, from the start of an answer. It holds text back while the start could still be one, and
// lets the rest through as it comes. A thinking block with words in it goes out as it is.
type answerStart struct {
	held     string
	started  bool
	stripped bool // a tag was taken off, so the space before the answer goes too
}

const space = " \t\r\n"

// leadingTag takes one "</think>", or one empty "<think></think>" block, off the start of t,
// which has no leading space: cut says it did, and rest is what follows. more says t may still
// become one once more text arrives.
func leadingTag(t string) (rest string, cut, more bool) {
	if strings.HasPrefix(t, thinkTag) {
		return t[len(thinkTag):], true, false
	}
	if inside, ok := strings.CutPrefix(t, thinkOpen); ok {
		inside = strings.TrimLeft(inside, space)
		if after, ok := strings.CutPrefix(inside, thinkTag); ok {
			return after, true, false
		}
		return t, false, inside == "" || strings.HasPrefix(thinkTag, inside)
	}
	return t, false, t == "" || strings.HasPrefix(thinkTag, t) || strings.HasPrefix(thinkOpen, t)
}

// next takes the next piece of the answer and returns what can go out now.
func (a *answerStart) next(s string) string {
	if a.started {
		return s
	}
	a.held += s
	for {
		rest, cut, more := leadingTag(strings.TrimLeft(a.held, space))
		switch {
		case cut:
			a.held, a.stripped = rest, true
		case more:
			return "" // space, or what may be the start of a tag: wait for more
		default:
			return a.flush()
		}
	}
}

// flush returns what is still held, when the answer ends or once it has started.
func (a *answerStart) flush() string {
	out := a.held
	if a.stripped {
		out = strings.TrimLeft(out, space)
	}
	a.held, a.started = "", true
	return out
}

func completionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return "chatcmpl-" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

// openAIStream writes /api/chat's answer as OpenAI's chat.completion.chunk events.
type openAIStream struct {
	id, model string
	created   int64
	role      bool // the role went out with the first content
}

func (o *openAIStream) event(v map[string]any) []byte {
	c := map[string]any{"id": o.id, "object": "chat.completion.chunk", "created": o.created, "model": o.model,
		"system_fingerprint": "fp_ollama"}
	for k, x := range v {
		c[k] = x
	}
	b, _ := json.Marshal(c)
	return append(append([]byte("data: "), b...), '\n', '\n')
}

func (o *openAIStream) delta(content, reasoning string) []byte {
	d := map[string]string{}
	if !o.role {
		d["role"], o.role = "assistant", true
	}
	if content != "" || reasoning == "" {
		d["content"] = content
	}
	if reasoning != "" {
		d["reasoning"] = reasoning
	}
	return o.event(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": d, "finish_reason": nil}}})
}

func (o *openAIStream) finish(reason string) []byte {
	return o.event(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{},
		"finish_reason": reason}}})
}

func (o *openAIStream) usage(u map[string]int) []byte {
	return o.event(map[string]any{"choices": []any{}, "usage": u})
}

// nativeModels names the shared models the relay serves through /api/chat, on Ollama those whose
// card turns thinking off, each with the num_ctx its calls ask for: the model's own num_ctx
// parameter (numCtx, from /api/show), or 0, which sends none. A Modelfile's parameter is the
// model's default, so asking for it asks for the context Ollama serves the model with anyway.
// Without one, the agent leaves the choice to Ollama, which sizes it for the computer (and to an
// OLLAMA_CONTEXT_LENGTH the producer set, which /api/show cannot see): a larger num_ctx would
// reload the model with a bigger cache than this computer may hold.
func nativeModels(info proto.EngineInfo, shared []proto.Model, numCtx map[string]int) map[string]int {
	out := map[string]int{}
	for _, m := range shared {
		if info.Name == "Ollama" && len(m.ThinkOff) > 0 {
			out[m.Name] = numCtx[m.Name]
		}
	}
	return out
}

// loadedFor is run's start line on how long the engine keeps a shared model loaded after each
// call. On Ollama that is the keep-alive, which each native chat carries and a refresh sends
// after calls through /v1 (keepalive.go), or Ollama's own setting when the keep-alive is 0.
// Another engine's OpenAI-compatible API takes no keep-alive, so its own setting decides.
func loadedFor(engineName string, keepAlive time.Duration) string {
	switch {
	case engineName != "Ollama":
		return "keep-alive cannot be set on " + engineName + "'s OpenAI-compatible API, so " + engineName +
			"'s own setting decides how long it stays loaded"
	case keepAlive > 0:
		return engineName + " keeps it loaded for " + spoken(keepAlive) + " after each call"
	default:
		return engineName + "'s own setting decides how long it stays loaded after each call"
	}
}

// spoken writes a duration as a person says it: 30 minutes, 2 hours, 90 seconds.
func spoken(d time.Duration) string {
	for _, u := range []struct {
		d    time.Duration
		name string
	}{{time.Hour, "hour"}, {time.Minute, "minute"}, {time.Second, "second"}} {
		if d%u.d == 0 {
			if n := int64(d / u.d); n != 1 {
				return fmt.Sprintf("%d %ss", n, u.name)
			}
			return "1 " + u.name
		}
	}
	return d.String()
}

// servesNativeChat asks the engine at base, within wait, whether it serves Ollama's native chat:
// POST /api/chat with no model. Ollama 0.40.21 answers 400 {"error":"model is required"} and
// loads nothing; a server without native chat answers 404 in plain text. The error says the
// engine gave no answer: it closed the connection, or said nothing within wait.
func servesNativeChat(ctx context.Context, client *http.Client, base string, wait time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/chat", strings.NewReader("{}"))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	return resp.StatusCode >= 400 && resp.StatusCode < 500 &&
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e) == nil && errorText(e.Error) != "", nil
}

// noAnswer says in a few words why a check got no answer.
func noAnswer(err error, wait time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "within " + wait.String()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return "(" + err.Error() + ")"
}

// serveNative serves a chat completion through Ollama's /api/chat with thinking off. The
// shared-model and model-key checks have passed; a request the translation refuses gets 400 and
// never reaches the engine. Like the passthrough it prints counts, never text, and aborts the
// engine's work when ctx ends.
func (rl *relay) serveNative(ctx context.Context, send func(proto.Frame) error, req proto.Frame,
	body map[string]json.RawMessage, model string) {
	nr, err := toNative(body, model, rl.native[model])
	if err != nil {
		reply(send, req.ID, http.StatusBadRequest, err.Error())
		return
	}
	if rl.keepAlive > 0 {
		nr.KeepAlive = rl.keepAlive.String()
	}
	n := rl.seq.Add(1)
	start := time.Now()
	rl.say("request %d: %s", n, model)
	b, _ := json.Marshal(nr)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, rl.base+"/api/chat", bytes.NewReader(b))
	if err != nil {
		reply(send, req.ID, http.StatusInternalServerError, "internal error")
		return
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := rl.client.Do(hreq)
	if err != nil {
		rl.fail(ctx, send, req.ID, n, "engine unavailable", err)
		return
	}
	defer func() { _ = resp.Body.Close() }() // before the answer ends this closes the engine connection, which ends the generation
	done := func(status int, c *nativeChunk) {
		tokens := ""
		if c != nil {
			if u := c.usage(); u != nil {
				tokens = fmt.Sprintf(", %d prompt + %d completion tokens", u["prompt_tokens"], u["completion_tokens"])
			}
		}
		rl.say("request %d done: %d%s, %.1f s", n, status, tokens, time.Since(start).Seconds())
	}
	frames := func(fs ...proto.Frame) bool {
		for _, f := range fs {
			if send(f) != nil {
				rl.say("request %d cancelled", n)
				return false
			}
		}
		return true
	}
	jsonHead := proto.Frame{T: "head", ID: req.ID, Header: map[string]string{"Content-Type": "application/json"}}

	if resp.StatusCode != http.StatusOK {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxEngineJSON))
		if err != nil {
			rl.fail(ctx, send, req.ID, n, "engine unavailable", err)
			return
		}
		var e struct {
			Error json.RawMessage `json:"error"`
		}
		msg := ""
		if json.Unmarshal(raw, &e) == nil {
			msg = errorText(e.Error)
		}
		if msg == "" {
			msg = fmt.Sprintf("engine answered %d", resp.StatusCode)
		}
		jsonHead.Status = resp.StatusCode
		if frames(jsonHead, proto.Frame{T: "body", ID: req.ID, Body: openAIError(resp.StatusCode, msg)}, proto.Frame{T: "end", ID: req.ID}) {
			done(resp.StatusCode, nil)
		}
		return
	}
	if nr.KeepAlive != "" {
		rl.noteKept(model) // Ollama took the call and its keep-alive, so a /v1 call soon after needs no refresh
	}

	out := &openAIStream{id: completionID(), model: model, created: time.Now().Unix()}
	var lead answerStart // takes stray "</think>" tags off the start of the answer
	if !nr.Stream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxEngineJSON+1))
		if err != nil {
			rl.fail(ctx, send, req.ID, n, "engine stopped mid-answer", err)
			return
		}
		var c nativeChunk
		if len(raw) > maxEngineJSON || json.Unmarshal(raw, &c) != nil || (!c.Done && len(c.Error) == 0) {
			rl.say("request %d failed: the engine sent an answer ct-agent cannot read", n)
			reply(send, req.ID, http.StatusBadGateway, "engine sent an answer ct-agent cannot read")
			return
		}
		if len(c.Error) > 0 {
			jsonHead.Status = http.StatusInternalServerError
			if frames(jsonHead, proto.Frame{T: "body", ID: req.ID, Body: openAIError(http.StatusInternalServerError, errorText(c.Error))},
				proto.Frame{T: "end", ID: req.ID}) {
				done(http.StatusInternalServerError, nil)
			}
			return
		}
		msg := map[string]string{"role": "assistant", "content": lead.next(c.Message.Content) + lead.flush()}
		if c.Message.Thinking != "" {
			msg["reasoning"] = c.Message.Thinking
		}
		whole := map[string]any{"id": out.id, "object": "chat.completion", "created": out.created, "model": model,
			"system_fingerprint": "fp_ollama",
			"choices":            []any{map[string]any{"index": 0, "message": msg, "finish_reason": finishReason(c.DoneReason)}}}
		if u := c.usage(); u != nil {
			whole["usage"] = u
		}
		b, _ := json.Marshal(whole)
		jsonHead.Status = http.StatusOK
		if frames(jsonHead, proto.Frame{T: "body", ID: req.ID, Body: b}, proto.Frame{T: "end", ID: req.ID}) {
			done(http.StatusOK, &c)
		}
		return
	}

	if !frames(proto.Frame{T: "head", ID: req.ID, Status: http.StatusOK, Header: map[string]string{"Content-Type": "text/event-stream"}}) {
		return
	}
	sendBody := func(b []byte) bool { return frames(proto.Frame{T: "body", ID: req.ID, Body: b}) }
	rd := bufio.NewReaderSize(resp.Body, chunkSize)
	for {
		line, err := readLine(rd, maxSSELine)
		if len(bytes.TrimSpace(line)) > 0 {
			var c nativeChunk
			if json.Unmarshal(line, &c) != nil {
				rl.fail(ctx, send, req.ID, n, "engine sent an answer ct-agent cannot read", errors.New("not a JSON line"))
				return
			}
			if len(c.Error) > 0 {
				rl.say("request %d failed: the engine stopped with an error", n)
				if sendBody([]byte("data: " + string(openAIError(http.StatusInternalServerError, errorText(c.Error))) + "\n\n")) {
					frames(proto.Frame{T: "end", ID: req.ID})
				}
				return
			}
			content := lead.next(c.Message.Content)
			if c.Done {
				content += lead.flush()
			}
			if content != "" || c.Message.Thinking != "" {
				if !sendBody(out.delta(content, c.Message.Thinking)) {
					return
				}
			}
			if c.Done {
				if !out.role && !sendBody(out.delta("", "")) { // an empty answer still names its role
					return
				}
				if !sendBody(out.finish(finishReason(c.DoneReason))) {
					return
				}
				if u := c.usage(); u != nil && !sendBody(out.usage(u)) {
					return
				}
				if sendBody([]byte("data: [DONE]\n\n")) && frames(proto.Frame{T: "end", ID: req.ID}) {
					done(http.StatusOK, &c)
				}
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF // the engine ended the answer without done
			}
			rl.fail(ctx, send, req.ID, n, "engine stopped mid-answer", err)
			return
		}
	}
}

// errLineTooLong: an answer line longer than the limit.
var errLineTooLong = errors.New("answer line too long")

// readLine reads one line of at most limit bytes, without its newline.
func readLine(rd *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		part, err := rd.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > limit {
			return nil, errLineTooLong
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), err
	}
}
