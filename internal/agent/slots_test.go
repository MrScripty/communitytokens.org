package agent

import "testing"

// TestRunSlotsOnCard verifies Env.Slots is advertised in the agent's opening hello card.
func TestRunSlotsOnCard(t *testing.T) {
	for _, want := range []int{0, 1} {
		eng, gw := newStubEngine(t), newFakeGateway(t)
		env, _ := newTestEnv(t, "")
		env.Slots = want
		saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
		startRun(t, env)
		c := gw.next(t)
		if c.hello.Card == nil || c.hello.Card.Slots != want {
			t.Errorf("Slots=%d: card=%+v", want, c.hello.Card)
		}
	}
}
