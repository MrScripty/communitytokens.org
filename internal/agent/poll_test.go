package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// pollEnv is rescanEnv with --rescan-every set and a ticker the test drives: it returns the
// channel each tick goes on and reports the interval run asked for.
func pollEnv(t *testing.T, gw *fakeGateway, eng *listEngine, models ...string) (Env, *syncBuf, chan struct{}, chan time.Time, <-chan time.Duration) {
	env, out, rescan, _ := rescanEnv(t, gw, eng, models...)
	tick := make(chan time.Time, 1)
	asked := make(chan time.Duration, 1)
	env.RescanEvery = 30 * time.Second
	env.Ticker = func(d time.Duration) (<-chan time.Time, func()) {
		asked <- d
		return tick, func() {}
	}
	return env, out, rescan, tick, asked
}

// TestPollWithdrawsAndReturns: with --rescan-every, each tick runs the rescan SIGHUP runs, so an
// engine that tells no one its models changed still has them withdrawn and returned.
func TestPollWithdrawsAndReturns(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, _, tick, asked := pollEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	if d := <-asked; d != 30*time.Second {
		t.Fatalf("ticker every %v", d)
	}
	eng.set("alpha")
	tick <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("after withdraw: card %v", got)
	}
	waitOut(t, out, "beta is no longer served; withdrawn")
	eng.set("alpha", "beta")
	tick <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("after return: card %v", got)
	}
}

// TestPollUnchangedSendsNoCard: a tick that finds the same shared set sends no hello.
func TestPollUnchangedSendsNoCard(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, _, tick, _ := pollEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	eng.set("alpha", "gamma")
	tick <- time.Now()
	waitOut(t, out, "the shared models are unchanged")
	tick <- time.Now()
	waitCount(t, out, "the shared models are unchanged", 2)
	select {
	case f := <-c.frames:
		if f.T == "hello" {
			t.Fatalf("unexpected hello %+v", f.Card.Models)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

// TestPollAndSignalCoalesce: a tick and a SIGHUP waiting together start one rescan, not two.
func TestPollAndSignalCoalesce(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, rescan, tick, _ := pollEnv(t, gw, eng, "alpha", "beta")
	eng.set("alpha", "beta", "gamma") // unchanged for the shared set
	tick <- time.Now()
	rescan <- struct{}{}
	startRun(t, env)
	c := gw.next(t)
	waitOut(t, out, "the shared models are unchanged")
	eng.set("alpha")
	rescan <- struct{}{} // a later trigger still runs
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if n := strings.Count(out.String(), "the shared models are unchanged"); n != 1 {
		t.Fatalf("%d unchanged rescans for one tick and one signal, want 1", n)
	}
}

// waitCount waits until out holds want at least n times.
func waitCount(t *testing.T, out *syncBuf, want string, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d of %q (have %q)", n, want, out.String()), func() bool { return strings.Count(out.String(), want) >= n })
}
