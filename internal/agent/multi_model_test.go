package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func newAudioStubServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"list","data":[
{"id":"kokoro-82m","object":"model"},
{"id":"whisper-large-v3","object":"model"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestConfigureMultiModel verifies ct-agent configure supports switching an existing box to
// multiple models via comma-separated --model, --model all, and interactive "1,2" / "all" answers,
// deduplicating entries and refusing unknown models without overwriting config.json.
func TestConfigureMultiModel(t *testing.T) {
	audioSrv := newAudioStubServer(t)

	for _, tc := range []struct {
		name  string
		flag  string
		input string
		want  []string
	}{
		{"comma list", "kokoro-82m,whisper-large-v3", "", []string{"kokoro-82m", "whisper-large-v3"}},
		{"comma list with spaces and duplicate", " whisper-large-v3 , kokoro-82m , whisper-large-v3 ", "", []string{"whisper-large-v3", "kokoro-82m"}},
		{"keyword all", "all", "", []string{"kokoro-82m", "whisper-large-v3"}},
		{"interactive comma indices", "", "1,2\n", []string{"kokoro-82m", "whisper-large-v3"}},
		{"interactive all", "", "all\n", []string{"kokoro-82m", "whisper-large-v3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newTestEnv(t, "")
			saveTestConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:11434", "qwen4:35b-a3b")
			env.EngineURL = audioSrv.URL
			if tc.input != "" {
				env.In = strings.NewReader(tc.input)
			}
			if err := Configure(context.Background(), env, tc.flag); err != nil {
				t.Fatalf("Configure(%q): %v", tc.flag, err)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.Models, tc.want) {
				t.Errorf("saved models %q, want %q", cfg.Models, tc.want)
			}
			if cfg.EngineBaseURL != audioSrv.URL {
				t.Errorf("saved engine %q, want %q", cfg.EngineBaseURL, audioSrv.URL)
			}
		})
	}

	t.Run("unknown model in list leaves config untouched", func(t *testing.T) {
		env, _ := newTestEnv(t, "")
		saveTestConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:11434", "qwen4:35b-a3b")
		env.EngineURL = audioSrv.URL
		err := Configure(context.Background(), env, "kokoro-82m,missing-model")
		if err == nil || !strings.Contains(err.Error(), "missing-model") {
			t.Fatalf("got err %v, want missing-model error", err)
		}
		cfg, err := LoadConfig(env.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(cfg.Models, []string{"qwen4:35b-a3b"}) {
			t.Fatalf("config overwritten on error: %+v", cfg)
		}
	})
}

// TestEnrollMultiModel verifies ct-agent enroll with --model a,b puts every selected model on the
// enrollment card and in config.json.
func TestEnrollMultiModel(t *testing.T) {
	audioSrv := newAudioStubServer(t)
	var gotCardModels []string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/enroll/redeem":
			var req struct {
				Card struct {
					Models []struct{ Name string }
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			for _, m := range req.Card.Models {
				gotCardModels = append(gotCardModels, m.Name)
			}
			_, _ = io.WriteString(w, `{"redeem_secret":"sec","confirm_code":"123456"}`)
		case "/api/enroll/token":
			_, _ = io.WriteString(w, `{"box":"kk-m2","token":"ctb_tok"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gw.Close)

	env, _ := newTestEnv(t, "")
	env.EngineURL = audioSrv.URL
	if err := Enroll(context.Background(), env, "CODE123", gw.URL, "kokoro-82m,whisper-large-v3"); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	want := []string{"kokoro-82m", "whisper-large-v3"}
	if !slices.Equal(gotCardModels, want) {
		t.Errorf("card models %q, want %q", gotCardModels, want)
	}
	cfg, err := LoadConfig(env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Models, want) {
		t.Errorf("saved models %q, want %q", cfg.Models, want)
	}
}
