package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestDetectAtSendsKey: detection sends the key from WithKey as a bearer token on every probe, and
// sends no Authorization header without one.
func TestDetectAtSendsKey(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write(fixture(t, "ollama-version.json"))
		case "/api/tags":
			_, _ = w.Write(fixture(t, "ollama-tags.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	for _, tc := range []struct{ key, want string }{{"ek_1", "Bearer ek_1"}, {"", ""}} {
		mu.Lock()
		seen = nil
		mu.Unlock()
		if _, _, err := DetectAt(WithKey(context.Background(), tc.key), srv.URL); err != nil {
			t.Fatalf("detect with key %q: %v", tc.key, err)
		}
		mu.Lock()
		if len(seen) == 0 {
			t.Fatal("no probe reached the engine")
		}
		for _, a := range seen {
			if a != tc.want {
				t.Errorf("key %q: a probe carried %q", tc.key, a)
			}
		}
		mu.Unlock()
	}
}
