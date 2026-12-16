package execnode

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/sandbox"
)

// receiptAt is a valid receipt for a call to tool with args on this gateway, dated ts.
func (g *fakeGateway) receiptAt(call, tool, args string, ts time.Time) proto.Receipt {
	sum := sha256.Sum256([]byte(args))
	return proto.Receipt{V: proto.ReceiptVersion, Gateway: domain, KeyID: proto.GatewayKeyID(g.pub()), Call: call, Node: nodeName, Tool: tool,
		PluginSHA256: testSHA(), ManifestSHA256: testManifestSHA(), Label: testLabel, TS: ts.Unix(), ArgsSHA256: hex.EncodeToString(sum[:])}
}

// recvKind reads frames until one of type kind arrives, within 10 s.
func (c *gwConn) recvKind(t *testing.T, kind string) proto.ToolFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		f, err := c.codec.Recv(ctx)
		if err != nil {
			t.Fatalf("no %s frame within 10 s: %v", kind, err)
		}
		if f.T == kind {
			return f
		}
	}
}

// The silence limit runs on the node's clock: a frame resets it, and 45 s with no frame ends the
// connection, after which the node dials again.
func TestNodeSilenceOnInjectedClock(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	start := clk.Now()
	rn := startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil), clk.tune)
	c := g.next()
	waitFor(t, "the silence wait at 45 s", func() bool { return clk.waitingAt(start.Add(defaultSilence)) })

	clk.Advance(defaultSilence - time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.codec.Send(ctx, proto.ToolFrame{T: "ping"}); err != nil {
		t.Fatal(err)
	}
	c.recvKind(t, "pong") // the node read the ping at 44.999 s
	clk.Advance(time.Millisecond)
	// The wait at 45 s fired and found the ping; the next one is 45 s after the ping.
	waitFor(t, "the silence wait 45 s after the ping", func() bool {
		return clk.waitingAt(start.Add(2*defaultSilence - time.Millisecond))
	})
	select {
	case <-g.conns:
		t.Fatal("the node dialled again at 45 s although a ping came at 44.999 s")
	default:
	}
	if strings.Contains(rn.out.String(), "no frame") {
		t.Fatalf("the node counted the connection as silent:\n%s", rn.out.String())
	}

	clk.Advance(defaultSilence - time.Millisecond)
	g.next()
	if !strings.Contains(rn.out.String(), "no frame from the gateway for 45s") {
		t.Fatalf("the output names no silence:\n%s", rn.out.String())
	}
}

// The recheck runs on the node's clock: a disabled plugin leaves the hello card once the clock
// passes the recheck interval.
func TestNodeRecheckOnInjectedClock(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil)
	startNode(t, dir, clk.tune)
	c := g.next()
	waitFor(t, "the recheck wait at 5 s", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	if _, err := Disable(dir, echoTool); err != nil {
		t.Fatal(err)
	}
	clk.Advance(defaultRecheck)
	hello := c.recvKind(t, "hello")
	if hello.Node == nil || len(hello.Node.Plugins) != 0 {
		t.Fatalf("hello after the recheck = %+v, want no plugins", hello.Node)
	}
}

// The receipt's time is checked against the node's clock: 120 s either side passes, 121 s fails.
func TestNodeReceiptTimeEdges(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil), clk.tune)
	c := g.next()
	const args = `{"do":"echo","text":"ok"}`
	now := clk.Now()
	cases := []struct {
		name string
		ts   time.Time
		ok   bool
	}{
		{"120 s old", now.Add(-receiptSkew), true},
		{"121 s old", now.Add(-receiptSkew - time.Second), false},
		{"120 s ahead", now.Add(receiptSkew), true},
		{"121 s ahead", now.Add(receiptSkew + time.Second), false},
	}
	for i, tc := range cases {
		body, sig := signed(t, g.key, g.receiptAt("edge-"+tc.name, echoTool, args, tc.ts))
		r := c.callRaw(t, uint64(100+i), echoTool, args, body, sig)
		if got := r.Err == ""; got != tc.ok {
			t.Errorf("%s: result %+v, want accepted %v", tc.name, r, tc.ok)
		}
	}
}

// A call id is remembered for 5 minutes on the node's clock: a replay at 4 min 59 s is refused, and
// one at 5 min 1 s, with a fresh time, is accepted.
func TestNodeReplayWindowExpiry(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil), clk.tune, func(e *Env) { e.Silence = time.Hour })
	c := g.next()
	const args = `{"do":"echo","text":"ok"}`
	call := func(id uint64) proto.ToolFrame {
		body, sig := signed(t, g.key, g.receiptAt("call-replayed", echoTool, args, clk.Now()))
		return c.callRaw(t, id, echoTool, args, body, sig)
	}
	if r := call(1); r.Err != "" {
		t.Fatalf("the first call = %+v", r)
	}
	clk.Advance(replayWindow - time.Second)
	if r := call(2); r.Err != proto.ToolErrReceipt {
		t.Fatalf("a replay at 4 min 59 s = %+v, want bad_receipt", r)
	}
	clk.Advance(2 * time.Second)
	if r := call(3); r.Err != "" {
		t.Fatalf("the call id at 5 min 1 s = %+v, want accepted", r)
	}
}

// statusServer answers /exec/connect with status and counts the dials.
func statusServer(t *testing.T, status int) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var dials atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		dials.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &dials
}

// A 401 on dial means the gateway does not know the token: Run stops with a fatal error.
func TestNodeDial401IsFatal(t *testing.T) {
	srv, dials := statusServer(t, http.StatusUnauthorized)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out := &syncBuffer{}
	err := Run(ctx, Env{Dir: nodeDir(t, srv.URL, "cte_"+strings.Repeat("b", 52), nil), Version: "test", Out: out, Cache: sharedCache,
		Backoff: func(int) time.Duration { return time.Millisecond }})
	if !errors.Is(err, ErrFatal) || ctx.Err() != nil {
		t.Fatalf("Run after a 401 = %v (ctx %v), want a fatal error", err, ctx.Err())
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("%d dials, want 1: a 401 is not retried", n)
	}
	if !strings.Contains(out.String(), "enroll") {
		t.Fatalf("the output does not say to re-enrol:\n%s", out.String())
	}
}

// A 403 on dial means the steward disabled the node: it dials again with backoff.
func TestNodeDial403Retries(t *testing.T) {
	srv, dials := statusServer(t, http.StatusForbidden)
	rn := startNode(t, nodeDir(t, srv.URL, "cte_"+strings.Repeat("b", 52), nil))
	waitFor(t, "a second dial after a 403", func() bool { return dials.Load() >= 2 })
	select {
	case err := <-rn.done:
		t.Fatalf("Run returned %v after a 403, want it to keep dialling", err)
	default:
	}
	if !strings.Contains(rn.out.String(), "403") {
		t.Fatalf("the output names no 403:\n%s", rn.out.String())
	}
}

// tokenGateway is a fake gateway that records the Authorization header of each dial.
func (g *fakeGateway) withTokens() *[]string {
	var mu sync.Mutex
	var seen []string
	inner := g.srv.Config.Handler
	g.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		mu.Unlock()
		inner.ServeHTTP(w, r)
	})
	return &seen
}

// A changed server in config.json ends the connection, and the node dials the new server.
func TestNodeServerChangeDialsNewServer(t *testing.T) {
	clk := newFakeClock()
	g1, g2 := newFakeGateway(t), newFakeGateway(t)
	token := "cte_" + strings.Repeat("b", 52)
	dir := nodeDir(t, g1.srv.URL, token, nil)
	rn := startNode(t, dir, clk.tune)
	g1.next()
	waitFor(t, "the key pinned", func() bool { return strings.Contains(rn.out.String(), "connected to") })
	if err := Enroll(dir, g2.srv.URL, token); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	clk.Advance(defaultRecheck)
	g2.next()
	if !strings.Contains(rn.out.String(), "the server or token in config.json changed") {
		t.Fatalf("the output names no change:\n%s", rn.out.String())
	}
}

// A changed token in config.json ends the connection, and the node dials again with the new token.
func TestNodeTokenChangeDialsAgain(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	seen := g.withTokens()
	oldToken, newToken := "cte_"+strings.Repeat("b", 52), "cte_"+strings.Repeat("c", 52)
	dir := nodeDir(t, g.srv.URL, oldToken, nil)
	rn := startNode(t, dir, clk.tune)
	g.next()
	waitFor(t, "the key pinned", func() bool { return strings.Contains(rn.out.String(), "connected to") })
	if err := Enroll(dir, g.srv.URL, newToken); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	clk.Advance(defaultRecheck)
	g.next()
	if got := *seen; len(got) < 2 || got[0] != oldToken || got[len(got)-1] != newToken {
		t.Fatalf("dialled with %d tokens, want the old one and then the new one", len(got))
	}
}

// A reload while a call runs leaves the call to end on its own terms: the plugin closes after the
// call. A close that cut the call would answer sandbox (ErrNodeFailed); a call that ran to its
// deadline answers timeout (ErrNodeTimeout).
func TestNodeReloadKeepsCallInFlight(t *testing.T) {
	e := newHubEnv(t)
	token := e.addNode(nodeName)
	dir := t.TempDir()
	short := strings.Replace(manifestJSON(echoTool, testSHA(), ""), `"timeout_ms":30000`, `"timeout_ms":2000`, 1)
	writePluginFiles(t, dir, echoTool, testPluginWasm, short)
	e.msha = plugin.ManifestHash([]byte(short))
	if err := SaveConfig(dir, Config{Server: e.srv.URL, Token: token, Enabled: []string{echoTool}}); err != nil {
		t.Fatal(err)
	}
	rn := startNode(t, dir, func(env *Env) { env.Recheck = 20 * time.Millisecond })
	waitFor(t, "the node online with the echo plugin", func() bool { return slices.Equal(e.hosting(), []string{nodeName}) })

	spin := make(chan error, 1)
	go func() {
		_, _, err := e.call(`{"do":"spin"}`, echoTool, testSHA())
		spin <- err
	}()
	waitFor(t, "the spin call admitted", func() bool { return len(receiptLines(t, dir)) == 1 })
	if _, err := Disable(dir, echoTool); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the reload", func() bool { return strings.Contains(rn.out.String(), "plugins loaded: 0") })
	select {
	case err := <-spin:
		t.Fatalf("the spin call ended before the reload finished: %v", err)
	default:
	}
	select {
	case err := <-spin:
		if !errors.Is(err, gateway.ErrNodeTimeout) {
			t.Fatalf("the spin call across a reload = %v, want ErrNodeTimeout", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the spin call had no answer within 15 s")
	}
}

// Module loading runs off the reader: while a reload compiles a module, the node still answers
// pings and runs calls to the plugins it holds.
func TestNodeReadsFramesWhileLoading(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil)
	installPlugin(t, dir, "slow_tool", "")
	release := make(chan struct{})
	loading := make(chan struct{}, 1)
	var slow atomic.Bool
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	startNode(t, dir, clk.tune, func(env *Env) {
		env.load = func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error) {
			if lim.TimeoutMS == 30000 && len(loading) == 0 && slow.Load() {
				loading <- struct{}{}
				<-release
			}
			return sandbox.Load(ctx, c, wasm, lim)
		}
	})
	c := g.next()
	slow.Store(true) // the start-up load ran at full speed
	waitFor(t, "the recheck wait", func() bool { return clk.waitingAt(clk.Now().Add(defaultRecheck)) })
	if _, err := Enable(dir, "slow_tool"); err != nil {
		t.Fatal(err)
	}
	clk.Advance(defaultRecheck)
	select {
	case <-loading:
	case <-time.After(10 * time.Second):
		t.Fatal("the reload did not start loading within 10 s")
	}

	const args = `{"do":"echo","text":"during"}`
	body, sig := signed(t, g.key, g.receiptAt("during-load", echoTool, args, clk.Now()))
	if r := c.callRaw(t, 1, echoTool, args, body, sig); r.Err != "" || r.Text != "during" {
		t.Fatalf("a call while a module loads = %+v", r)
	}
	close(release)
	hello := c.recvKind(t, "hello")
	if hello.Node == nil || len(hello.Node.Plugins) != 2 {
		t.Fatalf("hello after the load = %+v, want two plugins", hello.Node)
	}
}

// receiptCheck builds a node on clk and a connection whose pinned key is key's, and returns a
// function that checks a receipt for call id, dated at the clock, the way a frame would.
func receiptCheck(t *testing.T, clk *fakeClock, key ed25519.PrivateKey) (*node, func(id string) bool) {
	t.Helper()
	n := &node{env: Env{Now: clk.Now}, seen: map[string]int64{}}
	pub := publicOf(t, key)
	c := &conn{key: pub, name: nodeName}
	const args = `{"do":"echo","text":"ok"}`
	sum := sha256.Sum256([]byte(args))
	return n, func(id string) bool {
		r := proto.Receipt{V: proto.ReceiptVersion, Gateway: domain, KeyID: proto.GatewayKeyID(pub), Call: id, Node: nodeName, Tool: echoTool,
			PluginSHA256: testSHA(), ManifestSHA256: testManifestSHA(), Label: testLabel, TS: clk.Now().Unix(), ArgsSHA256: hex.EncodeToString(sum[:])}
		body, sig := signed(t, key, r)
		return n.checkReceipt(c, proto.ToolFrame{Tool: echoTool, SHA256: testSHA(), ManifestSHA256: testManifestSHA(), Args: json.RawMessage(args), Receipt: body, Sig: sig})
	}
}

// The replay set is swept at most once a second, by Unix seconds on the node's clock: an id that
// has aged past the window stays until the next sweep, and a replay of a live id is refused
// whether or not the sweep ran.
func TestNodeReplaySweepOncePerSecond(t *testing.T) {
	clk := newFakeClock()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	n, check := receiptCheck(t, clk, priv)
	if !check("a") {
		t.Fatal("a first receipt was refused")
	}
	clk.Advance(replayWindow + 2*time.Second)
	if !check("b") { // sweeps: a has aged out
		t.Fatal("a fresh receipt was refused")
	}
	if len(n.seen) != 1 {
		t.Fatalf("seen holds %d ids after the sweep, want b alone", len(n.seen))
	}
	// An aged entry planted after the sweep stays while the sweep is skipped within the second.
	n.seen["old"] = clk.Now().Add(-replayWindow - time.Minute).Unix()
	if !check("c") {
		t.Fatal("a fresh receipt was refused")
	}
	if _, ok := n.seen["old"]; !ok {
		t.Fatal("the replay set was swept twice inside one second")
	}
	if check("c") || check("b") {
		t.Fatal("a replay inside the window was accepted while the sweep was skipped")
	}
	clk.Advance(time.Second)
	if !check("d") {
		t.Fatal("a fresh receipt was refused")
	}
	if _, ok := n.seen["old"]; ok {
		t.Fatal("the next sweep left an aged id")
	}
}
