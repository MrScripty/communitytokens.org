package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

func unifiedCard(host string, models []string, caps []string, opts ...func(*proto.Card)) proto.Card {
	c := testCard(host)
	c.Models = make([]proto.Model, 0, len(models))
	for _, m := range models {
		c.Models = append(c.Models, proto.Model{Name: m})
	}
	c.Capabilities = caps
	c.AgentVersion = "0.1.11"
	for _, fn := range opts {
		fn(&c)
	}
	return c
}

func unifiedChatBody(model string) []byte {
	return []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`)
}

func issueConsumerKey(t *testing.T, e *gwEnv) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, 200).decode(t, &out)
	if out.Key == "" {
		t.Fatal("empty consumer key")
	}
	return out.Key
}

func serveFakeAgent(t *testing.T, a *fakeAgent, fn func(proto.Frame) (int, map[string]string, [][]byte)) {
	t.Helper()
	go func() {
		for {
			select {
			case <-a.done:
				return
			case req := <-a.reqs:
				go func(f proto.Frame) {
					status, hdr, chunks := fn(f)
					if status == 0 {
						return
					}
					a.send(proto.Frame{T: "head", ID: f.ID, Status: status, Header: hdr})
					for _, ch := range chunks {
						a.send(proto.Frame{T: "body", ID: f.ID, Body: ch})
					}
					a.send(proto.Frame{T: "end", ID: f.ID})
				}(req)
			}
		}
	}()
}

func multipartUpload(t *testing.T, model string) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("model", model); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("file", "clip.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), buf.Bytes()
}

func connectTestBrowserNode(t *testing.T, e *gwEnv, ownerKey, model string) (string, func()) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/browser-nodes/session",
		strings.NewReader(`{"display_name":"Test Tab","model":"`+model+`","engine":"WebAssembly"}`))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+ownerKey)
	var sess struct {
		ID           string `json:"id"`
		SessionToken string `json:"session_token"`
	}
	e.serve(r).want(t, 201).decode(t, &sess)

	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/agent/browser"
	ws, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{Host: "communitytokens.org"})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial /agent/browser: %v", err)
	}
	if err := wsjson.Write(t.Context(), ws, map[string]any{
		"type": "auth", "token": sess.SessionToken, "model": model,
		"display_name": "Test Tab", "engine": "WebAssembly",
	}); err != nil {
		t.Fatalf("auth frame: %v", err)
	}
	var welcome map[string]any
	if err := wsjson.Read(t.Context(), ws, &welcome); err != nil {
		t.Fatalf("welcome frame: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for {
			var msg struct {
				Type  string `json:"type"`
				ReqID string `json:"req_id"`
			}
			if err := wsjson.Read(ctx, ws, &msg); err != nil {
				return
			}
			switch msg.Type {
			case "ping":
				_ = wsjson.Write(ctx, ws, map[string]any{"type": "pong"})
			case "req":
				_ = wsjson.Write(ctx, ws, map[string]any{
					"type": "done", "req_id": msg.ReqID, "content": "from-browser-tab",
					"finish_reason": "stop", "prompt_tokens": 4, "completion_tokens": 3,
				})
			}
		}
	}()
	return sess.ID, func() {
		cancel()
		_ = ws.CloseNow()
	}
}

// TestGatewaySubdomainAndLegacyRouting verifies gateway.communitytokens.org and
// <box>.gateway.communitytokens.org alongside legacy <box>.communitytokens.org:
// reserved name, on-demand TLS approval, per-box proxy and messenger compatibility.
func TestGatewaySubdomainAndLegacyRouting(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.Site = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("site")) })
		g.Chat = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("messenger")) })
	})

	// "gateway" is reserved so no box can collide with gateway.<domain>.
	inv := e.invite()
	e.do("POST", "/api/enroll/start", map[string]string{
		"invite": inv, "box": "gateway", "display_name": "Bad Box",
	}).want(t, 400)

	c := unifiedCard("studio-host", []string{"qwen3:8b"}, []string{"chat"})
	en := e.enroll("sevslaptop", c, "")
	key := issueConsumerKey(t, e)

	// On-demand TLS approval covers gateway.<domain> and <box>.gateway.<domain>.
	ask := func(domain string) int {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", e.internal.URL+"/internal/tls-ask?domain="+domain, nil)
		return doReq(t, req).status
	}
	for domain, want := range map[string]int{
		"communitytokens.org":                      200,
		"www.communitytokens.org":                  200,
		"gateway.communitytokens.org":              200,
		"Gateway.CommunityTokens.org":              200,
		"sevslaptop.communitytokens.org":           200,
		"sevslaptop.gateway.communitytokens.org":   200,
		"SevsLaptop.Gateway.CommunityTokens.org":   200,
		"nobody.gateway.communitytokens.org":       404,
		"a.sevslaptop.gateway.communitytokens.org": 404,
		"gateway.gateway.communitytokens.org":      404,
		"api.gateway.communitytokens.org":          404,
	} {
		if got := ask(domain); got != want {
			t.Errorf("tls-ask(%q): got %d want %d", domain, got, want)
		}
	}

	// Internal routes stay 404 on the public listener for gateway.<domain> and <box>.gateway.<domain>.
	for _, host := range []string{"gateway.communitytokens.org", "sevslaptop.gateway.communitytokens.org"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/internal/tls-ask?domain=communitytokens.org", nil)
		r.Host = host
		if got := e.serve(r); got.status != 404 {
			t.Errorf("public %s /internal/tls-ask: got %d want 404", host, got.status)
		}
	}

	// Non-/v1 paths on gateway.<domain> return 404 JSON error.
	for _, path := range []string{"/", "/api/boxes", "/mcp"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		r.Host = "gateway.communitytokens.org"
		if got := e.serve(r); got.status != 404 {
			t.Errorf("gateway %s: got %d want 404", path, got.status)
		}
	}

	// Connect box agent and verify both <box>.gateway.<domain> and legacy <box>.<domain> serve identically.
	a := e.connectCard("sevslaptop", en.token, true, &c)
	serveFakeAgent(t, a, func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)}
	})

	for _, host := range []string{"sevslaptop.communitytokens.org", "sevslaptop.gateway.communitytokens.org"} {
		for _, path := range []string{"/", "/_/status"} {
			r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
			r.Host = host
			if got := e.serve(r); got.status != 200 {
				t.Errorf("%s%s: got %d %s", host, path, got.status, got.body)
			}
		}
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 || !strings.Contains(string(got.body), "qwen3:8b") {
			t.Errorf("%s /v1/models: %d %s", host, got.status, got.body)
		}
		r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 || !strings.Contains(string(got.body), `"ok"`) {
			t.Errorf("%s /v1/chat/completions: %d %s", host, got.status, got.body)
		}
	}
}

// TestUnifiedModelsListing verifies GET /v1/models on both gateway.<domain> and <domain>:
// auth check, deduplication with replica counts, auto alias, vouched-only visibility,
// and exclusion of offline, disabled and test-* boxes.
func TestUnifiedModelsListing(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	cChat := unifiedCard("box-a", []string{"qwen3:8b"}, []string{"chat"})
	cChat2 := unifiedCard("box-b", []string{"qwen3:8b", "llama3:8b"}, []string{"chat"})
	cImg := unifiedCard("box-img", []string{"z-image-turbo"}, []string{"images"})
	cVouched := unifiedCard("box-vouched", []string{"private-70b"}, []string{"chat"}, func(c *proto.Card) {
		c.VouchedOnly = true
	})
	cTest := unifiedCard("test-box", []string{"test-only-model"}, []string{"chat"})

	enA := e.enroll("box-a", cChat, "")
	enB := e.enroll("box-b", cChat2, "")
	enImg := e.enroll("box-img", cImg, "")
	enV := e.enroll("box-vouched", cVouched, "")
	enT := e.enroll("test-box", cTest, "")
	_ = e.enroll("box-offline", unifiedCard("off", []string{"offline-model"}, []string{"chat"}), "")

	for _, x := range []struct {
		name, tok string
		card      proto.Card
	}{
		{"box-a", enA.token, cChat},
		{"box-b", enB.token, cChat2},
		{"box-img", enImg.token, cImg},
		{"box-vouched", enV.token, cVouched},
		{"test-box", enT.token, cTest},
	} {
		c := x.card
		e.connectCard(x.name, x.tok, true, &c)
	}

	unvouchedKey := issueConsumerKey(t, e)
	vouchedKey := issueConsumerKey(t, e)
	vk, err := e.st.KeyByHash(t.Context(), hashSecret(vouchedKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, vk.ID, "steward", e.hub.now()); err != nil {
		t.Fatal(err)
	}

	for _, host := range []string{"gateway.communitytokens.org", "communitytokens.org"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
		r.Host = host
		if got := e.serve(r); got.status != 401 {
			t.Errorf("%s unauth /v1/models: got %d want 401", host, got.status)
		}

		opt := httptest.NewRequestWithContext(t.Context(), "OPTIONS", "/v1/models", nil)
		opt.Host = host
		gotOpt := e.serve(opt)
		if gotOpt.status != 204 {
			t.Errorf("%s OPTIONS /v1/models: got %d want 204", host, gotOpt.status)
		}
		expose := gotOpt.hdr.Get("Access-Control-Expose-Headers")
		if !strings.Contains(expose, "X-CT-Box") || !strings.Contains(expose, "X-CT-Model") {
			t.Errorf("%s OPTIONS expose headers: %q", host, expose)
		}

		r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+unvouchedKey)
		got := e.serve(r)
		if got.status != 200 {
			t.Fatalf("%s /v1/models: %d %s", host, got.status, got.body)
		}
		var list struct {
			Object string `json:"object"`
			Data   []struct {
				ID           string   `json:"id"`
				OwnedBy      string   `json:"owned_by"`
				Replicas     int      `json:"replicas"`
				Capabilities []string `json:"capabilities"`
			} `json:"data"`
		}
		if err := json.Unmarshal(got.body, &list); err != nil {
			t.Fatalf("decode models: %v", err)
		}
		byID := map[string]int{}
		for _, m := range list.Data {
			byID[m.ID] = m.Replicas
		}
		if byID["qwen3:8b"] != 2 || byID["llama3:8b"] != 1 || byID["z-image-turbo"] != 1 || byID["auto"] != 3 {
			t.Errorf("%s unvouched models replicas: %+v", host, byID)
		}
		for _, forbidden := range []string{"private-70b", "test-only-model", "offline-model"} {
			if _, ok := byID[forbidden]; ok {
				t.Errorf("%s unvouched models unexpectedly included %q", host, forbidden)
			}
		}

		r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+vouchedKey)
		gotV := e.serve(r)
		if gotV.status != 200 || !strings.Contains(string(gotV.body), "private-70b") {
			t.Errorf("%s vouched /v1/models: %d %s", host, gotV.status, gotV.body)
		}
	}
}

// TestUnifiedLoadBalancingAndFailover verifies concurrent horizontal load distribution across
// two boxes serving the same model, automatic failover when a box disconnects before first byte,
// and single rate-limit consumption across failover.
func TestUnifiedLoadBalancingAndFailover(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.hub.Slots = 1
	})
	cA := unifiedCard("host-a", []string{"qwen3:8b"}, []string{"chat"})
	cB := unifiedCard("host-b", []string{"qwen3:8b"}, []string{"chat"})
	enA := e.enroll("box-a", cA, "")
	enB := e.enroll("box-b", cB, "")
	key := issueConsumerKey(t, e)

	gateA := make(chan struct{})
	inA := make(chan struct{}, 4)
	aA := e.connectCard("box-a", enA.token, true, &cA)
	serveFakeAgent(t, aA, func(proto.Frame) (int, map[string]string, [][]byte) {
		inA <- struct{}{}
		<-gateA
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"from-a"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)}
	})

	gateB := make(chan struct{})
	inB := make(chan struct{}, 4)
	aB := e.connectCard("box-b", enB.token, true, &cB)
	serveFakeAgent(t, aB, func(proto.Frame) (int, map[string]string, [][]byte) {
		inB <- struct{}{}
		<-gateB
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"from-b"}}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`)}
	})

	type callRes struct {
		status int
		box    string
		model  string
		body   string
	}
	doUnified := func(host string) callRes {
		req, _ := http.NewRequestWithContext(t.Context(), "POST", e.srv.URL+"/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Errorf("request failed: %v", err)
			return callRes{}
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return callRes{status: resp.StatusCode, box: resp.Header.Get("X-CT-Box"), model: resp.Header.Get("X-CT-Model"), body: string(b)}
	}

	var wg sync.WaitGroup
	results := make([]callRes, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = doUnified("gateway.communitytokens.org")
		}(i)
	}

	select {
	case <-inA:
	case <-time.After(3 * time.Second):
		t.Fatal("box-a did not receive a concurrent request")
	}
	select {
	case <-inB:
	case <-time.After(3 * time.Second):
		t.Fatal("box-b did not receive a concurrent request")
	}
	close(gateA)
	close(gateB)
	wg.Wait()

	boxesSeen := map[string]bool{}
	for _, res := range results {
		if res.status != 200 {
			t.Fatalf("concurrent call failed: %+v", res)
		}
		if res.model != "qwen3:8b" {
			t.Errorf("X-CT-Model = %q, want qwen3:8b", res.model)
		}
		boxesSeen[res.box] = true
	}
	if !boxesSeen["box-a"] || !boxesSeen["box-b"] {
		t.Fatalf("expected load split across box-a and box-b, got %+v", boxesSeen)
	}

	rows, err := e.st.LedgerRows(t.Context(), 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %d, want 2", len(rows))
	}

	// Failover: box-a disconnects before sending head, so requests transparently fail over to box-b.
	_ = aA.ws.CloseNow()
	waitFor(t, "box-a offline", func() bool { return !e.hub.Online("box-a") })

	aDrop := e.connectCard("box-a", enA.token, true, &cA)
	serveFakeAgent(t, aDrop, func(proto.Frame) (int, map[string]string, [][]byte) {
		_ = aDrop.ws.CloseNow()
		return 0, nil, nil
	})

	for i := range 2 {
		res := doUnified("communitytokens.org")
		if res.status != 200 || res.box != "box-b" {
			t.Fatalf("failover call %d: got %+v, want 200 from box-b", i, res)
		}
	}
}

// TestUnifiedAutoModelAndAllModalities verifies model="auto" routing and rewriting across
// chat, images, speech, transcriptions (multipart) and async videos on both unified hostnames.
func TestUnifiedAutoModelAndAllModalities(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	cChat := unifiedCard("chat-h", []string{"qwen3:8b"}, []string{"chat"})
	cImg := unifiedCard("img-h", []string{"z-image-turbo"}, []string{"images"})
	cTTS := unifiedCard("tts-h", []string{"kokoro"}, []string{"speech"})
	cSTT := unifiedCard("stt-h", []string{"whisper-large"}, []string{"transcriptions"})
	cVid := unifiedCard("vid-h", []string{"ltx-video"}, []string{"videos"})

	enChat := e.enroll("chatbox", cChat, "")
	enImg := e.enroll("imgbox", cImg, "")
	enTTS := e.enroll("ttsbox", cTTS, "")
	enSTT := e.enroll("sttbox", cSTT, "")
	enVid := e.enroll("vidbox", cVid, "")
	key := issueConsumerKey(t, e)

	serveFakeAgent(t, e.connectCard("chatbox", enChat.token, true, &cChat), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if !strings.Contains(string(req.Body), `"model":"qwen3:8b"`) {
			return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong model"}}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"auto-chat"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`)}
	})
	serveFakeAgent(t, e.connectCard("imgbox", enImg.token, true, &cImg), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if !strings.Contains(string(req.Body), `"model":"z-image-turbo"`) {
			return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong model"}}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"data":[{"b64_json":"AAAA"}]}`)}
	})
	serveFakeAgent(t, e.connectCard("ttsbox", enTTS.token, true, &cTTS), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if !strings.Contains(string(req.Body), `"model":"kokoro"`) {
			return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong model"}}`)}
		}
		return 200, map[string]string{"Content-Type": "audio/mpeg"}, [][]byte{[]byte("ID3fakeaudio")}
	})
	serveFakeAgent(t, e.connectCard("sttbox", enSTT.token, true, &cSTT), func(req proto.Frame) (int, map[string]string, [][]byte) {
		m, err := proto.MultipartModel(req.Header["Content-Type"], req.Body)
		if err != nil || m != "whisper-large" {
			return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong multipart model"}}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"text":"hello world","duration":2.5}`)}
	})
	serveFakeAgent(t, e.connectCard("vidbox", enVid.token, true, &cVid), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if req.Method == http.MethodPost {
			if !strings.Contains(string(req.Body), `"model":"ltx-video"`) {
				return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong video model"}}`)}
			}
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"id":"vid_auto_1","status":"queued"}`)}
		}
		if req.Path == "/v1/videos/vid_auto_1" {
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"id":"vid_auto_1","status":"completed"}`)}
		}
		if req.Path == "/v1/videos/vid_auto_1/content" {
			return 200, map[string]string{"Content-Type": "video/mp4"}, [][]byte{[]byte("ftypmp42fake")}
		}
		return 404, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"not found"}}`)}
	})

	call := func(host, method, path, ct string, body []byte) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(body))
		r.Host = host
		r.Header.Set("Authorization", "Bearer "+key)
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		return e.serve(r)
	}

	got := call("gateway.communitytokens.org", "POST", "/v1/chat/completions", "application/json", unifiedChatBody("auto"))
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "chatbox" || got.hdr.Get("X-CT-Model") != "qwen3:8b" {
		t.Fatalf("auto chat: %d box=%q model=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
	}

	got = call("communitytokens.org", "POST", "/v1/images/generations", "application/json", []byte(`{"model":"auto","prompt":"a cat"}`))
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "imgbox" || got.hdr.Get("X-CT-Model") != "z-image-turbo" {
		t.Fatalf("auto images: %d box=%q model=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
	}

	got = call("gateway.communitytokens.org", "POST", "/v1/audio/speech", "application/json", []byte(`{"model":"auto","input":"hello"}`))
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "ttsbox" || got.hdr.Get("X-CT-Model") != "kokoro" {
		t.Fatalf("auto speech: %d box=%q model=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
	}

	mct, mbody := multipartUpload(t, "auto")
	got = call("gateway.communitytokens.org", "POST", "/v1/audio/transcriptions", mct, mbody)
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "sttbox" || got.hdr.Get("X-CT-Model") != "whisper-large" {
		t.Fatalf("auto transcriptions: %d box=%q model=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
	}

	got = call("gateway.communitytokens.org", "POST", "/v1/videos", "application/json", []byte(`{"model":"auto","prompt":"waves"}`))
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "vidbox" || got.hdr.Get("X-CT-Model") != "ltx-video" {
		t.Fatalf("auto video create: %d box=%q model=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
	}
	got = call("gateway.communitytokens.org", "GET", "/v1/videos/vid_auto_1", "", nil)
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "vidbox" {
		t.Fatalf("unified video status: %d box=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.body)
	}
	got = call("gateway.communitytokens.org", "GET", "/v1/videos/vid_auto_1/content", "", nil)
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "vidbox" || got.hdr.Get("Content-Type") != "video/mp4" {
		t.Fatalf("unified video content: %d box=%q ct=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("Content-Type"), got.body)
	}
}

// TestUnifiedVouchedAndAllowToolsFiltering verifies that unified routing respects --vouched-only
// and routes tool-calling requests only to boxes that allow tools.
func TestUnifiedVouchedAndAllowToolsFiltering(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	cNoTools := unifiedCard("notools-h", []string{"qwen3:8b"}, []string{"chat"}, func(c *proto.Card) {
		c.AllowTools = false
	})
	cTools := unifiedCard("tools-h", []string{"qwen3:8b"}, []string{"chat"}, func(c *proto.Card) {
		c.AllowTools = true
	})
	cVouched := unifiedCard("vouch-h", []string{"vouch-only-model"}, []string{"chat"}, func(c *proto.Card) {
		c.VouchedOnly = true
	})

	enNoTools := e.enroll("notools", cNoTools, "")
	enTools := e.enroll("withtools", cTools, "")
	enVouched := e.enroll("vouchbox", cVouched, "")

	okReply := func(tag string) func(proto.Frame) (int, map[string]string, [][]byte) {
		return func(proto.Frame) (int, map[string]string, [][]byte) {
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"choices":[{"message":{"content":"` + tag + `"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)}
		}
	}
	serveFakeAgent(t, e.connectCard("notools", enNoTools.token, true, &cNoTools), okReply("no-tools"))
	serveFakeAgent(t, e.connectCard("withtools", enTools.token, true, &cTools), okReply("with-tools"))
	serveFakeAgent(t, e.connectCard("vouchbox", enVouched.token, true, &cVouched), okReply("vouched"))

	unvouchedKey := issueConsumerKey(t, e)
	vouchedKey := issueConsumerKey(t, e)
	vk, _ := e.st.KeyByHash(t.Context(), hashSecret(vouchedKey))
	_ = e.st.AddVouch(t.Context(), store.VouchSubjectKey, vk.ID, "steward", e.hub.now())

	toolBody := []byte(`{"model":"qwen3:8b","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"ping"}}]}`)
	for i := range 4 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(toolBody))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+unvouchedKey)
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "withtools" {
			t.Fatalf("tool call %d: got %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}

	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("vouch-only-model")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+unvouchedKey)
	got := e.serve(r)
	if got.status != 403 || !strings.Contains(string(got.body), "vouched keys") {
		t.Fatalf("unvouched call: got %d %s", got.status, got.body)
	}

	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("vouch-only-model")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+vouchedKey)
	got = e.serve(r)
	if got.status != 200 || got.hdr.Get("X-CT-Box") != "vouchbox" {
		t.Fatalf("vouched call: got %d box=%q %s", got.status, got.hdr.Get("X-CT-Box"), got.body)
	}
}

// TestUnifiedBrowserNodeOptIn verifies that BrowserNode.exe (wasm-tab) workers stay out of
// default unified routing and are used only when the caller explicitly opts in.
func TestUnifiedBrowserNodeOptIn(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	enOwner := e.enroll("ownerbox", testCard("owner-h"), "")
	callerKey := issueConsumerKey(t, e)

	const browserModel = "stories15M-wasm"
	nodeID, stopBrowser := connectTestBrowserNode(t, e, enOwner.ownerKey, browserModel)
	defer stopBrowser()

	r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+callerKey)
	got := e.serve(r)
	if got.status != 200 || strings.Contains(string(got.body), browserModel) {
		t.Fatalf("default /v1/models leaked wasm-tab: %d %s", got.status, got.body)
	}

	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("auto")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+callerKey)
	if got := e.serve(r); got.status != 503 {
		t.Fatalf("default auto with only wasm-tab: got %d %s, want 503", got.status, got.body)
	}

	r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+callerKey)
	r.Header.Set("X-CT-Node-Kind", "wasm-tab")
	got = e.serve(r)
	if got.status != 200 || !strings.Contains(string(got.body), browserModel) {
		t.Fatalf("wasm-tab /v1/models: %d %s", got.status, got.body)
	}

	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("browser:auto")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+callerKey)
	got = e.serve(r)
	if got.status != 200 || got.hdr.Get("X-CT-Box") != nodeID || got.hdr.Get("X-CT-Node-Kind") != "wasm-tab" {
		t.Fatalf("browser:auto chat: %d box=%q kind=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Node-Kind"), got.body)
	}
}

// TestUnifiedEdgeCasesAndPrivacy verifies streaming SSE, Pass-2 queuing when all boxes are busy,
// single rate-limit accounting across failover, blocked integration keys, disabled-box exclusion,
// tool-call refusal when no box allows tools, loopback X-CT-Box compatibility, and zero prompt/key
// persistence in SQLite.
func TestUnifiedEdgeCasesAndPrivacy(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.hub.Slots = 1
		g.proxy.PerMinute = 10
	})
	cA := unifiedCard("host-a", []string{"qwen3:8b"}, []string{"chat"}, func(c *proto.Card) {
		c.AllowTools = false
	})
	cB := unifiedCard("host-b", []string{"qwen3:8b"}, []string{"chat"}, func(c *proto.Card) {
		c.AllowTools = false
	})
	enA := e.enroll("box-a", cA, "")
	enB := e.enroll("box-b", cB, "")
	key := issueConsumerKey(t, e)

	// 1. Streaming SSE through gateway.<domain> reports X-CT-Box, X-CT-Model, and records usage.
	aA := e.connectCard("box-a", enA.token, true, &cA)
	aB := e.connectCard("box-b", enB.token, true, &cB)
	sseReply := func(tag string) func(proto.Frame) (int, map[string]string, [][]byte) {
		return func(proto.Frame) (int, map[string]string, [][]byte) {
			return 200, map[string]string{"Content-Type": "text/event-stream"}, [][]byte{
				[]byte(`data: {"choices":[{"index":0,"delta":{"content":"` + tag + `"}}]}` + "\n\n"),
				[]byte(`data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7}}` + "\n\n"),
				[]byte("data: [DONE]\n\n"),
			}
		}
	}
	serveFakeAgent(t, aA, sseReply("stream-secret-answer"))
	serveFakeAgent(t, aB, sseReply("stream-secret-answer"))

	streamReq := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions",
		bytes.NewReader([]byte(`{"model":"qwen3:8b","stream":true,"messages":[{"role":"user","content":"super-secret-prompt"}]}`)))
	streamReq.Host = "gateway.communitytokens.org"
	streamReq.Header.Set("Authorization", "Bearer "+key)
	gotStream := e.serve(streamReq)
	if gotStream.status != 200 || !strings.HasPrefix(gotStream.hdr.Get("Content-Type"), "text/event-stream") ||
		gotStream.hdr.Get("X-CT-Box") == "" || gotStream.hdr.Get("X-CT-Model") != "qwen3:8b" ||
		!strings.Contains(string(gotStream.body), "stream-secret-answer") {
		t.Fatalf("stream: %d ct=%q box=%q model=%q body=%s", gotStream.status, gotStream.hdr.Get("Content-Type"),
			gotStream.hdr.Get("X-CT-Box"), gotStream.hdr.Get("X-CT-Model"), gotStream.body)
	}

	// Verify prompt, answer, and consumer key stay out of the ledger and activity feed.
	ledgerResp := e.do("GET", "/api/ledger", nil).want(t, 200)
	actResp := e.do("GET", "/api/activity", nil).want(t, 200)
	for _, secret := range []string{"super-secret-prompt", "stream-secret-answer", key} {
		if strings.Contains(string(ledgerResp.body), secret) {
			t.Errorf("ledger leaked %q", secret)
		}
		if strings.Contains(string(actResp.body), secret) {
			t.Errorf("activity leaked %q", secret)
		}
	}

	// 2. Server-side integration keys are refused locally on unified endpoint.
	for _, bad := range []string{
		`{"model":"qwen3:8b","messages":[],"integrations":[{"type":"mcp"}]}`,
		`{"model":"qwen3:8b","messages":[],"mcp_servers":[{"url":"http://127.0.0.1"}]}`,
	} {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", strings.NewReader(bad))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 400 {
			t.Errorf("blocked key %s: got %d want 400", bad, got.status)
		}
	}

	// 3. Tool calls are refused with 400 when every serving box has allow_tools=false.
	toolReq := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"qwen3:8b","messages":[],"tools":[{"type":"function","function":{"name":"f"}}]}`))
	toolReq.Host = "gateway.communitytokens.org"
	toolReq.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(toolReq); got.status != 400 {
		t.Errorf("tools disabled on all boxes: got %d %s, want 400", got.status, got.body)
	}

	// 4. Unknown model returns 503; unknown video job returns 404; oversized body returns 413.
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("missing-model")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 503 {
		t.Errorf("missing model: got %d want 503", got.status)
	}
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/videos/vid_does_not_exist", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 404 {
		t.Errorf("unknown video job: got %d want 404", got.status)
	}
	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(bytes.Repeat([]byte("a"), MaxBody+1)))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 413 {
		t.Errorf("oversized body: got %d want 413", got.status)
	}

	// 5. Loopback IP without X-CT-Box serves unified /v1/models; with X-CT-Box serves per-box.
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 200 || !strings.Contains(string(got.body), `"replicas":2`) {
		t.Errorf("loopback unified /v1/models: %d %s", got.status, got.body)
	}
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set("X-CT-Box", "box-a")
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 200 || !strings.Contains(string(got.body), `"owned_by":"box-a"`) {
		t.Errorf("loopback per-box /v1/models: %d %s", got.status, got.body)
	}

	// 6. Disabling box-a excludes it immediately from unified /v1/models and routing.
	if err := e.st.DisableBox(t.Context(), "box-a"); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 200 || !strings.Contains(string(got.body), `"replicas":1`) {
		t.Errorf("disabled box-a /v1/models: %d %s", got.status, got.body)
	}

	// 7. Pass-2 queuing when all eligible boxes (only box-b now) are busy.
	_ = aB.ws.CloseNow()
	waitFor(t, "box-b offline", func() bool { return !e.hub.Online("box-b") })
	gate := make(chan struct{})
	inFlight := make(chan struct{}, 2)
	aB2 := e.connectCard("box-b", enB.token, true, &cB)
	serveFakeAgent(t, aB2, func(proto.Frame) (int, map[string]string, [][]byte) {
		inFlight <- struct{}{}
		<-gate
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"queued-ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`)}
	})

	callHTTP := func() int {
		req, _ := http.NewRequestWithContext(t.Context(), "POST", e.srv.URL+"/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		req.Host = "gateway.communitytokens.org"
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.ReadAll(resp.Body)
		return resp.StatusCode
	}
	done1 := make(chan int, 1)
	go func() { done1 <- callHTTP() }()
	<-inFlight
	done2 := make(chan int, 1)
	go func() { done2 <- callHTTP() }()
	waitFor(t, "second request queued on box-b", func() bool { return e.hub.Queue("box-b") == 1 })
	close(gate)
	if st1, st2 := <-done1, <-done2; st1 != 200 || st2 != 200 {
		t.Fatalf("queued calls: st1=%d st2=%d, want 200 200", st1, st2)
	}
}

// TestUnifiedRateLimitCountedOnceAcrossFailover verifies a failover across two boxes consumes
// exactly one rate-limit slot.
func TestUnifiedRateLimitCountedOnceAcrossFailover(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.proxy.PerMinute = 2
	})
	cA := unifiedCard("host-a", []string{"qwen3:8b"}, []string{"chat"})
	cB := unifiedCard("host-b", []string{"qwen3:8b"}, []string{"chat"})
	enA := e.enroll("box-a", cA, "")
	enB := e.enroll("box-b", cB, "")
	key := issueConsumerKey(t, e)

	aA := e.connectCard("box-a", enA.token, true, &cA)
	serveFakeAgent(t, aA, func(proto.Frame) (int, map[string]string, [][]byte) {
		_ = aA.ws.CloseNow()
		return 0, nil, nil
	})
	aB := e.connectCard("box-b", enB.token, true, &cB)
	serveFakeAgent(t, aB, func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)}
	})

	for i := range 2 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 {
			t.Fatalf("call %d: got %d %s, want 200", i, got.status, got.body)
		}
	}
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 429 {
		t.Fatalf("3rd call past PerMinute=2: got %d %s, want 429", got.status, got.body)
	}
}

// TestUnifiedReviewHardening verifies capability-aware model="auto" selection on dual-model audio
// boxes (kokoro + whisper), exclusion of legacy empty-capability image boxes from auto chat, and
// key-scoped ownership checks on unified async video job follow-ups.
func TestUnifiedReviewHardening(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)

	cAudio := unifiedCard("audio-h", []string{"kokoro", "whisper"}, []string{"speech", "transcriptions"})
	cLegacyImg := unifiedCard("legacy-img-h", []string{"z-image-turbo"}, nil)
	cChat := unifiedCard("chat-h", []string{"qwen3:8b"}, []string{"chat"})
	cVid := unifiedCard("vid-h", []string{"ltx-video"}, []string{"videos"})

	enAudio := e.enroll("dual-audio", cAudio, "")
	enLegacy := e.enroll("legacy-img", cLegacyImg, "")
	enChat := e.enroll("chat-ok", cChat, "")
	enVid := e.enroll("vid-scoped", cVid, "")

	serveFakeAgent(t, e.connectCard("dual-audio", enAudio.token, true, &cAudio), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if req.Path == pathAudioTranscriptions {
			m, err := proto.MultipartModel(req.Header["Content-Type"], req.Body)
			if err != nil || m != "whisper" {
				return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"expected whisper"}}`)}
			}
			return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"text":"heard whisper"}`)}
		}
		if req.Path == pathAudioSpeech {
			if !strings.Contains(string(req.Body), `"model":"kokoro"`) {
				return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"expected kokoro"}}`)}
			}
			return 200, map[string]string{"Content-Type": "audio/mpeg"}, [][]byte{[]byte("ID3ok")}
		}
		return 404, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"not found"}}`)}
	})
	serveFakeAgent(t, e.connectCard("legacy-img", enLegacy.token, true, &cLegacyImg), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 404, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"image only"}}`)}
	})
	serveFakeAgent(t, e.connectCard("chat-ok", enChat.token, true, &cChat), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"chat-ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)}
	})
	serveFakeAgent(t, e.connectCard("vid-scoped", enVid.token, true, &cVid), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if req.Method == http.MethodPost {
			return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"id":"vid_scoped_1","status":"queued"}`)}
		}
		if req.Path == "/v1/videos/vid_scoped_1" {
			return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"id":"vid_scoped_1","status":"completed"}`)}
		}
		return 200, map[string]string{"Content-Type": "video/mp4"}, [][]byte{[]byte("ftypmp42ok")}
	})

	key1 := issueConsumerKey(t, e)
	key2 := issueConsumerKey(t, e)

	// 1. Dual-model audio box: auto transcription chooses whisper, auto speech chooses kokoro.
	mct, mbody := multipartUpload(t, "auto")
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", bytes.NewReader(mbody))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key1)
	r.Header.Set("Content-Type", mct)
	if got := e.serve(r); got.status != 200 || got.hdr.Get("X-CT-Model") != "whisper" {
		t.Fatalf("dual-audio auto transcription: %d model=%q body=%s", got.status, got.hdr.Get("X-CT-Model"), got.body)
	}

	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/speech", bytes.NewReader([]byte(`{"model":"auto","input":"hello"}`)))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key1)
	r.Header.Set("Content-Type", "application/json")
	if got := e.serve(r); got.status != 200 || got.hdr.Get("X-CT-Model") != "kokoro" {
		t.Fatalf("dual-audio auto speech: %d model=%q body=%s", got.status, got.hdr.Get("X-CT-Model"), got.body)
	}

	// 2. Legacy capabilities:[] image box is never picked for auto chat across round-robin turns.
	for i := range 6 {
		r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("auto")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key1)
		if got := e.serve(r); got.status != 200 || got.hdr.Get("X-CT-Box") != "chat-ok" {
			t.Fatalf("auto chat %d: %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}

	// 3. Unified async video follow-ups are scoped to the creating key (or box owner).
	r = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/videos", bytes.NewReader([]byte(`{"model":"auto","prompt":"aurora"}`)))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key1)
	if got := e.serve(r); got.status != 200 {
		t.Fatalf("video create: %d %s", got.status, got.body)
	}

	for _, path := range []string{"/v1/videos/vid_scoped_1", "/v1/videos/vid_scoped_1/content"} {
		other := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		other.Host = "gateway.communitytokens.org"
		other.Header.Set("Authorization", "Bearer "+key2)
		if got := e.serve(other); got.status != 404 {
			t.Fatalf("other key GET %s: got %d want 404", path, got.status)
		}

		mine := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		mine.Host = "gateway.communitytokens.org"
		mine.Header.Set("Authorization", "Bearer "+key1)
		if got := e.serve(mine); got.status != 200 {
			t.Fatalf("creating key GET %s: got %d %s", path, got.status, got.body)
		}
	}

	ownerReq := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/videos/vid_scoped_1", nil)
	ownerReq.Host = "gateway.communitytokens.org"
	ownerReq.Header.Set("Authorization", "Bearer "+enVid.ownerKey)
	if got := e.serve(ownerReq); got.status != 200 {
		t.Fatalf("box owner GET video status: got %d %s", got.status, got.body)
	}
}

// TestUnifiedNodeListAndBodyAttribution verifies that GET /v1/models lists nodes per model and a
// top-level nodes summary (with each node's models and capabilities), and that unified JSON/SSE
// responses include the serving communitytokens.{node,model,node_kind} attribution in the body.
func TestUnifiedNodeListAndBodyAttribution(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	cA := unifiedCard("host-a", []string{"qwen3:8b"}, []string{"chat"})
	cB := unifiedCard("host-b", []string{"qwen3:8b", "llama3:8b"}, []string{"chat"})
	cImg := unifiedCard("host-img", []string{"z-image-turbo"}, []string{"images"})
	cVouched := unifiedCard("host-v", []string{"private-70b"}, []string{"chat"}, func(c *proto.Card) {
		c.VouchedOnly = true
	})

	enA := e.enroll("box-a", cA, "")
	enB := e.enroll("box-b", cB, "")
	enImg := e.enroll("box-img", cImg, "")
	enV := e.enroll("box-vouched", cVouched, "")

	serveFakeAgent(t, e.connectCard("box-a", enA.token, true, &cA), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if strings.Contains(string(req.Body), `"stream":true`) {
			return 200, map[string]string{"Content-Type": "text/event-stream"}, [][]byte{
				[]byte(`data: {"choices":[{"index":0,"delta":{"content":"hi"}}]}` + "\n\n"),
				[]byte("data: [DONE]\n\n"),
			}
		}
		// Split opening brace across chunks to exercise streaming JSON object injection.
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{
			[]byte("  { "),
			[]byte(`"choices":[{"message":{"content":"from-a"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`),
		}
	})
	serveFakeAgent(t, e.connectCard("box-b", enB.token, true, &cB), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if strings.Contains(string(req.Body), `"stream":true`) {
			return 200, map[string]string{"Content-Type": "text/event-stream"}, [][]byte{
				[]byte(`data: {"choices":[{"index":0,"delta":{"content":"hi"}}]}` + "\n\n"),
				[]byte("data: [DONE]\n\n"),
			}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"from-b"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)}
	})
	serveFakeAgent(t, e.connectCard("box-img", enImg.token, true, &cImg), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"data":[{"b64_json":"AAAA"}]}`)}
	})
	e.connectCard("box-vouched", enV.token, true, &cVouched)

	const tabModel = "stories15M-wasm"
	tabID, stopTab := connectTestBrowserNode(t, e, enA.ownerKey, tabModel)
	defer stopTab()

	key := issueConsumerKey(t, e)

	// 1. GET /v1/models includes data[].nodes and top-level nodes[] with models and capabilities.
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	got := e.serve(r)
	if got.status != 200 {
		t.Fatalf("GET /v1/models: %d %s", got.status, got.body)
	}
	var list struct {
		Data []struct {
			ID           string   `json:"id"`
			Nodes        []string `json:"nodes"`
			Replicas     int      `json:"replicas"`
			Capabilities []string `json:"capabilities"`
		} `json:"data"`
		Nodes []struct {
			Name         string   `json:"name"`
			NodeKind     string   `json:"node_kind"`
			Models       []string `json:"models"`
			Capabilities []string `json:"capabilities"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(got.body, &list); err != nil {
		t.Fatalf("decode /v1/models: %v", err)
	}
	nodesByModel := map[string][]string{}
	for _, m := range list.Data {
		nodesByModel[m.ID] = m.Nodes
	}
	if strings.Join(nodesByModel["qwen3:8b"], ",") != "box-a,box-b" {
		t.Errorf("qwen3:8b nodes = %v, want [box-a box-b]", nodesByModel["qwen3:8b"])
	}
	if strings.Join(nodesByModel["llama3:8b"], ",") != "box-b" {
		t.Errorf("llama3:8b nodes = %v, want [box-b]", nodesByModel["llama3:8b"])
	}
	if strings.Join(nodesByModel["auto"], ",") != "box-a,box-b,box-img" {
		t.Errorf("auto nodes = %v, want [box-a box-b box-img]", nodesByModel["auto"])
	}
	if len(list.Nodes) != 3 {
		t.Fatalf("top-level nodes len = %d, want 3: %+v", len(list.Nodes), list.Nodes)
	}
	if list.Nodes[0].Name != "box-a" || list.Nodes[0].NodeKind != "dedicated" || strings.Join(list.Nodes[0].Models, ",") != "qwen3:8b" {
		t.Errorf("nodes[0] = %+v", list.Nodes[0])
	}
	if list.Nodes[1].Name != "box-b" || strings.Join(list.Nodes[1].Models, ",") != "qwen3:8b,llama3:8b" {
		t.Errorf("nodes[1] = %+v", list.Nodes[1])
	}

	// With X-CT-Node-Kind: any, top-level nodes[] also includes the online wasm-tab browser node.
	rAny := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	rAny.Host = "gateway.communitytokens.org"
	rAny.Header.Set("Authorization", "Bearer "+key)
	rAny.Header.Set("X-CT-Node-Kind", "any")
	gotAny := e.serve(rAny)
	if gotAny.status != 200 || !strings.Contains(string(gotAny.body), tabID) || !strings.Contains(string(gotAny.body), `"node_kind":"wasm-tab"`) {
		t.Fatalf("GET /v1/models any: %d %s", gotAny.status, gotAny.body)
	}

	// 2. Unified non-streaming chat returns communitytokens.{node,model,node_kind} in JSON body.
	for i := range 2 {
		rc := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		rc.Host = "gateway.communitytokens.org"
		rc.Header.Set("Authorization", "Bearer "+key)
		res := e.serve(rc)
		if res.status != 200 {
			t.Fatalf("chat %d: %d %s", i, res.status, res.body)
		}
		var body struct {
			CT struct {
				Node     string `json:"node"`
				Model    string `json:"model"`
				NodeKind string `json:"node_kind"`
			} `json:"communitytokens"`
			Choices []any `json:"choices"`
		}
		if err := json.Unmarshal(res.body, &body); err != nil {
			t.Fatalf("chat %d invalid JSON %s: %v", i, res.body, err)
		}
		wantBox := res.hdr.Get("X-CT-Box")
		if body.CT.Node != wantBox || body.CT.Model != "qwen3:8b" || body.CT.NodeKind != "dedicated" || len(body.Choices) != 1 {
			t.Fatalf("chat %d attribution mismatch: hdrBox=%q body=%+v", i, wantBox, body)
		}
		if res.hdr.Get("X-CT-Node-Kind") != "dedicated" {
			t.Errorf("chat %d X-CT-Node-Kind = %q, want dedicated", i, res.hdr.Get("X-CT-Node-Kind"))
		}
	}

	// 3. Unified streaming SSE injects communitytokens into JSON data chunks and keeps [DONE].
	rs := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions",
		bytes.NewReader([]byte(`{"model":"qwen3:8b","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
	rs.Host = "gateway.communitytokens.org"
	rs.Header.Set("Authorization", "Bearer "+key)
	gotStream := e.serve(rs)
	if gotStream.status != 200 {
		t.Fatalf("stream: %d %s", gotStream.status, gotStream.body)
	}
	streamBox := gotStream.hdr.Get("X-CT-Box")
	if !strings.Contains(string(gotStream.body), `"communitytokens":{"node":"`+streamBox+`","model":"qwen3:8b","node_kind":"dedicated"}`) ||
		!strings.Contains(string(gotStream.body), "data: [DONE]") {
		t.Fatalf("stream body missing attribution or DONE:\n%s", gotStream.body)
	}

	// 4. Unified images JSON response includes communitytokens attribution.
	ri := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/images/generations",
		bytes.NewReader([]byte(`{"model":"auto","prompt":"sunset"}`)))
	ri.Host = "gateway.communitytokens.org"
	ri.Header.Set("Authorization", "Bearer "+key)
	gotImg := e.serve(ri)
	if gotImg.status != 200 || !strings.Contains(string(gotImg.body), `"communitytokens":{"node":"box-img","model":"z-image-turbo","node_kind":"dedicated"}`) {
		t.Fatalf("image attribution: %d %s", gotImg.status, gotImg.body)
	}

	// 5. Unified browser:auto chat returns communitytokens.{node,model,node_kind:wasm-tab}.
	rb := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("browser:auto")))
	rb.Host = "gateway.communitytokens.org"
	rb.Header.Set("Authorization", "Bearer "+key)
	gotBr := e.serve(rb)
	if gotBr.status != 200 || !strings.Contains(string(gotBr.body), `"communitytokens":{"node":"`+tabID+`","model":"stories15M-wasm","node_kind":"wasm-tab"}`) {
		t.Fatalf("browser attribution: %d %s", gotBr.status, gotBr.body)
	}

	// 6. Direct per-box endpoint stays unchanged (no body mutation).
	rd := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
	rd.Host = "box-b.communitytokens.org"
	rd.Header.Set("Authorization", "Bearer "+key)
	gotDirect := e.serve(rd)
	if gotDirect.status != 200 || strings.Contains(string(gotDirect.body), `"communitytokens"`) {
		t.Fatalf("direct per-box response should stay unchanged: %d %s", gotDirect.status, gotDirect.body)
	}
}

func unifiedVisionBody(model string) []byte {
	return []byte(fmt.Sprintf(`{"model":%q,"stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`, model))
}

// TestUnifiedVisionFailoverAndCooldown verifies Issue #180: when one replica rejects an image_url
// chat call with HTTP 400 (e.g. text-only vLLM), the unified router fails over to a healthy
// replica, puts the rejecting replica in a vision-only cooldown (leaving plain-text routing
// unaffected), recovers after the cooldown expires, and still returns 400 when every replica
// rejects the request.
func TestUnifiedVisionFailoverAndCooldown(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, func(g *Gateway) {
		g.hub.PingEvery = 0
	})
	cText := unifiedCard("host-text", []string{"qwen3.5:4b"}, []string{"chat"})
	cVis := unifiedCard("host-vis", []string{"qwen3.5:4b"}, []string{"chat"})
	enText := e.enroll("box-textonly", cText, "")
	enVis := e.enroll("box-vision", cVis, "")

	var textOnlyAcceptImages atomic.Bool
	var visionAcceptImages atomic.Bool
	visionAcceptImages.Store(true)
	var textOnlyVisionHits atomic.Int32
	var textOnlyTextHits atomic.Int32
	var visionHits atomic.Int32

	serveFakeAgent(t, e.connectCard("box-textonly", enText.token, true, &cText), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if strings.Contains(string(req.Body), `"image_url"`) {
			textOnlyVisionHits.Add(1)
			if !textOnlyAcceptImages.Load() {
				return 400, map[string]string{"Content-Type": "application/json"},
					[][]byte{[]byte(`{"error":{"message":"At most 0 image(s) may be provided in one prompt."}}`)}
			}
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"choices":[{"message":{"content":"vision-from-textonly"}}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`)}
		}
		textOnlyTextHits.Add(1)
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"text-from-textonly"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`)}
	})
	serveFakeAgent(t, e.connectCard("box-vision", enVis.token, true, &cVis), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if strings.Contains(string(req.Body), `"image_url"`) {
			visionHits.Add(1)
			if !visionAcceptImages.Load() {
				return 400, map[string]string{"Content-Type": "application/json"},
					[][]byte{[]byte(`{"error":{"message":"invalid image payload"}}`)}
			}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok-from-vision"}}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`)}
	})

	key := issueConsumerKey(t, e)

	// 1. Six vision calls all succeed on box-vision; box-textonly is hit at most once before cooldown.
	for i := range 6 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedVisionBody("qwen3.5:4b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "box-vision" {
			t.Fatalf("vision call %d: got %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
		if !strings.Contains(string(got.body), `"communitytokens":{"node":"box-vision","model":"qwen3.5:4b","node_kind":"dedicated"}`) {
			t.Fatalf("vision call %d missing attribution: %s", i, got.body)
		}
	}
	if hits := textOnlyVisionHits.Load(); hits > 1 {
		t.Fatalf("box-textonly received %d vision hits during cooldown, want <= 1", hits)
	}

	// 2. Plain text calls still route to box-textonly normally (not penalized by vision cooldown).
	for i := range 4 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3.5:4b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 {
			t.Fatalf("text call %d: %d %s", i, got.status, got.body)
		}
	}
	if textOnlyTextHits.Load() == 0 {
		t.Fatalf("expected plain-text calls to still reach box-textonly during vision cooldown")
	}

	// 3. After cooldown expires and box-textonly enables vision, it rejoins the vision pool.
	textOnlyAcceptImages.Store(true)
	fc.Advance(3 * time.Minute)
	before := textOnlyVisionHits.Load()
	for i := range 4 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedVisionBody("qwen3.5:4b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 {
			t.Fatalf("recovered vision call %d: %d %s", i, got.status, got.body)
		}
	}
	if textOnlyVisionHits.Load() <= before {
		t.Fatalf("expected box-textonly to rejoin vision pool after cooldown expiry")
	}

	// 4. When every replica rejects an image request with 400, the caller gets 400.
	textOnlyAcceptImages.Store(false)
	visionAcceptImages.Store(false)
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedVisionBody("qwen3.5:4b")))
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	if got := e.serve(r); got.status != 400 {
		t.Fatalf("all-400 vision call: got %d %s, want 400", got.status, got.body)
	}
}

// TestUnifiedFastFailAvoidsCooledWhileHealthyBusy verifies that when the healthy vision replica
// has all slots busy and the cooled text-only replica is idle, a new vision call queues on the
// healthy replica rather than hammering the cooled fast-failing replica.
func TestUnifiedFastFailAvoidsCooledWhileHealthyBusy(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	cText := unifiedCard("host-text", []string{"qwen3.5:4b"}, []string{"chat"})
	cVis := unifiedCard("host-vis", []string{"qwen3.5:4b"}, []string{"chat"}, func(c *proto.Card) {
		c.Slots = 1
	})
	enText := e.enroll("box-textonly", cText, "")
	enVis := e.enroll("box-vision", cVis, "")

	var textOnlyHits atomic.Int32
	serveFakeAgent(t, e.connectCard("box-textonly", enText.token, true, &cText), func(proto.Frame) (int, map[string]string, [][]byte) {
		textOnlyHits.Add(1)
		return 400, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"error":{"message":"At most 0 image(s)"}}`)}
	})

	gate := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	var callNum atomic.Int32
	serveFakeAgent(t, e.connectCard("box-vision", enVis.token, true, &cVis), func(proto.Frame) (int, map[string]string, [][]byte) {
		if callNum.Add(1) == 2 { // hold the second call (first concurrent batch item)
			firstEntered <- struct{}{}
			<-gate
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)}
	})

	key := issueConsumerKey(t, e)

	// Warm-up call puts box-textonly into vision cooldown (whether round-robin picked it or not,
	// send 2 calls so box-textonly gets tried once if needed, then verify no further hits).
	for i := range 2 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedVisionBody("qwen3.5:4b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if got := e.serve(r); got.status != 200 {
			t.Fatalf("warmup %d: %d %s", i, got.status, got.body)
		}
		if textOnlyHits.Load() > 0 {
			break
		}
	}
	// Reset call counter so the next call blocks inside box-vision.
	callNum.Store(1)
	hitsBefore := textOnlyHits.Load()

	var wg sync.WaitGroup
	resCh := make(chan apiResp, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedVisionBody("qwen3.5:4b")))
			r.Host = "gateway.communitytokens.org"
			r.Header.Set("Authorization", "Bearer "+key)
			resCh <- e.serve(r)
		}()
	}
	<-firstEntered
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for e.hub.Queue("box-vision") < 1 {
		select {
		case <-deadline:
			t.Fatal("second concurrent vision call did not queue on box-vision")
		case <-tick.C:
		}
	}
	close(gate)
	wg.Wait()
	close(resCh)

	for got := range resCh {
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "box-vision" {
			t.Fatalf("concurrent vision call: got %d box=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}
	if textOnlyHits.Load() != hitsBefore {
		t.Fatalf("cooled box-textonly was hit %d extra time(s) while box-vision was busy", textOnlyHits.Load()-hitsBefore)
	}
}

// TestUnified5xxFailoverAndCooldown verifies that a replica returning HTTP 500 fails over to a
// healthy replica and enters a short cooldown so subsequent calls avoid it.
func TestUnified5xxFailoverAndCooldown(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	cBad := unifiedCard("host-bad", []string{"qwen3:8b"}, []string{"chat"})
	cGood := unifiedCard("host-good", []string{"qwen3:8b"}, []string{"chat"})
	enBad := e.enroll("box-bad", cBad, "")
	enGood := e.enroll("box-good", cGood, "")

	var badHits atomic.Int32
	serveFakeAgent(t, e.connectCard("box-bad", enBad.token, true, &cBad), func(proto.Frame) (int, map[string]string, [][]byte) {
		badHits.Add(1)
		return 500, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"cuda oom"}}`)}
	})
	serveFakeAgent(t, e.connectCard("box-good", enGood.token, true, &cGood), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"healthy"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)}
	})

	key := issueConsumerKey(t, e)
	for i := range 5 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("qwen3:8b")))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "box-good" {
			t.Fatalf("call %d: got %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}
	if badHits.Load() > 1 {
		t.Fatalf("box-bad received %d hits during 5xx cooldown, want <= 1", badHits.Load())
	}
}

// TestUnified415And404FailoverAndCapRanking verifies two protections against boxes that falsely
// advertise media endpoints (for example LM Studio rejecting multipart transcriptions with 415):
//  1. For non-chat auto routing, boxes whose model matches the capability regex (whisper, kokoro)
//     are ranked ahead of generic model names.
//  2. HTTP 404/405/415 responses fail over transparently to the next candidate box and cool down
//     only that (box, model, capability) so the box continues serving chat normally.
func TestUnified415And404FailoverAndCapRanking(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)

	cMis := unifiedCard("host-mis", []string{"gemma-4-e4b-it"}, []string{"chat", "images", "speech", "transcriptions", "videos"})
	cSTT := unifiedCard("host-stt", []string{"kokoro", "whisper"}, []string{"speech", "transcriptions"})
	cImg := unifiedCard("host-img", []string{"bc-ai"}, []string{"chat", "images", "videos"})

	enMis := e.enroll("astrophage", cMis, "")
	enSTT := e.enroll("kk-m2", cSTT, "")
	enImg := e.enroll("warden", cImg, "")

	var misSTTHits, misImgHits, misChatHits atomic.Int32
	serveFakeAgent(t, e.connectCard("astrophage", enMis.token, true, &cMis), func(req proto.Frame) (int, map[string]string, [][]byte) {
		switch req.Path {
		case "/v1/audio/transcriptions":
			misSTTHits.Add(1)
			return http.StatusUnsupportedMediaType, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"error":{"message":"Unsupported Media Type. POST requests must use 'application/json'"}}`)}
		case "/v1/images/generations":
			misImgHits.Add(1)
			return http.StatusNotFound, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"error":{"message":"not found"}}`)}
		default:
			misChatHits.Add(1)
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"choices":[{"message":{"content":"gemma chat ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)}
		}
	})
	serveFakeAgent(t, e.connectCard("kk-m2", enSTT.token, true, &cSTT), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"text":"hello from whisper"}`)}
	})
	serveFakeAgent(t, e.connectCard("warden", enImg.token, true, &cImg), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if req.Path == "/v1/images/generations" {
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"data":[{"b64_json":"AAAA"}]}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"warden chat"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`)}
	})

	key := issueConsumerKey(t, e)
	mct, mbody := multipartUpload(t, "auto")

	// 1. Auto transcriptions prefers kk-m2 (whisper) ahead of astrophage (gemma-4-e4b-it) on every call.
	for i := range 4 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", bytes.NewReader(mbody))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", mct)
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "kk-m2" || got.hdr.Get("X-CT-Model") != "whisper" {
			t.Fatalf("transcription %d: got %d box=%q model=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
		}
	}
	if misSTTHits.Load() != 0 {
		t.Fatalf("astrophage received %d transcription hits despite whisper-matched kk-m2 being free", misSTTHits.Load())
	}

	// 2. Auto images fails over cleanly past astrophage's 404 to warden and cools down (astrophage, images) only.
	for i := range 5 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/images/generations", bytes.NewReader([]byte(`{"model":"auto","prompt":"cedar tree"}`)))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "warden" {
			t.Fatalf("image %d: got %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}
	if misImgHits.Load() > 1 {
		t.Fatalf("astrophage received %d image hits during unsupported-cap cooldown, want <= 1", misImgHits.Load())
	}

	// 3. Even while astrophage is cooled down for images, chat to gemma-4-e4b-it still works normally.
	chatReq := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(unifiedChatBody("gemma-4-e4b-it")))
	chatReq.Host = "gateway.communitytokens.org"
	chatReq.Header.Set("Authorization", "Bearer "+key)
	chatReq.Header.Set("Content-Type", "application/json")
	if got := e.serve(chatReq); got.status != 200 || got.hdr.Get("X-CT-Box") != "astrophage" {
		t.Fatalf("chat on astrophage after image cooldown: got %d box=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.body)
	}
	if misChatHits.Load() != 1 {
		t.Fatalf("astrophage chat hits = %d, want 1", misChatHits.Load())
	}

	// 4. Direct 415 failover when another box has a generic model name (so astrophage can be tried first).
	e2 := newGatewayEnv(t, newFakeClock())
	enMis2 := e2.enroll("astrophage", cMis, "")
	cAltSTT := unifiedCard("host-alt-stt", []string{"custom-audio"}, []string{"transcriptions"})
	enAlt := e2.enroll("zzz-alt-stt", cAltSTT, "")
	var mis415Hits atomic.Int32
	serveFakeAgent(t, e2.connectCard("astrophage", enMis2.token, true, &cMis), func(proto.Frame) (int, map[string]string, [][]byte) {
		mis415Hits.Add(1)
		return http.StatusUnsupportedMediaType, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"error":{"message":"Unsupported Media Type. POST requests must use 'application/json'"}}`)}
	})
	serveFakeAgent(t, e2.connectCard("zzz-alt-stt", enAlt.token, true, &cAltSTT), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"text":"fallback transcription ok"}`)}
	})
	key2 := issueConsumerKey(t, e2)
	for i := range 4 {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", bytes.NewReader(mbody))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key2)
		r.Header.Set("Content-Type", mct)
		got := e2.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "zzz-alt-stt" {
			t.Fatalf("415 failover %d: got %d box=%q body=%s", i, got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}
	if mis415Hits.Load() > 1 {
		t.Fatalf("astrophage received %d 415 transcription hits during cooldown, want <= 1", mis415Hits.Load())
	}
}

func TestLMStudioCapsStrippedAndUnsupportedCap503(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock())

	cLMS := unifiedCard("host-lms", []string{"gemma-4-e4b-it"}, []string{"chat", "images", "speech", "transcriptions", "videos"})
	cLMS.Engine = proto.EngineInfo{Name: "LM Studio"}
	enLMS := e.enroll("astrophage", cLMS, "")
	serveFakeAgent(t, e.connectCard("astrophage", enLMS.token, true, &cLMS), func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}]}`)}
	})

	// 1. /api/boxes/astrophage exposes only chat (no fake images/speech/transcriptions/videos).
	var card struct {
		Capabilities []string `json:"capabilities"`
	}
	e.do("GET", "/api/boxes/astrophage", nil).want(t, 200).decode(t, &card)
	if len(card.Capabilities) != 1 || card.Capabilities[0] != proto.CapChat {
		t.Fatalf("LM Studio public card capabilities = %v, want [chat]", card.Capabilities)
	}

	// 2. Unified transcriptions skips LM Studio completely (503, no 415 hit).
	key := issueConsumerKey(t, e)
	mct, mbody := multipartUpload(t, "auto")
	trReq := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", bytes.NewReader(mbody))
	trReq.Host = "gateway.communitytokens.org"
	trReq.Header.Set("Authorization", "Bearer "+key)
	trReq.Header.Set("Content-Type", mct)
	e.serve(trReq).want(t, http.StatusServiceUnavailable)

	// 3. Chat on the same LM Studio box still works cleanly.
	chatReq := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"auto","messages":[{"role":"user","content":"hi"}]}`))
	chatReq.Host = "gateway.communitytokens.org"
	chatReq.Header.Set("Authorization", "Bearer "+key)
	chatReq.Header.Set("Content-Type", "application/json")
	if got := e.serve(chatReq); got.status != 200 || got.hdr.Get("X-CT-Box") != "astrophage" {
		t.Fatalf("chat on LM Studio box = %d box=%q body=%s", got.status, got.hdr.Get("X-CT-Box"), got.body)
	}

	// 4. If a non-LM-Studio sole candidate rejects a media endpoint with 415, return a clean 503
	// instead of bubbling raw engine 415 text to Messenger.
	cOther := unifiedCard("host-other", []string{"generic-llm"}, []string{"chat", "transcriptions"})
	cOther.Engine = proto.EngineInfo{Name: "OpenAI-compatible server"}
	enOther := e.enroll("otherbox", cOther, "")
	serveFakeAgent(t, e.connectCard("otherbox", enOther.token, true, &cOther), func(proto.Frame) (int, map[string]string, [][]byte) {
		return http.StatusUnsupportedMediaType, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"error":{"message":"Unsupported Media Type. POST requests must use 'application/json'"}}`)}
	})
	trReq2 := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", bytes.NewReader(mbody))
	trReq2.Host = "gateway.communitytokens.org"
	trReq2.Header.Set("Authorization", "Bearer "+key)
	trReq2.Header.Set("Content-Type", mct)
	got := e.serve(trReq2)
	if got.status != http.StatusServiceUnavailable || !strings.Contains(string(got.body), "no online box currently supports transcriptions") {
		t.Fatalf("sole 415 candidate = %d body=%s, want 503 clean unsupported-cap message", got.status, got.body)
	}
}

// TestAutoSpeech400OnUnmatchedModelQueuesOnBusyTTS: when real TTS boxes are busy and an unmatched
// chat box claiming speech returns 400 ("not a text-to-speech model"), auto speech queues on the
// busy TTS box instead of bubbling 400, and cools down (chatbox, speech) afterward.
func TestAutoSpeech400OnUnmatchedModelQueuesOnBusyTTS(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock())

	cTTS := unifiedCard("host-tts", []string{"kokoro"}, []string{"speech"}, func(c *proto.Card) {
		c.Slots = 1
	})
	cChatMis := unifiedCard("host-mis", []string{"Qwen4-35B-A3B-oQ3e-mtp"}, []string{"chat", "speech"})
	enTTS := e.enroll("apr", cTTS, "")
	enMis := e.enroll("xenonite", cChatMis, "")

	release := make(chan struct{})
	firstIn := make(chan struct{})
	var ttsCalls atomic.Int32
	serveFakeAgent(t, e.connectCard("apr", enTTS.token, true, &cTTS), func(proto.Frame) (int, map[string]string, [][]byte) {
		if ttsCalls.Add(1) == 1 {
			close(firstIn)
			<-release
		}
		return 200, map[string]string{"Content-Type": "audio/mpeg"}, [][]byte{[]byte("ID3ok")}
	})
	var misHits atomic.Int32
	serveFakeAgent(t, e.connectCard("xenonite", enMis.token, true, &cChatMis), func(proto.Frame) (int, map[string]string, [][]byte) {
		misHits.Add(1)
		return http.StatusBadRequest, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"error":{"message":"Model 'Qwen4-35B-A3B-oQ3e-mtp' is not a text-to-speech model"}}`)}
	})

	key := issueConsumerKey(t, e)
	sendSpeech := func() apiResp {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/speech",
			strings.NewReader(`{"model":"auto","input":"hello","voice":"af_bella","response_format":"mp3"}`))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		return e.serve(r)
	}

	// Occupy apr's single slot with call 1, then send call 2 while apr is busy.
	ch1 := make(chan apiResp, 1)
	go func() { ch1 <- sendSpeech() }()
	<-firstIn

	ch2 := make(chan apiResp, 1)
	go func() { ch2 <- sendSpeech() }()
	waitFor(t, "xenonite 400 attempt", func() bool { return misHits.Load() == 1 })
	close(release)

	r1, r2 := <-ch1, <-ch2
	if r1.status != 200 || r1.hdr.Get("X-CT-Box") != "apr" {
		t.Fatalf("call 1: %d box=%q body=%s", r1.status, r1.hdr.Get("X-CT-Box"), r1.body)
	}
	if r2.status != 200 || r2.hdr.Get("X-CT-Box") != "apr" {
		t.Fatalf("call 2 while apr busy: %d box=%q body=%s, want queued 200 on apr", r2.status, r2.hdr.Get("X-CT-Box"), r2.body)
	}
	if !e.gw.replicaHealth.inCooldown("xenonite", "Qwen4-35B-A3B-oQ3e-mtp", proto.CapSpeech, false, e.gw.proxy.now()) {
		t.Fatalf("expected xenonite speech to be cooled down after 400 superseded by apr 200")
	}
}
