package agent

import (
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// nextHelloCard waits for a later hello on c and returns its card.
func nextHelloCard(t *testing.T, c *gwConn) proto.Card {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f := <-c.frames:
			if f.T == "hello" {
				return *f.Card
			}
		case <-timeout:
			t.Fatal("no later hello")
		}
	}
}

// TestRescanRefreshesDevice: each rescan reads the shared models' declared devices again
// (ADR 0024 with ADR 0026). When every shared model moves to the CPU the next card leaves out
// the GPU, and when one moves back the GPU returns, with the same models shared throughout.
func TestRescanRefreshesDevice(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	eng.setDevice("alpha", "cuda")
	eng.setDevice("beta", "cpu")
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	checkServedHardware(t, c.hello.Card.Hardware, true)

	eng.setDevice("alpha", "cpu")
	rescan <- struct{}{}
	card := nextHelloCard(t, c)
	checkServedHardware(t, card.Hardware, false)
	if got := modelNames(card.Models); len(got) != 2 || card.Models[0].Device != "cpu" {
		t.Fatalf("card models %+v", card.Models)
	}
	waitOut(t, out, "declares every shared model on the CPU")

	eng.setDevice("beta", "cuda")
	rescan <- struct{}{}
	checkServedHardware(t, nextHelloCard(t, c).Hardware, true)

	rescan <- struct{}{} // nothing moved: no card
	waitOut(t, out, "the shared models are unchanged")
}
