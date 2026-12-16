package execnode

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/sandbox"
)

// A connection that ends while the recheck loads a module leaves the node's plugin set whole: the
// loads run under the node's own context, so the next connection's card lists every plugin. The
// fake load blocks the recheck's first load until the test releases it, and then honours its
// context as sandbox.Load does.
func TestRefreshKeepsPluginsWhenConnectionEnds(t *testing.T) {
	dir := nodeDir(t, "http://127.0.0.1:1", "cte_"+strings.Repeat("b", 52), nil)
	installPlugin(t, dir, "slow_tool", "")
	loading := make(chan struct{}, 1)
	release := make(chan struct{})
	var armed atomic.Bool
	n := &node{env: Env{Dir: dir, Version: "test", Out: &syncBuffer{}, Now: time.Now, After: time.After,
		load: func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error) {
			if armed.CompareAndSwap(true, false) {
				loading <- struct{}{}
				select {
				case <-release:
				case <-time.After(10 * time.Second):
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			return sandbox.Load(ctx, c, wasm, lim)
		}}, cache: sharedCache, seen: map[string]int64{}}
	t.Cleanup(func() { n.retireAll(context.Background()) })
	if err := n.reload(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(dir, "slow_tool"); err != nil {
		t.Fatal(err)
	}
	armed.Store(true)

	sctx, end := context.WithCancel(context.Background())
	defer end()
	refreshed := make(chan struct{})
	go func() {
		// A connection to another server: refresh ends it after the reload and sends no card.
		n.refresh(sctx, &conn{server: "http://elsewhere.invalid"}, func() {})
		close(refreshed)
	}()
	select {
	case <-loading:
	case <-time.After(10 * time.Second):
		t.Fatal("the recheck did not start loading within 10 s")
	}
	end() // the connection drops while a module loads
	close(release)
	select {
	case <-refreshed:
	case <-time.After(20 * time.Second):
		t.Fatal("refresh did not return within 20 s")
	}
	var names []string
	for _, p := range n.card().Plugins {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{echoTool, "slow_tool"}) {
		t.Fatalf("the card after a drop mid-reload lists %v, want [%s slow_tool]", names, echoTool)
	}
}
