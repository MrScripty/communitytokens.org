package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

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
// engine does not say (ADR 0043).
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

// TestRescanRefreshesModelDevices: a rescan compares each shared model by its device too. A model
// that stays listed but moves to another device goes out in a later hello with the new one, and
// the log says so; a rescan that finds the same devices sends no card.
func TestRescanRefreshesModelDevices(t *testing.T) {
	var list atomic.Value
	list.Store(deviceModels)
	var lists atomic.Int32
	eng := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			defer lists.Add(1)
			body, _ := list.Load().(string)
			_, _ = io.WriteString(w, body)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(eng.Close)
	gw := newFakeGateway(t)
	env, out := newTestEnv(t, "")
	tick := make(chan time.Time, 1)
	env.RescanEvery = 30 * time.Second
	env.Ticker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	env.PingEvery = time.Hour
	env.After = func(d time.Duration) <-chan time.Time { // the wait before a later hello passes at once
		if d == time.Hour {
			return time.After(d)
		}
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	saveTestConfig(t, env, gw.srv.URL, eng.URL, "small-cpu", "big-gpu", "plain")
	startRun(t, env)
	c := gw.next(t)

	want := lists.Load() + 1
	tick <- time.Now()
	waitFor(t, "a model list read", func() bool { return lists.Load() >= want })
	noHello(t, c)

	list.Store(`{"object":"list","data":[` +
		`{"id":"small-cpu","object":"model","owned_by":"x","device":"cuda"},` +
		`{"id":"big-gpu","object":"model","owned_by":"x","device":"cuda"},` +
		`{"id":"plain","object":"model","owned_by":"x","device":"cpu"}]}`)
	tick <- time.Now()
	var card *proto.Card
	for card == nil {
		select {
		case f := <-c.frames:
			if f.T == "hello" {
				card = f.Card
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no later hello")
		}
	}
	if want := []proto.Model{{Name: "small-cpu", Device: "cuda"}, {Name: "big-gpu", Device: "cuda"}, {Name: "plain", Device: "cpu"}}; !reflect.DeepEqual(card.Models, want) {
		t.Fatalf("card models after the move\n got %+v\nwant %+v", card.Models, want)
	}
	waitOut(t, out, "rescan: small-cpu runs on cuda now")
	waitOut(t, out, "rescan: plain runs on cpu now")
}
