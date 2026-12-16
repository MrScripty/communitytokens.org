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

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/proto"
)

// pumasModels is a Pumas Library model list as ADR 0025 describes it: each entry names the
// runtime that serves it and the endpoints it serves, and one older entry names neither.
const pumasModels = `{"object":"list","data":[` +
	`{"id":"qwen3-8b","object":"model","owned_by":"pumas","engine":{"name":"llama.cpp","version":"b1234"},"capabilities":["chat"],"context_length":32768},` +
	`{"id":"flux2-klein","object":"model","owned_by":"pumas","engine":{"name":"sd.cpp","version":"master-ab12cd3"},"capabilities":["images"]},` +
	`{"id":"kokoro-82m","object":"model","owned_by":"pumas","engine":{"name":"ONNX Runtime","version":"1.22.0"},"capabilities":["speech"]},` +
	`{"id":"plain-model","object":"model","owned_by":"pumas"},` +
	`{"id":"whisper-v3","object":"model","owned_by":"pumas","engine":{"name":"whisper.cpp"},"capabilities":["transcriptions"]}]}`

// pumasEngine stands in for Pumas Library: one OpenAI-compatible address in front of several
// runtimes, with an OpenAPI list of the endpoints it serves. It counts the calls that reach it.
type pumasEngine struct {
	srv          *httptest.Server
	chats, image atomic.Int32
}

func newPumasEngine(t *testing.T) *pumasEngine {
	e := &pumasEngine{}
	m := http.NewServeMux()
	m.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, pumasModels) })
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
		w.Header().Set("Server", "Pumas/0.9.0")
		m.ServeHTTP(w, r)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

// TestPumasPerModelEngines: run serves a Pumas Library box whose models each carry their own
// engine and capabilities. The card names Pumas Library and each model's engine, and each model's
// capabilities pass through the producer's endpoint allowlist, as the box's do (ADR 0012): a model
// whose every capability the allowlist leaves out is not shared, and says so. The relay refuses a
// call for an endpoint the model does not serve with 404 and a reason, before the engine sees it,
// so the unified router fails over to another box and cools only that model's endpoint on this
// one; a model without capabilities of its own takes the box's.
func TestPumasPerModelEngines(t *testing.T) {
	eng, gw := newPumasEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.AllowEndpoints, env.AllowEndpointsSet = []string{proto.CapChat, proto.CapImages}, true
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen3-8b", "flux2-klein", "kokoro-82m", "plain-model")
	startRun(t, env)
	c := gw.next(t)

	card := c.hello.Card
	if card.Engine.Name != engine.NamePumas || card.Engine.Version != "0.9.0" {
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
	eng := newPumasEngine(t)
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
	if card.Engine.Name != engine.NamePumas || !reflect.DeepEqual(card.Models, want) {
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

// TestPumasBoxCapabilitiesFromModels: when every shared model names its own capabilities, the
// box offers only what those models serve, so a box sharing one chat model does not offer images
// because its engine has an images route. A shared model without capabilities of its own keeps
// the box's probed endpoints.
func TestPumasBoxCapabilitiesFromModels(t *testing.T) {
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
			eng, gw := newPumasEngine(t), newFakeGateway(t)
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
	eng := newPumasEngine(t)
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
