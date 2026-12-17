package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent/event"
)

// TestEnrollNoSaveTokenJSON: with --json, enroll --no-save-token puts the new box token in the
// enrolled line's box_token, and the human lines, which a supervisor may log, leave it out.
func TestEnrollNoSaveTokenJSON(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	env.NoSaveToken = true
	buf := withEvents(&env)
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	enrolled := ofType(t, buf, "enrolled")
	if len(enrolled) != 1 {
		t.Fatalf("%d enrolled lines, want 1", len(enrolled))
	}
	token := str(enrolled[0]["box_token"])
	if !strings.HasPrefix(token, "ctt_") {
		t.Fatalf("enrolled box_token %q", token)
	}
	if strings.Contains(out.String(), token) || len(tokenLines(out.String())) != 0 {
		t.Fatalf("the human lines hold the box token:\n%s", out)
	}
	if raw := readRaw(t, env.ConfigPath); bytes.Contains(raw, []byte(token)) {
		t.Fatalf("config.json holds the box token:\n%s", raw)
	}
}

// TestEnrollSavedTokenJSON: without --no-save-token the enrolled line carries no box_token.
func TestEnrollSavedTokenJSON(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	buf := withEvents(&env)
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	enrolled := ofType(t, buf, "enrolled")
	if len(enrolled) != 1 {
		t.Fatalf("%d enrolled lines, want 1", len(enrolled))
	}
	if _, ok := enrolled[0]["box_token"]; ok {
		t.Fatalf("enrolled line carries a box_token: %v", enrolled[0])
	}
}

// TestStatusJSONTokenSource: status --json names where run gets the box token.
func TestStatusJSONTokenSource(t *testing.T) {
	eng := newStubEngine(t)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "offline"})
	}))
	t.Cleanup(gwSrv.Close)
	for _, tc := range []struct {
		cfg  Config
		want string
	}{
		{Config{TokenFromSupervisor: true}, event.BoxTokenSupervisor},
		{Config{Token: "ctt_saved"}, event.BoxTokenSaved},
		{Config{}, event.BoxTokenMissing},
	} {
		t.Run(tc.want, func(t *testing.T) {
			env, _ := newTestEnv(t, "")
			buf := withEvents(&env)
			cfg := tc.cfg
			cfg.Server, cfg.Box, cfg.Models, cfg.EngineBaseURL = gwSrv.URL, "sevslaptop", []string{"qwen4:35b-a3b"}, eng.srv.URL
			if err := SaveConfig(env.ConfigPath, cfg); err != nil {
				t.Fatal(err)
			}
			if err := Status(context.Background(), env); err != nil {
				t.Fatal(err)
			}
			st := ofType(t, buf, "status")
			if len(st) != 1 || st[0]["box_token_source"] != tc.want {
				t.Fatalf("status lines %v, want box_token_source %q", st, tc.want)
			}
			if strings.Contains(buf.String(), "ctt_saved") {
				t.Error("status --json printed the token")
			}
		})
	}
}
