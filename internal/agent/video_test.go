package agent

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestVideoRelaySyncAndAsync verifies ct-agent relays both synchronous POST /v1/videos (returning
// raw video/mp4, as FastAPI/Diffusers servers do) and asynchronous OpenAI/ComfyUI job routes
// (POST /v1/videos -> GET /v1/videos/{id} -> GET /v1/videos/{id}/content), probes the videos
// capability via FastAPI's /openapi.json, refuses unshared models and disallowed paths, and
// enforces --allow-endpoints.
func TestVideoRelaySyncAndAsync(t *testing.T) {
	mp4Reply := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, bytes.Repeat([]byte{0x12, 0x34, 0x56, 0x78}, 16000)...)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"openapi":"3.1.0","paths":{"/v1/models":{},"\/v1\/videos":{}}}`)
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"wan2.1-t2v-1.3b","object":"model"},{"id":"private-video","object":"model"}]}`)
	})
	mux.HandleFunc("POST /v1/videos", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"async":true`) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"vid_job_01","status":"queued"}`)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(mp4Reply)
	})
	mux.HandleFunc("GET /v1/videos/vid_job_01", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"vid_job_01","status":"completed","progress":100}`)
	})
	mux.HandleFunc("GET /v1/videos/vid_job_01/content", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(mp4Reply)
	})

	eng := httptest.NewServer(mux)
	t.Cleanup(eng.Close)

	// FastAPI /openapi.json capability detection finds "videos".
	caps := engine.ProbeCapabilities(t.Context(), eng.Client(), proto.EngineInfo{Name: engine.NameGeneric, BaseURL: eng.URL})
	if !slices.Equal(caps, []string{proto.CapVideos}) {
		t.Fatalf("ProbeCapabilities = %v, want [videos]", caps)
	}

	gw := newFakeGateway(t)
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.URL, "wan2.1-t2v-1.3b")
	startRun(t, env)
	c := gw.next(t)

	// 1. Synchronous POST /v1/videos returning raw video/mp4 (> 32 KiB, multiple frames).
	a := c.do(1, http.MethodPost, "/v1/videos", `{"model":"wan2.1-t2v-1.3b","prompt":"SECRET_VIDEO_PROMPT","seed":42}`)
	if a.head.Status != http.StatusOK || a.head.Header["Content-Type"] != "video/mp4" || !bytes.Equal(bytes.Join(a.bodies, nil), mp4Reply) {
		t.Fatalf("sync video: head=%+v len=%d want=%d", a.head, len(bytes.Join(a.bodies, nil)), len(mp4Reply))
	}

	// 2. Async POST /v1/videos -> GET /v1/videos/{id} -> GET /v1/videos/{id}/content.
	a = c.do(2, http.MethodPost, "/v1/videos", `{"model":"wan2.1-t2v-1.3b","prompt":"comfy prompt","async":true}`)
	if a.head.Status != http.StatusOK || !strings.Contains(a.body(), `"id":"vid_job_01"`) {
		t.Fatalf("async create: head=%+v body=%q", a.head, a.body())
	}
	a = c.do(3, http.MethodGet, "/v1/videos/vid_job_01", "")
	if a.head.Status != http.StatusOK || !strings.Contains(a.body(), `"status":"completed"`) {
		t.Fatalf("async poll: head=%+v body=%q", a.head, a.body())
	}
	a = c.do(4, http.MethodGet, "/v1/videos/vid_job_01/content", "")
	if a.head.Status != http.StatusOK || a.head.Header["Content-Type"] != "video/mp4" || !bytes.Equal(bytes.Join(a.bodies, nil), mp4Reply) {
		t.Fatalf("async download: head=%+v len=%d", a.head, len(bytes.Join(a.bodies, nil)))
	}

	// 3. Unshared model and traversal paths are refused locally.
	a = c.do(5, http.MethodPost, "/v1/videos", `{"model":"private-video","prompt":"nope"}`)
	if a.head.Status != http.StatusBadRequest {
		t.Errorf("unshared video model status = %d, want 400", a.head.Status)
	}
	for _, bad := range []string{"/v1/videos/../health", "/v1/videos/a/b/c", "/v1/videos/"} {
		a = c.do(6, http.MethodGet, bad, "")
		if a.head.Status != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", bad, a.head.Status)
		}
	}

	// 4. Prompt text never appears in agent logs.
	if strings.Contains(out.String(), "SECRET_VIDEO_PROMPT") {
		t.Errorf("agent log leaked prompt text: %s", out.String())
	}
}
