package engine

import (
	"context"
	"encoding/json"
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
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ollamaServer(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			w.Write(fixture(t, "ollama-version.json"))
		case "/api/tags":
			w.Write(fixture(t, "ollama-tags.json"))
		case "/api/show":
			var req struct{ Model, Name string }
			json.NewDecoder(r.Body).Decode(&req)
			n := req.Model
			if n == "" {
				n = req.Name
			}
			switch n {
			case "qwen2.5:0.5b":
				w.Write(fixture(t, "ollama-show-qwen2.5-0.5b.json"))
			case "qwen4:35b-a3b":
				w.Write(fixture(t, "ollama-show-qwen4-35b-a3b.json"))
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
	// context length; /api/show gives all three.
	q4 := models[by["qwen4:35b-a3b"]]
	if q4.Quantization != "nvfp4" || q4.Parameters != "56.8B" || q4.ContextLength != 1048576 {
		t.Fatalf("qwen4 %+v", q4)
	}
	if q := models[by["qwen2.5:0.5b"]]; q.Parameters != "494.03M" || q.ContextLength != 32768 {
		t.Fatalf("qwen2.5 %+v", q)
	}
	if q := models[by["qwen3:8b"]]; q.Parameters != "8.2B" || q.ContextLength != 40960 {
		t.Fatalf("qwen3 %+v", q)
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
			w.Write([]byte(`{"version":"0.40.21"}`))
		case "/api/tags":
			w.Write([]byte(`{"models":[{"name":"a","details":{}},{"name":"b","details":{}},{"name":"c","details":{"parameter_size":"7B"}}]}`))
		case "/api/show":
			var req struct{ Model string }
			json.NewDecoder(r.Body).Decode(&req)
			switch req.Model {
			case "a": // details empty, model_info has the count
				w.Write([]byte(`{"details":{},"model_info":{"general.architecture":"x","general.parameter_count":3210000000,"x.context_length":8192}}`))
			case "b": // nothing at all
				w.Write([]byte(`{"details":{},"model_info":{}}`))
			default: // tags already said 7B; show disagrees and loses
				w.Write([]byte(`{"details":{"parameter_size":"6.9B","quantization_level":"Q8_0"},"model_info":{}}`))
			}
		}
	}))
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || len(models) != 3 {
		t.Fatalf("%+v %v", models, err)
	}
	if m := models[0]; m.Parameters != "3.2B" || m.Quantization != "" || m.ContextLength != 8192 {
		t.Errorf("a: %+v", m)
	}
	if m := models[1]; m.Parameters != "" || m.Quantization != "" || m.ContextLength != 0 {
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
			w.Write([]byte(`{}`))
		case "/api/tags":
			w.Write([]byte(`{"models":[]}`))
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
		w.Write(fixture(t, "lmstudio-v1-models.json"))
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
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := "http://" + l.Addr().String()
	l.Close()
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
		w.Write(fixture(t, "lmstudio-v1-models.json"))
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
