package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// listEngine is an OpenAI-compatible engine whose model list a test changes, as a model manager
// that loads and unloads models does. A chat whose message is "hold" waits for release.
type listEngine struct {
	srv     *httptest.Server
	mu      sync.Mutex
	models  []string
	caps    map[string][]string // a model's own capabilities in the list, as Pumas Library sends (ADR 0025)
	devices map[string]string   // a model's declared device in the list (ADR 0026)
	held    chan struct{}       // a "hold" chat has started
	release chan struct{}
}

func newListEngine(t *testing.T, models ...string) *listEngine {
	e := &listEngine{models: models, held: make(chan struct{}, 4), release: make(chan struct{})}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			e.mu.Lock()
			data := []map[string]any{} // an engine with none loaded lists [], not null
			for _, m := range e.models {
				entry := map[string]any{"id": m, "object": "model"}
				if c := e.caps[m]; len(c) > 0 {
					entry["capabilities"] = c
				}
				if d := e.devices[m]; d != "" {
					entry["device"] = d
				}
				data = append(data, entry)
			}
			e.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"hold"`) {
				e.held <- struct{}{}
				<-e.release
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.srv.Close)
	return e
}

// setDevice declares the device the engine runs model on, as /v1/models's "device" says it.
func (e *listEngine) setDevice(model, device string) {
	e.mu.Lock()
	if e.devices == nil {
		e.devices = map[string]string{}
	}
	e.devices[model] = device
	e.mu.Unlock()
}

func (e *listEngine) set(models ...string) {
	e.mu.Lock()
	e.models = models
	e.mu.Unlock()
}

// rescanEnv is a test environment whose rescan signal the test sends, and whose wait before a
// later hello passes at once and is recorded.
func rescanEnv(t *testing.T, gw *fakeGateway, eng *listEngine, models ...string) (Env, *syncBuf, chan struct{}, func() []time.Duration) {
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, models...)
	rescan := make(chan struct{}, 1)
	env.Rescan = rescan
	env.PingEvery = time.Hour
	var mu sync.Mutex
	var waits []time.Duration
	env.After = func(d time.Duration) <-chan time.Time {
		if d == time.Hour {
			return time.After(d)
		}
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	return env, out, rescan, func() []time.Duration { mu.Lock(); defer mu.Unlock(); return slices.Clone(waits) }
}

// nextHello waits for a later hello on c and returns its models' names.
func nextHello(t *testing.T, c *gwConn) []string {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f := <-c.frames:
			if f.T == "hello" {
				return modelNames(f.Card.Models)
			}
		case <-timeout:
			t.Fatal("no later hello")
		}
	}
}

func chatStatus(t *testing.T, c *gwConn, id uint64, model string) (int, string) {
	t.Helper()
	a := c.do(id, "POST", "/v1/chat/completions", chatJSON(model, "hi", false))
	return a.head.Status, a.body()
}

// TestRescanWithdrawsAndReturns: after SIGHUP, a shared model the engine no longer lists leaves
// the card and its calls get the agent's 400 with the reason; when the engine lists it again, it
// returns. The agent refuses withdrawn models itself, so a gateway that ignores a later hello
// (one older than hello replacing the card) still relays no call for them to the engine.
func TestRescanWithdrawsAndReturns(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, rescan, waits := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("opening card %v", got)
	}

	eng.set("alpha")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("after withdraw: card %v", got)
	}
	waitOut(t, out, "beta is no longer served; withdrawn")
	if s, b := chatStatus(t, c, 1, "beta"); s != 400 || !strings.Contains(b, "model not shared: beta") {
		t.Fatalf("withdrawn model: %d %q", s, b)
	}
	if s, _ := chatStatus(t, c, 2, "alpha"); s != 200 {
		t.Fatalf("kept model: %d", s)
	}

	eng.set("alpha", "beta")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("after return: card %v", got)
	}
	if s, _ := chatStatus(t, c, 3, "beta"); s != 200 {
		t.Fatalf("returned model: %d", s)
	}
	for _, w := range waits() { // each later hello waits out the gateway's spacing, no longer
		if w <= 0 || w > cardEvery {
			t.Fatalf("waited %v before a later hello", w)
		}
	}
}

// TestRescanKeepsUnpicked: a model the engine starts serving that the configuration does not name
// stays unshared, and an unchanged set sends no hello.
func TestRescanKeepsUnpicked(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	eng.set("alpha", "gamma")
	rescan <- struct{}{}
	waitOut(t, out, "the shared models are unchanged")
	if s, _ := chatStatus(t, c, 1, "gamma"); s != 400 {
		t.Fatalf("unpicked model: %d", s)
	}
	select {
	case f := <-c.frames:
		if f.T == "hello" {
			t.Fatalf("unexpected hello %+v", f.Card.Models)
		}
	default:
	}
}

// TestRescanInFlightFinishes: a call already relayed for a model that is then withdrawn finishes.
func TestRescanInFlightFinishes(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	c.send(proto.Frame{T: "req", ID: 7, Method: "POST", Path: "/v1/chat/completions",
		Body: []byte(chatJSON("beta", "hold", false)), Header: map[string]string{"Content-Type": "application/json"}})
	<-eng.held
	eng.set("alpha")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	close(eng.release)
	if a := c.collect(7); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("in-flight call: %+v %q %+v", a.head, a.body(), a.last)
	}
}

// TestRescanNoneLeft: with every shared model withdrawn the box stays connected with no models,
// says so, and takes them back when they return.
func TestRescanNoneLeft(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	eng.set()
	rescan <- struct{}{}
	if got := nextHello(t, c); len(got) != 0 {
		t.Fatalf("card %v", got)
	}
	waitOut(t, out, "none until a shared model is served again")
	eng.set("alpha")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if n := gw.dials.Load(); n != 1 {
		t.Fatalf("%d dials, want 1", n)
	}
}

// TestRescanPerModelEndpoints: a model a rescan brings back keeps its own capabilities (ADR 0025).
// Under --allow-endpoints it passes the allowlist as at start, so one that serves only a left-out
// endpoint stays unshared; without one, the relay refuses it the endpoints it does not serve.
func TestRescanPerModelEndpoints(t *testing.T) {
	for _, allow := range [][]string{{"chat"}, nil} {
		t.Run(strings.Join(append([]string{"allow"}, allow...), "-"), func(t *testing.T) {
			eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
			eng.caps = map[string][]string{"alpha": {"chat"}, "beta": {"images"}}
			env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
			if allow != nil {
				env.AllowEndpoints, env.AllowEndpointsSet = allow, true
			}
			startRun(t, env)
			c := gw.next(t)
			eng.set("alpha", "beta")
			rescan <- struct{}{}
			if allow != nil {
				waitOut(t, out, "the shared models are unchanged")
				waitOut(t, out, "beta serves images, which --allow-endpoints leaves out")
				if s, b := chatStatus(t, c, 1, "beta"); s != 400 || !strings.Contains(b, "model not shared: beta") {
					t.Fatalf("left-out model: %d %q", s, b)
				}
				return
			}
			if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
				t.Fatalf("card %v", got)
			}
			if s, b := chatStatus(t, c, 1, "beta"); s != 404 || !strings.Contains(b, "does not serve chat") {
				t.Fatalf("chat to an images model: %d %q", s, b)
			}
		})
	}
}

// TestRescanModelsChangedEvent: with --events json, a rescan that changes the shared models writes
// a models_changed line naming the models shared now and counting them, and one that changes
// nothing writes none.
func TestRescanModelsChangedEvent(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	events := withEvents(&env)
	startRun(t, env)
	c := gw.next(t)
	rescan <- struct{}{}
	waitOut(t, out, "the shared models are unchanged")
	if got := ofType(t, events, "models_changed"); len(got) != 0 {
		t.Fatalf("an unchanged rescan wrote %v", got)
	}
	eng.set("alpha", "beta")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("card %v", got)
	}
	eng.set()
	rescan <- struct{}{}
	if got := nextHello(t, c); len(got) != 0 {
		t.Fatalf("card %v", got)
	}
	got := ofType(t, events, "models_changed")
	if len(got) != 2 {
		t.Fatalf("%d models_changed lines, want 2: %v", len(got), got)
	}
	if fmt.Sprint(got[0]["models"]) != "[alpha beta]" || got[0]["count"] != float64(2) {
		t.Fatalf("first line %v", got[0])
	}
	if fmt.Sprint(got[1]["models"]) != "[]" || got[1]["count"] != float64(0) {
		t.Fatalf("none left %v", got[1])
	}
}

// TestRunStartsWithNoModels: run starts and goes online when the engine has none of the
// configured models loaded, says why, and shares a model that loads later on the next rescan.
func TestRunStartsWithNoModels(t *testing.T) {
	eng, gw := newListEngine(t), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	waitOut(t, out, "has none of the shared models (alpha); the box goes online with no models")
	if s, b := chatStatus(t, c, 1, "alpha"); s != 400 || !strings.Contains(b, "model not shared: alpha") {
		t.Fatalf("before it loads: %d %q", s, b)
	}
	eng.set("alpha")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if s, b := chatStatus(t, c, 2, "alpha"); s != 200 {
		t.Fatalf("after it loads: %d %q", s, b)
	}
}

// TestRunStartsWithNoModelsSupervised: under a supervisor (the box token from Env.Token, --events
// json) run with none of the shared models loaded writes no error: it connects with no models,
// and the rescan after one loads writes models_changed and serves it.
func TestRunStartsWithNoModelsSupervised(t *testing.T) {
	eng, gw := newListEngine(t), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	env.Token = "ctt_test"
	events := withEvents(&env)
	startRun(t, env)
	c := gw.next(t)
	cn := waitType(t, events, "connected", 1)
	if fmt.Sprint(cn["models"]) != "[]" {
		t.Fatalf("connected %v", cn)
	}
	waitOut(t, out, "has none of the shared models (alpha)")
	if got := ofType(t, events, "error"); len(got) != 0 {
		t.Fatalf("error lines %v", got)
	}
	eng.set("alpha")
	rescan <- struct{}{}
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if mc := waitType(t, events, "models_changed", 1); fmt.Sprint(mc["models"]) != "[alpha]" || mc["count"] != float64(1) {
		t.Fatalf("models_changed %v", mc)
	}
	if s, b := chatStatus(t, c, 1, "alpha"); s != 200 {
		t.Fatalf("after it loads: %d %q", s, b)
	}
}
