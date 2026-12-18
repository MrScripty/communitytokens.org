package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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
		if got := withoutLoadedReads(eng.hitList()[before:]); len(got) != 0 {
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

// TestEnrollKeepsProducerControls: a re-enrollment keeps each producer control saved in
// config.json unless this command passed that control's flag, and the card sent at enrollment
// carries the values kept. A computer with no configuration takes the flags as given.
func TestEnrollKeepsProducerControls(t *testing.T) {
	saved := Config{Box: "sevslaptop", Token: "ctt_test", Models: []string{"qwen4:35b-a3b"},
		AllowTools: true, AllowEndpoints: []string{proto.CapImages}, VouchedOnly: true}
	for _, tc := range []struct {
		name     string
		saved    bool
		flags    func(*Env)
		want     Config // its AllowTools, AllowEndpoints and VouchedOnly
		wantCaps []string
	}{
		{"saved controls kept without flags", true, func(*Env) {},
			Config{AllowTools: true, AllowEndpoints: []string{proto.CapImages}, VouchedOnly: true}, nil},
		{"--vouched-only=false", true, func(e *Env) { e.VouchedOnly, e.VouchedOnlySet = false, true },
			Config{AllowTools: true, AllowEndpoints: []string{proto.CapImages}}, nil},
		{"--allow-tools=false", true, func(e *Env) { e.AllowTools, e.AllowToolsSet = false, true },
			Config{AllowEndpoints: []string{proto.CapImages}, VouchedOnly: true}, nil},
		{"--allow-endpoints all", true, func(e *Env) { e.AllowEndpoints, e.AllowEndpointsSet = nil, true },
			Config{AllowTools: true, VouchedOnly: true}, []string{proto.CapChat}},
		{"fresh computer with flags", false, func(e *Env) {
			e.VouchedOnly, e.VouchedOnlySet = true, true
			e.AllowTools, e.AllowToolsSet = true, true
			e.AllowEndpoints, e.AllowEndpointsSet = []string{proto.CapImages}, true
		}, Config{AllowTools: true, AllowEndpoints: []string{proto.CapImages}, VouchedOnly: true}, nil},
		{"fresh computer without flags", false, func(*Env) {}, Config{}, []string{proto.CapChat}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newStubEngine(t)
			var card proto.Card
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/enroll/redeem":
					var req struct{ Card proto.Card }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					card = req.Card
					_, _ = io.WriteString(w, `{"redeem_secret":"sec","confirm_code":"123456"}`)
				case "/api/enroll/token":
					_, _ = io.WriteString(w, `{"box":"sevslaptop","token":"ctt_new"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(gw.Close)
			env, _ := newTestEnv(t, eng.srv.URL)
			if tc.saved {
				c := saved
				c.Server, c.EngineBaseURL = gw.URL, eng.srv.URL
				if err := SaveConfig(env.ConfigPath, c); err != nil {
					t.Fatal(err)
				}
			}
			tc.flags(&env)
			if err := Enroll(context.Background(), env, "CODE123", gw.URL, "qwen4:35b-a3b"); err != nil {
				t.Fatalf("Enroll: %v", err)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AllowTools != tc.want.AllowTools || !slices.Equal(cfg.AllowEndpoints, tc.want.AllowEndpoints) ||
				cfg.VouchedOnly != tc.want.VouchedOnly {
				t.Errorf("saved allow_tools %v, allow_endpoints %v, vouched_only %v; want %v, %v, %v",
					cfg.AllowTools, cfg.AllowEndpoints, cfg.VouchedOnly,
					tc.want.AllowTools, tc.want.AllowEndpoints, tc.want.VouchedOnly)
			}
			if card.AllowTools != tc.want.AllowTools || card.VouchedOnly != tc.want.VouchedOnly ||
				!slices.Equal(card.Capabilities, tc.wantCaps) {
				t.Errorf("card allow_tools %v, vouched_only %v, capabilities %v; want %v, %v, %v",
					card.AllowTools, card.VouchedOnly, card.Capabilities,
					tc.want.AllowTools, tc.want.VouchedOnly, tc.wantCaps)
			}
		})
	}
}

// TestEnrollRefusesUnreadableConfig: a config.json that exists but cannot be read stops enroll
// before it redeems the code, so a typo in a hand-edited file leaves the file as it is and cannot
// reset vouched_only to the flags' default.
func TestEnrollRefusesUnreadableConfig(t *testing.T) {
	eng := newStubEngine(t)
	var redeemed atomic.Bool
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/enroll/redeem" {
			redeemed.Store(true)
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(gw.Close)
	env, _ := newTestEnv(t, eng.srv.URL)
	broken := []byte(`{"server":"` + gw.URL + `","box":"sevslaptop","token":"ctt_test","vouched_only":true,}`)
	if err := os.MkdirAll(filepath.Dir(env.ConfigPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.ConfigPath, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	err := Enroll(context.Background(), env, "CODE123", gw.URL, "qwen4:35b-a3b")
	if err == nil || !strings.Contains(err.Error(), env.ConfigPath) {
		t.Fatalf("Enroll with an unreadable config.json: got %v, want an error naming %s", err, env.ConfigPath)
	}
	if redeemed.Load() {
		t.Error("Enroll redeemed the code although config.json could not be read")
	}
	if got, rerr := os.ReadFile(env.ConfigPath); rerr != nil || string(got) != string(broken) {
		t.Errorf("config.json changed: %q, %v", got, rerr)
	}
}

// TestVouchedOnlyAccessLines: run and status say what a vouched-only box takes: vouched keys and
// the keys of box owners.
func TestVouchedOnlyAccessLines(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.VouchedOnly, env.VouchedOnlySet = true, true
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
	startRun(t, env)
	if c := gw.next(t); !c.hello.Card.VouchedOnly {
		t.Fatal("Card.VouchedOnly should be true")
	}
	waitOut(t, out, "access: vouched keys and box owners only (--vouched-only)")

	senv, sout := newTestEnv(t, "")
	if err := SaveConfig(senv.ConfigPath, Config{Server: "http://127.0.0.1:1", Box: "sevslaptop", Token: "ctt_test",
		Models: []string{"qwen4:35b-a3b"}, EngineBaseURL: eng.srv.URL, VouchedOnly: true}); err != nil {
		t.Fatal(err)
	}
	if err := Status(context.Background(), senv); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sout.String(), "Access: vouched keys and box owners only\n") {
		t.Fatalf("status output lacks the access line:\n%s", sout)
	}
}

func TestFilterCapabilitiesEmptyProbed(t *testing.T) {
	if got := filterCapabilities(nil, []string{proto.CapChat, proto.CapImages}); len(got) != 0 {
		t.Fatalf("filterCapabilities(nil, allow) = %v, want empty", got)
	}
}
