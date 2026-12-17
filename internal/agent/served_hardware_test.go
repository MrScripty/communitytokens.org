package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// deviceEngine is an OpenAI-compatible engine whose /v1/models entries carry the given devices.
func deviceEngine(t *testing.T, devices ...string) *httptest.Server {
	t.Helper()
	var data []string
	for i, d := range devices {
		e := `{"id":"m` + string(rune('1'+i)) + `","object":"model"`
		if d != "" {
			e += `,"device":"` + d + `"`
		}
		data = append(data, e+"}")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"object":"list","data":[`+strings.Join(data, ",")+`]}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// servedCases: the card leaves out the GPU only when the engine declares every shared model on
// the CPU; an undeclared or GPU device keeps the hardware the probe read.
var servedCases = []struct {
	name    string
	devices []string
	wantGPU bool
}{
	{"all on cpu", []string{"cpu", "CPU"}, false},
	{"one on gpu", []string{"cpu", "cuda"}, true},
	{"undeclared", []string{"", ""}, true},
}

func TestEnrollServedHardware(t *testing.T) {
	for _, tc := range servedCases {
		t.Run(tc.name, func(t *testing.T) {
			eng := deviceEngine(t, tc.devices...)
			var card proto.Card
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/enroll/redeem":
					var req struct{ Card proto.Card }
					_ = json.NewDecoder(r.Body).Decode(&req)
					card = req.Card
					_, _ = io.WriteString(w, `{"redeem_secret":"sec","confirm_code":"123456"}`)
				case "/api/enroll/token":
					_, _ = io.WriteString(w, `{"box":"kk-m2","token":"ctb_tok"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(gw.Close)
			env, out := newTestEnv(t, eng.URL)
			if err := Enroll(context.Background(), env, "CODE123", gw.URL, "all"); err != nil {
				t.Fatalf("Enroll: %v\n%s", err, out)
			}
			checkServedHardware(t, card.Hardware, tc.wantGPU)
			if !tc.wantGPU && !strings.Contains(out.String(), "declares every shared model on the CPU") {
				t.Errorf("no reason line in:\n%s", out)
			}
		})
	}
}

func TestRunServedHardware(t *testing.T) {
	for _, tc := range servedCases {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := deviceEngine(t, tc.devices...), newFakeGateway(t)
			env, _ := newTestEnv(t, "")
			names := []string{"m1", "m2"}
			saveTestConfig(t, env, gw.srv.URL, eng.URL, names...)
			startRun(t, env)
			checkServedHardware(t, gw.next(t).hello.Card.Hardware, tc.wantGPU)
		})
	}
}

func checkServedHardware(t *testing.T, h proto.Hardware, wantGPU bool) {
	t.Helper()
	if h.Chip != testHardware.Chip || h.MemoryGB != testHardware.MemoryGB {
		t.Errorf("chip or memory changed: %+v", h)
	}
	if gotGPU := h.GPU != "" || h.GPUCores > 0; gotGPU != wantGPU {
		t.Errorf("hardware %+v, want GPU %v", h, wantGPU)
	}
}
