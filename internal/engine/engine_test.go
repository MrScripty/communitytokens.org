package engine

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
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
	info, models, err := detect(context.Background(), srv.URL, "http://127.0.0.1:1")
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
		if got := numCtx(params); got != want {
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
	info, models, err := detect(context.Background(), "http://127.0.0.1:1", srv.URL)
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
	a, b := closedURL(t), closedURL(t)
	start := time.Now()
	_, _, err := detect(context.Background(), a, b)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, u := range []string{a, b} {
		if !strings.Contains(err.Error(), strings.TrimPrefix(u, "http://")) {
			t.Fatalf("error %q does not name %s", err, u)
		}
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("too slow")
	}
}

func TestDetectDefaultPortsNamed(t *testing.T) {
	// Detect's default error names both well-known ports.
	_, _, err := Detect(context.Background())
	if err != nil && (!strings.Contains(err.Error(), "11434") || !strings.Contains(err.Error(), "1234")) {
		t.Fatalf("error %q", err)
	}
}

// TestDetectAt: the engine at one configured address, Ollama or LM Studio.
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
	if err != nil || info.Name != "LM Studio" || info.BaseURL != lm.URL {
		t.Fatalf("%+v %v", info, err)
	}
	u := closedURL(t)
	if _, _, err := DetectAt(context.Background(), u); err == nil || !strings.Contains(err.Error(), u) {
		t.Fatalf("error %v does not name %s", err, u)
	}
}
