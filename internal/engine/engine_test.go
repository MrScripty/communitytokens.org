package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ollamaServer(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write(fixture(t, "ollama-version.json"))
		case "/api/tags":
			_, _ = w.Write(fixture(t, "ollama-tags.json"))
		case "/api/show":
			var req struct{ Model, Name string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			n := req.Model
			if n == "" {
				n = req.Name
			}
			switch n {
			case "qwen2.5:0.5b":
				_, _ = w.Write(fixture(t, "ollama-show-qwen2.5-0.5b.json"))
			case "qwen4:35b-a3b":
				_, _ = w.Write(fixture(t, "ollama-show-qwen4-35b-a3b.json"))
			default:
				http.Error(w, "no", 404) // qwen3:8b falls back to tags context_length
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestDetectOllama(t *testing.T) {
	srv := ollamaServer(t)
	defer srv.Close()
	info, models, err := detect(context.Background(), srv.URL, closedURL(t), closedURL(t), closedURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "Ollama" || info.Version != "0.40.21" || info.BaseURL != srv.URL {
		t.Fatalf("info %+v", info)
	}
	if len(models) != 3 {
		t.Fatalf("models %+v", models)
	}
	by := map[string]int{}
	for i, m := range models {
		by[m.Name] = i
	}
	// Captured from Ollama 0.40.21: /api/tags gives the MLX build no parameter size, quantization or
	// context length; /api/show gives all three. This server has no /api/ps and no model sets
	// num_ctx, so each context is the model's maximum, labelled so.
	q4 := models[by["qwen4:35b-a3b"]]
	if q4.Quantization != "nvfp4" || q4.Parameters != "56.8B" || q4.ContextLength != 1048576 || q4.ContextLabel != "model maximum" {
		t.Fatalf("qwen4 %+v", q4)
	}
	if q := models[by["qwen2.5:0.5b"]]; q.Parameters != "494.03M" || q.ContextLength != 32768 || q.ContextLabel != "model maximum" {
		t.Fatalf("qwen2.5 %+v", q)
	}
	if q := models[by["qwen3:8b"]]; q.Parameters != "8.2B" || q.ContextLength != 40960 || q.ContextLabel != "model maximum" {
		t.Fatalf("qwen3 %+v", q)
	}
}

// TestServedContext: the card's context is the one Ollama serves when that can be read, num_ctx in
// /api/show's parameters first, then /api/ps for a loaded model (captured from Ollama 0.40.21 with
// Qwen4 loaded), labelled "served"; otherwise the model's maximum, labelled "model maximum".
func TestServedContext(t *testing.T) {
	q4show := fixture(t, "ollama-show-qwen4-35b-a3b.json")
	var show map[string]json.RawMessage
	if err := json.Unmarshal(q4show, &show); err != nil {
		t.Fatal(err)
	}
	withNumCtx := func(params string) []byte {
		s := map[string]json.RawMessage{}
		for k, v := range show {
			s[k] = v
		}
		s["parameters"], _ = json.Marshal(params)
		b, _ := json.Marshal(s)
		return b
	}
	for _, c := range []struct {
		name      string
		show      []byte
		ps        string // "" answers 404, as an Ollama without /api/ps does
		wantCtx   int
		wantLabel string
	}{
		{"loaded, no num_ctx", q4show, string(fixture(t, "ollama-ps-qwen4-loaded.json")), 32768, "served"},
		{"not loaded, no num_ctx", q4show, `{"models":[]}`, 1048576, "model maximum"},
		{"no /api/ps", q4show, "", 1048576, "model maximum"},
		{"num_ctx set", withNumCtx("num_ctx                        8192\ntemperature                    1"), `{"models":[]}`, 8192, "served"},
		{"num_ctx over /api/ps", withNumCtx("temperature 1\nnum_ctx 16384"), string(fixture(t, "ollama-ps-qwen4-loaded.json")), 16384, "served"},
		{"num_ctx unreadable", withNumCtx("num_ctx lots"), string(fixture(t, "ollama-ps-qwen4-loaded.json")), 32768, "served"},
		{"loaded under its model name only", q4show, `{"models":[{"name":"other","model":"qwen4:35b-a3b","context_length":4096}]}`, 4096, "served"},
		{"loaded with no context", q4show, `{"models":[{"name":"qwen4:35b-a3b","model":"qwen4:35b-a3b"}]}`, 1048576, "model maximum"},
		{"another model loaded", q4show, `{"models":[{"name":"qwen2.5:0.5b","model":"qwen2.5:0.5b","context_length":4096}]}`, 1048576, "model maximum"},
		{"nothing known", []byte(`{"details":{},"model_info":{}}`), `{"models":[]}`, 0, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/version":
				_, _ = w.Write([]byte(`{"version":"0.40.21"}`))
			case "/api/tags":
				_, _ = w.Write([]byte(`{"models":[{"name":"qwen4:35b-a3b","details":{}}]}`))
			case "/api/show":
				_, _ = w.Write(c.show)
			case "/api/ps":
				if c.ps == "" {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(c.ps))
			default:
				http.NotFound(w, r)
			}
		}))
		_, models, err := DetectAt(context.Background(), srv.URL)
		srv.Close()
		if err != nil || len(models) != 1 {
			t.Fatalf("%s: %+v %v", c.name, models, err)
		}
		if m := models[0]; m.ContextLength != c.wantCtx || m.ContextLabel != c.wantLabel {
			t.Errorf("%s: context %d %q, want %d %q", c.name, m.ContextLength, m.ContextLabel, c.wantCtx, c.wantLabel)
		}
	}
}

// TestNumCtx: num_ctx read from /api/show's parameters text, as Ollama writes it.
func TestNumCtx(t *testing.T) {
	for params, want := range map[string]int{
		"num_ctx                        8192":              8192,
		"temperature 1\nnum_ctx 4096\nstop \"<|im_end|>\"": 4096,
		"num_ctx 2048\nnum_ctx 4096":                       4096, // the last one, as Ollama applies them
		"temperature                    1\ntop_k 20":       0,
		"num_ctx":            0,
		"num_ctx 0":          0,
		"num_ctx -1":         0,
		"num_ctx 8k":         0,
		"num_ctx_extra 8192": 0,
		"":                   0,
	} {
		if got := NumCtx(params); got != want {
			t.Errorf("%q: %d, want %d", params, got, want)
		}
	}
}

// TestContextLength: the key named by general.architecture wins; without an architecture, only a
// single context_length key is taken; otherwise the engine has not said.
func TestContextLength(t *testing.T) {
	for _, c := range []struct {
		name string
		info string
		want int
	}{
		{"architecture key", `{"general.architecture":"qwen4_moe","qwen4_moe.context_length":1048576}`, 1048576},
		{"architecture key over others", `{"general.architecture":"mllama","mllama.vision.context_length":8192,"mllama.context_length":131072,"clip.context_length":77}`, 131072},
		{"architecture without its key", `{"general.architecture":"qwen2","clip.context_length":77}`, 0},
		{"one key, no architecture", `{"qwen3moe.context_length":1048576}`, 1048576},
		{"two keys, no architecture", `{"a.context_length":77,"b.context_length":4096}`, 0},
		{"not a whole number", `{"general.architecture":"x","x.context_length":"32768"}`, 0},
		{"negative", `{"general.architecture":"x","x.context_length":-1}`, 0},
		{"none", `{}`, 0},
	} {
		var mi map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.info), &mi); err != nil {
			t.Fatal(err)
		}
		if got := contextLength(mi); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// TestParameterCount: general.parameter_count reads as Ollama writes parameter_size, checked
// against every captured /api/show that carries both.
func TestParameterCount(t *testing.T) {
	for _, name := range []string{"ollama-show-qwen2.5-0.5b.json", "ollama-show-qwen4-35b-a3b.json"} {
		var show struct {
			Details struct {
				ParameterSize string `json:"parameter_size"`
			} `json:"details"`
			ModelInfo map[string]json.RawMessage `json:"model_info"`
		}
		if err := json.Unmarshal(fixture(t, name), &show); err != nil {
			t.Fatal(err)
		}
		if got := parameterCount(show.ModelInfo); got == "" || got != show.Details.ParameterSize {
			t.Errorf("%s: %q from model_info, Ollama says %q", name, got, show.Details.ParameterSize)
		}
	}
	for n, want := range map[string]string{"8190735360": "8.2B", "7000000000": "7B", "494032768": "494.03M",
		"1000000": "1M", "135000": "135K", "999": "999", "1500000000000": "1500B", "0": "", "-5": "", `"7B"`: "", "1.5": ""} {
		if got := parameterCount(map[string]json.RawMessage{"general.parameter_count": json.RawMessage(n)}); got != want {
			t.Errorf("parameter_count %s: %q, want %q", n, got, want)
		}
	}
}

// TestDetectOllamaFromShow: a model /api/tags says nothing about gets what /api/show says, and
// a field neither gives stays empty.
func TestDetectOllamaFromShow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write([]byte(`{"version":"0.40.21"}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"a","details":{}},{"name":"b","details":{}},{"name":"c","details":{"parameter_size":"7B"}}]}`))
		case "/api/show":
			var req struct{ Model string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Model {
			case "a": // details empty, model_info has the count
				_, _ = w.Write([]byte(`{"details":{},"model_info":{"general.architecture":"x","general.parameter_count":3210000000,"x.context_length":8192}}`))
			case "b": // nothing at all
				_, _ = w.Write([]byte(`{"details":{},"model_info":{}}`))
			default: // tags already said 7B; show disagrees and loses
				_, _ = w.Write([]byte(`{"details":{"parameter_size":"6.9B","quantization_level":"Q8_0"},"model_info":{}}`))
			}
		}
	}))
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || len(models) != 3 {
		t.Fatalf("%+v %v", models, err)
	}
	if m := models[0]; m.Parameters != "3.2B" || m.Quantization != "" || m.ContextLength != 8192 || m.ContextLabel != "model maximum" {
		t.Errorf("a: %+v", m)
	}
	if m := models[1]; m.Parameters != "" || m.Quantization != "" || m.ContextLength != 0 || m.ContextLabel != "" {
		t.Errorf("b: %+v", m)
	}
	if m := models[2]; m.Parameters != "7B" || m.Quantization != "Q8_0" {
		t.Errorf("c: %+v", m)
	}
}

// TestOllamaNeedsVersion: something on Ollama's port that answers /api/version without a version
// is not taken for Ollama.
func TestOllamaNeedsVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write([]byte(`{}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if info, _, err := DetectAt(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), "no version") {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestDetectLMStudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(fixture(t, "lmstudio-v1-models.json"))
	}))
	defer srv.Close()
	info, models, err := detect(context.Background(), closedURL(t), srv.URL, closedURL(t), closedURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "LM Studio" || info.BaseURL != srv.URL || len(models) != 2 || models[0].Name != "qwen3:8b" {
		t.Fatalf("%+v %+v", info, models)
	}
}

func closedURL(t *testing.T) string {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := "http://" + l.Addr().String()
	_ = l.Close()
	return u
}

func TestDetectNone(t *testing.T) {
	urls := []string{closedURL(t), closedURL(t), closedURL(t), closedURL(t)}
	start := time.Now()
	_, _, err := detect(context.Background(), urls[0], urls[1], urls[2], urls[3])
	if err == nil {
		t.Fatal("expected error")
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	if first != "no AI model is running on this computer." {
		t.Fatalf("first line %q", first)
	}
	if strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error %q prints the probe errors", err)
	}
	var none *NoEngineError
	if !errors.As(err, &none) || len(none.Causes) != 4 {
		t.Fatalf("error %v keeps no probe detail", err)
	}
	for i, u := range urls {
		if !strings.Contains(none.Causes[i].Error(), strings.TrimPrefix(u, "http://")) {
			t.Fatalf("cause %q does not name %s", none.Causes[i], u)
		}
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("too slow")
	}
}

func TestDetectDefaultPortsNamed(t *testing.T) {
	// Detect's default error names the four well-known addresses.
	_, _, err := Detect(context.Background())
	if err == nil {
		return // an engine runs on this computer
	}
	for _, port := range []string{"11434", "1234", "8000", "8080"} {
		if !strings.Contains(err.Error(), port) {
			t.Fatalf("error %q lacks port %s", err, port)
		}
	}
}

// TestDetectAt: the engine at one configured address. A server that is not Ollama, vLLM or
// llama-server and sits off LM Studio's port is named by its shape, not its port.
func TestDetectAt(t *testing.T) {
	srv := ollamaServer(t)
	defer srv.Close()
	info, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || info.Name != "Ollama" || info.BaseURL != srv.URL || len(models) != 3 {
		t.Fatalf("%+v %+v %v", info, models, err)
	}
	lm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(fixture(t, "lmstudio-v1-models.json"))
	}))
	defer lm.Close()
	info, _, err = DetectAt(context.Background(), lm.URL)
	if err != nil || info.Name != "OpenAI-compatible server" || info.BaseURL != lm.URL {
		t.Fatalf("%+v %v", info, err)
	}
	u := closedURL(t)
	if _, _, err := DetectAt(context.Background(), u); err == nil || !strings.Contains(err.Error(), u) {
		t.Fatalf("error %v does not name %s", err, u)
	}
}

// The documented replies the stubs below return.
//
//	vLLM: GET /version is {"version": ...}; each /v1/models entry is a ModelCard with
//	  "owned_by": "vllm" and "max_model_len" (vllm/entrypoints/openai/ protocol.py, ModelCard; the
//	  route is in vllm/entrypoints/serve/instrumentator/basic.py).
//	llama-server: GET /props has default_generation_settings.n_ctx and model_path; each /v1/models
//	  entry has "owned_by": "llamacpp" (tools/server/README.md in ggml-org/llama.cpp, sections
//	  "GET /props" and "GET /v1/models").
const (
	vllmModels = `{"object":"list","data":[{"id":"Qwen/Qwen2.5-7B-Instruct","object":"model","created":1782096515,
"owned_by":"vllm","root":"Qwen/Qwen2.5-7B-Instruct","parent":null,"max_model_len":32768,"permission":[]}]}`
	llamaModels = `{"object":"list","data":[{"id":"../models/Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf","object":"model",
"created":1735142223,"owned_by":"llamacpp","meta":{"n_ctx_train":131072,"n_params":8030261312}}]}`
	llamaProps = `{"default_generation_settings":{"id":0,"n_ctx":8192,"params":{"n_predict":-1}},"total_slots":1,
"model_path":"../models/Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf","build_info":"b4000-abc"}`
)

// openAIStub answers the paths in routes with their bodies and 404s the rest.
func openAIStub(routes map[string]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := routes[r.URL.Path]; ok {
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
}

func TestDetectVLLM(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": vllmModels, "/version": `{"version":"0.10.2"}`})
	defer srv.Close()
	info, models, err := detect(context.Background(), closedURL(t), closedURL(t), srv.URL, closedURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "vLLM" || info.Version != "0.10.2" || info.BaseURL != srv.URL {
		t.Fatalf("info %+v", info)
	}
	if len(models) != 1 || models[0].Name != "Qwen/Qwen2.5-7B-Instruct" || models[0].ContextLength != 32768 || models[0].ContextLabel != ContextServed {
		t.Fatalf("models %+v", models)
	}
}

func TestDetectLlamaServer(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": llamaModels, "/props": llamaProps})
	defer srv.Close()
	info, models, err := detect(context.Background(), closedURL(t), closedURL(t), closedURL(t), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "llama.cpp llama-server" || info.BaseURL != srv.URL {
		t.Fatalf("info %+v", info)
	}
	if len(models) != 1 || models[0].ContextLength != 8192 || models[0].ContextLabel != ContextServed {
		t.Fatalf("models %+v", models)
	}
}

// The name comes from the reply, not the port: vLLM answering on LM Studio's, llama-server on
// vLLM's.
func TestEngineNamedByReplyNotPort(t *testing.T) {
	v := openAIStub(map[string]string{"/v1/models": vllmModels, "/version": `{"version":"0.10.2"}`})
	defer v.Close()
	l := openAIStub(map[string]string{"/v1/models": llamaModels, "/props": llamaProps})
	defer l.Close()
	info, _, err := detect(context.Background(), closedURL(t), v.URL, closedURL(t), closedURL(t))
	if err != nil || info.Name != "vLLM" {
		t.Fatalf("%+v %v", info, err)
	}
	info, _, err = detect(context.Background(), closedURL(t), closedURL(t), l.URL, closedURL(t))
	if err != nil || info.Name != "llama.cpp llama-server" {
		t.Fatalf("%+v %v", info, err)
	}
}

// No context from the server leaves the field empty.
func TestNoContextReported(t *testing.T) {
	v := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[{"id":"m","owned_by":"vllm"}]}`, "/version": `{"version":"0.10.2"}`})
	defer v.Close()
	_, models, err := detect(context.Background(), closedURL(t), closedURL(t), v.URL, closedURL(t))
	if err != nil || len(models) != 1 || models[0].ContextLength != 0 || models[0].ContextLabel != "" {
		t.Fatalf("%+v %v", models, err)
	}
	l := openAIStub(map[string]string{"/v1/models": llamaModels}) // no /props
	defer l.Close()
	_, models, err = detect(context.Background(), closedURL(t), closedURL(t), closedURL(t), l.URL)
	if err != nil || len(models) != 1 || models[0].ContextLength != 0 || models[0].ContextLabel != "" {
		t.Fatalf("%+v %v", models, err)
	}
}

func TestGenericOpenAIServer(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[{"id":"some-model","object":"model","owned_by":"someone"}]}`})
	defer srv.Close()
	info, models, err := detect(context.Background(), closedURL(t), closedURL(t), srv.URL, closedURL(t))
	if err != nil || info.Name != "OpenAI-compatible server" || len(models) != 1 || models[0].ContextLength != 0 {
		t.Fatalf("%+v %+v %v", info, models, err)
	}
	// LM Studio's own port keeps its name.
	info, _, err = detect(context.Background(), closedURL(t), srv.URL, closedURL(t), closedURL(t))
	if err != nil || info.Name != "LM Studio" {
		t.Fatalf("%+v %v", info, err)
	}
}

// Ollama first, then LM Studio, vLLM and llama-server: the first to answer wins.
func TestDetectOrder(t *testing.T) {
	ol := ollamaServer(t)
	defer ol.Close()
	lm := openAIStub(map[string]string{"/v1/models": `{"data":[{"id":"a"}]}`})
	defer lm.Close()
	v := openAIStub(map[string]string{"/v1/models": vllmModels, "/version": `{"version":"0.10.2"}`})
	defer v.Close()
	l := openAIStub(map[string]string{"/v1/models": llamaModels, "/props": llamaProps})
	defer l.Close()
	for _, tc := range []struct {
		name string
		urls [4]string
		want string
	}{
		{"all four answer", [4]string{ol.URL, lm.URL, v.URL, l.URL}, "Ollama"},
		{"no Ollama", [4]string{closedURL(t), lm.URL, v.URL, l.URL}, "LM Studio"},
		{"vLLM and llama-server", [4]string{closedURL(t), closedURL(t), v.URL, l.URL}, "vLLM"},
		{"llama-server alone", [4]string{closedURL(t), closedURL(t), closedURL(t), l.URL}, "llama.cpp llama-server"},
	} {
		info, _, err := detect(context.Background(), tc.urls[0], tc.urls[1], tc.urls[2], tc.urls[3])
		if err != nil || info.Name != tc.want {
			t.Errorf("%s: %+v %v", tc.name, info, err)
		}
	}
}

// Another server on 8000 or 8080 that answers something else is not an engine.
func TestUnrelatedServerNotDetected(t *testing.T) {
	for name, routes := range map[string]map[string]string{
		"web page":        {"/": "<html>hi</html>", "/v1/models": "<html>hi</html>"},
		"JSON, no models": {"/v1/models": `{"error":"unauthorized"}`, "/version": `{"version":"1.2"}`},
		"other API":       {"/api/models": `{"data":[]}`},
	} {
		srv := openAIStub(routes)
		_, _, err := detect(context.Background(), closedURL(t), closedURL(t), srv.URL, srv.URL)
		srv.Close()
		if err == nil {
			t.Errorf("%s was detected", name)
		}
	}
}

// The error names the four ports, on one line after the action.
func TestDetectNoneNamesFour(t *testing.T) {
	_, _, err := detect(context.Background(), "http://127.0.0.1:11434", "http://127.0.0.1:1234", "http://127.0.0.1:8000", "http://127.0.0.1:8080")
	if err == nil {
		t.Skip("an engine runs on this computer")
	}
	want := "(Looked for Ollama on port 11434, LM Studio on 1234, vLLM on 8000, llama-server on 8080.)"
	if lines := strings.Split(err.Error(), "\n"); len(lines) != 3 || lines[2] != want {
		t.Errorf("error %q lacks the last line %q", err, want)
	}
}

// TestDetectOllamaLoadedFirst: models currently loaded in /api/ps move ahead of unloaded models
// from /api/tags, so model 1 (the default when pressing Enter or with no terminal) is the model
// the engine has loaded.
func TestDetectOllamaLoadedFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write([]byte(`{"version":"0.40.21"}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"unloaded-huge:latest","details":{}},{"name":"active-model:latest","details":{}},{"name":"embed-tiny:latest","details":{}}]}`))
		case "/api/ps":
			_, _ = w.Write([]byte(`{"models":[{"name":"active-model:latest","model":"active-model:latest","context_length":32768}]}`))
		case "/api/show":
			_, _ = w.Write([]byte(`{"details":{},"model_info":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || len(models) != 3 {
		t.Fatalf("%+v %v", models, err)
	}
	if models[0].Name != "active-model:latest" {
		t.Fatalf("first model %q, want active-model:latest (loaded in /api/ps)", models[0].Name)
	}
}

// TestDetectOpenAIStrataAndContext: an OpenAI-compatible server that identifies itself as Strata
// through owned_by or its Server header is named Strata dynamically (never hardcoded to port 8080),
// and context_length or max_model_len from /v1/models is reported as served context.
func TestDetectOpenAIStrataAndContext(t *testing.T) {
	strataOwned := openAIStub(map[string]string{
		"/v1/models": `{"object":"list","data":[{"id":"qwen4-35b-a3b-unlocked","object":"model","owned_by":"strata","context_length":131072}]}`,
		"/version":   `{"version":"0.4.1"}`,
	})
	defer strataOwned.Close()
	info, models, err := DetectAt(context.Background(), strataOwned.URL)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != NameStrata || info.Version != "0.4.1" {
		t.Fatalf("owned_by strata: info %+v", info)
	}
	if len(models) != 1 || models[0].Name != "qwen4-35b-a3b-unlocked" || models[0].ContextLength != 131072 || models[0].ContextLabel != ContextServed {
		t.Fatalf("owned_by strata: models %+v", models)
	}

	// Server header dynamically names any OpenAI-compatible engine that identifies itself
	// (such as Strata or Warden) without hardcoding each engine name; generic HTTP servers stay generic.
	for _, tc := range []struct {
		header, wantName, wantVer string
	}{
		{"Strata/1.2.0", "Strata", "1.2.0"},
		{"Warden/0.3.0", "Warden", "0.3.0"},
		{"uvicorn", NameGeneric, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Server", tc.header)
			if r.URL.Path == "/v1/models" {
				_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen4-35b-a3b-unlocked","owned_by":"local","max_model_len":131072}]}`))
				return
			}
			http.NotFound(w, r)
		}))
		info, models, err = DetectAt(context.Background(), srv.URL)
		srv.Close()
		if err != nil {
			t.Fatalf("header %q: %v", tc.header, err)
		}
		if info.Name != tc.wantName || info.Version != tc.wantVer {
			t.Fatalf("header %q: info %+v, want (%q, %q)", tc.header, info, tc.wantName, tc.wantVer)
		}
		if len(models) != 1 || models[0].ContextLength != 131072 || models[0].ContextLabel != ContextServed {
			t.Fatalf("header %q: models %+v", tc.header, models)
		}
	}

	// An unidentified OpenAI server on port 8080 stays generic (nothing hardcoded to the port).
	generic := openAIStub(map[string]string{
		"/v1/models": `{"object":"list","data":[{"id":"some-model","owned_by":"someone","context_length":65536}]}`,
	})
	defer generic.Close()
	info, models, err = detect(context.Background(), closedURL(t), closedURL(t), closedURL(t), generic.URL)
	if err != nil || info.Name != NameGeneric || len(models) != 1 || models[0].ContextLength != 65536 || models[0].ContextLabel != ContextServed {
		t.Fatalf("generic on 8080: info %+v models %+v err %v", info, models, err)
	}
}

// TestDetectAllMultipleEngines: detectAll returns every answering engine across the four ports,
// recording whether each has a loaded/serving model.
func TestDetectAllMultipleEngines(t *testing.T) {
	olIdle := ollamaServer(t) // /api/ps returns 404 -> HasLoaded false
	defer olIdle.Close()
	strata := openAIStub(map[string]string{
		"/v1/models": `{"object":"list","data":[{"id":"qwen4-35b-a3b-unlocked","owned_by":"strata","context_length":131072}]}`,
	})
	defer strata.Close()
	found, err := detectAll(context.Background(), olIdle.URL, closedURL(t), closedURL(t), strata.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("got %d engines, want 2: %+v", len(found), found)
	}
	if found[0].Info.Name != "Ollama" || found[0].HasLoaded {
		t.Errorf("first engine %+v, want idle Ollama", found[0])
	}
	if found[1].Info.Name != NameStrata || !found[1].HasLoaded {
		t.Errorf("second engine %+v, want serving Strata", found[1])
	}
}

func TestProbeCapabilities(t *testing.T) {
	// Ollama reports chat only without probing /v1/*.
	ollamaHits := 0
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaHits++
		http.NotFound(w, r)
	}))
	defer olSrv.Close()
	got := ProbeCapabilities(t.Context(), olSrv.Client(), proto.EngineInfo{Name: "Ollama", BaseURL: olSrv.URL})
	if !slices.Equal(got, []string{proto.CapChat}) || ollamaHits != 0 {
		t.Fatalf("ollama: caps %v hits %d, want [chat] and 0 hits", got, ollamaHits)
	}

	// OpenAPI spec (/openapi.json) reports exact mounted endpoints in one GET.
	oaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.json" {
			_, _ = w.Write([]byte(`{"paths":{"/v1/audio/speech":{},"\/v1\/audio\/transcriptions":{}}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer oaSrv.Close()
	got = ProbeCapabilities(t.Context(), oaSrv.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: oaSrv.URL})
	if !slices.Equal(got, []string{proto.CapSpeech, proto.CapTranscriptions}) {
		t.Fatalf("openapi: caps %v, want [speech transcriptions]", got)
	}

	// Go ServeMux OPTIONS probe (405 Allow: POST) discovers endpoints without running POST handlers.
	postCalled := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { postCalled++ })
	mux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) { postCalled++ })
	muxSrv := httptest.NewServer(mux)
	defer muxSrv.Close()
	got = ProbeCapabilities(t.Context(), muxSrv.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: muxSrv.URL})
	if !slices.Equal(got, []string{proto.CapChat, proto.CapImages}) || postCalled != 0 {
		t.Fatalf("servemux: caps %v postCalled %d, want [chat images] and 0 POST calls", got, postCalled)
	}

	// Python BaseHTTPRequestHandler (OPTIONS -> 501) falls back to 1-byte malformed JSON POST probe.
	pySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			http.Error(w, "unsupported", http.StatusNotImplemented)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations" {
			http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
	}))
	defer pySrv.Close()
	got = ProbeCapabilities(t.Context(), pySrv.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: pySrv.URL})
	if !slices.Equal(got, []string{proto.CapImages}) {
		t.Fatalf("python 501 fallback: caps %v, want [images]", got)
	}

	// Catch-all CORS middleware (OPTIONS /* -> 204) is detected by the control probe and falls back to POST.
	corsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/audio/transcriptions" {
			http.Error(w, `{"error":"multipart required"}`, http.StatusUnsupportedMediaType)
			return
		}
		http.NotFound(w, r)
	}))
	defer corsSrv.Close()
	got = ProbeCapabilities(t.Context(), corsSrv.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: corsSrv.URL})
	if !slices.Equal(got, []string{proto.CapTranscriptions}) {
		t.Fatalf("cors fallback: caps %v, want [transcriptions]", got)
	}

	// Global 405 OPTIONS rejection (catch-all middleware) is caught by the control probe and falls back to POST.
	global405 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/audio/speech" {
			http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
	}))
	defer global405.Close()
	got = ProbeCapabilities(t.Context(), global405.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: global405.URL})
	if !slices.Equal(got, []string{proto.CapSpeech}) {
		t.Fatalf("global 405 fallback: caps %v, want [speech]", got)
	}

	// Server returning 404 to OPTIONS on POST-only routes falls back cleanly to POST probe.
	opt404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations" {
			http.Error(w, `{"error":"invalid JSON"}`, http.StatusUnprocessableEntity)
			return
		}
		http.NotFound(w, r)
	}))
	defer opt404.Close()
	got = ProbeCapabilities(t.Context(), opt404.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: opt404.URL})
	if !slices.Equal(got, []string{proto.CapImages}) {
		t.Fatalf("options 404 fallback: caps %v, want [images]", got)
	}

	// NormalizeCapabilities filters unknown entries, deduplicates and preserves canonical order.
	norm := proto.NormalizeCapabilities([]string{"bogus", "transcriptions", "IMAGES", "images", "chat"})
	if !slices.Equal(norm, []string{proto.CapChat, proto.CapImages, proto.CapTranscriptions}) {
		t.Fatalf("normalize: %v", norm)
	}
}

// TestProbeCapabilitiesGlobalJSONParser simulates servers like LM Studio or Express whose global
// JSON body parser rejects malformed JSON ("{") with HTTP 400 on every POST path before routing.
func TestProbeCapabilitiesGlobalJSONParser(t *testing.T) {
	lmStudio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost {
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, `{"error":"Unsupported Media Type. POST requests must use 'application/json'"}`, http.StatusUnsupportedMediaType)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			var parsed map[string]any
			if err := json.Unmarshal(body, &parsed); err != nil {
				http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
				return
			}
			if r.URL.Path == "/v1/chat/completions" {
				http.Error(w, `{"error":"messages required"}`, http.StatusBadRequest)
				return
			}
			http.NotFound(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	defer lmStudio.Close()

	got := ProbeCapabilities(t.Context(), lmStudio.Client(), proto.EngineInfo{Name: "LM Studio", BaseURL: lmStudio.URL})
	if !slices.Equal(got, []string{proto.CapChat}) {
		t.Fatalf("LM Studio global JSON parser: caps %v, want [chat]", got)
	}

	// If a server rejects even valid empty JSON {} on unknown control paths with 400/415/422,
	// probing falls back conservatively to [chat] instead of advertising every modality.
	catchAll400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
	}))
	defer catchAll400.Close()

	got = ProbeCapabilities(t.Context(), catchAll400.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: catchAll400.URL})
	if !slices.Equal(got, []string{proto.CapChat}) {
		t.Fatalf("catch-all 400 fallback: caps %v, want [chat]", got)
	}
}

// TestDetectPumas: Pumas Library is a gateway over several runtimes. It is named Pumas Library
// when its /v1/models entries say "owned_by": "pumas" or its Server header names Pumas, and the
// version comes from the Server header. The header wins over an owned_by that names a runtime
// behind it, such as llamacpp.
func TestDetectPumas(t *testing.T) {
	for _, tc := range []struct {
		name, header, models, wantVer string
	}{
		{"owned_by pumas, no header", "", string(fixture(t, "pumas-v1-models.json")), ""},
		{"owned_by pumas with Pumas header", "Pumas/0.9.0", string(fixture(t, "pumas-v1-models.json")), "0.9.0"},
		{"pumas-library header", "pumas-library/0.9.1 (linux)", `{"object":"list","data":[{"id":"m","owned_by":"local"}]}`, "0.9.1"},
		{"Pumas header over owned_by llamacpp", "Pumas/0.9.0", `{"object":"list","data":[{"id":"m","owned_by":"llamacpp"}]}`, "0.9.0"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.header != "" {
				w.Header().Set("Server", tc.header)
			}
			if r.URL.Path == "/v1/models" {
				_, _ = w.Write([]byte(tc.models))
				return
			}
			http.NotFound(w, r) // Pumas answers no /props or /version
		}))
		info, _, err := DetectAt(context.Background(), srv.URL)
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if info.Name != NamePumas || info.Version != tc.wantVer {
			t.Errorf("%s: info %+v, want (%q, %q)", tc.name, info, NamePumas, tc.wantVer)
		}
	}
	// Pumas on llama-server's port among the four default addresses is still Pumas Library.
	srv := openAIStub(map[string]string{"/v1/models": string(fixture(t, "pumas-v1-models.json"))})
	defer srv.Close()
	found, err := detectAll(context.Background(), closedURL(t), closedURL(t), closedURL(t), srv.URL)
	if err != nil || len(found) != 1 || found[0].Info.Name != NamePumas || !found[0].HasLoaded {
		t.Fatalf("detectAll: %+v %v", found, err)
	}
}

// TestDetectPerModelEngines: a gateway that fronts several runtimes says, for each /v1/models
// entry, which engine serves the model and which endpoints it serves. Detection reads both into
// the model, for Pumas Library and for any other server, and keeps reading context_length. A model
// without them has neither, so the box's own engine and capabilities apply to it.
func TestDetectPerModelEngines(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": string(fixture(t, "pumas-v1-models.json"))})
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	want := []proto.Model{
		{Name: "qwen3-8b-instruct-q4_k_m", ContextLength: 32768, ContextLabel: ContextServed,
			Engine: &proto.ModelEngine{Name: "llama.cpp", Version: "b1234"}, Capabilities: []string{proto.CapChat}},
		{Name: "flux2-klein-4b", Engine: &proto.ModelEngine{Name: "sd.cpp", Version: "master-ab12cd3"}, Capabilities: []string{proto.CapImages}},
		{Name: "kokoro-82m", Engine: &proto.ModelEngine{Name: "ONNX Runtime", Version: "1.22.0"}, Capabilities: []string{proto.CapSpeech}},
		{Name: "embeddinggemma-300m"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models\n got %+v\nwant %+v", models, want)
	}

	// Any OpenAI-compatible gateway may send the fields. Capabilities keep the known names in their
	// canonical order; an engine given as a bare string is a name; an engine without a name, or
	// with a name or version past 64 bytes, is left out; whitespace is trimmed.
	long := strings.Repeat("x", 65)
	other := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[` +
		`{"id":"a","owned_by":"openai","engine":" vllm ","capabilities":["Images","embeddings","chat","chat"]},` +
		`{"id":"b","owned_by":"openai","engine":{"version":"1.0"},"capabilities":["embeddings"]},` +
		`{"id":"c","owned_by":"openai","engine":{"name":"` + long + `"}},` +
		`{"id":"d","owned_by":"openai","engine":{"name":"exllamav3","version":"` + long + `"}},` +
		`{"id":"e","owned_by":"openai","engine":42,"capabilities":"chat"}]}`})
	defer other.Close()
	info, models, err := DetectAt(context.Background(), other.URL)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != NameGeneric {
		t.Errorf("info %+v, want %s", info, NameGeneric)
	}
	want = []proto.Model{
		{Name: "a", Engine: &proto.ModelEngine{Name: "vllm"}, Capabilities: []string{proto.CapChat, proto.CapImages}},
		{Name: "b"},
		{Name: "c"},
		{Name: "d", Engine: &proto.ModelEngine{Name: "exllamav3"}},
		{Name: "e"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("other gateway models\n got %+v\nwant %+v", models, want)
	}
}

// TestDetectModelDevice: a /v1/models entry's "device" is read, trimmed and lowercased, as the
// device the engine declares it runs the model on; an entry without one leaves it empty.
func TestDetectModelDevice(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[
{"id":"a","object":"model","device":" CPU "},{"id":"b","object":"model","device":"cuda"},{"id":"c","object":"model"}]}`})
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range models {
		got = append(got, m.Device)
	}
	if strings.Join(got, ",") != "cpu,cuda," {
		t.Fatalf("devices %q", got)
	}
}
