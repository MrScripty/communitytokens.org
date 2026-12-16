package integration

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// makeTestCollagePNG builds a synthetic 2x2 photographic collage (480x480) separated by crisp
// 8px black gutters so community-chronicles.py's adaptive segmenter exercises multi-panel
// splitting (when Pillow is available) or standalone fallback cleanly.
func makeTestCollagePNG(t *testing.T) []byte {
	t.Helper()
	const w, h = 480, 480
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Fill background black (gutters).
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
		}
	}
	panels := []struct {
		x0, y0, x1, y1 int
		c              color.RGBA
	}{
		{0, 0, 236, 236, color.RGBA{200, 90, 70, 255}},
		{244, 0, 480, 236, color.RGBA{70, 160, 210, 255}},
		{0, 244, 236, 480, color.RGBA{90, 190, 110, 255}},
		{244, 244, 480, 480, color.RGBA{220, 180, 75, 255}},
	}
	for _, p := range panels {
		for y := p.y0; y < p.y1; y++ {
			for x := p.x0; x < p.x1; x++ {
				img.SetRGBA(x, y, p.c)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestCommunityChroniclesPipeline exercises examples/community-chronicles.py end-to-end against a
// loopback unified-gateway stub serving three nodes ("sev", "apr", "sev-mac-mini"), verifying
// Strategy A whole-collage + Strategy B panel-level + Strategy C synthesis fan-out, governance
// guardrails, per-node telemetry & credits, CSP-safe CommunityChronicles.exe HTML (<4 MiB),
// flexible multi-node showcase_payload.json, and zero API-key leakage.
func TestCommunityChroniclesPipeline(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	var calls atomic.Int64
	nodes := []string{"sev", "apr", "sev-mac-mini"}
	const wantKey = "ctk_testkeyforchroniclespipeline12"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantKey {
			http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen3.5:4b","object":"model","replicas":3,"nodes":["sev","apr","sev-mac-mini"],"capabilities":["chat"]}]}`))
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantKey {
			http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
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

		// Simulate one truncated/empty JSON response on the very first call to verify automatic retry.
		if n == 1 {
			resp := map[string]any{
				"communitytokens": map[string]string{"node": node, "model": "qwen3.5:4b", "node_kind": "dedicated"},
				"id":              "chatcmpl-truncated",
				"object":          "chat.completion",
				"model":           "qwen3.5:4b",
				"choices":         []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": `{"title": "Truncated`}}},
				"usage":           map[string]int{"prompt_tokens": 30, "completion_tokens": 5, "total_tokens": 35},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		// Return tailored JSON depending on whether this is Strategy C synthesis or Vision/OCR.
		rawReq, _ := json.Marshal(req.Messages)
		content := `{"title":"Vancouver AI Gathering","caption":"Community members gathered at a presentation stage with slides.","visible_text":["Vancouver AI","Squatchies 2025"],"panel_type":"documentary_photo","themes":["community","public-ai"]}`
		if strings.Contains(string(rawReq), "Strategy C") {
			content = `{"chronicle_summary":"Community gathering documenting Vancouver AI presentations and collaborative workshops.","strategy_a_vs_b_delta":"Panel-level inference recovered stage signage missed at whole-collage scale.","suggested_event_title":"Squatchies Awards 2025","suggested_date":"2025-12","extracted_signage":["Vancouver AI","Squatchies 2025"]}`
		}
		resp := map[string]any{
			"communitytokens": map[string]string{
				"node":      node,
				"model":     "qwen3.5:4b",
				"node_kind": "dedicated",
			},
			"id":     "chatcmpl-chronicles",
			"object": "chat.completion",
			"model":  "qwen3.5:4b",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": content,
				},
			}},
			"usage": map[string]int{"prompt_tokens": 30, "completion_tokens": 20, "total_tokens": 50},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	inDir := t.TempDir()
	collageBytes := makeTestCollagePNG(t)
	if err := os.WriteFile(filepath.Join(inDir, "001_squatchies_2025.png"), collageBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	standaloneImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			standaloneImg.SetRGBA(x, y, color.RGBA{40, 120, 200, 255})
		}
	}
	var standaloneBuf bytes.Buffer
	if err := png.Encode(&standaloneBuf, standaloneImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inDir, "002_standalone.png"), standaloneBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(t.TempDir(), "events.json")
	if err := os.WriteFile(eventsPath, []byte(`{"001_squatchies_2025.png":{"event_name":"Squatchies Awards 2025","event_date":"2025-12","venue":"Vancouver","narrative":"Opening night of the annual Vancouver AI retrospective."}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "chronicles-out")
	script := filepath.Join("..", "..", "examples", "community-chronicles.py")
	cmd := exec.CommandContext(t.Context(), py, script, //nolint:gosec // G204: test runs local repo example script
		"--input", inDir,
		"--out", outDir,
		"--events", eventsPath,
		"--base-url", srv.URL+"/v1",
		"--model", "qwen3.5:4b",
		"--workers", "3",
		"--git-init",
	)
	cmd.Env = append(os.Environ(), "CT_API_KEY="+wantKey)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("community-chronicles.py failed: %v\n%s", err, out)
	}

	// Verify chronicles.json, showcase.html, showcase_payload.json, README.md, and events.template.json.
	dataBytes, err := os.ReadFile(filepath.Join(outDir, "chronicles.json")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatalf("read chronicles.json: %v", err)
	}
	if strings.Contains(string(dataBytes), wantKey) {
		t.Fatal("chronicles.json leaked CT_API_KEY")
	}
	var report struct {
		Summary struct {
			SourceImages    int `json:"source_images"`
			PanelsDetected  int `json:"panels_detected"`
			TasksCompleted  int `json:"tasks_completed"`
			UniqueNodes     int `json:"unique_nodes"`
			ExactDuplicates int `json:"exact_duplicates"`
		} `json:"summary"`
		Credits []struct {
			Node  string `json:"node"`
			Tasks int    `json:"tasks"`
		} `json:"credits"`
		Events []struct {
			Filename      string `json:"filename"`
			HumanMetadata struct {
				EventName string `json:"event_name"`
			} `json:"human_metadata"`
			StrategyC struct {
				ChronicleSummary string `json:"chronicle_summary"`
			} `json:"strategy_c"`
		} `json:"events"`
	}
	if err := json.Unmarshal(dataBytes, &report); err != nil {
		t.Fatalf("decode chronicles.json: %v", err)
	}
	if report.Summary.SourceImages != 2 || report.Summary.TasksCompleted < 4 || report.Summary.UniqueNodes < 2 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	if len(report.Events) != 2 || report.Events[0].HumanMetadata.EventName != "Squatchies Awards 2025" {
		t.Fatalf("unexpected events: %+v", report.Events)
	}
	if !strings.Contains(report.Events[0].StrategyC.ChronicleSummary, "Vancouver AI") {
		t.Errorf("missing Strategy C summary: %+v", report.Events[0].StrategyC)
	}

	htmlBytes, err := os.ReadFile(filepath.Join(outDir, "showcase.html")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatalf("read showcase.html: %v", err)
	}
	html := string(htmlBytes)
	if len(htmlBytes) >= 4<<20 {
		t.Errorf("showcase.html is %d bytes, must stay under 4 MiB", len(htmlBytes))
	}
	if strings.Contains(html, "<script") {
		t.Error("showcase.html must contain zero <script> tags under showcasePreviewCSP")
	}
	if strings.Contains(html, wantKey) {
		t.Error("showcase.html leaked CT_API_KEY")
	}
	for _, want := range []string{
		"CommunityChronicles.exe",
		"From Squatchies to Squatchies",
		"EXPERIMENTAL RESEARCH SHOWCASE",
		"Historical accuracy remains subject to human curator verification by <strong>APR (April Ai)</strong>.",
		"not a finalized or historically verified archive.",
		"SHA-256",
		"Squatchies Awards 2025",
		"Distributed Compute Telemetry",
		"Community Compute Credits",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("showcase.html missing %q", want)
		}
	}
	noticeIdx := strings.Index(html, "EXPERIMENTAL RESEARCH SHOWCASE")
	creditsIdx := strings.Index(html, "Community Compute Credits")
	if noticeIdx < 0 || creditsIdx < 0 || noticeIdx > creditsIdx {
		t.Errorf("EXPERIMENTAL RESEARCH SHOWCASE banner must appear at the top before Community Compute Credits (notice=%d, credits=%d)", noticeIdx, creditsIdx)
	}

	payloadBytes, err := os.ReadFile(filepath.Join(outDir, "showcase_payload.json")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatalf("read showcase_payload.json: %v", err)
	}
	var payload struct {
		Title string `json:"title"`
		Nodes []struct {
			Box   string `json:"box"`
			Model string `json:"model"`
			Role  string `json:"role"`
		} `json:"nodes"`
		HTML string `json:"html"`
	}
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("decode showcase_payload.json: %v", err)
	}
	if len(payload.Nodes) < 2 || payload.HTML == "" {
		t.Fatalf("unexpected showcase_payload.json: nodes=%+v html_len=%d", payload.Nodes, len(payload.HTML))
	}

	if _, err := os.Stat(filepath.Join(outDir, "events.template.json")); err != nil {
		t.Errorf("expected events.template.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, ".git", "HEAD")); err != nil {
		t.Errorf("expected initialized git repo: %v", err)
	}

	// Verify --resume skips already-complete valid tasks (making zero extra chat calls).
	callsBeforeResume := calls.Load()
	resumeCmd := exec.CommandContext(t.Context(), py, script, //nolint:gosec // G204: test runs local repo example script
		"--input", inDir,
		"--out", outDir,
		"--events", eventsPath,
		"--base-url", srv.URL+"/v1",
		"--model", "qwen3.5:4b",
		"--workers", "3",
		"--resume",
	)
	resumeCmd.Env = append(os.Environ(), "CT_API_KEY="+wantKey)
	resumeOut, err := resumeCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("community-chronicles.py --resume failed: %v\n%s", err, resumeOut)
	}
	if got := calls.Load(); got != callsBeforeResume {
		t.Errorf("--resume made %d unexpected extra chat calls (want 0)", got-callsBeforeResume)
	}
}
