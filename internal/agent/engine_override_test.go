package agent

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// closedEngineURL is a loopback address with nothing behind it.
func closedEngineURL(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := "http://" + l.Addr().String()
	_ = l.Close()
	return u
}

func rawConfig(t *testing.T, env Env) []byte {
	t.Helper()
	b, err := os.ReadFile(env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRunEngineOverride: run --engine serves from the address it names for this run only, as a
// port or a loopback URL, and leaves config.json as it was. The engine's models are read again at
// that address, and the hello's card names it.
func TestRunEngineOverride(t *testing.T) {
	eng := newStubEngine(t)
	u, err := url.Parse(eng.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{u.Port(), ":" + u.Port(), eng.srv.URL, eng.srv.URL + "/"} {
		t.Run(override, func(t *testing.T) {
			gw := newFakeGateway(t)
			env, out := newTestEnv(t, override)
			saved := closedEngineURL(t) // the port the engine had when the box was enrolled
			saveTestConfig(t, env, gw.srv.URL, saved, "qwen4:35b-a3b")
			before := rawConfig(t, env)
			stop := startRun(t, env)
			c := gw.next(t)
			if got := c.hello.Card.Engine.BaseURL; got != eng.srv.URL {
				t.Fatalf("hello names engine %q, want %q", got, eng.srv.URL)
			}
			if ms := c.hello.Card.Models; len(ms) != 1 || ms[0].Name != "qwen4:35b-a3b" {
				t.Fatalf("hello models %+v", ms)
			}
			if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", false)); a.head.Status != 200 {
				t.Fatalf("chat: %+v", a.head)
			}
			waitOut(t, out, "engine: "+eng.srv.URL+" from --engine, for this run; "+env.ConfigPath+" keeps "+saved+"\n")
			if err := stop(); err != nil {
				t.Fatalf("run: %v", err)
			}
			if after := rawConfig(t, env); !bytes.Equal(after, before) {
				t.Fatalf("run --engine changed config.json:\n%s", after)
			}
		})
	}
}

// TestRunEngineOverrideRefused: an --engine address off loopback, a host name, or a port out of
// range stops run before it reaches the engine or the gateway, as enroll and configure refuse
// them. An address with no engine behind it, or one whose engine lacks every shared model, stops
// run with a reason that names --engine and the saved address.
func TestRunEngineOverrideRefused(t *testing.T) {
	gw := newFakeGateway(t)
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"some-other-model","object":"model","owned_by":"llamacpp"}]}`)
	}))
	t.Cleanup(other.Close)
	eng := newStubEngine(t)
	closed := closedEngineURL(t)
	for _, tc := range []struct {
		override string
		want     []string
	}{
		{"http://192.0.2.10:11434", []string{"127.0.0.1"}},
		{"http://localhost:11434", []string{"127.0.0.1"}},
		{"http://example.com:11434", []string{"127.0.0.1"}},
		{"70000", []string{"engine port \"70000\" must be between 1 and 65535"}},
		{closed, []string{"--engine " + closed, "no engine answers at " + closed, eng.srv.URL}},
		{other.URL, []string{"--engine " + other.URL, "has none of the shared models (qwen4:35b-a3b)",
			"some-other-model", "saved engine address is " + eng.srv.URL}},
	} {
		t.Run(tc.override, func(t *testing.T) {
			env, _ := newTestEnv(t, tc.override)
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
			before := rawConfig(t, env)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := Run(ctx, env)
			if err == nil {
				t.Fatal("run started")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if after := rawConfig(t, env); !bytes.Equal(after, before) {
				t.Fatalf("config.json changed:\n%s", after)
			}
		})
	}
	if n := gw.dials.Load(); n != 0 {
		t.Fatalf("run dialled the gateway %d times", n)
	}
	if eng.count("GET /v1/models")+eng.count("GET /api/tags") != 0 {
		t.Fatalf("run read the saved engine in place of --engine: %v", eng.hitList())
	}
	if otherHits.Load() == 0 {
		t.Fatal("run did not read the engine at --engine")
	}
}

// TestEngineOverrideKeptOnReload: when the gateway refuses the box token and the configuration
// holds a new one for the same models, run keeps serving from the --engine address. The saved
// address in the file does not take its place.
func TestEngineOverrideKeptOnReload(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	env.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	saved := closedEngineURL(t)
	saveTestConfig(t, env, gw.srv.URL, saved, "qwen4:35b-a3b")
	startRun(t, env)
	c1 := gw.next(t)
	cfg := loadTestConfig(t, env)
	cfg.Token = "ctt_new" // what enroll saves after Confirm
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}
	gw.revoked.Store("Bearer ctt_test", true)
	_ = c1.ws.CloseNow()
	c2 := gw.next(t)
	if got := c2.hello.Card.Engine.BaseURL; got != eng.srv.URL {
		t.Fatalf("hello after the new token names engine %q, want %q", got, eng.srv.URL)
	}
	if a := c2.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat after the new token: %+v", a.head)
	}
	waitOut(t, out, env.ConfigPath+" has a new box token; connecting with it\n")
	if strings.Contains(out.String(), "reading the engine again") {
		t.Fatalf("run read the engine at the saved address:\n%s", out)
	}
}
