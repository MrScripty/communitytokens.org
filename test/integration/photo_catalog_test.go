package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// tinyTestPNG is a valid 1x1 PNG so photo-catalog.py probes dimensions and sends it cleanly.
var tinyTestPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x60, 0x60, 0xf8, 0x0f,
	0x00, 0x01, 0x04, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb4, 0x00, 0x00, 0x00,
	0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

// TestPhotoCatalogBatchExample exercises examples/photo-catalog.py end-to-end against a loopback
// unified-gateway stub serving two replicated vision nodes ("sev" and "sev-mac-mini"), verifying
// parallel fan-out, Community Compute Credits in catalog.json and README.md, git repo creation,
// and zero API-key leakage.
func TestPhotoCatalogBatchExample(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	var calls atomic.Int64
	nodes := []string{"sev", "sev-mac-mini"}
	const wantKey = "ctk_testkeyforphotocatalog123456"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantKey {
			http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen3.5:4b","object":"model","replicas":2,"nodes":["sev","sev-mac-mini"],"capabilities":["chat"]}]}`))
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantKey {
			http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		node := nodes[int(n-1)%len(nodes)]
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-CT-Box", node)
		w.Header().Set("X-CT-Model", "qwen3.5:4b")
		w.Header().Set("X-CT-Node-Kind", "dedicated")
		resp := map[string]any{
			"communitytokens": map[string]string{
				"node":      node,
				"model":     "qwen3.5:4b",
				"node_kind": "dedicated",
			},
			"id":     "chatcmpl-test",
			"object": "chat.completion",
			"model":  "qwen3.5:4b",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"title":"Vancouver Harbor","caption":"Calm water with mountains.","tags":["vancouver","water"],"objects":["mountain","water"],"scene":"outdoors","colors":["blue","green"],"alt_text":"Harbor view."}`,
				},
			}},
			"usage": map[string]int{"prompt_tokens": 20, "completion_tokens": 15, "total_tokens": 35},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	inDir := t.TempDir()
	for _, name := range []string{"01-harbor.png", "02-forest.png", "03-sunset.png", "04-bridge.png"} {
		if err := os.WriteFile(filepath.Join(inDir, name), tinyTestPNG, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outDir := filepath.Join(t.TempDir(), "archive-repo")
	script := filepath.Join("..", "..", "examples", "photo-catalog.py")

	cmd := exec.CommandContext(t.Context(), py, script, //nolint:gosec // G204: test runs local repo example script
		"--input", inDir,
		"--out", outDir,
		"--base-url", srv.URL+"/v1",
		"--model", "qwen3.5:4b",
		"--workers", "2",
		"--copy-photos",
		"--git-init",
	)
	cmd.Env = append(os.Environ(), "CT_API_KEY="+wantKey)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("photo-catalog.py failed: %v\n%s", err, out)
	}

	catBytes, err := os.ReadFile(filepath.Join(outDir, "catalog.json")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatalf("read catalog.json: %v", err)
	}
	if strings.Contains(string(catBytes), wantKey) {
		t.Fatal("catalog.json leaked CT_API_KEY")
	}
	var cat struct {
		Summary struct {
			PhotosCompleted int `json:"photos_completed"`
			UniqueNodes     int `json:"unique_nodes"`
		} `json:"summary"`
		Credits []struct {
			Node   string `json:"node"`
			Photos int    `json:"photos"`
		} `json:"credits"`
		Items []struct {
			File struct {
				Filename string `json:"filename"`
			} `json:"file"`
		} `json:"items"`
	}
	if err := json.Unmarshal(catBytes, &cat); err != nil {
		t.Fatalf("decode catalog.json: %v", err)
	}
	if cat.Summary.PhotosCompleted != 4 || cat.Summary.UniqueNodes != 2 {
		t.Fatalf("summary = %+v, want 4 completed across 2 nodes", cat.Summary)
	}
	if len(cat.Items) != 4 || cat.Items[0].File.Filename != "01-harbor.png" || cat.Items[3].File.Filename != "04-bridge.png" {
		t.Fatalf("items ordering wrong: %+v", cat.Items)
	}

	readmeBytes, err := os.ReadFile(filepath.Join(outDir, "README.md")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readme := string(readmeBytes)
	if strings.Contains(readme, wantKey) {
		t.Fatal("README.md leaked CT_API_KEY")
	}
	for _, want := range []string{"Community Compute Credits", "https://communitytokens.org/hero/sev", "https://communitytokens.org/hero/sev-mac-mini", "photos/01-harbor.png"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(outDir, ".git", "HEAD")); err != nil {
		t.Errorf("expected initialized git repo: %v", err)
	}
}
