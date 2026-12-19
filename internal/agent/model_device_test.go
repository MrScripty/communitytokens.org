package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// deviceModels is an OpenAI-compatible model list whose entries say where the engine runs each
// model: one on the CPU, one on a CUDA GPU, one that does not say.
const deviceModels = `{"object":"list","data":[` +
	`{"id":"small-cpu","object":"model","owned_by":"x","device":"cpu"},` +
	`{"id":"big-gpu","object":"model","owned_by":"x","device":"cuda"},` +
	`{"id":"plain","object":"model","owned_by":"x"}]}`

func deviceEngine(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, deviceModels)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

var wantDeviceModels = []proto.Model{{Name: "small-cpu", Device: "cpu"}, {Name: "big-gpu", Device: "cuda"}, {Name: "plain"}}

// TestRunCardModelDevices: the card run sends keeps this computer's hardware as the probe read it,
// GPU included, and each shared model carries the device the engine runs it on, or none when the
// engine does not say (ADR 0039).
func TestRunCardModelDevices(t *testing.T) {
	eng, gw := deviceEngine(t), newFakeGateway(t)
	env, _ := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.URL, "small-cpu", "big-gpu", "plain")
	startRun(t, env)
	card := gw.next(t).hello.Card
	if card.Hardware != testHardware {
		t.Errorf("card hardware %+v, want the probe's %+v", card.Hardware, testHardware)
	}
	if !reflect.DeepEqual(card.Models, wantDeviceModels) {
		t.Fatalf("card models\n got %+v\nwant %+v", card.Models, wantDeviceModels)
	}
}

// TestEnrollCardModelDevices: the card enroll redeems with carries the same.
func TestEnrollCardModelDevices(t *testing.T) {
	eng := deviceEngine(t)
	tgw := newTestGateway(t)
	env, out := newTestEnv(t, eng.URL)
	s := tgw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, tgw.srv.URL, "small-cpu,big-gpu,plain")
	tgw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	var card proto.Card
	if err := json.Unmarshal(tgw.lastRedeem(t)["card"], &card); err != nil {
		t.Fatal(err)
	}
	if card.Hardware != testHardware || !reflect.DeepEqual(card.Models, wantDeviceModels) {
		t.Fatalf("redeemed card hardware %+v\nmodels %+v", card.Hardware, card.Models)
	}
}
