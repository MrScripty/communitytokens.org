package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/past5/communitytokens.org/internal/store"
)

func TestBrowserNodeAdmissionRelayAndRevocation(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	sev := e.enroll("sev", testCard("sev-mac"), "Sev MacBook")
	const consumerKey = "ctk_browser_friend"
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_browser_friend", Hash: hashSecret(consumerKey), Label: "bf0001", CreatedAt: fc.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	req := func(method, path, body, bearer string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = "communitytokens.org"
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return e.serve(r)
	}

	// Dedicated box advertises node_kind="dedicated".
	var cards []cardView
	req(http.MethodGet, "/api/boxes", "", "").want(t, http.StatusOK).decode(t, &cards)
	if len(cards) != 1 || cards[0].NodeKind != nodeKindDedicated {
		t.Fatalf("dedicated card node_kind = %+v", cards)
	}

	// 1. Unvouched consumer key is refused from starting a browser node session.
	req(http.MethodPost, "/api/browser-nodes/session",
		`{"display_name":"Anon Tab","model":"stories15M-wasm"}`, consumerKey).want(t, http.StatusForbidden)

	// 2. Peer-vouch the consumer key by box "sev"; now session minting succeeds.
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_browser_friend", "sev", fc.Now()); err != nil {
		t.Fatal(err)
	}
	var sess struct {
		ID           string   `json:"id"`
		SessionToken string   `json:"session_token"`
		NodeKind     string   `json:"node_kind"`
		TrustLabel   string   `json:"trust_label"`
		VouchedBy    []string `json:"vouched_by"`
	}
	req(http.MethodPost, "/api/browser-nodes/session",
		`{"display_name":"Friend Laptop Tab","model":"stories15M-wasm","engine":"WebAssembly"}`, consumerKey).
		want(t, http.StatusCreated).decode(t, &sess)
	if !strings.HasPrefix(sess.ID, "tab-") || sess.SessionToken == "" || sess.NodeKind != nodeKindWasmTab {
		t.Fatalf("unexpected session payload: %+v", sess)
	}
	if len(sess.VouchedBy) != 1 || sess.VouchedBy[0] != "sev" {
		t.Fatalf("vouched_by = %v, want [sev]", sess.VouchedBy)
	}

	// 3. Connect WebSocket to /agent/browser and authenticate via first JSON frame.
	srv := httptest.NewServer(e.gw)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent/browser"
	ws, dialResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		Host: "communitytokens.org",
	})
	if dialResp != nil && dialResp.Body != nil {
		_ = dialResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial /agent/browser: %v", err)
	}
	defer func() { _ = ws.CloseNow() }()

	if err := wsjson.Write(t.Context(), ws, map[string]any{
		"type":         "auth",
		"token":        sess.SessionToken,
		"model":        "stories15M-wasm",
		"display_name": "Friend Laptop Tab",
		"engine":       "WebAssembly + WebGPU",
		"gpu":          "Apple M4",
	}); err != nil {
		t.Fatalf("write auth frame: %v", err)
	}
	var welcome map[string]any
	if err := wsjson.Read(t.Context(), ws, &welcome); err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	if welcome["type"] != "welcome" || welcome["id"] != sess.ID {
		t.Fatalf("unexpected welcome: %+v", welcome)
	}

	// Start mock browser worker loop handling incoming chat requests.
	workerCtx, stopWorker := context.WithCancel(t.Context())
	defer stopWorker()
	go func() {
		for {
			var msg struct {
				Type   string `json:"type"`
				ReqID  string `json:"req_id"`
				Stream bool   `json:"stream"`
			}
			if err := wsjson.Read(workerCtx, ws, &msg); err != nil {
				return
			}
			if msg.Type == "ping" {
				_ = wsjson.Write(workerCtx, ws, map[string]any{"type": "pong"})
				continue
			}
			if msg.Type != "req" {
				continue
			}
			_ = wsjson.Write(workerCtx, ws, map[string]any{
				"type":   "chunk",
				"req_id": msg.ReqID,
				"delta":  "Hello from ",
			})
			_ = wsjson.Write(workerCtx, ws, map[string]any{
				"type":   "chunk",
				"req_id": msg.ReqID,
				"delta":  "WebAssembly!",
			})
			_ = wsjson.Write(workerCtx, ws, map[string]any{
				"type":              "done",
				"req_id":            msg.ReqID,
				"content":           "Hello from WebAssembly!",
				"finish_reason":     "stop",
				"prompt_tokens":     6,
				"completion_tokens": 4,
			})
		}
	}()

	// 4. Node appears in GET /api/browser-nodes and MCP ct_list_browser_nodes, NOT in /api/boxes.
	var nodes []browserNodeView
	req(http.MethodGet, "/api/browser-nodes", "", "").want(t, http.StatusOK).decode(t, &nodes)
	if len(nodes) != 1 || nodes[0].ID != sess.ID || nodes[0].NodeKind != nodeKindWasmTab || nodes[0].GPU != "Apple M4" {
		t.Fatalf("browser nodes list = %+v", nodes)
	}
	wantAPIBase := "https://communitytokens.org/api/browser-nodes/" + sess.ID + "/v1"
	if nodes[0].APIBase != wantAPIBase {
		t.Fatalf("browser node api_base = %q, want %q", nodes[0].APIBase, wantAPIBase)
	}

	// OpenAI-compatible GET /api/browser-nodes/{id}/v1/models lists the active model.
	var modelsOut struct {
		Object string `json:"object"`
		Data   []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	req(http.MethodGet, "/api/browser-nodes/"+sess.ID+"/v1/models", "", "").want(t, http.StatusOK).decode(t, &modelsOut)
	if modelsOut.Object != "list" || len(modelsOut.Data) != 1 || modelsOut.Data[0].ID != "stories15M-wasm" || modelsOut.Data[0].OwnedBy != sess.ID {
		t.Fatalf("browser node /v1/models = %+v", modelsOut)
	}
	req(http.MethodGet, "/api/browser-nodes/tab-missing/v1/models", "", "").want(t, http.StatusNotFound)

	mcpRes := req(http.MethodPost, "/mcp",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ct_list_browser_nodes","arguments":{}}}`, "").
		want(t, http.StatusOK)
	if !strings.Contains(string(mcpRes.body), sess.ID) {
		t.Fatalf("MCP ct_list_browser_nodes missing %s: %s", sess.ID, mcpRes.body)
	}

	// 5. Explicit opt-in chat completion (non-streaming JSON).
	var chatOut struct {
		CTNodeKind  string   `json:"ct_node_kind"`
		CTVouchedBy []string `json:"ct_vouched_by"`
		Choices     []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	req(http.MethodPost, "/api/browser-nodes/"+sess.ID+"/v1/chat/completions",
		`{"model":"stories15M-wasm","messages":[{"role":"user","content":"hi"}]}`, sev.ownerKey).
		want(t, http.StatusOK).decode(t, &chatOut)
	if chatOut.CTNodeKind != nodeKindWasmTab || len(chatOut.Choices) != 1 || chatOut.Choices[0].Message.Content != "Hello from WebAssembly!" {
		t.Fatalf("unexpected chat output: %+v", chatOut)
	}

	// 6. Explicit opt-in streaming SSE chat completion.
	streamRes := req(http.MethodPost, "/api/browser-nodes/"+sess.ID+"/v1/chat/completions",
		`{"model":"stories15M-wasm","stream":true,"messages":[{"role":"user","content":"hi"}]}`, sev.ownerKey).
		want(t, http.StatusOK)
	if !strings.Contains(string(streamRes.body), "Hello from ") || !strings.Contains(string(streamRes.body), "data: [DONE]") {
		t.Fatalf("unexpected SSE body: %s", streamRes.body)
	}

	// Verify /api/stats aggregates both browser tab counts and tokens served by browser tabs
	// (2 calls above: 6+4=10 tokens each -> 20 tokens total, 1 live tab, 1 tab added all time).
	var st statsView
	req(http.MethodGet, "/api/stats", "", "").want(t, http.StatusOK).decode(t, &st)
	if st.BrowserTabsOnline != 1 || st.BrowserTabsAll != 1 {
		t.Fatalf("/api/stats browser tabs online=%d all=%d, want 1 and 1", st.BrowserTabsOnline, st.BrowserTabsAll)
	}
	if st.CallsAll != 2 || st.CallsToday != 2 || st.TokensAll != 20 || st.TokensToday != 20 {
		t.Fatalf("/api/stats calls/tokens = (%d/%d, %d/%d), want (2/2, 20/20)", st.CallsToday, st.CallsAll, st.TokensToday, st.TokensAll)
	}
	var nodesAfter []browserNodeView
	req(http.MethodGet, "/api/browser-nodes", "", "").want(t, http.StatusOK).decode(t, &nodesAfter)
	if len(nodesAfter) != 1 || nodesAfter[0].CallsServed != 2 || nodesAfter[0].TokensServed != 20 {
		t.Fatalf("browser node view after 2 calls = %+v", nodesAfter)
	}

	// 7. Revoking the vouch immediately rejects further calls and disconnects the tab.
	if err := e.st.RevokeVouch(t.Context(), store.VouchSubjectKey, "key_browser_friend", "sev", fc.Now()); err != nil {
		t.Fatal(err)
	}
	req(http.MethodPost, "/api/browser-nodes/"+sess.ID+"/v1/chat/completions",
		`{"model":"stories15M-wasm","messages":[{"role":"user","content":"after revoke"}]}`, sev.ownerKey).
		want(t, http.StatusServiceUnavailable)
}

func TestBrowserNodeCSPIsolation(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	r1 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/browser-node", nil)
	r1.Host = "communitytokens.org"
	bn := e.serve(r1)
	bnCSP := bn.hdr.Get("Content-Security-Policy")
	for _, want := range []string{"'wasm-unsafe-eval'", "https://*.hf.co", "https://*.huggingface.co", "https://raw.githubusercontent.com"} {
		if !strings.Contains(bnCSP, want) {
			t.Fatalf("/browser-node CSP missing %q: %q", want, bnCSP)
		}
	}
	rw := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/browser-node-worker.js", nil)
	rw.Host = "communitytokens.org"
	wk := e.serve(rw)
	if !strings.Contains(wk.hdr.Get("Content-Security-Policy"), "'wasm-unsafe-eval'") {
		t.Fatalf("/browser-node-worker.js CSP missing wasm-unsafe-eval: %q", wk.hdr.Get("Content-Security-Policy"))
	}
	r2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r2.Host = "communitytokens.org"
	home := e.serve(r2)
	if strings.Contains(home.hdr.Get("Content-Security-Policy"), "wasm-unsafe-eval") {
		t.Fatalf("root CSP should not contain wasm-unsafe-eval: %q", home.hdr.Get("Content-Security-Policy"))
	}
}
