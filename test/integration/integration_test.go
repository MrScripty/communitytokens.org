package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const domain = "communitytokens.localhost"

// TestEndToEndStub: a producer enrolls a computer, a consumer gets a key and streams an answer
// through the box host, the ledger holds the call's counts and the card reads Online. A network
// that goes silent takes the box offline 45 s later on the hub's clock, not a second sooner;
// stopping the agent takes it offline at once.
func TestEndToEndStub(t *testing.T) {
	const box, model = "studio", "qwen4:35b-a3b"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	t.Cleanup(eng.Close)
	eng.Reasoning = []string{"A short ", "poem."}
	link := newLink(t, s.addr)

	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "studio-mbp" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: time.Hour, // the agent stays quiet, so only the hub's clock decides when the box goes offline
		Silence:   time.Hour,
		KeepAlive: agent.DefaultKeepAlive,
	}
	ownerKey := enroll(t, s, link.url(), box, model, env, out)
	if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(ownerKey) {
		t.Fatalf("owner key %q", ownerKey)
	}
	stopAgent := runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	c := s.card(t, box)
	if c.Status != "online" || c.DisplayName != "Integration "+box || c.Location != "Vancouver" ||
		c.Hardware.Chip != "Apple M4 Pro" || c.Hardware.MemoryGB != 48 || c.Hardware.OS != "macOS" ||
		c.Engine.Name != "Ollama" || c.Engine.Version != "" {
		t.Errorf("card %+v", c)
	}
	// What Ollama 0.40.21 reports for Qwen4's MLX build, from the captured /api/tags and /api/show.
	// Its /api/show sets no num_ctx and the stub reports nothing loaded, so the card shows the
	// model's maximum, labelled so; the native chat asks for no context of its own.
	if len(c.Models) != 1 || c.Models[0] != (cardModel{Name: model, Parameters: "56.8B", Quantization: "nvfp4", ContextLength: 1048576,
		ContextLabel: "model maximum"}) {
		t.Errorf("card models %+v", c.Models)
	}

	key := s.issueKey(t)
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if st, body := s.boxCall(t, box, http.MethodGet, "/v1/models", key, nil); st != 200 || json.Unmarshal(body, &models) != nil ||
		len(models.Data) != 1 || models.Data[0].ID != model {
		t.Errorf("/v1/models: %d %s", st, body)
	}
	for body, want := range map[string]string{ //nolint:gosec // G101: request bodies naming the max_tokens field, no credential
		`{"model":"qwen2.5:0.5b","messages":[]}`:                                    "model not shared: qwen2.5:0.5b",
		"{\"model\":\"qwen4:35b-a3b\",\"max_tokens\":3,\"max_to\u212aens\":100000}": "key \"max_to\u212aens\" must be spelled \"max_tokens\"",
	} {
		st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, []byte(body))
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		if err := json.Unmarshal(b, &e); err != nil || st != 400 || e.Error.Message != want {
			t.Errorf("%s: %d %s, want 400 %q", body, st, b, want)
		}
	}
	if n := len(eng.Requests()); n != 0 {
		t.Fatalf("refused calls reached the engine: %d", n)
	}

	const prompt = "Write a two-line poem about sharing a laptop."
	res := streamChat(t, s, box, key, map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": prompt}}})
	// Qwen4's /api/show lists thinking, so the agent asks Ollama's native chat with thinking off:
	// the answer comes with no reasoning, in OpenAI's chunks.
	if res.content != strings.Join(StubAnswer, "") || res.reasoning != "" || !res.done || res.finish != "stop" {
		t.Errorf("answer %q, reasoning %q, done %v, finish %q", res.content, res.reasoning, res.done, res.finish)
	}
	completion := len(StubAnswer)
	if res.usage == nil || res.usage.PromptTokens != StubPromptTokens || res.usage.CompletionTokens != completion {
		t.Errorf("usage %+v", res.usage)
	}

	// The engine got the translated request at /api/chat: the gateway's cap as num_predict, thinking
	// off, no num_ctx (the model sets none, so Ollama chooses), nothing else, and never the
	// consumer's key.
	reqs := eng.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/chat" {
		t.Fatalf("engine got %+v", reqs)
	}
	var native map[string]any
	_ = json.Unmarshal(reqs[0].Body, &native)
	if want := map[string]any{"model": model, "stream": true, "think": false, "keep_alive": "30m0s",
		"messages": []any{map[string]any{"role": "user", "content": prompt}},
		"options":  map[string]any{"num_predict": 4096.0}}; !reflect.DeepEqual(native, want) {
		t.Errorf("engine got %s", reqs[0].Body)
	}
	if a := reqs[0].Header.Get("Authorization"); a != "" || strings.Contains(string(reqs[0].Body), key) {
		t.Errorf("the consumer's key reached the engine: %q", a)
	}

	row := s.ledgerRow(t, box)
	if row.Model != model || row.Key != key[4:10] || row.Status != 200 || deref(row.PromptTokens) != StubPromptTokens ||
		deref(row.CompletionTokens) != completion || row.TTFTMS == nil {
		t.Errorf("ledger row %+v", row)
	}
	for _, secret := range []string{key, ownerKey, "A short", "neighbour", "two-line"} {
		if strings.Contains(s.ledgerJSON(t), secret) {
			t.Errorf("the ledger holds %q", secret)
		}
	}

	// Not streamed: one chat.completion body, whose usage the gateway reads for the ledger.
	st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key,
		[]byte(`{"model":"`+model+`","messages":[{"role":"user","content":"`+prompt+`"}]}`))
	var whole struct {
		Object  string `json:"object"`
		Choices []struct {
			Message      map[string]string `json:"message"`
			FinishReason string            `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if st != 200 || json.Unmarshal(b, &whole) != nil || whole.Object != "chat.completion" || len(whole.Choices) != 1 ||
		!reflect.DeepEqual(whole.Choices[0].Message, map[string]string{"role": "assistant", "content": strings.Join(StubAnswer, "")}) ||
		whole.Choices[0].FinishReason != "stop" || whole.Usage.PromptTokens != StubPromptTokens || whole.Usage.CompletionTokens != completion {
		t.Errorf("not streamed: %d %s", st, b)
	}
	if reqs := eng.Requests(); len(reqs) != 2 || reqs[1].Path != "/api/chat" || !strings.Contains(string(reqs[1].Body), `"stream":false`) {
		t.Errorf("engine got %+v", reqs)
	}

	// A done line without its token counts: the answer has no usage report, and the ledger keeps
	// NULL, never 0.
	eng.mu.Lock()
	eng.NoCounts = true
	eng.mu.Unlock()
	bare := streamChat(t, s, box, key, map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": prompt}}})
	if bare.content != strings.Join(StubAnswer, "") || !bare.done || bare.finish != "stop" || bare.usage != nil {
		t.Errorf("no counts: answer %q, done %v, finish %q, usage %+v", bare.content, bare.done, bare.finish, bare.usage)
	}
	eng.mu.Lock()
	eng.NoCounts = false
	eng.mu.Unlock()

	// The three rows, told apart by what they hold: the hub's clock stands still, so they share a
	// time and come back in id order.
	rows, err := s.st.ListUsage(t.Context(), box)
	var streamedRows, wholeRows, bareRows int
	for _, r := range rows {
		switch {
		case r.Status != 200:
		case r.PromptTokens == nil && r.CompletionTokens == nil && r.TTFTMS != nil:
			bareRows++
		case deref(r.PromptTokens) == StubPromptTokens && deref(r.CompletionTokens) == completion && r.TTFTMS != nil:
			streamedRows++
		case deref(r.PromptTokens) == StubPromptTokens && deref(r.CompletionTokens) == completion && r.TTFTMS == nil:
			wholeRows++
		}
	}
	if err != nil || len(rows) != 3 || streamedRows != 1 || wholeRows != 1 || bareRows != 1 {
		t.Errorf("ledger rows %+v %v", rows, err)
	}

	// The card the gateway keeps says what its context figure is.
	if sb, err := s.st.GetBox(t.Context(), box); err != nil || !strings.Contains(sb.CardJSON, `"ContextLength":1048576,"context_label":"model maximum"`) {
		t.Errorf("card %s %v", sb.CardJSON, err)
	}
	if !s.hub.Online(box) || s.card(t, box).Status != "online" {
		t.Fatal("box not online after the call")
	}

	// The network goes silent: the agent sends nothing and closes nothing. The hub pings every
	// 15 s on its clock and gives up 45 s after it last heard from the agent.
	link.freeze()
	pause(t.Context(), 200*time.Millisecond) // frames already past the link land first
	silent := clock.Now()
	for _, step := range []time.Duration{15 * time.Second, 15 * time.Second, 14 * time.Second} {
		clock.advanceWhenWaiting(t, step)
	}
	pause(t.Context(), 200*time.Millisecond)
	if !s.hub.Online(box) || s.card(t, box).Status != "online" {
		t.Fatalf("offline after %v of silence", clock.Now().Sub(silent))
	}
	clock.advanceWhenWaiting(t, time.Second)
	waitFor(t, "the box offline", 5*time.Second, func() bool { return !s.hub.Online(box) })
	if c := s.card(t, box); c.Status != "offline" {
		t.Errorf("card status %q after %v of silence", c.Status, clock.Now().Sub(silent))
	}
	t.Logf("offline after %v of silence on the hub's clock", clock.Now().Sub(silent))

	// The network comes back: the agent finds its connection gone and connects again.
	link.thaw()
	waitFor(t, "the box online again", 10*time.Second, func() bool { return s.hub.Online(box) })

	// The producer stops the agent: offline at once, with no time passing on the hub's clock.
	stopped := clock.Now()
	if err := stopAgent(); err != nil {
		t.Errorf("run: %v", err)
	}
	waitFor(t, "the box offline after stop", 5*time.Second, func() bool { return !s.hub.Online(box) })
	if c := s.card(t, box); c.Status != "offline" || clock.Now() != stopped {
		t.Errorf("card %q, hub clock moved %v", c.Status, clock.Now().Sub(stopped))
	}
	if st, _ := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, []byte(`{"model":"`+model+`"}`)); st != 503 {
		t.Errorf("a call to the stopped box: %d, want 503", st)
	}
	conns, err := s.st.ListConnections(t.Context(), box)
	if err != nil || len(conns) != 2 || conns[0].DisconnectedAt == nil || conns[1].DisconnectedAt == nil ||
		!conns[0].DisconnectedAt.Equal(silent.Add(45*time.Second)) {
		t.Errorf("connections %+v %v", conns, err)
	}
	for _, line := range []string{"connected: " + box + " is online", model + ": thinking off, through Ollama's native chat",
		model + ": Ollama keeps it loaded for 30 minutes after each call",
		"request 1: " + model, "request 1 done: 200, 21 prompt + 11 completion tokens", "stopped: " + box + " is offline"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("agent output lacks %q:\n%s", line, out)
		}
	}
	if strings.Contains(out.String(), "neighbour") || strings.Contains(out.String(), "poem") {
		t.Errorf("agent output holds prompt or answer text:\n%s", out)
	}
}

// TestEndToEndOllama runs the same path against the laptop's Ollama, once per model. A relay in
// front of Ollama records what the engine received. Qwen4, which thinks, goes through Ollama's
// native chat with thinking off: it must answer with no reasoning, and its second call, warm by
// then, must show the first answer word within 3 s. Only with CT_REAL_ENGINE=1:
//
//	CT_REAL_ENGINE=1 go test ./test/integration/ -run Ollama -v
func TestEndToEndOllama(t *testing.T) {
	if os.Getenv("CT_REAL_ENGINE") != "1" {
		t.Skip("set CT_REAL_ENGINE=1 to run against Ollama at 127.0.0.1:11434")
	}
	for _, c := range []struct {
		model, box string
		maxTokens  int
	}{
		{"qwen2.5:0.5b", "laptop-small", 16},
		{"qwen4:35b-a3b", "laptop-qwen4", 64},
	} {
		t.Run(c.model, func(t *testing.T) { ollamaRun(t, c.model, c.box, c.maxTokens) })
	}
}

const ollamaURL = "http://127.0.0.1:11434"

func ollamaRun(t *testing.T, model, box string, maxTokens int) {
	show := ollamaShow(t, model)
	thinks := slices.Contains(show.capabilities, "thinking")
	rec := newRecorder(t, ollamaURL)
	s := startSite(t, time.Now, time.After)
	out := &lockedBuffer{}
	env := agent.Env{ConfigPath: filepath.Join(t.TempDir(), "config.json"), Out: out, EngineURL: rec.url, PollEvery: 200 * time.Millisecond,
		KeepAlive: agent.DefaultKeepAlive}
	enroll(t, s, s.url, box, model, env, out)
	wantCtx, wantLabel := ollamaContext(t, model, show)
	stopAgent := runAgent(t, env)
	waitFor(t, "the box online", 30*time.Second, func() bool { return s.hub.Online(box) })

	c := s.card(t, box)
	if len(c.Models) != 1 {
		t.Fatalf("card models %+v", c.Models)
	}
	cm := c.Models[0]
	sb, _ := s.st.GetBox(t.Context(), box)
	t.Logf("card: %s, %s, %s, %d GB, %d GPU cores; model %s (%s, %s, context %d %s)", c.Status, c.Engine.Name,
		c.Hardware.Chip, c.Hardware.MemoryGB, c.Hardware.GPUCores, cm.Name, cm.Parameters, cm.Quantization, cm.ContextLength, wantLabel)
	if c.Status != "online" || c.Engine.Name != "Ollama" || c.Engine.Version != "" || cm.Name != model ||
		cm.Parameters != show.parameters || cm.Quantization != show.quantization || cm.ContextLength != wantCtx ||
		cm.ContextLabel != wantLabel || !strings.Contains(sb.CardJSON, `"context_label":"`+wantLabel+`"`) {
		t.Errorf("card %+v (%s), Ollama says %+v, context %d %q", c, sb.CardJSON, show, wantCtx, wantLabel)
	}

	key := s.issueKey(t)
	var seen []chatResult
	for call := 1; call <= 2; call++ {
		res := streamChat(t, s, box, key, map[string]any{"model": model, "stream": true, "max_tokens": maxTokens,
			"temperature": 0, "seed": 1,
			"messages": []map[string]string{{"role": "user", "content": "What is the capital of France? Answer with one word."}}})
		t.Logf("call %d: answer %q (finish %s), %d characters of reasoning", call, res.content, res.finish, len(res.reasoning))
		if !strings.Contains(strings.ToLower(res.content), "paris") || !res.done || (thinks && res.reasoning != "") {
			t.Errorf("call %d: answer %q, reasoning %q, finish %q, done %v", call, res.content, res.reasoning, res.finish, res.done)
		}
		if res.usage == nil || res.usage.CompletionTokens < 1 || res.usage.CompletionTokens > maxTokens {
			t.Fatalf("call %d: usage %+v", call, res.usage)
		}
		gen := res.total - res.firstToken
		t.Logf("call %d timings: first token %.2f s, first answer token %.2f s, all %.2f s; %d prompt + %d completion tokens; "+
			"%.1f completion tokens/s after the first token", call, res.firstToken.Seconds(), res.firstContent.Seconds(),
			res.total.Seconds(), res.usage.PromptTokens, res.usage.CompletionTokens, float64(res.usage.CompletionTokens-1)/gen.Seconds())
		if call == 2 && res.firstContent > 3*time.Second {
			t.Errorf("warm: first answer token after %v", res.firstContent)
		}
		seen = append(seen, res)
	}

	// The context Ollama serves the model with after the agent's calls, which asked for none unless
	// the Modelfile sets one: Ollama's own choice for this computer.
	served := loadedContext(t, model)
	t.Logf("after the calls, /api/ps: %s loaded with context %d", model, served)
	if show.numCtx > 0 && served != show.numCtx {
		t.Errorf("Ollama serves %s with context %d; its Modelfile sets %d", model, served, show.numCtx)
	}

	// For a model that thinks, run asks Ollama once, with no model, whether it serves its native
	// chat; a check is not a chat. The recorder sees enroll's calls too, and enroll asks nothing.
	var bodies []StubRequest
	checks := 0
	for _, b := range rec.chats() {
		if b.Path == "/api/chat" && string(b.Body) == "{}" {
			checks++
			continue
		}
		bodies = append(bodies, b)
	}
	if len(bodies) != 2 || (thinks && checks != 1) || (!thinks && checks != 0) {
		t.Fatalf("Ollama got %d chat requests and %d checks", len(bodies), checks)
	}
	for _, b := range bodies {
		var got map[string]any
		_ = json.Unmarshal(b.Body, &got)
		if thinks {
			opts := map[string]any{"num_predict": float64(maxTokens), "temperature": 0.0, "seed": 1.0}
			if show.numCtx > 0 { // the Modelfile's own; with none the agent leaves the choice to Ollama
				opts["num_ctx"] = float64(show.numCtx)
			}
			want := map[string]any{"model": model, "stream": true, "think": false, "keep_alive": "30m0s",
				"messages": []any{map[string]any{"role": "user", "content": "What is the capital of France? Answer with one word."}},
				"options":  opts}
			if b.Path != "/api/chat" || !reflect.DeepEqual(got, want) || b.Header.Get("Authorization") != "" {
				t.Errorf("Ollama got %s %s (Authorization %q)", b.Path, b.Body, b.Header.Get("Authorization"))
			}
		} else if _, think := got["think"]; b.Path != "/v1/chat/completions" || got["max_tokens"] != float64(maxTokens) ||
			!includesUsage(got) || think || b.Header.Get("Authorization") != "" {
			t.Errorf("Ollama got %s %s (Authorization %q)", b.Path, b.Body, b.Header.Get("Authorization"))
		}
	}
	t.Logf("Ollama received at %s: %s", bodies[0].Path, bodies[0].Body)

	var rows []store.Usage
	waitFor(t, "the ledger rows", 5*time.Second, func() bool { // written once each relay ends
		rows, _ = s.st.ListUsage(t.Context(), box)
		return len(rows) == 2
	})
	// Rows within one second come back in id order, so each row is matched to a call by its counts.
	for _, row := range rows {
		match := slices.ContainsFunc(seen, func(r chatResult) bool {
			return deref(row.PromptTokens) == r.usage.PromptTokens && deref(row.CompletionTokens) == r.usage.CompletionTokens
		})
		if row.Status != 200 || !match || row.TTFTMS == nil {
			t.Errorf("ledger row %+v", row)
			continue
		}
		t.Logf("ledger row: %d + %d tokens, first token %d ms, %d ms in all, from arrival at the gateway",
			*row.PromptTokens, *row.CompletionTokens, *row.TTFTMS, row.DurationMS)
	}

	if err := stopAgent(); err != nil {
		t.Errorf("run: %v", err)
	}
	waitFor(t, "the box offline after stop", 5*time.Second, func() bool { return !s.hub.Online(box) })
	t.Logf("agent output:\n%s", out)
}

// ollamaContext is the context the card should show for model, read from Ollama as the agent
// reads it, whichever path the model takes: num_ctx in /api/show's parameters, "served"; else the
// context /api/ps gives a loaded model, "served"; else the model's maximum.
func ollamaContext(t *testing.T, model string, show showFacts) (int, string) {
	t.Helper()
	if show.numCtx > 0 {
		return show.numCtx, "served"
	}
	if n := loadedContext(t, model); n > 0 {
		return n, "served"
	}
	return show.contextLength, "model maximum"
}

// loadedContext is the context /api/ps reports for model, 0 when it is not loaded.
func loadedContext(t *testing.T, model string) int {
	t.Helper()
	resp, err := fetch(t, http.MethodGet, ollamaURL+"/api/ps", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var ps struct {
		Models []struct {
			Name          string `json:"name"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ps)
	for _, m := range ps.Models {
		if m.Name == model && m.ContextLength > 0 {
			return m.ContextLength
		}
	}
	return 0
}

// site is a gateway on a temporary database and a free port, as
// `ct-gateway serve --domain communitytokens.localhost --origin http://communitytokens.localhost:<port>` runs.
type site struct {
	url  string // http://127.0.0.1:<port>: the agent and the API calls use it
	addr string // 127.0.0.1:<port>
	port string
	st   *store.Store
	hub  *gateway.Hub
}

// startSite starts the site; tune changes the hub's limits before it serves.
func startSite(t *testing.T, now func() time.Time, after func(time.Duration) <-chan time.Time, tune ...func(*gateway.Hub)) *site {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	hub := gateway.NewHub(t.Context(), st, now)
	hub.After = after
	for _, f := range tune {
		f(hub)
	}
	proxy := gateway.NewProxy(hub)
	proxy.Domain = domain
	gw := gateway.NewGateway(hub, proxy)
	srv := httptest.NewUnstartedServer(gw)
	addr, ok := srv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address %v is not TCP", srv.Listener.Addr())
	}
	port := strconv.Itoa(addr.Port)
	if err := gw.SetOrigin("http://" + domain + ":" + port); err != nil {
		t.Fatal(err)
	}
	srv.Start()
	t.Cleanup(func() {
		hub.Close()
		srv.CloseClientConnections()
		srv.Close()
		_ = st.Close()
	})
	return &site{url: srv.URL, addr: srv.Listener.Addr().String(), port: port, st: st, hub: hub}
}

// api calls the site's API and decodes a 200 answer into out.
func (s *site) api(t *testing.T, method, path string, body any, hdr map[string]string, out any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(t.Context(), method, s.url+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
}

// boxRequest is a request to <box>.<domain>:<port>, as a browser or an OpenAI client sends it.
func (s *site) boxRequest(ctx context.Context, box, method, path, key string, body []byte) *http.Request {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(ctx, method, s.url+path, rd)
	req.Host = box + "." + domain + ":" + s.port
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func (s *site) boxCall(t *testing.T, box, method, path, key string, body []byte) (int, []byte) {
	t.Helper()
	resp, err := http.DefaultClient.Do(s.boxRequest(context.Background(), box, method, path, key, body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (s *site) issueKey(t *testing.T) string {
	t.Helper()
	var k struct {
		Key string `json:"key"`
	}
	s.api(t, http.MethodPost, "/api/keys", map[string]any{"accept": true, "label": "integration"}, nil, &k)
	return k.Key
}

type cardModel struct {
	Name          string `json:"name"`
	Parameters    string `json:"parameters"`
	Quantization  string `json:"quantization"`
	ContextLength int    `json:"context_length"`
	ContextLabel  string `json:"context_label"`
}

type cardView struct {
	Status      string     `json:"status"`
	LastSeen    *time.Time `json:"last_seen"`
	DisplayName string     `json:"display_name"`
	Location    string     `json:"location"`
	Hardware    struct {
		Chip     string `json:"chip"`
		MemoryGB int    `json:"memory_gb"`
		GPUCores int    `json:"gpu_cores"`
		OS       string `json:"os"`
	} `json:"hardware"`
	Engine struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"engine"`
	Models []cardModel `json:"models"`
}

func (s *site) card(t *testing.T, box string) cardView {
	t.Helper()
	var c cardView
	s.api(t, http.MethodGet, "/api/boxes/"+box, nil, nil, &c)
	return c
}

type ledgerRow struct {
	Box              string `json:"box"`
	Model            string `json:"model"`
	Key              string `json:"key"`
	PromptTokens     *int   `json:"prompt_tokens"`
	CompletionTokens *int   `json:"completion_tokens"`
	TTFTMS           *int   `json:"ttft_ms_including_queue"`
	DurationMS       int    `json:"duration_ms"`
	Status           int    `json:"status"`
}

func (s *site) ledgerJSON(t *testing.T) string {
	t.Helper()
	var raw json.RawMessage
	s.api(t, http.MethodGet, "/api/ledger", nil, nil, &raw)
	return string(raw)
}

// ledgerRow returns box's one ledger row.
func (s *site) ledgerRow(t *testing.T, box string) ledgerRow {
	t.Helper()
	var led struct {
		Rows []ledgerRow `json:"rows"`
	}
	var rows []ledgerRow
	waitFor(t, "the ledger row", 5*time.Second, func() bool { // written once the relay ends
		s.api(t, http.MethodGet, "/api/ledger", nil, nil, &led)
		rows = rows[:0]
		for _, r := range led.Rows {
			if r.Box == box {
				rows = append(rows, r)
			}
		}
		return len(rows) > 0
	})
	if len(rows) != 1 {
		t.Fatalf("ledger rows for %s: %+v", box, rows)
	}
	return rows[0]
}

// includesUsage reports whether a shaped request asks the engine for its usage report.
func includesUsage(shaped map[string]any) bool {
	so, _ := shaped["stream_options"].(map[string]any)
	return so["include_usage"] == true
}

func deref(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

var confirmRE = regexp.MustCompile(`Confirmation code: ([0-9A-HJKMNP-TV-Z]{3}-[0-9A-HJKMNP-TV-Z]{3})`)

// enroll walks enrollment as the page and the agent do: an invite, start, the agent's enroll with
// the code, the confirmation code it prints typed at Confirm. It returns the owner key.
func enroll(t *testing.T, s *site, server, box, model string, env agent.Env, out *lockedBuffer) string {
	t.Helper()
	var inv bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, []string{"invite", "integration test"}, &inv); err != nil {
		t.Fatal(err)
	}
	return enrollWith(t, s, server, box, model, env, out, strings.TrimSpace(inv.String()))
}

// enrollWith is enroll with an invite made before.
func enrollWith(t *testing.T, s *site, server, box, model string, env agent.Env, out *lockedBuffer, invite string) string {
	t.Helper()
	var start struct {
		Code          string `json:"code"`
		BrowserSecret string `json:"browser_secret"`
	}
	s.api(t, http.MethodPost, "/api/enroll/start", map[string]string{"invite": invite, "box": box,
		"display_name": "Integration " + box, "location": "Vancouver"}, nil, &start)
	done := make(chan error, 1)
	go func() { done <- agent.Enroll(context.Background(), env, start.Code, server, model) }()
	var code string
	waitFor(t, "the confirmation code", 15*time.Second, func() bool {
		select {
		case err := <-done:
			t.Fatalf("enroll ended before Confirm: %v\n%s", err, out)
		default:
		}
		if m := confirmRE.FindStringSubmatch(out.String()); m != nil {
			code = m[1]
		}
		return code != ""
	})
	var conf struct {
		OwnerKey string `json:"owner_key"`
	}
	s.api(t, http.MethodPost, "/api/enroll/confirm", map[string]string{"code": start.Code, "confirm_code": code},
		map[string]string{"X-Browser-Secret": start.BrowserSecret}, &conf)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("enroll: %v\n%s", err, out)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("enroll did not end after Confirm:\n%s", out)
	}
	return conf.OwnerKey
}

// runAgent starts ct-agent run; the returned stop ends it, as Ctrl-C does, and returns its error.
func runAgent(t *testing.T, env agent.Env) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, env) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(15 * time.Second):
				err = fmt.Errorf("run did not stop within 15 s")
			}
		})
		return err
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

type chatResult struct {
	content, reasoning, finish string
	done                       bool
	usage                      *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	}
	predictedPerSecond              float64 // Ollama's own timings, when it sends them
	firstToken, firstContent, total time.Duration
}

// streamChat sends a streamed chat completion to box's host and reads the answer as an OpenAI
// client does.
func streamChat(t *testing.T, s *site, box, key string, body map[string]any) chatResult {
	t.Helper()
	b, _ := json.Marshal(body)
	start := time.Now()
	resp, err := http.DefaultClient.Do(s.boxRequest(context.Background(), box, http.MethodPost, "/v1/chat/completions", key, b))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		msg, _ := io.ReadAll(resp.Body)
		t.Fatalf("chat: %d %s %s", resp.StatusCode, resp.Header.Get("Content-Type"), msg)
	}
	var res chatResult
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			res.done = true
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					Reasoning        string `json:"reasoning"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage   json.RawMessage `json:"usage"`
			Timings *struct {
				PredictedPerSecond float64 `json:"predicted_per_second"`
			} `json:"timings"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("chunk %q: %v", data, err)
		}
		if c.Error != nil {
			t.Fatalf("stream error: %s", c.Error.Message)
		}
		for _, ch := range c.Choices {
			r := ch.Delta.Reasoning + ch.Delta.ReasoningContent
			if (ch.Delta.Content != "" || r != "") && res.firstToken == 0 {
				res.firstToken = time.Since(start)
			}
			if ch.Delta.Content != "" && res.firstContent == 0 {
				res.firstContent = time.Since(start)
			}
			res.content += ch.Delta.Content
			res.reasoning += r
			if ch.FinishReason != nil {
				res.finish = *ch.FinishReason
			}
		}
		if len(c.Usage) > 0 && string(c.Usage) != "null" {
			_ = json.Unmarshal(c.Usage, &res.usage)
		}
		if c.Timings != nil {
			res.predictedPerSecond = c.Timings.PredictedPerSecond
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	res.total = time.Since(start)
	return res
}

// fakeClock is the hub's clock in TestEndToEndStub, and the hub's and the agent's in
// TestLongCallsKeepTheConnection: its timestamps, heartbeats and limits move only when the test
// advances it.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []fakeTimer
	nextID int
}

// fakeTimer sends on ch (After) or calls f (AfterFunc) at at.
type fakeTimer struct {
	at time.Time
	ch chan time.Time
	f  func()
	id int
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.t
		return ch
	}
	c.timers = append(c.timers, fakeTimer{at: c.t.Add(d), ch: ch})
	return ch
}

// AfterFunc calls f once the clock has moved d on, unless stop runs first.
func (c *fakeClock) AfterFunc(d time.Duration, f func()) (stop func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := c.nextID
	c.timers = append(c.timers, fakeTimer{at: c.t.Add(d), f: f, id: id})
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, tm := range c.timers {
			if tm.f != nil && tm.id == id {
				c.timers = slices.Delete(c.timers, i, i+1)
				return true
			}
		}
		return false
	}
}

// waiting counts the After timers due within d: the heartbeats, when d is their interval.
func (c *fakeClock) waiting(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tm := range c.timers {
		if tm.ch != nil && !tm.at.After(c.t.Add(d)) {
			n++
		}
	}
	return n
}

// advance moves the clock by d and fires the timers now due; the AfterFunc calls have returned when
// it returns.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	var calls []func()
	keep := c.timers[:0]
	for _, tm := range c.timers {
		switch {
		case tm.at.After(c.t):
			keep = append(keep, tm)
		case tm.f != nil:
			calls = append(calls, tm.f)
		default:
			tm.ch <- c.t
		}
	}
	c.timers = keep
	c.mu.Unlock()
	for _, f := range calls {
		f()
	}
}

// advanceWhenWaiting moves the clock by d once the heartbeat waits on it, firing timers now due.
func (c *fakeClock) advanceWhenWaiting(t *testing.T, d time.Duration) {
	t.Helper()
	waitFor(t, "the heartbeat's timer", 5*time.Second, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.timers) > 0
	})
	c.advance(d)
}

// link relays TCP from the agent to the gateway. Frozen, nothing passes either way, a closed
// connection included, as when a network drops without a word.
type link struct {
	ln     net.Listener
	target string
	dial   context.Context // the test's, for each connection to the target
	mu     sync.Mutex
	open   chan struct{} // closed while traffic passes
	conns  []net.Conn
}

func newLink(t *testing.T, target string) *link {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &link{ln: ln, target: target, dial: t.Context(), open: make(chan struct{})}
	close(l.open)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go l.pipe(c)
		}
	}()
	t.Cleanup(func() {
		l.thaw()
		_ = ln.Close()
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, c := range l.conns {
			_ = c.Close()
		}
	})
	return l
}

// fetch sends one request on the test's context; a body is sent as JSON.
func fetch(t *testing.T, method, url string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(t.Context(), method, url, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return http.DefaultClient.Do(req)
}

func (l *link) url() string { return "http://" + l.ln.Addr().String() }

func (l *link) pipe(a net.Conn) {
	b, err := (&net.Dialer{}).DialContext(l.dial, "tcp", l.target)
	if err != nil {
		_ = a.Close()
		return
	}
	l.mu.Lock()
	l.conns = append(l.conns, a, b)
	l.mu.Unlock()
	go l.copy(b, a)
	l.copy(a, b)
}

func (l *link) copy(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		l.mu.Lock()
		open := l.open
		l.mu.Unlock()
		<-open
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	_ = dst.Close()
	_ = src.Close()
}

func (l *link) freeze() {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.open:
		l.open = make(chan struct{})
	default:
	}
}

func (l *link) thaw() {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.open:
	default:
		close(l.open)
	}
}

// recorder relays the agent's engine calls to Ollama and keeps each chat request, /v1 or native,
// as Ollama received it.
type recorder struct {
	url string
	mu  sync.Mutex
	got []StubRequest
}

func newRecorder(t *testing.T, target string) *recorder {
	t.Helper()
	u, _ := url.Parse(target)
	rp := httputil.NewSingleHostReverseProxy(u)
	rp.FlushInterval = -1
	r := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && (req.URL.Path == "/v1/chat/completions" || req.URL.Path == "/api/chat") {
			b, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(bytes.NewReader(b))
			r.mu.Lock()
			r.got = append(r.got, StubRequest{Path: req.URL.Path, Header: req.Header.Clone(), Body: b})
			r.mu.Unlock()
		}
		rp.ServeHTTP(w, req)
	}))
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	r.url = srv.URL
	return r
}

func (r *recorder) chats() []StubRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]StubRequest(nil), r.got...)
}

type showFacts struct {
	parameters, quantization string
	contextLength, numCtx    int
	capabilities             []string
}

// ollamaShow reads what Ollama says about model, straight from Ollama, for the card to match.
func ollamaShow(t *testing.T, model string) showFacts {
	t.Helper()
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Details struct {
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	resp, err := fetch(t, http.MethodGet, ollamaURL+"/api/tags", nil)
	if err != nil {
		t.Fatalf("Ollama: %v", err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&tags)
	_ = resp.Body.Close()
	var f showFacts
	found := false
	for _, m := range tags.Models {
		if m.Name == model {
			found, f.parameters, f.quantization = true, m.Details.ParameterSize, m.Details.QuantizationLevel
		}
	}
	if !found {
		t.Fatalf("Ollama lacks %s: ollama pull %s", model, model)
	}
	b, _ := json.Marshal(map[string]string{"model": model})
	resp, err = fetch(t, http.MethodPost, ollamaURL+"/api/show", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var show struct {
		Details struct {
			ParameterSize     string `json:"parameter_size"`
			QuantizationLevel string `json:"quantization_level"`
		} `json:"details"`
		ModelInfo    map[string]any `json:"model_info"`
		Capabilities []string       `json:"capabilities"`
		Parameters   string         `json:"parameters"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&show); err != nil {
		t.Fatal(err)
	}
	if f.parameters == "" {
		f.parameters = show.Details.ParameterSize
	}
	if f.quantization == "" {
		f.quantization = show.Details.QuantizationLevel
	}
	arch, _ := show.ModelInfo["general.architecture"].(string)
	n, _ := show.ModelInfo[arch+".context_length"].(float64)
	f.contextLength, f.capabilities = int(n), show.Capabilities
	for _, line := range strings.Split(show.Parameters, "\n") {
		if fs := strings.Fields(line); len(fs) == 2 && fs[0] == "num_ctx" {
			f.numCtx, _ = strconv.Atoi(fs[1])
		}
	}
	return f
}

func engineFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS(filepath.Join("..", "..", "internal", "engine", "testdata")), name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !cond(); pause(t.Context(), 20*time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", d, what)
		}
	}
}

// TestReenrollOwnerKeyAloneIntegration: a producer loses config.json (as on a container rebuild)
// and re-enrolls the existing box using only its saved owner key with no new invite. The agent
// collects a fresh ctt_ token, reconnects online, answers calls with the original owner key, and
// preserves the box's display name, location, usage, vouches and badges without consuming invites.
func TestReenrollOwnerKeyAloneIntegration(t *testing.T) {
	const box, model = "rebuild-box", "qwen4:35b-a3b"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	t.Cleanup(eng.Close)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	out1 := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: cfgPath,
		Out:        out1,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "rebuild-host" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: time.Hour,
		Silence:   time.Hour,
		KeepAlive: agent.DefaultKeepAlive,
	}
	ownerKey := enroll(t, s, s.url, box, model, env, out1)
	stop1 := runAgent(t, env)
	waitFor(t, "initial box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	// Record a vouch and a chat call before losing config.json.
	var vouchOut bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, []string{"vouch", "box", box}, &vouchOut); err != nil {
		t.Fatal(err)
	}
	res1 := streamChat(t, s, box, ownerKey, map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": "before rebuild"}}})
	if res1.content == "" || !res1.done {
		t.Fatalf("first chat failed: %+v", res1)
	}
	_ = s.ledgerRow(t, box)
	badgesBefore, err := s.st.Awards(t.Context(), box)
	if err != nil {
		t.Fatal(err)
	}
	boxBefore, err := s.st.GetBox(t.Context(), box)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate losing config.json when rebuilding a container.
	if err := stop1(); err != nil {
		t.Fatalf("stop first agent: %v", err)
	}
	waitFor(t, "box offline after stop", 5*time.Second, func() bool { return !s.hub.Online(box) })
	if err := os.Remove(cfgPath); err != nil {
		t.Fatalf("remove config.json: %v", err)
	}

	// Start re-enrollment with empty invite and the saved owner key alone.
	var start struct {
		Code          string `json:"code"`
		BrowserSecret string `json:"browser_secret"`
		Taken         bool   `json:"taken"`
		Proved        bool   `json:"proved"`
	}
	s.api(t, http.MethodPost, "/api/enroll/start", map[string]string{
		"invite": "", "box": box, "owner_key": ownerKey,
	}, nil, &start)
	if !start.Taken || !start.Proved {
		t.Fatalf("start without invite: %+v", start)
	}

	out2 := &lockedBuffer{}
	env.Out = out2
	done := make(chan error, 1)
	go func() { done <- agent.Enroll(context.Background(), env, start.Code, s.url, model) }()
	var confirmCode string
	waitFor(t, "re-enroll confirmation code", 15*time.Second, func() bool {
		select {
		case err := <-done:
			t.Fatalf("re-enroll ended before Confirm: %v\n%s", err, out2)
		default:
		}
		if m := confirmRE.FindStringSubmatch(out2.String()); m != nil {
			confirmCode = m[1]
		}
		return confirmCode != ""
	})
	var conf struct {
		Box          string `json:"box"`
		OwnerKey     string `json:"owner_key"`
		OwnerKeyKept bool   `json:"owner_key_kept"`
	}
	s.api(t, http.MethodPost, "/api/enroll/confirm", map[string]string{
		"code": start.Code, "confirm_code": confirmCode,
	}, map[string]string{"X-Browser-Secret": start.BrowserSecret}, &conf)
	if !conf.OwnerKeyKept || conf.OwnerKey != "" {
		t.Fatalf("re-enroll confirm: %+v", conf)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("re-enroll agent: %v\n%s", err, out2)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("re-enroll did not end after Confirm:\n%s", out2)
	}

	stop2 := runAgent(t, env)
	defer func() { _ = stop2() }()
	waitFor(t, "re-enrolled box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	// Fresh token minted; box metadata, owner key, vouches, badges and usage preserved.
	boxAfter, err := s.st.GetBox(t.Context(), box)
	if err != nil {
		t.Fatal(err)
	}
	if boxAfter.TokenHash == "" || boxAfter.TokenHash == boxBefore.TokenHash {
		t.Fatalf("box token hash not rotated: before=%q after=%q", boxBefore.TokenHash, boxAfter.TokenHash)
	}
	if !boxAfter.CreatedAt.Equal(boxBefore.CreatedAt) || boxAfter.OwnerKeyID != boxBefore.OwnerKeyID ||
		boxAfter.DisplayName != boxBefore.DisplayName || boxAfter.Location != boxBefore.Location {
		t.Fatalf("box state changed: before=%+v after=%+v", boxBefore, boxAfter)
	}
	if vouches, err := s.st.ActiveVouchers(t.Context(), "box", box); err != nil || len(vouches) != 1 {
		t.Fatalf("vouches lost: %+v %v", vouches, err)
	}
	if badgesAfter, err := s.st.Awards(t.Context(), box); err != nil || len(badgesAfter) < len(badgesBefore) {
		t.Fatalf("badges lost: %+v (was %+v) %v", badgesAfter, badgesBefore, err)
	}
	res2 := streamChat(t, s, box, ownerKey, map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": "after rebuild"}}})
	if res2.content == "" || !res2.done {
		t.Fatalf("second chat failed: %+v", res2)
	}
}

// lockedBuffer collects the agent's output, which its goroutines write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// pause waits d on a timer, or less when ctx ends first.
func pause(ctx context.Context, d time.Duration) {
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-tm.C:
	case <-ctx.Done():
	}
}
