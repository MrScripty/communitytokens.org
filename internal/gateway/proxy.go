package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	MaxBody          = 1 << 20 // request body limit
	DefaultMaxTokens = 4096    // the answer cap (max_tokens) until admin max-tokens sets one
	maxTokensCeiling = 32768   // the highest answer cap admin max-tokens takes

	capTTL = 2 * time.Second // the answer cap is read from the database at most once in this time
)

// ErrTooLarge is ShapeRequest's error for a body over MaxBody.
var ErrTooLarge = errors.New("request too large")

var boxNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func validBoxName(s string) bool { return len(s) >= 3 && len(s) <= 32 && boxNameRE.MatchString(s) }

// Proxy serves each box's OpenAI-compatible API at <box>.<Domain>: it checks the consumer's key
// and limits, shapes the request, relays it through the hub, and writes one ledger row per chat
// completion. Only GET /v1/models (answered from the box's card) and POST /v1/chat/completions
// are served.
type Proxy struct {
	Domain      string // box hosts are <box>.<Domain>
	AllowOrigin string // the landing page, which calls boxes from the browser
	PerMinute   int    // requests per key per minute
	PerDay      int    // requests per key per 24 hours
	// WriteTimeout is the deadline for each write of a relayed response to the consumer: a
	// consumer that stops reading frees the box's slot when one write takes longer.
	WriteTimeout time.Duration

	hub *Hub
	st  *store.Store // takes each request's context without its cancellation, as Gateway.st does
	now func() time.Time

	mu   sync.Mutex
	hits map[string][]time.Time // admitted requests per key id, oldest first, within a day

	capMu sync.Mutex // held while the answer cap is read, so one read serves every request in capTTL
	capAt time.Time  // when capN was read; zero before the first read
	capN  int        // the answer cap as the settings table gave it at capAt
}

// maxTokens is the answer cap: admin max-tokens' setting, or DefaultMaxTokens while it is unset or
// holds anything but a whole number from 1 to maxTokensCeiling. It reads the database at most once
// in capTTL, so a chat completion adds no read of its own, and a change applies within capTTL.
func (p *Proxy) maxTokens(ctx context.Context) (int, error) {
	p.capMu.Lock()
	defer p.capMu.Unlock()
	now := p.now()
	if age := now.Sub(p.capAt); !p.capAt.IsZero() && age >= 0 && age < capTTL {
		return p.capN, nil
	}
	v, err := p.st.Setting(ctx, settingMaxTokens)
	if err != nil {
		return 0, err
	}
	p.capN, p.capAt = maxTokensOf(v), now
	return p.capN, nil
}

// maxTokensOf reads a max_tokens setting: a whole number from 1 to maxTokensCeiling, or
// DefaultMaxTokens for anything else, unset included.
func maxTokensOf(v string) int {
	if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= maxTokensCeiling {
		return n
	}
	return DefaultMaxTokens
}

// NewProxy returns a proxy with the production limits, sharing h's store and clock.
func NewProxy(h *Hub) *Proxy {
	return &Proxy{Domain: "communitytokens.org", AllowOrigin: "https://communitytokens.org",
		PerMinute: 20, PerDay: 200, WriteTimeout: 30 * time.Second, hub: h, st: h.st, now: h.now, hits: map[string][]time.Time{}}
}

// boxName reads the box from Host (<box>.<Domain>). X-CT-Box is honoured only when Host is an
// IP address or localhost, which is how tests and local runs address a box.
func (p *Proxy) boxName(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	name := ""
	if sub, ok := strings.CutSuffix(host, "."+p.Domain); ok {
		name = sub
	} else if net.ParseIP(host) != nil || host == "localhost" {
		name = strings.ToLower(r.Header.Get("X-CT-Box"))
	}
	if !validBoxName(name) {
		return ""
	}
	return name
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(errorJSON(msg), '\n'))
}

func errorJSON(msg string) []byte {
	var v struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	v.Error.Message = msg
	b, _ := json.Marshal(v)
	return b
}

// statusOf maps a relay error to the status the consumer gets and the ledger records.
func statusOf(err error) int {
	var ae *AgentError
	switch {
	case errors.Is(err, ErrBusy):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrOffline), errors.Is(err, ErrWentOffline):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrTimeout):
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return 499 // the consumer went away
	case errors.As(err, &ae), errors.Is(err, errTooSlow):
		return http.StatusBadGateway
	}
	return http.StatusBadGateway
}

// allow counts one request for key id at now, or refuses it past PerMinute or PerDay.
func (p *Proxy) allow(id string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	hs := p.hits[id]
	i := 0
	for i < len(hs) && now.Sub(hs[i]) >= 24*time.Hour {
		i++
	}
	hs = hs[i:]
	minute := 0
	for j := len(hs) - 1; j >= 0 && now.Sub(hs[j]) < time.Minute; j-- {
		minute++
	}
	if minute >= p.PerMinute || len(hs) >= p.PerDay {
		p.hits[id] = hs
		return false
	}
	p.hits[id] = append(hs, now)
	return true
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context()) // store calls run to the end (Proxy.st)
	start := p.now()
	hd := w.Header()
	hd.Set("Access-Control-Allow-Origin", p.AllowOrigin)
	hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	hd.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	hd.Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	box := p.boxName(r)
	if box == "" {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	chat := r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions"
	if !chat && (r.Method != http.MethodGet || r.URL.Path != "/v1/models") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	key, err := p.key(r)
	if err != nil {
		if !errors.Is(err, store.ErrNoRows) {
			log.Printf("key lookup: %v", err)
		}
		writeError(w, http.StatusUnauthorized, "invalid key")
		return
	}
	if chat && !p.allow(key.ID, start) { // model lists do not count toward the limits
		writeError(w, http.StatusTooManyRequests, "rate limit")
		return
	}
	b, err := p.st.GetBox(sctx, box)
	if errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	if err != nil {
		log.Printf("box %s: %v", box, err) //nolint:gosec // G706: box passed validBoxName: lowercase letters, digits and hyphens
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if b.Disabled {
		writeError(w, http.StatusServiceUnavailable, "box offline")
		return
	}

	if !p.hub.Online(box) { // before shaping: an offline box's models may be unknown
		writeError(w, http.StatusServiceUnavailable, ErrOffline.Error())
		if chat {
			p.ledger(sctx, box, key.ID, "", start, http.StatusServiceUnavailable, nil)
		}
		return
	}
	if !chat {
		p.writeModels(w, box)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the request body")
		return
	}
	maxTokens, err := p.maxTokens(sctx)
	if err != nil {
		log.Printf("max_tokens setting: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	shaped, model, err := ShapeRequest(body, p.hub.models(box), maxTokens)
	if errors.Is(err, ErrTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req := proto.Frame{Method: r.Method, Path: r.URL.Path, Body: shaped,
		Header: map[string]string{"Content-Type": "application/json"}}

	status, m, abort := p.relay(w, r, box, key.OwnerBox == box, streamed(shaped), req, start)
	p.ledger(sctx, box, key.ID, model, start, status, m)
	if abort {
		panic(http.ErrAbortHandler) // a JSON body cut short must not look complete
	}
}

// writeModels answers GET /v1/models from the box's latest card: the shared models, in OpenAI's
// shape. It sends nothing to the agent and takes no slot.
func (p *Proxy) writeModels(w http.ResponseWriter, box string) {
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	list := struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}{Object: "list", Data: []model{}}
	for _, m := range p.hub.models(box) {
		list.Data = append(list.Data, model{ID: m.Name, Object: "model", OwnedBy: box})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}

// ledger writes one usage row: counts and timings only, never prompt or answer text. Token counts
// come from the engine's usage report and stay NULL without one. A served call outside the tests
// then has the gateway check the box's rule badges.
func (p *Proxy) ledger(ctx context.Context, box, keyID, model string, start time.Time, status int, m *meter) {
	u := store.Usage{ID: newID(), TS: start, Box: box, KeyID: keyID, Model: model,
		DurationMS: int(p.now().Sub(start).Milliseconds()), Status: status, Test: strings.HasPrefix(box, "test-")}
	if m != nil {
		u.PromptTokens, u.CompletionTokens = m.tokens()
		if !m.first.IsZero() {
			ttft := int(m.first.Sub(start).Milliseconds())
			u.TTFTMS = &ttft
		}
	}
	if err := p.st.InsertUsage(ctx, u); err != nil {
		log.Printf("box %s: ledger: %v", box, err) //nolint:gosec // G706: box passed validBoxName: lowercase letters, digits and hyphens
		return
	}
	if u.Status >= 200 && u.Status <= 299 && !u.Test {
		p.hub.checkBox(ctx, box)
	}
}

func (p *Proxy) key(r *http.Request) (store.Key, error) {
	sctx := context.WithoutCancel(r.Context()) // store calls run to the end (Proxy.st)
	tok, ok := bearer(r)
	if !ok {
		return store.Key{}, store.ErrNoRows
	}
	k, err := p.st.KeyByHash(sctx, hashSecret(tok))
	if err == nil && k.Disabled {
		err = store.ErrNoRows
	}
	return k, err
}

// streamed reports whether a shaped chat completion body asks for a streamed answer, as the engine
// reads it: ShapeRequest has refused any other spelling of "stream".
func streamed(shaped []byte) bool {
	var v struct {
		Stream json.RawMessage `json:"stream"`
	}
	var on bool
	return json.Unmarshal(shaped, &v) == nil && json.Unmarshal(v.Stream, &on) == nil && on
}

// relay sends req through the hub and copies the response to w. stream says the call asked for a
// streamed answer (Hub.Do). It returns the status for the ledger, the meter that watched the body
// (nil when no head arrived), and whether the handler must abort the connection.
func (p *Proxy) relay(w http.ResponseWriter, r *http.Request, box string, owner, stream bool, req proto.Frame, start time.Time) (int, *meter, bool) {
	ctx := r.Context()
	s, err := p.hub.Do(ctx, box, owner, stream, req)
	if err != nil {
		status := statusOf(err)
		if ctx.Err() == nil {
			writeError(w, status, err.Error())
		}
		return status, nil, false
	}
	defer s.Close()

	status := s.Head.Status
	if status == 0 {
		status = http.StatusOK
	}
	if status < 200 || status > 599 {
		status = http.StatusBadGateway
	}
	// The agent may serve only JSON or SSE on a box name; anything else, HTML included, goes out
	// as JSON, so a modified agent cannot serve a page from the Foundation's domain.
	ct := "application/json"
	for k, v := range s.Head.Header {
		if http.CanonicalHeaderKey(k) == "Content-Type" {
			if mt := mediaType(v); mt == "application/json" || mt == "text/event-stream" {
				ct = v
			}
		}
	}
	w.Header().Set("Content-Type", ct)
	m := &meter{now: p.now, sse: mediaType(ct) == "text/event-stream"}
	if m.sse {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(status)
	rc := http.NewResponseController(w)
	// out writes b to the consumer and flushes it, the head alone when b is nil, each time within
	// WriteTimeout. A consumer that stops reading fails the write, and the deferred Close frees the
	// slot. The deadline is on the consumer's connection, so it is wall-clock time, never p.now.
	out := func(b []byte) error {
		if p.WriteTimeout > 0 {
			if err := rc.SetWriteDeadline(time.Now().Add(p.WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return err
			}
		}
		if len(b) > 0 {
			//nolint:gosec // G705: the body goes out as JSON or an event stream with nosniff, never HTML (above)
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		return nil
	}
	if out(nil) != nil {
		return statusOf(context.Canceled), m, false
	}
	for {
		chunk, err := s.Next(ctx)
		if errors.Is(err, io.EOF) {
			return status, m, false
		}
		if err != nil {
			if ctx.Err() != nil {
				return statusOf(ctx.Err()), m, false
			}
			if !m.sse {
				return statusOf(err), m, true
			}
			_ = out([]byte("data: " + string(errorJSON(err.Error())) + "\n\n"))
			return statusOf(err), m, false
		}
		m.feed(chunk) // before the consumer can see it, so the first-token time is not late
		if out(chunk) != nil {
			return statusOf(context.Canceled), m, false
		}
	}
}

// mediaType returns a Content-Type's media type, lowercased, without parameters.
func mediaType(v string) string {
	mt, _, _ := strings.Cut(v, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

const maxLine = MaxBody // longest SSE line or JSON body the meter reads; longer ones are skipped

// meter watches a response for the engine's usage report and, on a stream, the first token.
// It never keeps the text.
type meter struct {
	sse   bool
	now   func() time.Time
	first time.Time
	line  []byte // a partial SSE line
	skip  bool   // the current line is too long and is being skipped
	body  []byte // a JSON response, read for usage when it ends
	usage *usageReport
}

type usageReport struct {
	PromptTokens     *int `json:"prompt_tokens"`
	CompletionTokens *int `json:"completion_tokens"`
}

type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *usageReport `json:"usage"`
}

func (m *meter) feed(b []byte) {
	if !m.sse {
		if !m.skip {
			m.body = append(m.body, b...)
			if len(m.body) > maxLine {
				m.body, m.skip = nil, true
			}
		}
		return
	}
	at := m.now()
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if !m.skip {
				m.line = append(m.line, b...)
				if len(m.line) > maxLine {
					m.line, m.skip = m.line[:0], true
				}
			}
			return
		}
		if !m.skip {
			m.line = append(m.line, b[:i]...)
			m.sseLine(m.line, at)
		}
		m.line, m.skip = m.line[:0], false
		b = b[i+1:]
	}
}

func (m *meter) sseLine(line []byte, at time.Time) {
	data, ok := bytes.CutPrefix(bytes.TrimSuffix(line, []byte("\r")), []byte("data:"))
	if !ok {
		return
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return
	}
	var c sseChunk
	if json.Unmarshal(data, &c) != nil {
		return
	}
	if m.first.IsZero() {
		for _, ch := range c.Choices {
			if d := ch.Delta; d.Content != "" || d.ReasoningContent != "" || d.Reasoning != "" {
				m.first = at
				break
			}
		}
	}
	if c.Usage != nil {
		m.usage = c.Usage
	}
}

// maxReportedTokens is the largest token count the ledger takes from an engine's usage report.
// A call is capped at MaxTokens of answer and MaxBody of prompt, so a count past this is no
// engine's: a modified agent or another server on the engine port sent it.
const maxReportedTokens = 10_000_000

// tokens returns the engine's reported counts, nil when it reported none or a count outside 0 to
// maxReportedTokens.
func (m *meter) tokens() (prompt, completion *int) {
	if !m.sse && m.body != nil {
		var v struct {
			Usage *usageReport `json:"usage"`
		}
		if json.Unmarshal(m.body, &v) == nil && v.Usage != nil {
			m.usage = v.Usage
		}
	}
	if m.usage == nil {
		return nil, nil
	}
	return plausibleCount(m.usage.PromptTokens), plausibleCount(m.usage.CompletionTokens)
}

// plausibleCount is n when it is from 0 to maxReportedTokens, otherwise nil.
func plausibleCount(n *int) *int {
	if n == nil || *n < 0 || *n > maxReportedTokens {
		return nil
	}
	return n
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// shapedKeys are the top-level keys ShapeRequest reads or sets, besides "model".
var shapedKeys = []string{"max_tokens", "max_completion_tokens", "num_predict", "options", "n", "stream",
	"stream_options", "think", "reasoning_effort"}

// ShapeRequest applies the box limits to a chat completion body: it requires a shared model, named
// once and spelled exactly "model" (the proxy calls it before the queue), refuses any other key it
// sets spelled otherwise, caps max_tokens (and max_completion_tokens) at maxTokens, the answer cap
// (a body without max_tokens gets it), removes Ollama's num_predict (top level or in options) unless
// it is from 1 to maxTokens, forces n to 1, asks a stream for its usage, and merges the model's
// ThinkOff fields when the caller sets neither think nor reasoning_effort. It returns the new body
// and the model.
func ShapeRequest(body []byte, shared []proto.Model, maxTokens int) ([]byte, string, error) {
	if len(body) > MaxBody {
		return nil, "", ErrTooLarge
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return nil, "", errors.New("request body must be a JSON object")
	}
	// The map keeps one "model" and carries a case variant along, which Ollama would read.
	if !proto.ModelKeyOnce(body) {
		return nil, "", errors.New(`request must name the model once, as "model"`)
	}
	// Ollama decodes keys as Go does: without regard to case, with Unicode folding (the Kelvin sign
	// reads as k, the long s as s), the last one winning. The map is encoded with its keys sorted,
	// which puts a non-ASCII variant after the key set here, so the engine would read the variant.
	for _, k := range slices.Sorted(maps.Keys(req)) {
		for _, s := range shapedKeys {
			if k != s && strings.EqualFold(k, s) {
				return nil, "", fmt.Errorf("key %q must be spelled %q", k, s)
			}
		}
	}
	var model string
	if json.Unmarshal(req["model"], &model) != nil || model == "" {
		return nil, "", errors.New("model is required")
	}
	var found *proto.Model
	for i := range shared {
		if shared[i].Name == model {
			found = &shared[i]
			break
		}
	}
	if found == nil {
		return nil, "", fmt.Errorf("model not shared: %s", model)
	}
	req["max_tokens"] = capTokens(req["max_tokens"], maxTokens)
	if raw, ok := req["max_completion_tokens"]; ok {
		req["max_completion_tokens"] = capTokens(raw, maxTokens)
	}
	if raw, ok := req["num_predict"]; ok && !withinCap(raw, maxTokens) {
		delete(req, "num_predict")
	}
	var opts map[string]json.RawMessage
	if json.Unmarshal(req["options"], &opts) == nil && opts != nil {
		if raw, ok := opts["num_predict"]; ok && !withinCap(raw, maxTokens) {
			delete(opts, "num_predict")
			b, _ := json.Marshal(opts)
			req["options"] = b
		}
	}
	if _, ok := req["n"]; ok {
		req["n"] = json.RawMessage("1")
	}
	var stream bool
	if json.Unmarshal(req["stream"], &stream) == nil && stream {
		var opts map[string]json.RawMessage
		_ = json.Unmarshal(req["stream_options"], &opts)
		if opts == nil {
			opts = map[string]json.RawMessage{}
		}
		maps.DeleteFunc(opts, func(k string, _ json.RawMessage) bool { return strings.EqualFold(k, "include_usage") })
		opts["include_usage"] = json.RawMessage("true")
		b, _ := json.Marshal(opts)
		req["stream_options"] = b
	}
	_, think := req["think"]
	_, effort := req["reasoning_effort"]
	if len(found.ThinkOff) > 0 && !think && !effort {
		var extra map[string]json.RawMessage
		if json.Unmarshal(found.ThinkOff, &extra) == nil {
			for k, v := range extra {
				if _, set := req[k]; !set {
					req[k] = v
				}
			}
		}
	}
	out, err := json.Marshal(req)
	return out, model, err
}

// withinCap reports whether raw is a whole number from 1 to maxTokens. Ollama reads -1 and -2 as
// no limit, so those fall outside it too.
func withinCap(raw json.RawMessage, maxTokens int) bool {
	var n float64
	return json.Unmarshal(raw, &n) == nil && n >= 1 && n <= float64(maxTokens) && n == math.Trunc(n)
}

// capTokens keeps a value within the cap, maxTokens, and replaces anything else with maxTokens.
func capTokens(raw json.RawMessage, maxTokens int) json.RawMessage {
	if withinCap(raw, maxTokens) {
		return raw
	}
	return json.RawMessage(strconv.Itoa(maxTokens))
}
