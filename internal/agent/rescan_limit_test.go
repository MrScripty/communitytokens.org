package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// stalledEngine puts a server in front of eng whose model list hangs while stall is set: it takes
// the request and never answers, or with inBody sends the head and the first bytes and then stops.
// Every other request gets eng's answer. hangs counts the lists that hung.
func stalledEngine(t *testing.T, eng *listEngine, inBody bool) (stall *atomic.Bool, hangs *atomic.Int32) {
	stall, hangs = &atomic.Bool{}, &atomic.Int32{}
	inner := eng.srv.Config.Handler
	eng.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !stall.Load() || r.URL.Path != "/v1/models" {
			inner.ServeHTTP(w, r)
			return
		}
		if inBody {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"list","data":[`)
			_ = http.NewResponseController(w).Flush()
		}
		hangs.Add(1)
		<-r.Context().Done() // the agent gave up
	}))
	t.Cleanup(eng.srv.Close)
	return stall, hangs
}

// TestRescanLeavesAStalledList: an engine that takes the read of its model list and never finishes
// the answer holds a rescan for ShowWait. The shared models stay as they were, the log says so once,
// and the next tick reads the list again.
func TestRescanLeavesAStalledList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inBody bool
	}{{"no answer", false}, {"stops in the body", true}} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
			stall, hangs := stalledEngine(t, eng, tc.inBody)
			env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
			env.ShowWait = 200 * time.Millisecond
			startRun(t, env)
			c := gw.next(t)

			stall.Store(true)
			for n := int32(1); n <= 2; n++ {
				rescan <- time.Now()
				waitFor(t, "a stalled model list read", func() bool { return hangs.Load() == n })
			}
			waitOut(t, out, "rescan: could not read the engine's models, so the shared models stay as they were: "+
				"the engine did not send its model list within 200ms")
			noHello(t, c)

			stall.Store(false)
			eng.set("alpha")
			rescan <- time.Now()
			if got := nextHello(t, c); len(got) != 1 || got[0] != "alpha" {
				t.Fatalf("card after the engine answered again %v, want alpha", got)
			}
			waitOut(t, out, "rescan: the engine's models can be read again")
			if n := strings.Count(out.String(), "could not read the engine's models"); n != 1 {
				t.Errorf("the log says %d times that the models could not be read, want once:\n%s", n, out)
			}
		})
	}
}

// TestStalledListDoesNotHoldTheReconnect: when the gateway's connection ends during a rescan that
// waits for a stalled engine, run connects again.
func TestStalledListDoesNotHoldTheReconnect(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	stall, hangs := stalledEngine(t, eng, false)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	env.ShowWait = 200 * time.Millisecond
	startRun(t, env)
	c := gw.next(t)

	stall.Store(true)
	rescan <- time.Now()
	waitFor(t, "a stalled model list read", func() bool { return hangs.Load() == 1 })
	_ = c.ws.Close(websocket.StatusGoingAway, "gateway restarts")
	if again := gw.next(t); len(again.hello.Card.Models) != 1 {
		t.Errorf("card after the reconnect %+v, want alpha", again.hello.Card.Models)
	}
}

// TestLateListDuringAnOutageIsNoReturn: a model list that hangs says nothing of the engine, so once
// engine_lost went out it writes no engine_detected.
func TestLateListDuringAnOutageIsNoReturn(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	stall, hangs := stalledEngine(t, eng, false)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	env.ShowWait = 200 * time.Millisecond
	evs := withEvents(&env)
	stop := startRun(t, env)
	gw.next(t)
	waitType(t, evs, "connected", 1)

	eng.gone.Store(true)
	rescan <- time.Now()
	waitType(t, evs, "engine_lost", 1)
	stall.Store(true)
	// Rescans run one after another: a third read starts once the first two have ended.
	for n := int32(1); n <= 3; n++ {
		rescan <- time.Now()
		waitFor(t, "a stalled model list read", func() bool { return hangs.Load() == n })
	}
	_ = stop()
	if back := len(ofType(t, evs, "engine_detected")); back != 1 {
		t.Errorf("%d engine_detected lines, want the 1 from start: the engine answered nothing since engine_lost:\n%s", back, evs)
	}
}

// TestAnswerAfterAnOutageIsAReturn is the control: a list the engine sends does write engine_detected.
func TestAnswerAfterAnOutageIsAReturn(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	env.ShowWait = 200 * time.Millisecond
	evs := withEvents(&env)
	startRun(t, env)
	gw.next(t)
	waitType(t, evs, "connected", 1)

	eng.gone.Store(true)
	rescan <- time.Now()
	waitType(t, evs, "engine_lost", 1)
	eng.gone.Store(false)
	rescan <- time.Now()
	waitType(t, evs, "engine_detected", 2)
}
