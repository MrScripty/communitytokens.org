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
	q4 := models[by["qwen4:35b-a3b"]]
	if q4.Quantization != "Q4_K_M" || q4.Parameters != "35B" || q4.ContextLength != 262144 {
		t.Fatalf("qwen4 %+v", q4)
	}
	if q := models[by["qwen2.5:0.5b"]]; q.Parameters != "494.03M" || q.ContextLength != 32768 {
		t.Fatalf("qwen2.5 %+v", q)
	}
	if q := models[by["qwen3:8b"]]; q.Parameters != "8.2B" || q.ContextLength != 40960 {
		t.Fatalf("qwen3 %+v", q)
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
