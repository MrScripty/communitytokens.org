package execnode

import (
	"context"
	"errors"
	"fmt"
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

// A load that runs past its deadline is tried again at the next recheck, with no change to any
// file: the compile it gave up on runs on and fills the cache. A plugin skipped for another reason
// waits for a change to its files. The fake load holds the echo plugin's first load until its
// deadline passes, as a compile longer than the deadline does, and fails the broken plugin's load
// at once.
func TestRecheckRetriesLoadPastDeadline(t *testing.T) {
	const brokenTimeoutMS = 29000 // tells the broken plugin's load from the echo plugin's
	clk := newFakeClock()
	g := newFakeGateway(t)
	dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), func(c *Config) {
		c.Enabled = append(c.Enabled, "broken_tool", "bad_manifest")
	})
	writePluginFiles(t, dir, "broken_tool", testPluginWasm,
		strings.Replace(manifestJSON("broken_tool", testSHA(), ""), `"timeout_ms":30000`, fmt.Sprintf(`"timeout_ms":%d`, brokenTimeoutMS), 1))
	writePluginFiles(t, dir, "bad_manifest", testPluginWasm, `{"name":"bad_manifest"}`)
	var echoLoads, brokenLoads atomic.Int64
	rn := startNode(t, dir, clk.tune, func(env *Env) {
		env.loadTimeout = time.Second
		env.load = func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error) {
			if lim.TimeoutMS == brokenTimeoutMS {
				brokenLoads.Add(1)
				return nil, errors.New("the module does not compile")
			}
			if echoLoads.Add(1) == 1 {
				<-ctx.Done() // the compile outlasts the deadline
				return sandbox.Load(ctx, c, wasm, lim)
			}
			// The retry finds the compiled code in the cache. Its load runs free of the test's
			// 1 s deadline: under -race on a busy 2-vCPU runner a load from the cache has taken
			// longer than 1 s, and this test is about when the node retries.
			return sandbox.Load(context.WithoutCancel(ctx), c, wasm, lim)
		}
	})
	c := g.next()
	if c.hello.Node == nil || len(c.hello.Node.Plugins) != 0 {
		t.Fatalf("the first hello = %+v, want no plugins", c.hello.Node)
	}

	waitFor(t, "the recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	clk.Advance(defaultRecheck)
	hello := c.recvKind(t, "hello")
	if hello.Node == nil || len(hello.Node.Plugins) != 1 || hello.Node.Plugins[0].Name != echoTool {
		t.Fatalf("hello after the recheck = %+v, want %s alone", hello.Node, echoTool)
	}
	const args = `{"do":"echo","text":"retried"}`
	body, sig := signed(t, g.key, g.receiptAt("after-retry", echoTool, args, clk.Now()))
	if r := c.callRaw(t, 1, echoTool, args, body, sig); r.Err != "" || r.Text != "retried" {
		t.Fatalf("a call after the retry = %+v", r)
	}

	// A second recheck with no change loads nothing.
	waitFor(t, "the second recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	clk.Advance(defaultRecheck)
	waitFor(t, "the third recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	if e, b := echoLoads.Load(), brokenLoads.Load(); e != 2 || b != 1 {
		t.Fatalf("loads: echo %d, broken %d; want echo 2 (the first and the retry) and broken 1", e, b)
	}
	out := rn.out.String()
	for line, want := range map[string]int{
		"plugin " + echoTool + " skipped: " + ReasonLoadTimeout: 1,
		"plugin broken_tool skipped: " + ReasonLoadFailed:       1,
		"plugin bad_manifest skipped: " + ReasonBadManifest:     1,
		"plugin " + echoTool + " loaded on a retry":             1,
	} {
		if got := strings.Count(out, line); got != want {
			t.Errorf("the output holds %q %d times, want %d:\n%s", line, got, want, out)
		}
	}
}
