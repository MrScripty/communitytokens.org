package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestProducerToolControls verifies ct-agent refuses tool-calling fields locally by default,
// allows client-side tools only when the producer opts in (--allow-tools), and always refuses
// vendor server-side integration keys (integrations, mcp_servers) locally.
func TestProducerToolControls(t *testing.T) {
	t.Run("default_off", func(t *testing.T) {
		eng, gw := newStubEngine(t), newFakeGateway(t)
		env, out := newTestEnv(t, "")
		saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
		startRun(t, env)
		c := gw.next(t)
		if c.hello.Card.AllowTools {
			t.Fatal("default Card.AllowTools should be false")
		}
		waitOut(t, out, "tool calls: disabled (pass --allow-tools to enable)")

		before := len(eng.hitList())
		for i, extra := range []string{
			`"tools":[{"type":"function","function":{"name":"weather"}}]`,
			`"Tools":[{"type":"function","function":{"name":"weather"}}]`,
			`"tool\u017f":[]`,
			`"tool_choice":"auto"`,
			`"functions":[{"name":"weather"}]`,
			`"function_call":"auto"`,
			`"integrations":[{"type":"ephemeral_mcp"}]`,
			`"mcp_servers":[{"url":"http://127.0.0.1:9999"}]`,
			`"tools":[{"type":"function","function":{"name":"weather"}}],"tools":null`,
		} {
			body := `{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"hi"}],` + extra + `}`
			a := c.do(uint64(i+1), http.MethodPost, "/v1/chat/completions", body)
			if a.head.Status != http.StatusBadRequest {
				t.Errorf("%s: got status %d (%s), want 400", extra, a.head.Status, a.body())
			}
		}
		if got := eng.hitList()[before:]; len(got) != 0 {
			t.Fatalf("refused tool requests reached the engine: %v", got)
		}

		// Plain chat and "tools": null still succeed.
		a := c.do(99, http.MethodPost, "/v1/chat/completions", `{"model":"qwen4:35b-a3b","stream":false,"messages":[{"role":"user","content":"hi"}],"tools":null}`)
		if a.head.Status != http.StatusOK {
			t.Fatalf("plain chat with tools:null failed: %d %s", a.head.Status, a.body())
		}
	})

	t.Run("opt_in_allow_tools", func(t *testing.T) {
		eng, gw := newStubEngine(t), newFakeGateway(t)
		env, out := newTestEnv(t, "")
		env.AllowTools = true
		env.AllowToolsSet = true
		saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
		startRun(t, env)
		c := gw.next(t)
		if !c.hello.Card.AllowTools {
			t.Fatal("opted-in Card.AllowTools should be true")
		}
		waitOut(t, out, "tool calls: enabled (--allow-tools)")

		// Standard client-side tools pass through.
		a := c.do(1, http.MethodPost, "/v1/chat/completions", `{"model":"qwen4:35b-a3b","stream":false,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`)
		if a.head.Status != http.StatusOK {
			t.Fatalf("client-side tools should succeed when opted in: %d %s", a.head.Status, a.body())
		}

		// Vendor server-side integration keys remain blocked even when --allow-tools is set,
		// including duplicate-key attempts and alongside valid tools.
		for i, extra := range []string{
			`"integrations":[]`,
			`"mcp_servers":[]`,
			`"MCP_SERVERS":[]`,
			`"tools":[{"type":"function","function":{"name":"w"}}],"integrations":[]`,
			`"integrations":[{"type":"ephemeral_mcp"}],"integrations":null`,
		} {
			body := `{"model":"qwen4:35b-a3b","messages":[{"role":"user","content":"hi"}],` + extra + `}`
			r := c.do(uint64(i+10), http.MethodPost, "/v1/chat/completions", body)
			if r.head.Status != http.StatusBadRequest || !strings.Contains(r.body(), "not permitted") {
				t.Errorf("%s: got %d %s, want 400 not permitted", extra, r.head.Status, r.body())
			}
		}
	})
}

// TestProducerEndpointAllowlist verifies --allow-endpoints restricts both the advertised
// Card.Capabilities and the local relay inside ct-agent.
func TestProducerEndpointAllowlist(t *testing.T) {
	var imgHits int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"multi-model","object":"model"}]}`)
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	})
	mux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		imgHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":1,"data":[{"b64_json":"AA=="}]}`)
	})
	eng := httptest.NewServer(mux)
	defer eng.Close()

	gw := newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.AllowEndpoints = []string{proto.CapChat}
	env.AllowEndpointsSet = true
	saveTestConfig(t, env, gw.srv.URL, eng.URL, "multi-model")
	startRun(t, env)
	c := gw.next(t)

	if !slices.Equal(c.hello.Card.Capabilities, []string{proto.CapChat}) {
		t.Fatalf("card capabilities %v, want [chat]", c.hello.Card.Capabilities)
	}
	waitOut(t, out, "allowed endpoints: chat")

	// Chat works; images is refused locally with 404 and never reaches the engine.
	a := c.do(1, http.MethodPost, "/v1/chat/completions", `{"model":"multi-model","messages":[{"role":"user","content":"hi"}]}`)
	if a.head.Status != http.StatusOK {
		t.Fatalf("allowed chat failed: %d %s", a.head.Status, a.body())
	}
	b := c.do(2, http.MethodPost, "/v1/images/generations", `{"model":"multi-model","prompt":"sunset"}`)
	if b.head.Status != http.StatusNotFound || imgHits != 0 {
		t.Fatalf("disabled images: status %d body %s imgHits %d, want 404 and 0 hits", b.head.Status, b.body(), imgHits)
	}
}

func TestFilterCapabilitiesEmptyProbed(t *testing.T) {
	if got := filterCapabilities(nil, []string{proto.CapChat, proto.CapImages}); len(got) != 0 {
		t.Fatalf("filterCapabilities(nil, allow) = %v, want empty", got)
	}
}
