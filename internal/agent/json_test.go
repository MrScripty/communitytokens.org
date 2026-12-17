package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent/event"
	"github.com/past5/communitytokens.org/internal/proto"
)

// withEvents makes env write JSON lines to the returned buffer, as --json and --events json do.
func withEvents(env *Env) *syncBuf {
	buf := &syncBuf{}
	env.Events = event.NewWriter(buf, nil)
	return buf
}

// lines decodes every JSON line in buf.
func lines(t *testing.T, buf *syncBuf) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not a JSON line: %q", l)
		}
		out = append(out, m)
	}
	return out
}

// ofType returns the lines of type typ.
func ofType(t *testing.T, buf *syncBuf, typ string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, m := range lines(t, buf) {
		if m["type"] == typ {
			out = append(out, m)
		}
	}
	return out
}

// waitType waits for the n-th line of type typ and returns it.
func waitType(t *testing.T, buf *syncBuf, typ string, n int) map[string]any {
	t.Helper()
	var got []map[string]any
	waitFor(t, "event "+typ+" (have "+buf.String()+")", func() bool {
		got = ofType(t, buf, typ)
		return len(got) >= n
	})
	return got[n-1]
}

func types(t *testing.T, buf *syncBuf) []string {
	t.Helper()
	var out []string
	for _, m := range lines(t, buf) {
		out = append(out, str(m["type"]))
	}
	return out
}

// frontEngine stands before a stub engine: while down it closes every connection unanswered, as
// a stopped engine's port does, and while hold is set it keeps chats until release closes.
type frontEngine struct {
	srv     *httptest.Server
	down    atomic.Bool
	hold    atomic.Bool
	held    chan struct{} // one per chat held
	release chan struct{}
}

func newFrontEngine(t *testing.T, eng *stubEngine) *frontEngine {
	f := &frontEngine{held: make(chan struct{}, 16), release: make(chan struct{})}
	target, _ := url.Parse(eng.srv.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			hj, _ := w.(http.Hijacker)
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		if f.hold.Load() && r.URL.Path == "/v1/chat/completions" {
			f.held <- struct{}{}
			select {
			case <-f.release:
			case <-r.Context().Done():
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		f.srv.CloseClientConnections()
		f.srv.Close()
	})
	return f
}

func (f *frontEngine) waitHeld(t *testing.T) {
	t.Helper()
	select {
	case <-f.held:
	case <-time.After(5 * time.Second):
		t.Fatal("no chat reached the engine")
	}
}

// TestRunEvents: run --events json writes starting, engine_detected and connected; one call line
// per relayed call with its endpoint, model, status, outcome, the engine's token counts and its
// duration, and never a word of the prompt or the answer; disconnected with the reason and the
// retry delay; and on a stop, shutting_down and stopped. Human lines stay on Out.
func TestRunEvents(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	evs := withEvents(&env)
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
	stop := startRun(t, env)
	c := gw.next(t)
	waitType(t, evs, "connected", 1)
	if got := types(t, evs); !slices.Equal(got, []string{"starting", "engine_detected", "connected"}) {
		t.Fatalf("first lines %q", got)
	}
	st := ofType(t, evs, "starting")[0]
	if st["box"] != "sevslaptop" || st["server"] != gw.srv.URL || st["config"] != env.ConfigPath ||
		st["agent_version"] != Version || st["engine_url"] != eng.srv.URL || !sameList(st["models"], "qwen2.5:0.5b") {
		t.Errorf("starting %v", st)
	}
	ed := ofType(t, evs, "engine_detected")[0]
	engine, _ := ed["engine"].(map[string]any)
	if engine["name"] != "Ollama" || engine["version"] != "0.40.21" || engine["url"] != eng.srv.URL ||
		!sameList(ed["models"], "qwen2.5:0.5b") || !sameList(ed["capabilities"], "chat") || ed["recovered"] != false {
		t.Errorf("engine_detected %v", ed)
	}
	cn := ofType(t, evs, "connected")[0]
	if cn["box"] != "sevslaptop" || !strings.HasPrefix(str(cn["api"]), gw.srv.URL+"/v1") || !sameList(cn["models"], "qwen2.5:0.5b") {
		t.Errorf("connected %v", cn)
	}
	if !strings.Contains(out.String(), "connected: sevslaptop is online") {
		t.Errorf("human lines left Out:\n%s", out)
	}

	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "secret prompt words", false)); a.head.Status != 200 {
		t.Fatalf("chat: %+v", a)
	}
	call := waitType(t, evs, "call", 1)
	if call["request"] != 1.0 || call["endpoint"] != "/v1/chat/completions" || call["model"] != "qwen2.5:0.5b" ||
		call["status"] != 200.0 || call["outcome"] != "completed" || call["tokens_in"] != 7.0 || call["tokens_out"] != 3.0 {
		t.Errorf("call %v", call)
	}
	if _, ok := call["duration_ms"].(float64); !ok {
		t.Errorf("call without duration_ms: %v", call)
	}
	if a := c.do(2, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "streamed words", true)); a.head.Status != 200 {
		t.Fatalf("streamed chat: %+v", a)
	}
	if call := waitType(t, evs, "call", 2); call["tokens_in"] != 7.0 || call["tokens_out"] != 3.0 || call["outcome"] != "completed" {
		t.Errorf("streamed call %v", call)
	}
	if a := c.do(3, "POST", "/v1/chat/completions", chatJSON("llama3.2:3b", "hi", false)); a.head.Status != 400 {
		t.Fatalf("unshared: %+v", a)
	}
	ref := waitType(t, evs, "call", 3)
	if ref["outcome"] != "refused" || ref["status"] != 400.0 || ref["model"] != "llama3.2:3b" || ref["tokens_in"] != nil {
		t.Errorf("refused call %v", ref)
	}
	for _, words := range []string{"secret prompt words", "streamed words", "hello from the stub", "tok0"} {
		if strings.Contains(evs.String(), words) {
			t.Errorf("an event carries %q:\n%s", words, evs)
		}
	}

	_ = c.ws.Close(4000, "replaced by a test")
	dc := waitType(t, evs, "disconnected", 1)
	if dc["was_connected"] != true || dc["token_refused"] != false || dc["retry_in_ms"] != 1000.0 ||
		!strings.Contains(str(dc["reason"]), "replaced by a test") {
		t.Errorf("disconnected %v", dc)
	}
	gw.next(t)
	waitType(t, evs, "connected", 2)

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	all := lines(t, evs)
	sd, last := all[len(all)-2], all[len(all)-1]
	if sd["type"] != "shutting_down" || sd["mode"] != "abort" || sd["in_flight"] != 0.0 {
		t.Errorf("shutting_down %v", sd)
	}
	if last["type"] != "stopped" || last["box"] != "sevslaptop" || last["reason"] != "stopped" {
		t.Errorf("last line %v", last)
	}
}

func sameList(v any, want ...string) bool {
	l, ok := v.([]any)
	if !ok {
		return false
	}
	got := make([]string, 0, len(l))
	for _, x := range l {
		got = append(got, str(x))
	}
	return slices.Equal(got, want)
}

// str is v as a string, or "" when it is none.
func str(v any) string {
	s, _ := v.(string)
	return s
}

// TestRunEventsEngineLost: a call that finds the engine gone writes a failed call and engine_lost;
// the next call the engine answers writes engine_detected with recovered true.
func TestRunEventsEngineLost(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	front := newFrontEngine(t, eng)
	env, _ := newTestEnv(t, "")
	evs := withEvents(&env)
	saveTestConfig(t, env, gw.srv.URL, front.srv.URL, "qwen2.5:0.5b")
	startRun(t, env)
	c := gw.next(t)

	front.down.Store(true)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.last.T != "error" {
		t.Fatalf("chat with the engine down: %+v", a)
	}
	call := waitType(t, evs, "call", 1)
	if call["outcome"] != "failed" || call["error"] != "engine unavailable" || call["status"] != nil {
		t.Errorf("call %v", call)
	}
	lost := waitType(t, evs, "engine_lost", 1)
	if lost["engine_url"] != front.srv.URL || lost["reason"] == "" {
		t.Errorf("engine_lost %v", lost)
	}
	if a := c.do(2, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.last.T != "error" {
		t.Fatalf("second chat with the engine down: %+v", a)
	}
	waitType(t, evs, "call", 2)
	if n := len(ofType(t, evs, "engine_lost")); n != 1 {
		t.Errorf("%d engine_lost lines for one loss", n)
	}

	front.down.Store(false)
	if a := c.do(3, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat with the engine back: %+v", a)
	}
	back := waitType(t, evs, "engine_detected", 2)
	if back["recovered"] != true || !sameList(back["models"], "qwen2.5:0.5b") {
		t.Errorf("engine_detected %v", back)
	}
}

// TestRunEventsStartFailures: run ends with an error whose code says what failed, and an engine
// that does not answer at start writes engine_lost first.
func TestRunEventsStartFailures(t *testing.T) {
	eng := newStubEngine(t)
	closed := func() string {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		u := "http://" + l.Addr().String()
		_ = l.Close()
		return u
	}()
	for _, tc := range []struct {
		name  string
		setup func(env Env)
		code  string
		lost  bool
	}{
		{"no configuration", func(Env) {}, event.CodeNotEnrolled, false},
		{"unreadable configuration", func(env Env) {
			_ = os.MkdirAll(filepath.Dir(env.ConfigPath), 0o700)
			_ = os.WriteFile(env.ConfigPath, []byte("{"), 0o600)
		}, event.CodeConfigInvalid, false},
		{"no token", func(env Env) {
			_ = SaveConfig(env.ConfigPath, Config{Server: "http://127.0.0.1:1", Box: "sevslaptop", Models: []string{"m"},
				EngineBaseURL: eng.srv.URL})
		}, event.CodeConfigInvalid, false},
		{"engine off loopback", func(env Env) {
			saveTestConfig(t, env, "http://127.0.0.1:1", "http://192.168.1.5:11434", "qwen2.5:0.5b")
		}, event.CodeEngineAddress, false},
		{"engine not answering", func(env Env) {
			saveTestConfig(t, env, "http://127.0.0.1:1", closed, "qwen2.5:0.5b")
		}, event.CodeEngineUnavailable, true},
		{"none of the models", func(env Env) {
			saveTestConfig(t, env, "http://127.0.0.1:1", eng.srv.URL, "gone:1b")
		}, event.CodeModelUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newTestEnv(t, "")
			evs := withEvents(&env)
			tc.setup(env)
			err := Run(context.Background(), env)
			if got := ErrorCode(err); got != tc.code {
				t.Fatalf("code %q, want %q (%v)", got, tc.code, err)
			}
			if lost := len(ofType(t, evs, "engine_lost")) == 1; lost != tc.lost {
				t.Errorf("engine_lost written: %v, want %v\n%s", lost, tc.lost, evs)
			}
		})
	}
}

// TestRunEventsTokenRefused: a refused token writes disconnected with token_refused, and run ends
// with token_refused when config.json holds no new token.
func TestRunEventsTokenRefused(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, _ := newTestEnv(t, "")
	evs := withEvents(&env)
	env.Sleep = func(context.Context, time.Duration) error { return nil }
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
	gw.revoked.Store("Bearer ctt_test", true)
	err := Run(context.Background(), env)
	if ErrorCode(err) != event.CodeTokenRefused {
		t.Fatalf("code %q (%v)", ErrorCode(err), err)
	}
	if dc := ofType(t, evs, "disconnected"); len(dc) == 0 || dc[0]["token_refused"] != true || dc[0]["was_connected"] != false {
		t.Errorf("disconnected %v", dc)
	}
}

// TestDrain: when Drain closes, run stops taking calls: a new call gets 503 and never reaches the
// engine. The call in flight finishes, and run then closes the connection and returns nil.
func TestDrain(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	front := newFrontEngine(t, eng)
	env, out := newTestEnv(t, "")
	evs := withEvents(&env)
	drain := make(chan struct{})
	env.Drain = drain
	saveTestConfig(t, env, gw.srv.URL, front.srv.URL, "qwen2.5:0.5b")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- Run(ctx, env) }()
	c := gw.next(t)

	front.hold.Store(true)
	c.send(proto.Frame{T: "req", ID: 1, Method: "POST", Path: "/v1/chat/completions", Body: []byte(chatJSON("qwen2.5:0.5b", "hi", false))})
	front.waitHeld(t)
	close(drain)
	sd := waitType(t, evs, "shutting_down", 1)
	if sd["mode"] != "drain" || sd["in_flight"] != 1.0 || sd["drain_timeout_ms"] != 30000.0 {
		t.Errorf("shutting_down %v", sd)
	}
	if a := c.do(2, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "late", false)); a.head.Status != http.StatusServiceUnavailable ||
		!strings.Contains(a.body(), "box is shutting down") {
		t.Fatalf("a call during the drain: %+v %s", a.head, a.body())
	}
	select {
	case err := <-errc:
		t.Fatalf("run returned with a call in flight: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(front.release)
	if a := c.collect(1); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("the call in flight: %+v", a)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the drain")
	}
	<-c.done
	if c.ended == nil || !strings.Contains(c.ended.Error(), "ct-agent stopped") {
		t.Errorf("the connection ended with %v", c.ended)
	}
	if eng.count("POST /v1/chat/completions") != 1 {
		t.Errorf("engine hits %v", eng.hitList())
	}
	all := lines(t, evs)
	if last := all[len(all)-1]; last["type"] != "stopped" || last["reason"] != "drained" {
		t.Errorf("last line %v", last)
	}
	if !strings.Contains(out.String(), "draining: 1 call in flight finishes within 30s; new calls get 503\n") {
		t.Errorf("no human line about the drain:\n%s", out)
	}
}

// TestDrainTimeout: a call still running when the drain timeout ends is stopped, and run returns
// nil.
func TestDrainTimeout(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	evs := withEvents(&env)
	drain := make(chan struct{})
	env.Drain, env.DrainTimeout = drain, 200*time.Millisecond
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
	errc := make(chan error, 1)
	go func() { errc <- Run(context.Background(), env) }()
	c := gw.next(t)
	c.send(proto.Frame{T: "req", ID: 1, Method: "POST", Path: "/v1/chat/completions", Body: []byte(chatJSON("qwen2.5:0.5b", "stall", false))})
	eng.waitStarted(t, "stall")
	close(drain)
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the drain timeout")
	}
	eng.waitAborted(t, "stall")
	if call := waitType(t, evs, "call", 1); call["outcome"] != "cancelled" {
		t.Errorf("call %v", call)
	}
	all := lines(t, evs)
	if last := all[len(all)-1]; last["type"] != "stopped" || last["reason"] != "drain_timeout" {
		t.Errorf("last line %v", last)
	}
	for _, line := range []string{"draining: 1 call in flight finishes within 200ms", "the drain timeout ended; stopping 1 call in flight\n"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("output lacks %q:\n%s", line, out)
		}
	}
}

// TestDrainWhileOffline: a drain while run waits to connect again ends run at once.
func TestDrainWhileOffline(t *testing.T) {
	eng := newStubEngine(t)
	env, _ := newTestEnv(t, "")
	evs := withEvents(&env)
	drain := make(chan struct{})
	env.Drain = drain
	saveTestConfig(t, env, "http://127.0.0.1:1", eng.srv.URL, "qwen2.5:0.5b")
	errc := make(chan error, 1)
	go func() { errc <- Run(context.Background(), env) }()
	waitType(t, evs, "disconnected", 1)
	close(drain)
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return")
	}
	all := lines(t, evs)
	if last := all[len(all)-1]; last["type"] != "stopped" || last["reason"] != "drained" {
		t.Errorf("last line %v", last)
	}
}

// TestStatusJSON: status with Events writes one status line with what the human lines say.
func TestStatusJSON(t *testing.T) {
	eng := newStubEngine(t)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/boxes/sevslaptop" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"status":"online"}`)
	}))
	t.Cleanup(gwSrv.Close)
	env, out := newTestEnv(t, "")
	evs := withEvents(&env)
	if err := SaveConfig(env.ConfigPath, Config{Server: gwSrv.URL, Box: "sevslaptop", Token: "ctt_test",
		Models: []string{"qwen2.5:0.5b", "gone:1b"}, EngineBaseURL: eng.srv.URL, AllowEndpoints: []string{"chat"}, VouchedOnly: true}); err != nil {
		t.Fatal(err)
	}
	if err := Status(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	all := lines(t, evs)
	if len(all) != 1 || all[0]["type"] != "status" {
		t.Fatalf("lines %v", all)
	}
	s := all[0]
	engine, _ := s["engine"].(map[string]any)
	if s["box"] != "sevslaptop" || s["server"] != gwSrv.URL || !sameList(s["models"], "qwen2.5:0.5b", "gone:1b") ||
		s["allow_tools"] != false || !sameList(s["allow_endpoints"], "chat") || s["vouched_only"] != true ||
		s["box_status"] != "online" || s["config"] != env.ConfigPath || engine["url"] != eng.srv.URL ||
		engine["answering"] != true || engine["name"] != "Ollama" || !sameList(engine["missing"], "gone:1b") {
		t.Errorf("status %v", s)
	}
	if strings.Contains(evs.String(), "ctt_test") || strings.Contains(out.String(), "ctt_test") {
		t.Error("status wrote the box token")
	}
	if !strings.Contains(out.String(), "Box status: online") {
		t.Errorf("human lines:\n%s", out)
	}

	// An engine that does not answer, and a gateway that cannot be reached.
	gwSrv.Close()
	_ = SaveConfig(env.ConfigPath, Config{Server: gwSrv.URL, Box: "sevslaptop", Token: "ctt_test", Models: []string{"m"},
		EngineBaseURL: gwSrv.URL})
	evs.mu.Lock()
	evs.b.Reset()
	evs.mu.Unlock()
	if err := Status(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	s = lines(t, evs)[0]
	engine, _ = s["engine"].(map[string]any)
	if engine["answering"] != false || engine["error"] == nil || s["box_status"] != "" || s["box_status_error"] == nil {
		t.Errorf("status with nothing answering %v", s)
	}
}

// TestEnrollJSON: with Events and no terminal, enroll asks nothing, writes the confirmation code
// as a confirm line before it waits for Confirm, and ends with an enrolled line that matches the
// configuration it saved, without the box token.
func TestEnrollJSON(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	evs := withEvents(&env)
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen2.5:0.5b")
	conf := waitType(t, evs, "confirm", 1)
	code, _ := conf["confirm_code"].(string)
	if !confirmLineRE.MatchString("Confirmation code: " + code + "\n") {
		t.Fatalf("confirm %v", conf)
	}
	if exp, err := time.Parse(time.RFC3339, str(conf["expires_at"])); err != nil || time.Until(exp) < 9*time.Minute {
		t.Errorf("expires_at %v %v", conf["expires_at"], err)
	}
	if len(ofType(t, evs, "enrolled")) != 0 {
		t.Fatal("enrolled before Confirm")
	}
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	if strings.Contains(out.String(), "Share which model?") && !strings.Contains(out.String(), "no terminal") {
		t.Errorf("enroll asked:\n%s", out)
	}
	cfg := loadTestConfig(t, env)
	all := lines(t, evs)
	if len(all) != 2 {
		t.Fatalf("lines %v", all)
	}
	e := all[1]
	engine, _ := e["engine"].(map[string]any)
	if e["type"] != "enrolled" || e["box"] != "sevslaptop" || e["server"] != gw.srv.URL || e["config"] != env.ConfigPath ||
		!sameList(e["models"], "qwen2.5:0.5b") || engine["url"] != eng.srv.URL || engine["name"] != "Ollama" ||
		e["card"] != gw.srv.URL+"/#sevslaptop" || !strings.HasPrefix(str(e["api"]), gw.srv.URL+"/v1") {
		t.Errorf("enrolled %v", e)
	}
	if strings.Contains(evs.String(), cfg.Token) {
		t.Error("an event carries the box token")
	}
}

// TestEnrollErrorCodes: enroll's failures carry the codes a supervisor branches on.
func TestEnrollErrorCodes(t *testing.T) {
	eng := newStubEngine(t)
	closedGW := httptest.NewServer(http.NotFoundHandler())
	closedGW.Close()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"unknown enrollment code"}}`)
	}))
	t.Cleanup(refusing.Close)
	for _, tc := range []struct {
		name, engine, server, model, code string
	}{
		{"server over http", eng.srv.URL, "http://example.com", "qwen2.5:0.5b", event.CodeUsage},
		{"engine off loopback", "http://192.168.1.5:8080", closedGW.URL, "qwen2.5:0.5b", event.CodeEngineAddress},
		{"model the engine lacks", eng.srv.URL, closedGW.URL, "nope", event.CodeModelUnavailable},
		{"gateway unreachable", eng.srv.URL, closedGW.URL, "qwen2.5:0.5b", event.CodeGatewayUnreachable},
		{"gateway refuses", eng.srv.URL, refusing.URL, "qwen2.5:0.5b", event.CodeGatewayRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newTestEnv(t, tc.engine)
			withEvents(&env)
			err := Enroll(context.Background(), env, "somecode", tc.server, tc.model)
			if got := ErrorCode(err); got != tc.code {
				t.Fatalf("code %q, want %q (%v)", got, tc.code, err)
			}
		})
	}
	if ErrorCode(nil) != "" || ErrorCode(errors.New("x")) != event.CodeInternal || ErrorCode(context.Canceled) != event.CodeStopped {
		t.Error("ErrorCode of nil, a plain error or a stop")
	}
}

// TestConfigureJSON: configure with Events writes one configured line with what it saved.
func TestConfigureJSON(t *testing.T) {
	eng := newStubEngine(t)
	env, _ := newTestEnv(t, eng.srv.URL)
	evs := withEvents(&env)
	saveTestConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:11434", "old:1b")
	if err := Configure(context.Background(), env, "qwen4:35b-a3b"); err != nil {
		t.Fatal(err)
	}
	all := lines(t, evs)
	if len(all) != 1 {
		t.Fatalf("lines %v", all)
	}
	c := all[0]
	engine, _ := c["engine"].(map[string]any)
	if c["type"] != "configured" || c["box"] != "sevslaptop" || c["config"] != env.ConfigPath ||
		!sameList(c["models"], "qwen4:35b-a3b") || engine["url"] != eng.srv.URL || !sameList(c["allow_endpoints"]) {
		t.Errorf("configured %v", c)
	}
	env.EngineURL = "http://192.168.1.5:8080"
	if err := Configure(context.Background(), env, "qwen4:35b-a3b"); ErrorCode(err) != event.CodeEngineAddress {
		t.Errorf("configure off loopback: %q %v", ErrorCode(err), err)
	}
}
