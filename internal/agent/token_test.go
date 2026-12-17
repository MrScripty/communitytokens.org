package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// saveSupervisedConfig saves a configuration that holds no box token, as enroll --no-save-token
// writes it.
func saveSupervisedConfig(t *testing.T, env Env, server, engineURL string, models ...string) {
	t.Helper()
	if err := SaveConfig(env.ConfigPath, Config{Server: server, Box: "sevslaptop", TokenFromSupervisor: true,
		Models: models, EngineBaseURL: engineURL}); err != nil {
		t.Fatal(err)
	}
}

func readRaw(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary configuration
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// tokenLines returns the lines of out that carry the box token for a supervisor.
func tokenLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, TokenLinePrefix) {
			lines = append(lines, l)
		}
	}
	return lines
}

// TestEnrollNoSaveToken: enroll --no-save-token saves the configuration without the box token,
// marks it as supplied by the supervisor, and prints the token once on its own line, which starts
// with TokenLinePrefix. Enrolling again with the token from the supervisor sends it as the proof
// of possession and still keeps it out of the file.
func TestEnrollNoSaveToken(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	env.NoSaveToken = true
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	lines := tokenLines(out.String())
	if len(lines) != 1 {
		t.Fatalf("%d token lines, want 1:\n%s", len(lines), out)
	}
	token := strings.TrimPrefix(lines[0], TokenLinePrefix)
	if !strings.HasPrefix(token, "ctt_") || strings.ContainsAny(token, " \t\r") {
		t.Fatalf("token line %q", lines[0])
	}
	if n := strings.Count(out.String(), token); n != 1 {
		t.Fatalf("the token appears %d times in the output, want once", n)
	}
	raw := readRaw(t, env.ConfigPath)
	if bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte(`"token"`)) {
		t.Fatalf("config.json holds the box token:\n%s", raw)
	}
	cfg := loadTestConfig(t, env)
	if cfg.Token != "" || !cfg.TokenFromSupervisor || cfg.Box != "sevslaptop" || cfg.EngineBaseURL != eng.srv.URL {
		t.Fatalf("config %+v", cfg)
	}
	for _, line := range []string{
		"Saved the configuration in " + env.ConfigPath + " without the box token\n",
		"Serve it with: ct-agent run --token-stdin, with the box token on standard input\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("output lacks %q:\n%s", line, out)
		}
	}

	// Again from the same computer: the supervisor supplies the token, which proves the name.
	out = &syncBuf{}
	env.Out = out
	env.Token = token
	s = gw.start(t, "sevslaptop")
	errc = enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	c := gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("re-enroll: %v\n%s", err, out)
	}
	if got := string(gw.lastRedeem(t)["box_token"]); got != `"`+token+`"` {
		t.Fatalf("redeem box_token %s", got)
	}
	if c["owner_key_kept"] != true {
		t.Fatalf("confirm %+v", c)
	}
	lines = tokenLines(out.String())
	if len(lines) != 1 || strings.TrimPrefix(lines[0], TokenLinePrefix) == token {
		t.Fatalf("token lines after re-enrolling %q", lines)
	}
	if strings.Contains(out.String(), token) {
		t.Fatal("the old token, from the supervisor, was printed")
	}
	if raw := readRaw(t, env.ConfigPath); bytes.Contains(raw, []byte("ctt_")) {
		t.Fatalf("config.json holds a box token:\n%s", raw)
	}
}

// TestEnrollSavedTokenUnchanged: without --no-save-token, enroll saves the token as before and
// prints no token line.
func TestEnrollSavedTokenUnchanged(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	cfg := loadTestConfig(t, env)
	if !strings.HasPrefix(cfg.Token, "ctt_") || cfg.TokenFromSupervisor {
		t.Fatalf("config %+v", cfg)
	}
	if l := tokenLines(out.String()); len(l) != 0 || strings.Contains(out.String(), cfg.Token) {
		t.Fatalf("a saved token was printed:\n%s", out)
	}
}

// TestRunTokenFromSupervisor: run connects with the token the supervisor supplied, in place of
// the one saved in the file when there is one. It leaves config.json as it was and prints no token.
func TestRunTokenFromSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		saved bool // the file holds a token of its own
	}{
		{"no token in the file", false},
		{"overrides the saved token", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			if tc.saved {
				saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
			} else {
				saveSupervisedConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b")
			}
			before := readRaw(t, env.ConfigPath)
			env.Token = "ctt_fromsupervisor"
			stop := startRun(t, env)
			c := gw.next(t)
			select {
			case a := <-gw.auth:
				if a != "Bearer ctt_fromsupervisor" {
					t.Fatalf("authorization %q", a)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no dial")
			}
			if a := c.do(1, "GET", "/v1/models", ""); a.head.Status != 200 {
				t.Fatalf("model list: %+v", a.head)
			}
			waitOut(t, out, "box token: supplied by the supervisor, not saved")
			if err := stop(); err != nil {
				t.Fatalf("run: %v", err)
			}
			if after := readRaw(t, env.ConfigPath); !bytes.Equal(after, before) {
				t.Fatalf("run changed config.json:\n%s", after)
			}
			if strings.Contains(out.String(), "ctt_fromsupervisor") {
				t.Fatalf("the token was printed:\n%s", out)
			}
		})
	}
}

// TestRunNeedsToken: with no token in the file and none from the supervisor, run says how to
// supply one before it reaches the engine or the gateway.
func TestRunNeedsToken(t *testing.T) {
	for _, tc := range []struct {
		name       string
		supervised bool
		want       []string
	}{
		{"enrolled with --no-save-token", true,
			[]string{"holds no box token", "--no-save-token", "--token-stdin", "--token-fd N"}},
		{"token missing", false,
			[]string{"holds no box token", "--token-stdin", "--token-fd N", "enroll again"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			eng := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
			t.Cleanup(eng.Close)
			env, _ := newTestEnv(t, "")
			if err := SaveConfig(env.ConfigPath, Config{Server: "http://127.0.0.1:1", Box: "sevslaptop",
				TokenFromSupervisor: tc.supervised, Models: []string{"m"}, EngineBaseURL: eng.URL}); err != nil {
				t.Fatal(err)
			}
			err := Run(context.Background(), env)
			if err == nil {
				t.Fatal("run started without a token")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("run reached the engine %d times", n)
			}
		})
	}
}

// TestSupervisedTokenRefused: when the gateway refuses the token the supervisor supplied, run ends
// and says to restart it with a new token. It does not take a token from the file in its place.
func TestSupervisedTokenRefused(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b") // the file's token works
	env.Token = "ctt_refused"
	gw.revoked.Store("Bearer ctt_refused", true)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errc := make(chan error, 1)
	go func() { errc <- Run(ctx, env) }()
	var err error
	select {
	case err = <-errc:
	case <-time.After(10 * time.Second):
		t.Fatal("run kept going")
	}
	if err == nil || !strings.Contains(err.Error(), "refused the box token from the supervisor") ||
		!strings.Contains(err.Error(), "restart ct-agent run with the new token") {
		t.Fatalf("run ended with %v", err)
	}
	if n := gw.dials.Load(); n != 1 {
		t.Fatalf("%d dials, want 1", n)
	}
	if strings.Contains(out.String(), "ctt_refused") || strings.Contains(err.Error(), "ctt_refused") {
		t.Fatal("the token was printed")
	}
}

// TestStatusTokenSource: status says where run's box token comes from, and never prints it.
func TestStatusTokenSource(t *testing.T) {
	eng := newStubEngine(t)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "offline"})
	}))
	t.Cleanup(gwSrv.Close)
	for _, tc := range []struct {
		name string
		cfg  Config
		want string
	}{
		{"supervisor", Config{TokenFromSupervisor: true}, "Box token: supplied by the supervisor to ct-agent run (--token-stdin or --token-fd); not saved\n"},
		{"saved", Config{Token: "ctt_saved"}, "Box token: saved in the configuration\n"},
		{"missing", Config{}, "Box token: missing; enroll again or supply it with --token-stdin or --token-fd\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, out := newTestEnv(t, "")
			cfg := tc.cfg
			cfg.Server, cfg.Box, cfg.Models, cfg.EngineBaseURL = gwSrv.URL, "sevslaptop", []string{"qwen4:35b-a3b"}, eng.srv.URL
			if err := SaveConfig(env.ConfigPath, cfg); err != nil {
				t.Fatal(err)
			}
			if err := Status(context.Background(), env); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Errorf("status lacks %q:\n%s", tc.want, out)
			}
			if strings.Contains(out.String(), "ctt_saved") {
				t.Error("status printed the token")
			}
		})
	}
}

// TestConfigureWithoutSavedToken: configure works on a configuration enrolled with
// --no-save-token and keeps the token out of it.
func TestConfigureWithoutSavedToken(t *testing.T) {
	eng := newStubEngine(t)
	env, _ := newTestEnv(t, eng.srv.URL)
	saveSupervisedConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:11434", "qwen4:35b-a3b")
	if err := Configure(context.Background(), env, "qwen2.5:0.5b"); err != nil {
		t.Fatal(err)
	}
	cfg := loadTestConfig(t, env)
	if cfg.Token != "" || !cfg.TokenFromSupervisor || cfg.EngineBaseURL != eng.srv.URL ||
		len(cfg.Models) != 1 || cfg.Models[0] != "qwen2.5:0.5b" {
		t.Fatalf("config %+v", cfg)
	}
	// A configuration with neither a token nor the supervisor mark is still refused.
	if err := SaveConfig(env.ConfigPath, Config{Server: "https://communitytokens.org", Box: "sevslaptop",
		Models: []string{"qwen4:35b-a3b"}, EngineBaseURL: eng.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if err := Configure(context.Background(), env, "qwen2.5:0.5b"); err == nil || !strings.Contains(err.Error(), "enroll again") {
		t.Fatalf("configure without a token: %v", err)
	}
}
