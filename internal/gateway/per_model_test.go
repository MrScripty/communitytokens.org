package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// pumasCard is a box behind a gateway over several runtimes (ADR 0025): the box serves chat and
// images, and each model but one says which runtime serves it and which endpoint. The images
// model comes first and has a name the unified router's name patterns do not read as images.
func pumasCard() proto.Card {
	return unifiedCard("pumas-h", nil, []string{"chat", "images"}, func(c *proto.Card) {
		c.Engine = proto.EngineInfo{Name: "Pumas Library", Version: "0.9.0", BaseURL: "http://127.0.0.1:41000"}
		c.Models = []proto.Model{
			{Name: "klein-4b", Engine: &proto.ModelEngine{Name: "sd.cpp", Version: "master-ab12cd3"}, Capabilities: []string{"images"}},
			{Name: "qwen3-8b", ContextLength: 32768, ContextLabel: "served",
				Engine: &proto.ModelEngine{Name: "llama.cpp", Version: "b1234"}, Capabilities: []string{"chat", "bogus"}},
			{Name: "plain-model"},
		}
	})
}

// TestUnifiedPerModelCapabilities: the unified router reads a model's own capabilities when its
// card has them, and the box's otherwise (ADR 0025). A call for an endpoint the named model does
// not serve is refused with the reason and reaches no agent; model "auto" picks the model that
// serves the endpoint; the model list shows each model's own capabilities.
func TestUnifiedPerModelCapabilities(t *testing.T) {
	e := newGatewayEnv(t, nil)
	card := pumasCard()
	en := e.enroll("pumasbox", card, "")
	key := issueConsumerKey(t, e)
	var calls atomic.Int32
	var lastModel atomic.Value
	serveFakeAgent(t, e.connectCard("pumasbox", en.token, true, &card), func(req proto.Frame) (int, map[string]string, [][]byte) {
		calls.Add(1)
		var b struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(req.Body, &b)
		lastModel.Store(b.Model)
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"data":[{"b64_json":"AA=="}],"choices":[]}`)}
	})
	call := func(path string, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader([]byte(body)))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		return e.serve(r)
	}

	for _, tc := range []struct {
		path, body string
		status     int
		want       string // the refusal, or the model the agent got
	}{
		{"/v1/images/generations", `{"model":"qwen3-8b","prompt":"a fox"}`, 400, "model qwen3-8b does not serve images; it serves chat"},
		{"/v1/chat/completions", string(unifiedChatBody("klein-4b")), 400, "model klein-4b does not serve chat; it serves images"},
		{"/v1/images/generations", `{"model":"klein-4b","prompt":"a fox"}`, 200, "klein-4b"},
		{"/v1/images/generations", `{"model":"plain-model","prompt":"a fox"}`, 200, "plain-model"}, // the box's capabilities
		{"/v1/chat/completions", string(unifiedChatBody("auto")), 200, "qwen3-8b"},
		{"/v1/images/generations", `{"model":"auto","prompt":"a fox"}`, 200, "klein-4b"},
	} {
		before := calls.Load()
		got := call(tc.path, tc.body)
		if got.status != tc.status {
			t.Errorf("%s %s: %d %s, want %d", tc.path, tc.body, got.status, got.body, tc.status)
			continue
		}
		if tc.status != 200 {
			if !strings.Contains(string(got.body), tc.want) || calls.Load() != before {
				t.Errorf("%s %s: %s (agent calls %d to %d), want the refusal %q and no call", tc.path, tc.body, got.body, before, calls.Load(), tc.want)
			}
			continue
		}
		if m, _ := lastModel.Load().(string); m != tc.want || got.hdr.Get("X-CT-Model") != tc.want {
			t.Errorf("%s %s: agent got model %q, X-CT-Model %q, want %q", tc.path, tc.body, m, got.hdr.Get("X-CT-Model"), tc.want)
		}
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models", nil)
	r.Host = "gateway.communitytokens.org"
	r.Header.Set("Authorization", "Bearer "+key)
	var list struct {
		Data []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
		} `json:"data"`
	}
	e.serve(r).want(t, 200).decode(t, &list)
	caps := map[string][]string{}
	for _, d := range list.Data {
		caps[d.ID] = d.Capabilities
	}
	want := map[string][]string{"auto": {"chat", "images"}, "klein-4b": {"images"}, "qwen3-8b": {"chat"}, "plain-model": {"chat", "images"}}
	if !reflect.DeepEqual(caps, want) {
		t.Errorf("unified model capabilities %v, want %v", caps, want)
	}
}

// TestUnifiedPerModelFallsBackPerBox: one box's model serves chat only, and another box shares a
// model of the same name with no capabilities of its own on a box that serves images. An images
// call goes to the second box: each box's model is read on its own.
func TestUnifiedPerModelFallsBackPerBox(t *testing.T) {
	e := newGatewayEnv(t, nil)
	cP := pumasCard()
	cL := unifiedCard("legacy-h", []string{"qwen3-8b"}, []string{"images"})
	enP, enL := e.enroll("pumasbox", cP, ""), e.enroll("legacybox", cL, "")
	key := issueConsumerKey(t, e)
	answer := func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"data":[{"b64_json":"AA=="}]}`)}
	}
	serveFakeAgent(t, e.connectCard("pumasbox", enP.token, true, &cP), answer)
	serveFakeAgent(t, e.connectCard("legacybox", enL.token, true, &cL), answer)
	for range 3 { // round-robin would reach pumasbox within three calls if it were a candidate
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/images/generations",
			strings.NewReader(`{"model":"qwen3-8b","prompt":"a fox"}`))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		got := e.serve(r)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "legacybox" {
			t.Fatalf("images for qwen3-8b: %d box %q %s", got.status, got.hdr.Get("X-CT-Box"), got.body)
		}
	}
}

// TestUnifiedAutoRanksDeclaredModels: for model "auto", the router ranks a box whose model's name
// reads as the endpoint's ahead of one whose model only guesses (8464605). A model whose card
// names the endpoint among its own capabilities (ADR 0025) ranks with the name matches, though its
// name reads as nothing, so the two boxes share the calls.
func TestUnifiedAutoRanksDeclaredModels(t *testing.T) {
	e := newGatewayEnv(t, nil)
	cP := pumasCard()
	cF := unifiedCard("flux-h", []string{"flux2-dev"}, []string{"images"})
	enP, enF := e.enroll("pumasbox", cP, ""), e.enroll("fluxbox", cF, "")
	key := issueConsumerKey(t, e)
	answer := func(proto.Frame) (int, map[string]string, [][]byte) {
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"data":[{"b64_json":"AA=="}]}`)}
	}
	serveFakeAgent(t, e.connectCard("pumasbox", enP.token, true, &cP), answer)
	serveFakeAgent(t, e.connectCard("fluxbox", enF.token, true, &cF), answer)
	got := map[string]string{}
	for range 4 {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/images/generations",
			strings.NewReader(`{"model":"auto","prompt":"a fox"}`))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		a := e.serve(r)
		if a.status != 200 {
			t.Fatalf("auto images: %d %s", a.status, a.body)
		}
		got[a.hdr.Get("X-CT-Box")] = a.hdr.Get("X-CT-Model")
	}
	want := map[string]string{"pumasbox": "klein-4b", "fluxbox": "flux2-dev"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auto images went to %v, want both boxes %v", got, want)
	}
}

// TestCardShowsPerModelEngines: /api/boxes and /_/status list each model's own engine and
// capabilities when its card has them, the engine by name alone (public views leave versions out),
// with unknown capability names dropped, and leave both keys
// out for a model without them.
func TestCardShowsPerModelEngines(t *testing.T) {
	e := newGatewayEnv(t, nil, func(g *Gateway) { g.Chat = echoChat })
	card := pumasCard()
	card.Models = append(card.Models, proto.Model{Name: "long-engine", Engine: &proto.ModelEngine{Name: strings.Repeat("x", 65)}})
	en := e.enroll("pumasbox", card, "")
	e.connectCard("pumasbox", en.token, true, &card)
	type model struct {
		Name         string          `json:"name"`
		Engine       json.RawMessage `json:"engine"`
		Capabilities json.RawMessage `json:"capabilities"`
	}
	want := []model{
		{Name: "klein-4b", Engine: json.RawMessage(`{"name":"sd.cpp"}`), Capabilities: json.RawMessage(`["images"]`)},
		{Name: "qwen3-8b", Engine: json.RawMessage(`{"name":"llama.cpp"}`), Capabilities: json.RawMessage(`["chat"]`)},
		{Name: "plain-model"},
		{Name: "long-engine"},
	}
	var c struct {
		Engine struct {
			Name string `json:"name"`
		} `json:"engine"`
		Models []model `json:"models"`
	}
	e.do("GET", "/api/boxes/pumasbox", nil).want(t, 200).decode(t, &c)
	if c.Engine.Name != "Pumas Library" || !reflect.DeepEqual(c.Models, want) {
		t.Fatalf("/api/boxes/pumasbox: engine %q models %s", c.Engine.Name, mustJSON(t, c.Models))
	}
	var list []struct {
		Name   string  `json:"name"`
		Models []model `json:"models"`
	}
	e.do("GET", "/api/boxes", nil).want(t, 200).decode(t, &list)
	if len(list) != 1 || !reflect.DeepEqual(list[0].Models, want) {
		t.Fatalf("/api/boxes: %s", mustJSON(t, list))
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_/status", nil)
	r.Host = "pumasbox.communitytokens.org"
	var st struct {
		Models []model `json:"models"`
	}
	e.serve(r).want(t, 200).decode(t, &st)
	if !reflect.DeepEqual(st.Models, want) {
		t.Fatalf("/_/status: %s", mustJSON(t, st.Models))
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
