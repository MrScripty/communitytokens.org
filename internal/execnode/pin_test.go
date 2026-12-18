package execnode

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// An operator's disable that lands while the node pins the gateway key on its first welcome holds,
// in config.json and in the node. pin and the operator's commands take one lock on the node's
// directory, so the disable lands wholly before pin's stamp or wholly after its save.
//
// The hook starts the disable at a point inside pin and waits up to 200 ms for it. Without the lock
// the disable ends inside that window; with it, the disable waits for pin. The 200 ms is wall time
// because the disable runs in the operator's code path, which has no clock to inject.
func TestPinKeepsOperatorWrite(t *testing.T) {
	for _, point := range []string{pinAfterStamp, pinAfterLoad} {
		t.Run(point, func(t *testing.T) {
			clk := newFakeClock()
			g := newFakeGateway(t)
			dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil)
			disabled := make(chan error, 1)
			var once sync.Once
			hook := func(at string) {
				if at != point {
					return
				}
				once.Do(func() {
					go func() {
						_, err := Disable(dir, echoTool)
						disabled <- err
					}()
					select {
					case err := <-disabled:
						disabled <- err
					case <-time.After(200 * time.Millisecond):
					}
				})
			}
			startNode(t, dir, clk.tune, func(e *Env) { e.pinHook = hook })
			c := g.next()
			select {
			case err := <-disabled:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the operator's disable did not end within 10 s")
			}
			waitFor(t, "the key pinned in config.json", func() bool {
				cfg, err := LoadConfig(dir)
				return err == nil && cfg.GatewayKey != ""
			})
			cfg, err := LoadConfig(dir)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(cfg.Enabled, echoTool) {
				t.Fatalf("config.json enables %s again after the operator's disable: pin saved over it", echoTool)
			}

			waitFor(t, "the recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
			clk.Advance(defaultRecheck)
			hello := c.recvKind(t, "hello")
			if hello.Node == nil || len(hello.Node.Plugins) != 0 {
				t.Fatalf("hello after the recheck = %+v, want no plugins", hello.Node)
			}
		})
	}
}
