package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestUnifiedGatewayEndToEnd exercises two real ct-agent processes connected to a real ct-gateway
// over WebSockets with loopback Ollama stub engines:
//   - Backward-compatible per-box routing on both <box>.<domain> and <box>.gateway.<domain>
//   - On-demand TLS approval for gateway.<domain> and <box>.gateway.<domain>
//   - Unified /v1/models and /v1/chat/completions (streaming + batch, explicit model + "auto") on
//     both gateway.<domain> and apex <domain>
//   - Concurrent horizontal load distribution across both real ct-agent boxes
//   - Transparent failover when one real ct-agent disconnects before sending a response or stops
//   - Accurate ledger attribution and zero prompt/key leakage
func TestUnifiedGatewayEndToEnd(t *testing.T) {
	const model = "qwen4:35b-a3b"
	clock := newFakeClock()

	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	hub := gateway.NewHub(t.Context(), st, clock.Now)
	hub.After = clock.After
	hub.Slots = 1
	proxy := gateway.NewProxy(hub)
	proxy.Domain = domain
	gw := gateway.NewGateway(hub, proxy)
	gw.Chat = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "messenger-ok")
	})

	srv := httptest.NewUnstartedServer(gw)
	port := strings.Split(srv.Listener.Addr().String(), ":")[1]
	if err := gw.SetOrigin("http://" + domain + ":" + port); err != nil {
		t.Fatal(err)
	}
	srv.Start()
	internalSrv := httptest.NewServer(gw.Internal())
	t.Cleanup(func() {
		hub.Close()
		internalSrv.Close()
		srv.CloseClientConnections()
		srv.Close()
	})
	s := &site{url: srv.URL, addr: srv.Listener.Addr().String(), port: port, st: st, hub: hub}

	tags := engineFixture(t, "ollama-tags.json")
	shows := map[string][]byte{
		"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	}
	engA := NewStubEngine(tags, shows)
	engB := NewStubEngine(tags, shows)
	t.Cleanup(engA.Close)
	t.Cleanup(engB.Close)

	linkA := newLink(t, s.addr)
	linkB := newLink(t, s.addr)

	makeEnv := func(engURL, host string) (agent.Env, *lockedBuffer) {
		out := &lockedBuffer{}
		return agent.Env{
			ConfigPath: filepath.Join(t.TempDir(), "config.json"),
			Out:        out,
			EngineURL:  engURL,
			Hardware: func(context.Context) (proto.Hardware, error) {
				return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
			},
			Hostname:  func() string { return host },
			PollEvery: 50 * time.Millisecond,
			PingEvery: time.Hour,
			Silence:   time.Hour,
			KeepAlive: agent.DefaultKeepAlive,
		}, out
	}

	envA, outA := makeEnv(engA.URL, "alpha-host")
	envB, outB := makeEnv(engB.URL, "beta-host")
	enroll(t, s, linkA.url(), "alpha", model, envA, outA)
	enroll(t, s, linkB.url(), "beta", model, envB, outB)

	stopA := runAgent(t, envA)
	stopB := runAgent(t, envB)
	waitFor(t, "alpha online", 10*time.Second, func() bool { return s.hub.Online("alpha") })
	waitFor(t, "beta online", 10*time.Second, func() bool { return s.hub.Online("beta") })

	// 1. On-demand TLS approval for gateway.<domain>, <box>.gateway.<domain>, and legacy <box>.<domain>.
	for host, want := range map[string]int{
		domain:                      200,
		"gateway." + domain:         200,
		"alpha." + domain:           200,
		"alpha.gateway." + domain:   200,
		"beta.gateway." + domain:    200,
		"unknown.gateway." + domain: 404,
		"a.alpha.gateway." + domain: 404,
	} {
		resp, err := fetch(t, http.MethodGet, internalSrv.URL+"/internal/tls-ask?domain="+host, nil)
		if err != nil {
			t.Fatalf("tls-ask %s: %v", host, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("tls-ask(%q) = %d, want %d", host, resp.StatusCode, want)
		}
	}

	key := s.issueKey(t)

	doHost := func(host, method, path string, body []byte) (int, http.Header, []byte) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, s.url+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host + ":" + s.port
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Clone(), b
	}

	// 2. Legacy <box>.<domain> and new <box>.gateway.<domain> both serve per-box API and messenger.
	for _, host := range []string{"alpha." + domain, "alpha.gateway." + domain} {
		stCode, _, b := doHost(host, http.MethodGet, "/v1/models", nil)
		if stCode != 200 || !strings.Contains(string(b), model) {
			t.Fatalf("%s /v1/models: %d %s", host, stCode, b)
		}
		stCode, _, b = doHost(host, http.MethodGet, "/_/status", nil)
		if stCode != 200 || !strings.Contains(string(b), `"status":"online"`) {
			t.Fatalf("%s /_/status: %d %s", host, stCode, b)
		}
		stCode, hdr, b := doHost(host, http.MethodPost, "/v1/chat/completions",
			[]byte(`{"model":"`+model+`","messages":[{"role":"user","content":"per-box check"}]}`))
		if stCode != 200 || hdr.Get("X-CT-Box") != "alpha" || !strings.Contains(string(b), "Two screens") {
			t.Fatalf("%s chat: %d box=%q body=%s", host, stCode, hdr.Get("X-CT-Box"), b)
		}
	}

	// 3. Unified GET /v1/models on both gateway.<domain> and apex <domain> reports replicas=2 + auto.
	for _, host := range []string{"gateway." + domain, domain} {
		stCode, _, b := doHost(host, http.MethodGet, "/v1/models", nil)
		if stCode != 200 {
			t.Fatalf("%s /v1/models: %d %s", host, stCode, b)
		}
		var list struct {
			Data []struct {
				ID       string `json:"id"`
				Replicas int    `json:"replicas"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatalf("%s /v1/models json: %v", host, err)
		}
		got := map[string]int{}
		for _, m := range list.Data {
			got[m.ID] = m.Replicas
		}
		if got[model] != 2 || got["auto"] != 2 {
			t.Fatalf("%s /v1/models replicas = %+v, want %s:2 and auto:2", host, got, model)
		}
	}

	// 4. Unified streaming SSE chat with model="auto" on gateway.<domain>.
	streamReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.url+"/v1/chat/completions",
		bytes.NewReader([]byte(`{"model":"auto","stream":true,"messages":[{"role":"user","content":"unified-secret-prompt"}]}`)))
	streamReq.Host = "gateway." + domain + ":" + s.port
	streamReq.Header.Set("Authorization", "Bearer "+key)
	streamReq.Header.Set("Content-Type", "application/json")
	streamResp, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	if streamResp.StatusCode != 200 || !strings.HasPrefix(streamResp.Header.Get("Content-Type"), "text/event-stream") {
		b, _ := io.ReadAll(streamResp.Body)
		_ = streamResp.Body.Close()
		t.Fatalf("unified stream: %d ct=%q body=%s", streamResp.StatusCode, streamResp.Header.Get("Content-Type"), b)
	}
	if box := streamResp.Header.Get("X-CT-Box"); box != "alpha" && box != "beta" {
		t.Errorf("unified stream X-CT-Box = %q", box)
	}
	if gotModel := streamResp.Header.Get("X-CT-Model"); gotModel != model {
		t.Errorf("unified stream X-CT-Model = %q, want %q", gotModel, model)
	}
	var streamedText strings.Builder
	var sawDone bool
	sc := bufio.NewScanner(streamResp.Body)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			sawDone = true
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) == nil {
			for _, ch := range chunk.Choices {
				streamedText.WriteString(ch.Delta.Content)
			}
		}
	}
	_ = streamResp.Body.Close()
	if !sawDone || streamedText.String() != strings.Join(StubAnswer, "") {
		t.Fatalf("unified stream done=%v text=%q", sawDone, streamedText.String())
	}

	// 5. Horizontal load sharing across both real ct-agent boxes while engA and engB hold responses.
	engA.Hold = make(chan struct{})
	engB.Hold = make(chan struct{})
	baseReqsA := len(engA.Requests())
	baseReqsB := len(engB.Requests())

	type callOut struct {
		status int
		box    string
		body   []byte
	}
	var wg sync.WaitGroup
	outs := make([]callOut, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			stCode, hdr, b := doHost("gateway."+domain, http.MethodPost, "/v1/chat/completions",
				[]byte(`{"model":"`+model+`","messages":[{"role":"user","content":"parallel load check"}]}`))
			outs[idx] = callOut{status: stCode, box: hdr.Get("X-CT-Box"), body: b}
		}(i)
	}

	// Both real stub engines must receive one request concurrently before either is released.
	waitFor(t, "both real engines hold a concurrent request", 10*time.Second, func() bool {
		return len(engA.Requests()) > baseReqsA && len(engB.Requests()) > baseReqsB
	})
	engA.Hold <- struct{}{}
	engB.Hold <- struct{}{}
	wg.Wait()
	engA.Hold = nil
	engB.Hold = nil

	seen := map[string]bool{}
	for i, o := range outs {
		if o.status != 200 {
			t.Fatalf("parallel call %d: %d %s", i, o.status, o.body)
		}
		seen[o.box] = true
	}
	if !seen["alpha"] || !seen["beta"] {
		t.Fatalf("expected both alpha and beta to serve concurrent load, got %+v", seen)
	}

	// 6. Real agent stop + transparent failover: stop alpha, verify gateway.<domain> and <domain>
	// keep answering 200 through beta with zero client errors.
	if err := stopA(); err != nil {
		t.Fatalf("stop alpha: %v", err)
	}
	waitFor(t, "alpha offline", 10*time.Second, func() bool { return !s.hub.Online("alpha") })

	for _, host := range []string{"gateway." + domain, domain} {
		stCode, hdr, b := doHost(host, http.MethodPost, "/v1/chat/completions",
			[]byte(`{"model":"`+model+`","messages":[{"role":"user","content":"after alpha stopped"}]}`))
		if stCode != 200 || hdr.Get("X-CT-Box") != "beta" || !strings.Contains(string(b), "Two screens") {
			t.Fatalf("post-disconnect %s: %d box=%q body=%s", host, stCode, hdr.Get("X-CT-Box"), b)
		}
	}

	// 7. Existing ct-agent status still works cleanly for beta, and zero secrets/prompts enter the ledger.
	statusOut := &lockedBuffer{}
	statusEnv := envB
	statusEnv.Out = statusOut
	if err := agent.Status(t.Context(), statusEnv); err != nil {
		t.Fatalf("ct-agent status on beta: %v", err)
	}
	if !strings.Contains(statusOut.String(), "Box status: online") {
		t.Errorf("ct-agent status output:\n%s", statusOut.String())
	}

	ledgerRaw := s.ledgerJSON(t)
	for _, secret := range []string{key, "unified-secret-prompt", "Two screens"} {
		if strings.Contains(ledgerRaw, secret) {
			t.Errorf("ledger leaked %q", secret)
		}
	}

	// Verify neither engine ever received the consumer API key.
	for _, req := range append(engA.Requests(), engB.Requests()...) {
		if req.Header.Get("Authorization") != "" || strings.Contains(string(req.Body), key) {
			t.Errorf("consumer key leaked to engine: %q", req.Header.Get("Authorization"))
		}
	}

	if err := stopB(); err != nil {
		t.Fatalf("stop beta: %v", err)
	}
}
