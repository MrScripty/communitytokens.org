package execnode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/sandbox"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	echoTool = "echo_tool"
	nodeName = "node-a"
	domain   = "communitytokens.org"
)

func testSHA() string { return plugin.FileSHA256(testPluginWasm) }

// testManifestSHA is the manifest hash of the echo plugin's manifest as installPlugin writes it.
func testManifestSHA() string {
	return plugin.ManifestHash([]byte(manifestJSON(echoTool, testSHA(), "")))
}

// syncBuffer is the node's output, read while the node writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor polls cond until it holds or 10 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after 10 s waiting for %s", what)
		}
		select {
		case <-t.Context().Done():
			t.Fatalf("the test ended waiting for %s", what)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// hubEnv is a gateway node hub behind a test server. The server passes /exec/connect to the
// current hub, so a test can replace it.
type hubEnv struct {
	t    *testing.T
	st   *store.Store
	key  ed25519.PrivateKey
	hub  atomic.Pointer[gateway.NodeHub]
	srv  *httptest.Server
	msha string // the manifest hash calls and hosting ask for; testManifestSHA unless a test sets it
}

func newHubEnv(t *testing.T) *hubEnv {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := &hubEnv{t: t, st: st, key: key, msha: testManifestSHA()}
	e.hub.Store(gateway.NewNodeHub(st, nil, key, domain))
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exec/connect" {
			http.NotFound(w, r)
			return
		}
		e.hub.Load().ServeNode(w, r)
	}))
	t.Cleanup(e.srv.Close)
	t.Cleanup(func() { e.hub.Load().Close() })
	return e
}

func (e *hubEnv) pub() ed25519.PublicKey { return publicOf(e.t, e.key) }

func publicOf(t *testing.T, key ed25519.PrivateKey) ed25519.PublicKey {
	t.Helper()
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("an ed25519 key with no ed25519 public key")
	}
	return pub
}

// addNode stores node name with a token and returns the token.
func (e *hubEnv) addNode(name string) string {
	e.t.Helper()
	token := "cte_" + strings.Repeat("C", 52)
	sum := sha256.Sum256([]byte(token))
	if err := e.st.InsertExecNode(e.t.Context(), store.ExecNode{Name: name, TokenHash: hex.EncodeToString(sum[:]), CreatedAt: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
	return token
}

var callIDs atomic.Uint64

func (e *hubEnv) call(args string, tool, sha string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return e.hub.Load().Call(ctx, nodeName, gateway.NodeCall{ID: fmt.Sprintf("call-%d", callIDs.Add(1)), Tool: tool,
		SHA256: sha, ManifestSHA256: e.msha, Args: json.RawMessage(args), Timeout: 15 * time.Second, MaxResultBytes: 262144})
}

func (e *hubEnv) hosting() []string {
	return e.hub.Load().Hosting(proto.NodePlugin{Name: echoTool, SHA256: testSHA(), ManifestSHA256: e.msha})
}

// nodeDir writes a node directory enrolled at server with token, with the echo plugin installed
// and enabled.
func nodeDir(t *testing.T, server, token string, mod func(*Config)) string {
	t.Helper()
	dir := t.TempDir()
	installPlugin(t, dir, echoTool, "")
	c := Config{Server: server, Token: token, Enabled: []string{echoTool}}
	if mod != nil {
		mod(&c)
	}
	if err := SaveConfig(dir, c); err != nil {
		t.Fatal(err)
	}
	return dir
}

type runningNode struct {
	out  *syncBuffer
	done chan error
	stop context.CancelFunc
}

// startNode runs the node on dir until the test ends, and checks that Run returns within 20 s of
// its context ending.
func startNode(t *testing.T, dir string, tune ...func(*Env)) *runningNode {
	t.Helper()
	out := &syncBuffer{}
	env := Env{Dir: dir, Version: "test", Out: out, Cache: sharedCache, Backoff: func(int) time.Duration { return 10 * time.Millisecond }}
	for _, f := range tune {
		f(&env)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rn := &runningNode{out: out, done: make(chan error, 1), stop: cancel}
	go func() { rn.done <- Run(ctx, env) }()
	t.Cleanup(func() {
		cancel()
		if t.Failed() {
			t.Logf("node output:\n%s", out.String())
		}
		select {
		case err := <-rn.done:
			if err != nil {
				t.Errorf("Run = %v after its context ended, want nil", err)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("Run did not return within 20 s of its context ending")
		}
	})
	return rn
}

func receiptLines(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "receipts.jsonl")) //nolint:gosec // G304: the test's own temporary directory
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

// online starts the node on a fresh directory and waits until the hub lists it.
func (e *hubEnv) online(t *testing.T, mod func(*Config), tune ...func(*Env)) (string, *runningNode) {
	t.Helper()
	dir := nodeDir(t, e.srv.URL, e.addNode(nodeName), mod)
	rn := startNode(t, dir, tune...)
	waitFor(t, "the node online with the echo plugin", func() bool { return slices.Equal(e.hosting(), []string{nodeName}) })
	return dir, rn
}

func TestNodeRunsCall(t *testing.T) {
	e := newHubEnv(t)
	_, rn := e.online(t, nil)
	text, isErr, err := e.call(`{"do":"echo","text":"héllo"}`, echoTool, testSHA())
	if err != nil || isErr || text != "héllo" {
		t.Fatalf("Call = %q, %v, %v; want the echo", text, isErr, err)
	}
	waitFor(t, "the call line", func() bool { return strings.Contains(rn.out.String(), "call echo_tool: ok") })
	text, isErr, err = e.call(`{"do":"fail","text":"no such city"}`, echoTool, testSHA())
	if err != nil || !isErr || text != "no such city" {
		t.Fatalf("a tool error = %q, %v, %v", text, isErr, err)
	}
}

func TestNodePinsGatewayKey(t *testing.T) {
	e := newHubEnv(t)
	dir, _ := e.online(t, nil)
	// The hub lists the node once it has sent welcome, which can be before the node has read it.
	waitFor(t, "the hub's key pinned in config.json", func() bool {
		c, err := LoadConfig(dir)
		return err == nil && c.GatewayKey == base64.StdEncoding.EncodeToString(e.pub())
	})

	other, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	e2 := newHubEnv(t)
	dir2 := nodeDir(t, e2.srv.URL, e2.addNode(nodeName), func(c *Config) { c.GatewayKey = base64.StdEncoding.EncodeToString(other) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out := &syncBuffer{}
	err = Run(ctx, Env{Dir: dir2, Version: "test", Out: out, Cache: sharedCache, Backoff: func(int) time.Duration { return 10 * time.Millisecond }})
	if err == nil || ctx.Err() != nil {
		t.Fatalf("Run against a hub with another key = %v (ctx %v), want a fatal error", err, ctx.Err())
	}
	for _, kid := range []string{proto.GatewayKeyID(other), proto.GatewayKeyID(e2.pub())} {
		if !strings.Contains(err.Error(), kid) {
			t.Fatalf("the error %q names no key id %s", err, kid)
		}
	}
	if lines := receiptLines(t, dir2); len(lines) != 0 {
		t.Fatalf("the node kept %d receipts with a changed key", len(lines))
	}
	if c, _ := LoadConfig(dir2); c.GatewayKey != base64.StdEncoding.EncodeToString(other) {
		t.Fatal("the node replaced its pinned key")
	}
}

func TestNodeBusy(t *testing.T) {
	e := newHubEnv(t)
	dir, _ := e.online(t, func(c *Config) { c.MaxCalls = 1 })
	spin := make(chan error, 1)
	go func() {
		_, _, err := e.call(`{"do":"spin"}`, echoTool, testSHA())
		spin <- err
	}()
	waitFor(t, "the spin call admitted", func() bool { return len(receiptLines(t, dir)) == 1 })
	if _, _, err := e.call(`{"do":"echo","text":"x"}`, echoTool, testSHA()); !errors.Is(err, gateway.ErrNodeBusy) {
		t.Fatalf("a second call with max_calls 1 = %v, want ErrNodeBusy", err)
	}
	if n := len(receiptLines(t, dir)); n != 1 {
		t.Fatalf("%d receipts kept, want the spin call's alone", n)
	}
}

func TestNodeUnknownPlugin(t *testing.T) {
	e := newHubEnv(t)
	dir, rn := e.online(t, nil)
	if _, _, err := e.call(`{}`, "other_tool", testSHA()); !errors.Is(err, gateway.ErrNodeFailed) {
		t.Fatalf("a call to a plugin the node lacks = %v, want ErrNodeFailed", err)
	}
	if _, _, err := e.call(`{"do":"echo","text":"x"}`, echoTool, strings.Repeat("0", 64)); !errors.Is(err, gateway.ErrNodeFailed) {
		t.Fatalf("a call with another module hash = %v, want ErrNodeFailed", err)
	}
	waitFor(t, "the hash_mismatch line", func() bool { return strings.Contains(rn.out.String(), proto.ToolErrHash) })
	if n := len(receiptLines(t, dir)); n != 0 {
		t.Fatalf("%d receipts kept for calls that ran nothing", n)
	}
}

func TestNodeDisableAppliesOnNextCall(t *testing.T) {
	e := newHubEnv(t)
	dir, _ := e.online(t, nil)
	if text, _, err := e.call(`{"do":"echo","text":"before"}`, echoTool, testSHA()); err != nil || text != "before" {
		t.Fatalf("first call = %q, %v", text, err)
	}
	c, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Enabled = nil
	if err := SaveConfig(dir, c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.call(`{"do":"echo","text":"after"}`, echoTool, testSHA()); !errors.Is(err, gateway.ErrNodeFailed) {
		t.Fatalf("the call after disable = %v, want unknown_plugin (ErrNodeFailed)", err)
	}
	if h := e.hosting(); len(h) != 0 {
		t.Fatalf("Hosting = %v after disable, want none", h)
	}
}

func TestNodeKeepsReceipts(t *testing.T) {
	e := newHubEnv(t)
	dir, _ := e.online(t, nil)
	const marker = "ARGUMENT-MARKER-7731"
	if _, _, err := e.call(`{"do":"echo","text":"`+marker+`"}`, echoTool, testSHA()); err != nil {
		t.Fatal(err)
	}
	lines := receiptLines(t, dir)
	if len(lines) != 1 {
		t.Fatalf("receipts.jsonl holds %d lines, want 1", len(lines))
	}
	if strings.Contains(lines[0], marker) {
		t.Fatal("the receipt line holds argument text")
	}
	var line struct {
		Receipt []byte `json:"receipt"`
		Sig     []byte `json:"sig"`
	}
	dec := json.NewDecoder(strings.NewReader(lines[0]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&line); err != nil {
		t.Fatalf("the line %q: %v", lines[0], err)
	}
	r, err := proto.VerifyReceipt(e.pub(), line.Receipt, line.Sig)
	if err != nil {
		t.Fatalf("the kept receipt does not verify under the hub's key: %v", err)
	}
	if r.Tool != echoTool || r.Node != nodeName {
		t.Fatalf("receipt %+v, want tool %s, node %s", r, echoTool, nodeName)
	}
	fi, err := os.Stat(filepath.Join(dir, "receipts.jsonl"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("receipts.jsonl mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
}

func TestNodeReconnects(t *testing.T) {
	e := newHubEnv(t)
	e.online(t, nil)
	old := e.hub.Load()
	e.hub.Store(gateway.NewNodeHub(e.st, nil, e.key, domain))
	old.Close() // closes the node's socket
	waitFor(t, "the node online on the new hub", func() bool { return slices.Equal(e.hosting(), []string{nodeName}) })
	if text, _, err := e.call(`{"do":"echo","text":"again"}`, echoTool, testSHA()); err != nil || text != "again" {
		t.Fatalf("a call after the reconnect = %q, %v", text, err)
	}
}

func TestNodeRefusesUnsafeResult(t *testing.T) {
	e := newHubEnv(t)
	e.online(t, nil)
	for _, args := range []string{
		`{"do":"echo","text":"a\u202eb"}`,
		`{"do":"echo","text":"a\u200bb"}`,
		`{"do":"echo","text":"a\udb40\udc41b"}`,
		`{"do":"echo","text":"a\u0000b"}`,
		`{"do":"fail","text":"a\ufeffb"}`,
	} {
		if text, _, err := e.call(args, echoTool, testSHA()); !errors.Is(err, gateway.ErrNodeFailed) {
			t.Errorf("%s: Call = %q, %v; want the node to refuse the result (ErrNodeFailed)", args, text, err)
		}
	}
	if text, _, err := e.call(`{"do":"echo","text":"tab\tand\nlines\r\n"}`, echoTool, testSHA()); err != nil || text != "tab\tand\nlines\r\n" {
		t.Fatalf("ordinary control characters: %q, %v", text, err)
	}
}

func TestNodeOutputHoldsNoContent(t *testing.T) {
	e := newHubEnv(t)
	token := e.addNode(nodeName)
	dir := nodeDir(t, e.srv.URL, token, func(c *Config) { c.Enabled = append(c.Enabled, "secret_tool") })
	installPlugin(t, dir, "secret_tool", "API_KEY")
	if err := SaveSecrets(dir, map[string]string{"API_KEY": testSecret}); err != nil {
		t.Fatal(err)
	}
	rn := startNode(t, dir)
	waitFor(t, "the node online", func() bool { return slices.Equal(e.hosting(), []string{nodeName}) })
	const argMarker, resultMarker = "ARGUMENT-MARKER-1180", "RESULT-MARKER-5521"
	if _, _, err := e.call(`{"do":"echo","text":"`+resultMarker+`","name":"`+argMarker+`"}`, echoTool, testSHA()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.call(`{"do":"fail","text":"`+resultMarker+`","name":"`+argMarker+`"}`, echoTool, testSHA()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two call lines", func() bool { return strings.Count(rn.out.String(), "call echo_tool:") == 2 })
	out := rn.out.String()
	for _, s := range []string{argMarker, resultMarker, token, token[4:], testSecret} {
		if strings.Contains(out, s) {
			t.Fatalf("the output holds %q:\n%s", s, out)
		}
	}
	if !strings.Contains(out, "secret_tool") {
		t.Fatalf("the output names no loaded plugin:\n%s", out)
	}
}

func TestCallCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{sandbox.ErrTimeout, proto.ToolErrTimeout},
		{context.Canceled, proto.ToolErrTimeout},
		{context.DeadlineExceeded, proto.ToolErrTimeout},
		{sandbox.ErrTooLarge, proto.ToolErrTooLarge},
		{sandbox.ErrCrashed, proto.ToolErrSandbox},
		{errors.New("anything else"), proto.ToolErrSandbox},
	}
	for _, c := range cases {
		if got := callCode(c.err); got != c.want {
			t.Errorf("callCode(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

// fakeGateway is the gateway side of the wire, run by the test: it welcomes the node with its own
// key and hands the test each connection.
type fakeGateway struct {
	t     *testing.T
	key   ed25519.PrivateKey
	srv   *httptest.Server
	conns chan *gwConn
	quit  chan struct{}
}

type gwConn struct {
	ws    *websocket.Conn
	codec *proto.ToolCodec
	hello proto.ToolFrame
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGateway{t: t, key: key, conns: make(chan *gwConn, 8), quit: make(chan struct{})}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		c := &gwConn{ws: ws, codec: proto.NewToolCodec(ws)}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if c.hello, err = c.codec.Recv(ctx); err != nil || c.hello.T != "hello" {
			return
		}
		if err := c.codec.Send(ctx, proto.ToolFrame{T: "welcome", Name: nodeName, Key: g.pub()}); err != nil {
			return
		}
		g.conns <- c
		select {
		case <-g.quit:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(g.srv.Close)
	t.Cleanup(func() { close(g.quit) })
	return g
}

func (g *fakeGateway) pub() ed25519.PublicKey { return publicOf(g.t, g.key) }

func (g *fakeGateway) next() *gwConn {
	g.t.Helper()
	select {
	case c := <-g.conns:
		return c
	case <-time.After(10 * time.Second):
		g.t.Fatal("the node did not connect within 10 s")
	}
	return nil
}

// receipt is a valid receipt for a call to tool with args on this gateway, at now.
func (g *fakeGateway) receipt(call, tool, args string) proto.Receipt {
	sum := sha256.Sum256([]byte(args))
	return proto.Receipt{V: 1, Gateway: domain, KeyID: proto.GatewayKeyID(g.pub()), Call: call, Node: nodeName, Tool: tool,
		PluginSHA256: testSHA(), ManifestSHA256: testManifestSHA(), TS: time.Now().Unix(), ArgsSHA256: hex.EncodeToString(sum[:])}
}

// callRaw writes a call frame whose args are the exact bytes given, and returns the result frame.
func (c *gwConn) callRaw(t *testing.T, id uint64, tool, args string, body, sig []byte) proto.ToolFrame {
	t.Helper()
	return c.callUnder(t, id, tool, testManifestSHA(), args, body, sig)
}

// callUnder is callRaw with the frame's manifest hash msha.
func (c *gwConn) callUnder(t *testing.T, id uint64, tool, msha, args string, body, sig []byte) proto.ToolFrame {
	t.Helper()
	f, err := json.Marshal(proto.ToolFrame{T: "call", ID: id, Tool: tool, SHA256: testSHA(), ManifestSHA256: msha, Args: json.RawMessage(`0`), Receipt: body, Sig: sig})
	if err != nil {
		t.Fatal(err)
	}
	f = bytes.Replace(f, []byte(`"args":0`), []byte(`"args":`+args), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, f); err != nil {
		t.Fatal(err)
	}
	for {
		r, err := c.codec.Recv(ctx)
		if err != nil {
			t.Fatalf("no result for call %d: %v", id, err)
		}
		if r.T == "result" {
			if r.ID != id {
				t.Fatalf("result for id %d, want %d", r.ID, id)
			}
			return r
		}
	}
}

func signed(t *testing.T, key ed25519.PrivateKey, r proto.Receipt) ([]byte, []byte) {
	t.Helper()
	body, sig, err := proto.SignReceipt(key, r)
	if err != nil {
		t.Fatal(err)
	}
	return body, sig
}

// The node's clock is the fake one and stands still, so each receipt time sits exactly where the
// case puts it against the node's window.
func TestNodeRefusesBadReceipt(t *testing.T) {
	clk := newFakeClock()
	g := newFakeGateway(t)
	dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("B", 52), nil)
	startNode(t, dir, clk.tune)
	c := g.next()
	receipt := func(call, tool, args string) proto.Receipt {
		r := g.receipt(call, tool, args)
		r.TS = clk.Now().Unix()
		return r
	}
	const args = `{"do":"echo","text":"ok"}`

	// Arguments with spaces and escapes: the node hashes the bytes it received.
	const spaced = `{ "do" : "echo", "text" : "\u006fk" }`
	body, sig := signed(t, g.key, receipt("call-1", echoTool, spaced))
	if r := c.callRaw(t, 1, echoTool, spaced, body, sig); r.Err != "" || r.Text != "ok" {
		t.Fatalf("a valid call = %+v", r)
	}

	_, otherKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		tool string
		args string
		make func() ([]byte, []byte)
	}{
		{"unsigned", echoTool, args, func() ([]byte, []byte) {
			body, _ := signed(t, g.key, receipt("call-2", echoTool, args))
			return body, nil
		}},
		{"another key", echoTool, args, func() ([]byte, []byte) {
			return signed(t, otherKey, receipt("call-3", echoTool, args))
		}},
		{"another node's name", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-4", echoTool, args)
			r.Node = "node-b"
			return signed(t, g.key, r)
		}},
		{"another tool", echoTool, args, func() ([]byte, []byte) {
			return signed(t, g.key, receipt("call-5", "other_tool", args))
		}},
		{"altered arguments", echoTool, `{"do":"echo","text":"altered"}`, func() ([]byte, []byte) {
			return signed(t, g.key, receipt("call-6", echoTool, args))
		}},
		{"a stale time", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-7", echoTool, args)
			r.TS = clk.Now().Add(-receiptSkew - time.Second).Unix()
			return signed(t, g.key, r)
		}},
		{"a time in the future", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-8", echoTool, args)
			r.TS = clk.Now().Add(receiptSkew + time.Second).Unix()
			return signed(t, g.key, r)
		}},
		{"a replayed call id", echoTool, spaced, func() ([]byte, []byte) {
			return signed(t, g.key, receipt("call-1", echoTool, spaced))
		}},
		{"another version", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-9", echoTool, args)
			r.V = 2
			return signed(t, g.key, r)
		}},
		{"another plugin hash", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-10", echoTool, args)
			r.PluginSHA256 = strings.Repeat("1", 64)
			return signed(t, g.key, r)
		}},
		{"another manifest hash", echoTool, args, func() ([]byte, []byte) {
			r := receipt("call-11", echoTool, args)
			r.ManifestSHA256 = strings.Repeat("1", 64)
			return signed(t, g.key, r)
		}},
	}
	for i, tc := range cases {
		body, sig := tc.make()
		if r := c.callRaw(t, uint64(10+i), tc.tool, tc.args, body, sig); r.Err != proto.ToolErrReceipt || r.Text != "" {
			t.Errorf("%s: result %+v, want bad_receipt", tc.name, r)
		}
	}
	if n := len(receiptLines(t, dir)); n != 1 {
		t.Fatalf("%d receipts kept, want the valid call's alone", n)
	}
}

func TestNodeAnswersPing(t *testing.T) {
	g := newFakeGateway(t)
	startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("B", 52), nil))
	c := g.next()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.codec.Send(ctx, proto.ToolFrame{T: "ping"}); err != nil {
		t.Fatal(err)
	}
	for {
		f, err := c.codec.Recv(ctx)
		if err != nil {
			t.Fatalf("no pong: %v", err)
		}
		if f.T == "pong" {
			return
		}
	}
}

// A connection with no frame for the silence limit is lost, and the node dials again.
func TestNodeTreatsSilenceAsLost(t *testing.T) {
	g := newFakeGateway(t)
	rn := startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("B", 52), nil), func(e *Env) { e.Silence = 200 * time.Millisecond })
	g.next()
	g.next()
	if !strings.Contains(rn.out.String(), "no frame") {
		t.Fatalf("the output names no silence:\n%s", rn.out.String())
	}
}

func TestNodeHelloCard(t *testing.T) {
	g := newFakeGateway(t)
	startNode(t, nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("B", 52), func(c *Config) { c.MaxCalls = 3 }))
	c := g.next()
	card := c.hello.Node
	if card == nil || card.Version != "test" || card.MaxCalls != 3 || card.OS == "" || card.Arch == "" ||
		!slices.Equal(card.Plugins, []proto.NodePlugin{{Name: echoTool, SHA256: testSHA(), ManifestSHA256: testManifestSHA()}}) {
		t.Fatalf("hello card %+v", card)
	}
}

// A node that cannot keep a call's receipt answers sandbox: it had the arguments, so the gateway
// sends the call to no other node (ErrNodeFailed), and the plugin does not run.
func TestNodeReceiptWriteFailure(t *testing.T) {
	e := newHubEnv(t)
	dir, rn := e.online(t, nil)
	if err := os.Mkdir(filepath.Join(dir, "receipts.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.call(`{"do":"echo","text":"x"}`, echoTool, testSHA()); !errors.Is(err, gateway.ErrNodeFailed) {
		t.Fatalf("a call whose receipt cannot be kept = %v, want ErrNodeFailed", err)
	}
	waitFor(t, "the receipt failure line", func() bool { return strings.Contains(rn.out.String(), "keeping a receipt failed") })
	if strings.Contains(rn.out.String(), "call echo_tool: ok") {
		t.Fatal("the plugin ran with no receipt kept")
	}
}

// TestNodeDoesNotFollowRedirect: a 3xx on the dial is a failure that the node retries. The node
// sends nothing to the host the redirect names, the Authorization header included.
func TestNodeDoesNotFollowRedirect(t *testing.T) {
	var reached atomic.Int32
	var sawAuth atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
		http.Error(w, "unexpected", http.StatusTeapot)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+connectPath, http.StatusFound)
	}))
	defer redirector.Close()

	dir := nodeDir(t, redirector.URL, "ctn_test_token", nil)
	rn := startNode(t, dir)
	waitFor(t, "two dials answered 302", func() bool {
		return strings.Count(rn.out.String(), "dial answered 302") >= 2
	})
	if n := reached.Load(); n != 0 || sawAuth.Load() {
		t.Fatalf("the redirect target saw %d requests, Authorization header seen: %v; want none", n, sawAuth.Load())
	}
}

// A call for the node's module under another manifest hash answers hash_mismatch and runs nothing:
// the node runs a plugin under the manifest the steward approved, which the gateway names by its
// hash in the frame and the receipt.
func TestNodeManifestMismatch(t *testing.T) {
	g := newFakeGateway(t)
	dir := nodeDir(t, g.srv.URL, "cte_"+strings.Repeat("b", 52), nil)
	startNode(t, dir)
	c := g.next()
	const args = `{"do":"echo","text":"x"}`
	other := strings.Repeat("e", 64)
	r := g.receipt("call-other-manifest", echoTool, args)
	r.ManifestSHA256 = other
	body, sig := signed(t, g.key, r)
	if res := c.callUnder(t, 1, echoTool, other, args, body, sig); res.Err != proto.ToolErrHash || res.Text != "" {
		t.Fatalf("a call under another manifest = %+v, want hash_mismatch", res)
	}
	if n := len(receiptLines(t, dir)); n != 0 {
		t.Fatalf("%d receipts kept for a call that ran nothing", n)
	}
}
