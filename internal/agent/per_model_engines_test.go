package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/proto"
)

// routerModels is the model list of a server in front of several runtimes, as ADR 0042 describes
// it: each entry names the runtime that serves it and the endpoints it serves, and one entry names
// neither.
const routerModels = `{"object":"list","data":[` +
	`{"id":"qwen3-8b","object":"model","owned_by":"router","engine":{"name":"llama.cpp","version":"b1234"},"capabilities":["chat"],"context_length":32768},` +
	`{"id":"flux2-klein","object":"model","owned_by":"router","engine":{"name":"sd.cpp","version":"master-ab12cd3"},"capabilities":["images"]},` +
	`{"id":"kokoro-82m","object":"model","owned_by":"router","engine":{"name":"ONNX Runtime","version":"1.22.0"},"capabilities":["speech"]},` +
	`{"id":"plain-model","object":"model","owned_by":"router"},` +
	`{"id":"whisper-v3","object":"model","owned_by":"router","engine":{"name":"whisper.cpp"},"capabilities":["transcriptions"]}]}`

// routerEngine stands in for one OpenAI-compatible address in front of several runtimes, with an
// OpenAPI list of the endpoints it serves. It counts the calls that reach it.
type routerEngine struct {
	srv          *httptest.Server
	chats, image atomic.Int32
	models       atomic.Value // string: the model list it answers; routerModels until a test sets another
	lists        atomic.Int32 // model list reads so far
}

func newRouterEngine(t *testing.T) *routerEngine {
	e := &routerEngine{}
	e.models.Store(routerModels)
	m := http.NewServeMux()
	m.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		defer e.lists.Add(1)
		list, _ := e.models.Load().(string)
		_, _ = io.WriteString(w, list)
	})
	m.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"paths":{"/v1/chat/completions":{},"/v1/images/generations":{},"/v1/audio/speech":{}}}`)
	})
	m.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		e.chats.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	})
	m.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		e.image.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":1,"data":[{"b64_json":"AA=="}]}`)
	})
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "router/1.2.0")
		m.ServeHTTP(w, r)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

// TestRunPerModelEngines: run serves a box whose models each carry their own engine and
// capabilities. The card names the server and each model's engine, and each model's
// capabilities pass through the producer's endpoint allowlist, as the box's do (ADR 0012): a model
// whose every capability the allowlist leaves out is not shared, and says so. The relay refuses a
// call for an endpoint the model does not serve with 404 and a reason, before the engine sees it,
// so the unified router fails over to another box and cools only that model's endpoint on this
// one; a model without capabilities of its own takes the box's.
func TestRunPerModelEngines(t *testing.T) {
	eng, gw := newRouterEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.AllowEndpoints, env.AllowEndpointsSet = []string{proto.CapChat, proto.CapImages}, true
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen3-8b", "flux2-klein", "kokoro-82m", "plain-model")
	startRun(t, env)
	c := gw.next(t)

	card := c.hello.Card
	if card.Engine.Name != "router" || card.Engine.Version != "1.2.0" {
		t.Fatalf("card engine %+v", card.Engine)
	}
	if want := []string{proto.CapChat, proto.CapImages}; !reflect.DeepEqual(card.Capabilities, want) {
		t.Errorf("card capabilities %v, want %v", card.Capabilities, want)
	}
	want := []proto.Model{
		{Name: "qwen3-8b", ContextLength: 32768, ContextLabel: engine.ContextServed,
			Engine: &proto.ModelEngine{Name: "llama.cpp", Version: "b1234"}, Capabilities: []string{proto.CapChat}},
		{Name: "flux2-klein", Engine: &proto.ModelEngine{Name: "sd.cpp", Version: "master-ab12cd3"}, Capabilities: []string{proto.CapImages}},
		{Name: "plain-model"},
	}
	if !reflect.DeepEqual(card.Models, want) {
		t.Fatalf("card models\n got %+v\nwant %+v", card.Models, want)
	}
	waitOut(t, out, "kokoro-82m serves speech, which --allow-endpoints leaves out; it is not shared.\n")

	for i, tc := range []struct {
		path, body string
		status     int
		reason     string
	}{
		{"/v1/images/generations", `{"model":"qwen3-8b","prompt":"a fox"}`, http.StatusNotFound,
			"model qwen3-8b does not serve images on this box; it serves chat"},
		{"/v1/chat/completions", chatJSON("flux2-klein", "hi", false), http.StatusNotFound,
			"model flux2-klein does not serve chat on this box; it serves images"},
		{"/v1/chat/completions", chatJSON("qwen3-8b", "hi", false), http.StatusOK, ""},
		{"/v1/images/generations", `{"model":"flux2-klein","prompt":"a fox"}`, http.StatusOK, ""},
		{"/v1/images/generations", `{"model":"plain-model","prompt":"a fox"}`, http.StatusOK, ""}, // the box serves images
		{"/v1/chat/completions", chatJSON("kokoro-82m", "hi", false), http.StatusBadRequest, "model not shared: kokoro-82m"},
	} {
		a := c.do(uint64(i+1), http.MethodPost, tc.path, tc.body)
		if a.head.Status != tc.status || (tc.reason != "" && !strings.Contains(a.body(), tc.reason)) {
			t.Errorf("%s %s: %d %s, want %d %q", tc.path, tc.body, a.head.Status, a.body(), tc.status, tc.reason)
		}
	}
	if eng.chats.Load() != 1 || eng.image.Load() != 2 {
		t.Errorf("engine saw %d chats and %d image calls, want 1 and 2", eng.chats.Load(), eng.image.Load())
	}
}

// TestEnrollPerModelEngines: the card enroll sends at redeem carries each chosen model's engine
// and its capabilities after the allowlist, and leaves out a model the allowlist leaves nothing
// of. When the allowlist leaves nothing of any chosen model, enroll stops before it redeems.
func TestEnrollPerModelEngines(t *testing.T) {
	eng := newRouterEngine(t)
	tgw := newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	env.AllowEndpoints, env.AllowEndpointsSet = []string{proto.CapImages}, true
	s := tgw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, tgw.srv.URL, "flux2-klein,kokoro-82m,plain-model")
	tgw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	if !strings.Contains(out.String(), "kokoro-82m serves speech, which --allow-endpoints leaves out; it is not shared.\n") {
		t.Errorf("enroll output lacks the line for kokoro-82m:\n%s", out)
	}
	var card proto.Card
	if err := json.Unmarshal(tgw.lastRedeem(t)["card"], &card); err != nil {
		t.Fatal(err)
	}
	want := []proto.Model{
		{Name: "flux2-klein", Engine: &proto.ModelEngine{Name: "sd.cpp", Version: "master-ab12cd3"}, Capabilities: []string{proto.CapImages}},
		{Name: "plain-model"},
	}
	if card.Engine.Name != "router" || !reflect.DeepEqual(card.Models, want) {
		t.Fatalf("redeemed card %+v\nmodels %+v", card.Engine, card.Models)
	}
	if cfg := loadTestConfig(t, env); !reflect.DeepEqual(cfg.Models, []string{"flux2-klein", "plain-model"}) {
		t.Errorf("saved models %q", cfg.Models)
	}

	env2, _ := newTestEnv(t, eng.srv.URL)
	env2.AllowEndpoints, env2.AllowEndpointsSet = []string{proto.CapChat}, true
	err := Enroll(context.Background(), env2, "somecode", tgw.srv.URL, "flux2-klein")
	if err == nil || !strings.Contains(err.Error(), "--allow-endpoints leaves nothing of flux2-klein to share") {
		t.Fatalf("enroll with nothing left: %v", err)
	}
}

// TestBoxCapabilitiesFromModels: when every shared model names its own capabilities, the
// box offers only what those models serve, so a box sharing one chat model does not offer images
// because its engine has an images route. A shared model without capabilities of its own keeps
// the box's probed endpoints.
func TestBoxCapabilitiesFromModels(t *testing.T) {
	for _, tc := range []struct {
		models []string
		want   []string
	}{
		{[]string{"qwen3-8b"}, []string{proto.CapChat}},
		{[]string{"qwen3-8b", "kokoro-82m"}, []string{proto.CapChat, proto.CapSpeech}},
		{[]string{"qwen3-8b", "plain-model"}, []string{proto.CapChat, proto.CapImages, proto.CapSpeech}},
		{[]string{"whisper-v3"}, []string{proto.CapChat, proto.CapImages, proto.CapSpeech}}, // serves none of them
	} {
		t.Run(strings.Join(tc.models, "+"), func(t *testing.T) {
			eng, gw := newRouterEngine(t), newFakeGateway(t)
			env, _ := newTestEnv(t, "")
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, tc.models...)
			startRun(t, env)
			c := gw.next(t)
			if got := c.hello.Card.Capabilities; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("card capabilities %v, want %v", got, tc.want)
			}
		})
	}

	// enroll sends the same on the card it redeems with.
	eng := newRouterEngine(t)
	tgw := newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	s := tgw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, tgw.srv.URL, "qwen3-8b")
	tgw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	var card proto.Card
	if err := json.Unmarshal(tgw.lastRedeem(t)["card"], &card); err != nil {
		t.Fatal(err)
	}
	if want := []string{proto.CapChat}; !reflect.DeepEqual(card.Capabilities, want) {
		t.Errorf("redeemed card capabilities %v, want %v", card.Capabilities, want)
	}
}

// TestRescanRefreshesPerModelEngines: a rescan compares each shared model by value. A model that
// stays listed but moves to another runtime, or serves other endpoints, gets the new engine and
// capabilities on the card and in the relay, through the endpoint allowlist, and the card's
// endpoints follow; a model whose new endpoints the allowlist leaves out is withdrawn and says
// why. A model that returns goes through the allowlist too. A rescan that finds the same values
// sends no card.
func TestRescanRefreshesPerModelEngines(t *testing.T) {
	eng, gw := newRouterEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.AllowEndpoints, env.AllowEndpointsSet = []string{proto.CapChat, proto.CapImages}, true
	tick := make(chan time.Time, 1)
	env.RescanEvery = 30 * time.Second
	env.Ticker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	env.PingEvery = time.Hour
	env.After = func(d time.Duration) <-chan time.Time { // the wait before a later hello passes at once
		if d == time.Hour {
			return time.After(d)
		}
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen3-8b", "flux2-klein", "kokoro-82m")
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); !reflect.DeepEqual(got, []string{"qwen3-8b", "flux2-klein"}) {
		t.Fatalf("opening card %v", got)
	}

	// The same list again: no card.
	want := eng.lists.Load() + 1
	tick <- time.Now()
	waitFor(t, "a model list read", func() bool { return eng.lists.Load() >= want })
	noHello(t, c)

	// qwen3-8b moves to vLLM and serves images as well; flux2-klein now lists speech alone, which
	// the allowlist leaves out; kokoro-82m now serves chat, so the allowlist lets it in.
	eng.models.Store(`{"object":"list","data":[` +
		`{"id":"qwen3-8b","object":"model","owned_by":"router","engine":{"name":"vLLM","version":"0.12.0"},"capabilities":["chat","images","speech"]},` +
		`{"id":"flux2-klein","object":"model","owned_by":"router","engine":{"name":"sd.cpp"},"capabilities":["speech"]},` +
		`{"id":"kokoro-82m","object":"model","owned_by":"router","engine":{"name":"ONNX Runtime"},"capabilities":["chat"]}]}`)
	tick <- time.Now()
	var card *proto.Card
	for card == nil {
		select {
		case f := <-c.frames:
			if f.T == "hello" {
				card = f.Card
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no later hello")
		}
	}
	wantModels := []proto.Model{
		{Name: "qwen3-8b", ContextLength: 32768, ContextLabel: engine.ContextServed,
			Engine: &proto.ModelEngine{Name: "vLLM", Version: "0.12.0"}, Capabilities: []string{proto.CapChat, proto.CapImages}},
		{Name: "kokoro-82m", Engine: &proto.ModelEngine{Name: "ONNX Runtime"}, Capabilities: []string{proto.CapChat}},
	}
	if !reflect.DeepEqual(card.Models, wantModels) {
		t.Fatalf("card models after the change\n got %+v\nwant %+v", card.Models, wantModels)
	}
	if want := []string{proto.CapChat, proto.CapImages}; !reflect.DeepEqual(card.Capabilities, want) {
		t.Errorf("card capabilities %v, want %v", card.Capabilities, want)
	}
	waitOut(t, out, "flux2-klein serves speech, which --allow-endpoints leaves out; it is not shared.\n")
	waitOut(t, out, "rescan: qwen3-8b: its engine or endpoints changed; sharing what the engine lists now")
	if a := c.do(1, http.MethodPost, "/v1/images/generations", `{"model":"qwen3-8b","prompt":"a fox"}`); a.head.Status != http.StatusOK {
		t.Errorf("images on qwen3-8b after it serves them: %d %s", a.head.Status, a.body())
	}
	if a := c.do(2, http.MethodPost, "/v1/images/generations", `{"model":"kokoro-82m","prompt":"a fox"}`); a.head.Status != http.StatusNotFound ||
		!strings.Contains(a.body(), "model kokoro-82m does not serve images on this box; it serves chat") {
		t.Errorf("images on kokoro-82m: %d %s", a.head.Status, a.body())
	}
}
