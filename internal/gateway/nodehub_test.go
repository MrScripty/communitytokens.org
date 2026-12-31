package gateway

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const testDomain = "communitytokens.org"

type nodeEnv struct {
	t     *testing.T
	st    *store.Store
	hub   *NodeHub
	srv   *httptest.Server
	clock *fakeClock
	logs  *logLines
}

// newNodeEnv starts a node hub behind a test server at /exec/connect, on fc's clock. tune changes
// the hub's limits before the server starts.
func newNodeEnv(t *testing.T, fc *fakeClock, tune ...func(*NodeHub)) *nodeEnv {
	t.Helper()
	st, _ := openStore(t)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h := NewNodeHub(st, fc.Now, key, testDomain)
	h.After = fc.After
	logs := &logLines{}
	h.logf = logs.logf
	for _, f := range tune {
		f(h)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/exec/connect", h.ServeNode)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(h.Close) // runs first: nodes gone, so handlers end and srv.Close can return
	return &nodeEnv{t: t, st: st, hub: h, srv: srv, clock: fc, logs: logs}
}

// noHeartbeat turns the heartbeat off, so the only timer on the fake clock is the one under test.
func noHeartbeat(h *NodeHub) { h.PingEvery = 0 }

// addNode stores a node and returns its token.
func (e *nodeEnv) addNode(name string) string {
	e.t.Helper()
	token := newSecret(prefixNodeToken)
	if err := e.st.InsertExecNode(e.t.Context(), store.ExecNode{Name: name, TokenHash: hashSecret(token), CreatedAt: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
	return token
}

// dialExec dials url's /exec/connect with token. status is the HTTP status of a refused dial.
func dialExec(base, token string) (ws *websocket.Conn, status int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/exec/connect", &websocket.DialOptions{HTTPHeader: h})
	if resp != nil {
		status = resp.StatusCode
	}
	return ws, status, err
}

// fakeNode is the node side of the wire: it says hello, receives call frames and answers them.
type fakeNode struct {
	t           *testing.T
	ws          *websocket.Conn
	c           *proto.ToolCodec
	welcome     proto.ToolFrame
	calls       chan proto.ToolFrame
	pings       chan struct{}
	done        chan struct{} // closed when the connection has ended
	answerPings bool
}

func card(plugins ...proto.NodePlugin) *proto.NodeCard {
	return &proto.NodeCard{Version: "test", OS: "linux", Arch: "arm64", MaxCalls: 4, Plugins: plugins}
}

// connect dials as node name, says hello with c and waits until the hub lists the node online.
func (e *nodeEnv) connect(name, token string, answerPings bool, c *proto.NodeCard) *fakeNode {
	e.t.Helper()
	ws, _, err := dialExec(e.srv.URL, token)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	n := &fakeNode{t: e.t, ws: ws, c: proto.NewToolCodec(ws), calls: make(chan proto.ToolFrame, 64),
		pings: make(chan struct{}, 64), done: make(chan struct{}), answerPings: answerPings}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.c.Send(ctx, proto.ToolFrame{T: "hello", Node: c}); err != nil {
		e.t.Fatal(err)
	}
	if n.welcome, err = n.c.Recv(ctx); err != nil || n.welcome.T != "welcome" {
		e.t.Fatalf("welcome %+v %v", n.welcome, err)
	}
	go n.read()
	waitFor(e.t, name+" online", func() bool { return e.hub.online(name) })
	return n
}

func (n *fakeNode) read() {
	defer close(n.done)
	for {
		f, err := n.c.Recv(context.Background())
		if err != nil {
			return
		}
		switch f.T {
		case "call":
			n.calls <- f
		case "ping":
			n.pings <- struct{}{}
			if n.answerPings {
				n.send(proto.ToolFrame{T: "pong"})
			}
		}
	}
}

func (n *fakeNode) send(f proto.ToolFrame) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = n.c.Send(ctx, f) // the test that cares sees the outcome on the hub's side
}

func (n *fakeNode) nextCall() proto.ToolFrame {
	n.t.Helper()
	select {
	case f := <-n.calls:
		return f
	case <-time.After(5 * time.Second):
		n.t.Fatal("node got no call within 5 s")
	}
	return proto.ToolFrame{}
}

func (n *fakeNode) waitClosed(what string) {
	n.t.Helper()
	select {
	case <-n.done:
	case <-time.After(5 * time.Second):
		n.t.Fatalf("%s: connection still open after 5 s", what)
	}
}

type callResult struct {
	text    string
	isError bool
	err     error
}

func (e *nodeEnv) callAsync(node string, c NodeCall) <-chan callResult {
	ch := make(chan callResult, 1)
	go func() {
		text, isErr, err := e.hub.Call(context.Background(), node, c)
		ch <- callResult{text, isErr, err}
	}()
	return ch
}

func recvCall(t *testing.T, ch <-chan callResult) callResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("Call did not return within 5 s")
	}
	return callResult{}
}

func testCall(id string) NodeCall {
	return NodeCall{ID: id, Tool: "weather", SHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256, Args: json.RawMessage(`{"q":"rain"}`),
		Timeout: 5 * time.Second, MaxResultBytes: 1024}
}

var weather = proto.NodePlugin{Name: "weather", SHA256: strings.Repeat("a", 64), ManifestSHA256: strings.Repeat("c", 64)}

func TestNodeConnectAuth(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	token := e.addNode("node-one")
	disabled := e.addNode("node-off")
	if err := e.st.SetExecNodeDisabled(t.Context(), "node-off", true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"unknown token", newSecret(prefixNodeToken), http.StatusUnauthorized},
		{"disabled node", disabled, http.StatusForbidden},
	} {
		ws, status, err := dialExec(e.srv.URL, tc.token)
		if err == nil {
			_ = ws.CloseNow()
		}
		if status != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, status, tc.want)
		}
	}
	n := e.connect("node-one", token, true, card(weather))
	if n.welcome.Name != "node-one" || !ed25519.PublicKey(n.welcome.Key).Equal(e.hub.PublicKey()) {
		t.Fatalf("welcome name %q key %x, want node-one and the hub's key", n.welcome.Name, n.welcome.Key)
	}
}

// TestNodeHelloTimeout: a node that says nothing for 10 s after the upgrade is closed.
func TestNodeHelloTimeout(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	token := e.addNode("node-quiet")
	ws, _, err := dialExec(e.srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	closed := make(chan error, 1)
	go func() { _, _, err := ws.Read(context.Background()); closed <- err }()
	waitFor(t, "hello timer", func() bool { return fc.Pending() == 1 })
	fc.Advance(helloTimeout - time.Second)
	select {
	case err := <-closed:
		t.Fatalf("closed before 10 s: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	fc.Advance(time.Second)
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("read a message from a hub that should have closed the connection")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a silent node was kept past 10 s")
	}
	if e.hub.online("node-quiet") {
		t.Fatal("a node with no hello shows online")
	}
}

// TestNodeReplaced: a second connection on one token replaces the first, and calls go to it.
func TestNodeReplaced(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	token := e.addNode("node-two")
	first := e.connect("node-two", token, true, card(weather))
	inFlight := e.callAsync("node-two", testCall("call-0"))
	first.nextCall()
	second := e.connect("node-two", token, true, card(weather))
	first.waitClosed("the replaced connection")
	if r := recvCall(t, inFlight); !errors.Is(r.err, ErrNodeLost) {
		t.Fatalf("a call in flight on the replaced connection: %+v, want ErrNodeLost", r)
	}
	if got := e.hub.Hosting(weather); !slices.Equal(got, []string{"node-two"}) {
		t.Fatalf("Hosting %v after the replacement", got)
	}
	res := e.callAsync("node-two", testCall("call-1"))
	f := second.nextCall()
	second.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "sunny"})
	if r := recvCall(t, res); r.err != nil || r.text != "sunny" {
		t.Fatalf("call on the new connection: %+v", r)
	}
}

// TestNodeDisabledClosesConnection: the heartbeat after SetExecNodeDisabled closes the connection,
// and Hosting drops the node.
func TestNodeDisabledClosesConnection(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc)
	token := e.addNode("node-three")
	n := e.connect("node-three", token, true, card(weather))
	waitFor(t, "heartbeat timer", func() bool { return fc.dueIn(15 * time.Second) })
	fc.Advance(15 * time.Second)
	select {
	case <-n.pings:
	case <-time.After(5 * time.Second):
		t.Fatal("no ping at 15 s")
	}
	if err := e.st.SetExecNodeDisabled(t.Context(), "node-three", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "heartbeat timer", func() bool { return fc.dueIn(15 * time.Second) })
	fc.Advance(15 * time.Second)
	n.waitClosed("a disabled node")
	waitFor(t, "node offline", func() bool { return len(e.hub.Hosting(weather)) == 0 })
}

// TestNodeHeartbeatOffline: a node silent for OfflineAfter is closed.
func TestNodeHeartbeatOffline(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc)
	n := e.connect("node-silent", e.addNode("node-silent"), false, card(weather))
	for range 2 {
		waitFor(t, "heartbeat timer", func() bool { return fc.dueIn(15 * time.Second) })
		fc.Advance(15 * time.Second)
		select {
		case <-n.pings:
		case <-time.After(5 * time.Second):
			t.Fatal("no ping")
		}
	}
	waitFor(t, "heartbeat timer", func() bool { return fc.dueIn(15 * time.Second) })
	fc.Advance(15 * time.Second)
	n.waitClosed("a silent node")
	waitFor(t, "node offline", func() bool { return !e.hub.online("node-silent") })
}

// TestNodeCallRoundTrip: the node receives the tool and the argument bytes the receipt hashes;
// the receipt verifies under PublicKey and names the node, tool, call id and time, and no key label.
func TestNodeCallRoundTrip(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	n := e.connect("node-rt", e.addNode("node-rt"), true, card(weather))

	for _, tc := range []struct {
		name, args, wire string
	}{
		{"spaced", "{ \"q\" : \"rain\",\n  \"n\": 2 }", `{"q":"rain","n":2}`},
		{"empty", "", `{}`},
		{"null", " null ", `{}`},
		{"html characters", `{"q": "a<b & c>d"}`, `{"q":"a\u003cb \u0026 c\u003ed"}`},
	} {
		c := testCall("call-" + tc.name)
		c.Args = json.RawMessage(tc.args)
		res := e.callAsync("node-rt", c)
		f := n.nextCall()
		if f.Tool != "weather" || f.SHA256 != weather.SHA256 || f.ManifestSHA256 != weather.ManifestSHA256 || string(f.Args) != tc.wire {
			t.Fatalf("%s: node got tool %q args %s, want weather %s", tc.name, f.Tool, f.Args, tc.wire)
		}
		r, err := proto.VerifyReceipt(e.hub.PublicKey(), f.Receipt, f.Sig)
		if err != nil {
			t.Fatalf("%s: receipt: %v", tc.name, err)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(f.Receipt, &members); err != nil {
			t.Fatalf("%s: receipt body: %v", tc.name, err)
		}
		if _, ok := members["key"]; ok {
			t.Fatalf("%s: receipt %s names the caller's key label", tc.name, f.Receipt)
		}
		sum := sha256.Sum256(f.Args)
		want := proto.Receipt{V: 1, Gateway: testDomain, KeyID: proto.GatewayKeyID(e.hub.PublicKey()), Call: c.ID,
			Node: "node-rt", Tool: "weather", PluginSHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256, TS: fc.Now().Unix(), ArgsSHA256: hex.EncodeToString(sum[:])}
		if r != want {
			t.Fatalf("%s: receipt %+v, want %+v", tc.name, r, want)
		}
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "sunny " + tc.name})
		if got := recvCall(t, res); got.err != nil || got.isError || got.text != "sunny "+tc.name {
			t.Fatalf("%s: result %+v", tc.name, got)
		}
	}

	res := e.callAsync("node-rt", testCall("call-tool-error"))
	f := n.nextCall()
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "no such city", IsError: true})
	if got := recvCall(t, res); got.err != nil || !got.isError || got.text != "no such city" {
		t.Fatalf("tool error: %+v", got)
	}

	bad := testCall("call-bad-json")
	bad.Args = json.RawMessage(`{"q":`)
	if _, _, err := e.hub.Call(t.Context(), "node-rt", bad); err == nil {
		t.Fatal("invalid JSON arguments were accepted")
	}
	res = e.callAsync("node-rt", testCall("call-after"))
	if f := n.nextCall(); f.Receipt == nil || !strings.Contains(string(f.Receipt), `"call":"call-after"`) {
		t.Fatalf("the first frame after the refused call is %s, want call-after", f.Receipt)
	} else {
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "ok"})
	}
	recvCall(t, res)

	if _, _, err := e.hub.Call(t.Context(), "node-absent", testCall("call-x")); !errors.Is(err, ErrNodeOffline) {
		t.Fatalf("a call to an absent node: %v, want ErrNodeOffline", err)
	}
}

// TestNodeCallTimeout: with no result by Timeout plus Grace, Call returns ErrNodeTimeout.
func TestNodeCallTimeout(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	n := e.connect("node-slow", e.addNode("node-slow"), true, card(weather))
	res := e.callAsync("node-slow", testCall("call-slow"))
	n.nextCall()
	fc.Advance(5*time.Second + 2*time.Second - time.Millisecond)
	select {
	case r := <-res:
		t.Fatalf("returned before Timeout plus Grace: %+v", r)
	case <-time.After(50 * time.Millisecond):
	}
	fc.Advance(time.Millisecond)
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeTimeout) {
		t.Fatalf("got %+v, want ErrNodeTimeout", r)
	}
	if !e.hub.online("node-slow") {
		t.Fatal("a timed-out call took the node offline")
	}
}

// TestNodeLateResultDropped: a result that arrives after its call timed out reaches nobody, and
// the next call gets its own result.
func TestNodeLateResultDropped(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	n := e.connect("node-late", e.addNode("node-late"), true, card(weather))
	res := e.callAsync("node-late", testCall("call-late"))
	late := n.nextCall()
	fc.Advance(7 * time.Second)
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeTimeout) {
		t.Fatalf("got %+v, want ErrNodeTimeout", r)
	}
	n.send(proto.ToolFrame{T: "result", ID: late.ID, Text: "too late"})
	res = e.callAsync("node-late", testCall("call-next"))
	f := n.nextCall()
	if f.ID == late.ID {
		t.Fatal("frame id reused")
	}
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "on time"})
	if r := recvCall(t, res); r.err != nil || r.text != "on time" {
		t.Fatalf("next call got %+v", r)
	}
	if !e.hub.online("node-late") {
		t.Fatal("a late result took the node offline")
	}
}

// TestNodeGoesOfflineMidCall: the connection ending fails every call in flight with ErrNodeLost
// at once, well before the deadline.
func TestNodeGoesOfflineMidCall(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	n := e.connect("node-drop", e.addNode("node-drop"), true, card(weather))
	a := e.callAsync("node-drop", testCall("call-a"))
	b := e.callAsync("node-drop", testCall("call-b"))
	n.nextCall()
	n.nextCall()
	_ = n.ws.CloseNow()
	for _, ch := range []<-chan callResult{a, b} {
		if r := recvCall(t, ch); !errors.Is(r.err, ErrNodeLost) || errors.Is(r.err, ErrNodeOffline) {
			t.Fatalf("got %+v, want ErrNodeLost alone", r)
		}
	}
	waitFor(t, "node offline", func() bool { return len(e.hub.Hosting(weather)) == 0 })
}

// TestNodeHubClose: Close fails calls in flight with ErrNodeLost and refuses new connections.
func TestNodeHubClose(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	token := e.addNode("node-close")
	n := e.connect("node-close", token, true, card(weather))
	res := e.callAsync("node-close", testCall("call-close"))
	n.nextCall()
	e.hub.Close()
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeLost) {
		t.Fatalf("got %+v, want ErrNodeLost", r)
	}
	n.waitClosed("after Close")
	if _, status, _ := dialExec(e.srv.URL, token); status != http.StatusServiceUnavailable {
		t.Fatalf("dial after Close: %d, want 503", status)
	}
	e.hub.Close() // a second Close is safe
}

func TestNodeBusy(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-busy", e.addNode("node-busy"), true, card(weather))
	res := e.callAsync("node-busy", testCall("call-busy"))
	f := n.nextCall()
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Err: proto.ToolErrBusy})
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeBusy) {
		t.Fatalf("got %+v, want ErrNodeBusy", r)
	}
}

// TestNodeResultTooLarge: text longer than MaxResultBytes fails the call; text of exactly that
// length passes.
func TestNodeResultTooLarge(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-big", e.addNode("node-big"), true, card(weather))
	for _, tc := range []struct {
		size int
		want error
	}{{10, nil}, {11, ErrNodeFailed}} {
		c := testCall("call-big")
		c.MaxResultBytes = 10
		res := e.callAsync("node-big", c)
		f := n.nextCall()
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: strings.Repeat("x", tc.size)})
		if r := recvCall(t, res); !errors.Is(r.err, tc.want) {
			t.Fatalf("%d bytes: got %+v, want %v", tc.size, r, tc.want)
		}
	}
}

// TestNodeResultNotUTF8: a result message whose bytes are not UTF-8 fails the call, though the
// JSON decoder would have turned the bad bytes into U+FFFD.
func TestNodeResultNotUTF8(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-bytes", e.addNode("node-bytes"), true, card(weather))
	res := e.callAsync("node-bytes", testCall("call-bytes"))
	f := n.nextCall()
	raw := []byte(`{"t":"result","id":` + jsonNumber(f.ID) + `,"text":"ab` + "\xff\xfe" + `cd"}`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := n.ws.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeFailed) {
		t.Fatalf("got %+v, want ErrNodeFailed", r)
	}
}

// TestNodeResultRefusedCharacter: a result holding a character the text rule refuses fails the
// call, whatever the node's own scan did; a safe result passes. The log line names the cause and
// holds no result text.
func TestNodeResultRefusedCharacter(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-text", e.addNode("node-text"), true, card(weather))
	for _, tc := range []struct {
		name string
		text string
		want error
	}{
		{"safe text", "rain, 12 degrees \U0001f3f4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f", nil},
		{"right-to-left override", "ab\u202ecd", ErrNodeFailed},
		{"bare tag characters", "ab\U000e0067\U000e0062cd", ErrNodeFailed},
		{"zero-width space", "ab\u200bcd", ErrNodeFailed},
	} {
		res := e.callAsync("node-text", testCall("call-text"))
		f := n.nextCall()
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: tc.text})
		r := recvCall(t, res)
		if !errors.Is(r.err, tc.want) {
			t.Fatalf("%s: got %+v, want %v", tc.name, r, tc.want)
		}
		if tc.want == nil && r.text != tc.text {
			t.Fatalf("%s: text changed to %q", tc.name, r.text)
		}
	}
	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	found := 0
	for _, line := range e.logs.lines {
		if strings.Contains(line, "the result holds a refused character") {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("%d refusal lines, want 3: %q", found, e.logs.lines)
	}
}

func jsonNumber(id uint64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

// TestNodeErrCodes: timeout gives ErrNodeTimeout, busy ErrNodeBusy, and every other code, with
// unknown_plugin, hash_mismatch and any code the hub does not know, ErrNodeFailed.
func TestNodeErrCodes(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-codes", e.addNode("node-codes"), true, card(weather))
	for code, want := range map[string]error{
		proto.ToolErrTimeout:  ErrNodeTimeout,
		proto.ToolErrBusy:     ErrNodeBusy,
		proto.ToolErrUnknown:  ErrNodeFailed,
		proto.ToolErrHash:     ErrNodeFailed,
		proto.ToolErrReceipt:  ErrNodeFailed,
		proto.ToolErrSandbox:  ErrNodeFailed,
		proto.ToolErrTooLarge: ErrNodeFailed,
		"something new":       ErrNodeFailed,
	} {
		res := e.callAsync("node-codes", testCall("call-"+code))
		f := n.nextCall()
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Err: code})
		if r := recvCall(t, res); !errors.Is(r.err, want) {
			t.Errorf("e=%q: got %+v, want %v", code, r, want)
		}
	}
}

// news is a second plugin, at weather's hashes.
var news = proto.NodePlugin{Name: "news", SHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256}

// TestHosting: nodes whose latest hello lists the plugin under its module hash and its manifest
// hash, online, sorted. A node that runs the approved module under another manifest is left out.
func TestHosting(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	other := proto.NodePlugin{Name: weather.Name, SHA256: strings.Repeat("b", 64), ManifestSHA256: weather.ManifestSHA256}
	oldManifest := proto.NodePlugin{Name: weather.Name, SHA256: weather.SHA256, ManifestSHA256: strings.Repeat("d", 64)}
	c := e.connect("node-c", e.addNode("node-c"), true, card(weather))
	e.connect("node-b", e.addNode("node-b"), true, card(other))
	e.connect("node-d", e.addNode("node-d"), true, card(oldManifest))
	a := e.connect("node-a", e.addNode("node-a"), true, card(news, weather))
	if got := e.hub.Hosting(weather); !slices.Equal(got, []string{"node-a", "node-c"}) {
		t.Fatalf("Hosting %v, want [node-a node-c]: node-d runs the module under another manifest", got)
	}
	if got := e.hub.Hosting(oldManifest); !slices.Equal(got, []string{"node-d"}) {
		t.Fatalf("Hosting under the other manifest %v, want [node-d]", got)
	}
	if got := e.hub.Hosting(proto.NodePlugin{Name: "absent", SHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256}); len(got) != 0 {
		t.Fatalf("Hosting of an absent plugin %v", got)
	}
	_ = c.ws.CloseNow()
	waitFor(t, "node-c offline", func() bool { return !e.hub.online("node-c") })
	if got := e.hub.Hosting(weather); !slices.Equal(got, []string{"node-a"}) {
		t.Fatalf("Hosting %v after node-c left, want [node-a]", got)
	}
	a.send(proto.ToolFrame{T: "hello", Node: card(news)})
	waitFor(t, "the later hello", func() bool { return len(e.hub.Hosting(weather)) == 0 })
	if got := e.hub.Hosting(news); !slices.Equal(got, []string{"node-a"}) {
		t.Fatalf("Hosting(news) %v, want [node-a]", got)
	}
}

// TestGatewayKeyEndpoint: GET /api/gateway-key gives the hub's key id and public key, and the
// gateway passes /exec/connect to the hub. With no hub set, both answer 404.
func TestGatewayKeyEndpoint(t *testing.T) {
	t.Parallel()
	bare := newGatewayEnv(t, nil)
	for _, path := range []string{"/api/gateway-key", "/exec/connect"} {
		resp, err := http.Get(bare.srv.URL + path) //nolint:noctx // a test request to the test's own server
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s with no node hub: %d, want 404", path, resp.StatusCode)
		}
	}

	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var nodes *NodeHub
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		nodes = NewNodeHub(g.st, time.Now, key, testDomain)
		g.SetNodes(nodes)
	})
	t.Cleanup(nodes.Close)
	resp, err := http.Get(e.srv.URL + "/api/gateway-key") //nolint:noctx // a test request to the test's own server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Alg       string `json:"alg"`
		KeyID     string `json:"key_id"`
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	pub, err := base64.StdEncoding.DecodeString(got.PublicKey)
	if err != nil || got.Alg != "ed25519" || got.KeyID != proto.GatewayKeyID(nodes.PublicKey()) ||
		!ed25519.PublicKey(pub).Equal(nodes.PublicKey()) {
		t.Fatalf("got %+v, want the hub's key", got)
	}
	if _, status, _ := dialExec(e.srv.URL, newSecret(prefixNodeToken)); status != http.StatusUnauthorized {
		t.Fatalf("/exec/connect with an unknown token: %d, want 401", status)
	}
}

// TestNodeLogsHoldNoContent: the hub's lines through a good call, a failed call and a timeout name
// the node and hold neither argument nor result text.
func TestNodeLogsHoldNoContent(t *testing.T) {
	t.Parallel()
	const argMarker, resMarker = "ARGMARKER7741", "RESMARKER8852"
	fc := newFakeClock()
	e := newNodeEnv(t, fc, noHeartbeat)
	n := e.connect("node-logs", e.addNode("node-logs"), true, card(weather))
	c := testCall("call-logs")
	c.Args = json.RawMessage(`{"q":"` + argMarker + `"}`)

	res := e.callAsync("node-logs", c)
	f := n.nextCall()
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: resMarker})
	recvCall(t, res)

	res = e.callAsync("node-logs", c)
	f = n.nextCall()
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: resMarker, Err: resMarker})
	if r := recvCall(t, res); !errors.Is(r.err, ErrNodeFailed) {
		t.Fatalf("got %+v", r)
	}

	res = e.callAsync("node-logs", c)
	f = n.nextCall()
	fc.Advance(7 * time.Second)
	recvCall(t, res)
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: resMarker})
	_ = n.ws.CloseNow()
	waitFor(t, "close line", func() bool {
		e.logs.mu.Lock()
		defer e.logs.mu.Unlock()
		return slices.ContainsFunc(e.logs.lines, func(s string) bool { return strings.Contains(s, "connection closed") })
	})

	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	if len(e.logs.lines) < 3 {
		t.Fatalf("only %d lines: %q", len(e.logs.lines), e.logs.lines)
	}
	for _, line := range e.logs.lines {
		if strings.Contains(line, argMarker) || strings.Contains(line, resMarker) {
			t.Errorf("line holds call content: %q", line)
		}
		if !strings.HasPrefix(line, "node node-logs: ") {
			t.Errorf("line names no node: %q", line)
		}
	}
}

// TestNodeCallRefusesBadCalls: a call with no timeout, no result limit or a malformed plugin hash
// is a wiring slip; Call refuses it before anything reaches the node.
func TestNodeCallRefusesBadCalls(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-wire", e.addNode("node-wire"), true, card(weather))
	for name, change := range map[string]func(*NodeCall){
		"zero timeout":      func(c *NodeCall) { c.Timeout = 0 },
		"negative timeout":  func(c *NodeCall) { c.Timeout = -time.Second },
		"zero result limit": func(c *NodeCall) { c.MaxResultBytes = 0 },
		"no plugin hash":    func(c *NodeCall) { c.SHA256 = "" },
		"short plugin hash": func(c *NodeCall) { c.SHA256 = "abc" },
	} {
		c := testCall("call-" + name)
		change(&c)
		if _, _, err := e.hub.Call(t.Context(), "node-wire", c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	res := e.callAsync("node-wire", testCall("call-good"))
	f := n.nextCall()
	if !strings.Contains(string(f.Receipt), `"call":"call-good"`) {
		t.Fatalf("the first frame the node saw is %s, want call-good", f.Receipt)
	}
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "ok"})
	recvCall(t, res)
}

// TestNodeResultAtCeiling: a result at the manifest ceiling, 262144 bytes, that json.Marshal writes
// as 6-byte escapes, fits the read limit, and the node stays online.
func TestNodeResultAtCeiling(t *testing.T) {
	t.Parallel()
	const ceiling = 262144
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-ceiling", e.addNode("node-ceiling"), true, card(weather))
	for _, ch := range []string{"<", "&"} {
		c := testCall("call-ceiling")
		c.MaxResultBytes = ceiling
		res := e.callAsync("node-ceiling", c)
		f := n.nextCall()
		text := strings.Repeat(ch, ceiling)
		n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: text})
		if r := recvCall(t, res); r.err != nil || r.text != text {
			t.Fatalf("%q x %d: err %v, %d bytes back", ch, ceiling, r.err, len(r.text))
		}
	}
	if !e.hub.online("node-ceiling") {
		t.Fatal("a result at the ceiling took the node offline")
	}
}

// TestNodeCardFiltered: hello entries whose name, module hash or manifest hash fails the manifest's
// patterns are dropped, and MaxCalls is held to 0 through maxNodeCalls.
func TestNodeCardFiltered(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	c := card(weather,
		proto.NodePlugin{Name: "Bad Name", SHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256},
		proto.NodePlugin{Name: "ct_search", SHA256: weather.SHA256, ManifestSHA256: weather.ManifestSHA256},
		proto.NodePlugin{Name: "news", SHA256: "ABC", ManifestSHA256: weather.ManifestSHA256},
		proto.NodePlugin{Name: "news", SHA256: strings.Repeat("A", 64), ManifestSHA256: weather.ManifestSHA256},
		proto.NodePlugin{Name: "news", SHA256: weather.SHA256},
		proto.NodePlugin{Name: "news", SHA256: weather.SHA256, ManifestSHA256: strings.Repeat("C", 64)})
	c.MaxCalls = 1 << 30
	n := e.connect("node-card", e.addNode("node-card"), true, c)
	got := e.hub.card("node-card")
	if !slices.Equal(got.Plugins, []proto.NodePlugin{weather}) {
		t.Fatalf("plugins kept %v, want [weather]", got.Plugins)
	}
	if got.MaxCalls != maxNodeCalls {
		t.Fatalf("MaxCalls %d, want %d", got.MaxCalls, maxNodeCalls)
	}
	low := card(weather)
	low.MaxCalls = -3
	n.send(proto.ToolFrame{T: "hello", Node: low})
	waitFor(t, "the later card", func() bool { return e.hub.card("node-card").MaxCalls == 0 })
}

// TestNodeDroppedResultsLoggedOnce: results for calls that have ended are counted and logged in one
// line when the connection closes.
func TestNodeDroppedResultsLoggedOnce(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	n := e.connect("node-flood", e.addNode("node-flood"), true, card(weather))
	for id := range uint64(3) {
		n.send(proto.ToolFrame{T: "result", ID: 1000 + id, Text: "nobody asked"})
	}
	res := e.callAsync("node-flood", testCall("call-after-flood")) // the reader has passed the three
	f := n.nextCall()
	n.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "ok"})
	recvCall(t, res)
	count := func() int {
		e.logs.mu.Lock()
		defer e.logs.mu.Unlock()
		k := 0
		for _, l := range e.logs.lines {
			if strings.Contains(l, "dropped") {
				k++
			}
		}
		return k
	}
	if k := count(); k != 0 {
		t.Fatalf("%d drop lines before the close", k)
	}
	_ = n.ws.CloseNow()
	waitFor(t, "close line", func() bool {
		e.logs.mu.Lock()
		defer e.logs.mu.Unlock()
		return slices.ContainsFunc(e.logs.lines, func(s string) bool { return strings.Contains(s, "connection closed") })
	})
	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	var drops []string
	for _, l := range e.logs.lines {
		if strings.Contains(l, "dropped") {
			drops = append(drops, l)
		}
	}
	if len(drops) != 1 || !strings.Contains(drops[0], "dropped 3 results") {
		t.Fatalf("drop lines %q, want one naming 3 results", drops)
	}
}

// TestNodeConnectStoreErrorLogged: a failed token lookup answers 500 and logs through the hub's
// logf.
func TestNodeConnectStoreErrorLogged(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	token := e.addNode("node-db")
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, status, _ := dialExec(e.srv.URL, token); status != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", status)
	}
	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	if !slices.ContainsFunc(e.logs.lines, func(s string) bool { return strings.HasPrefix(s, "node connect: ") }) {
		t.Fatalf("no node connect line in %q", e.logs.lines)
	}
}

// online reports whether node has a connection past its hello.
func (h *NodeHub) online(node string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nodes[node] != nil
}

// card returns a copy of node's current card, or an empty one when it is offline.
func (h *NodeHub) card(node string) proto.NodeCard {
	h.mu.Lock()
	nc := h.nodes[node]
	h.mu.Unlock()
	if nc == nil {
		return proto.NodeCard{}
	}
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return *nc.card
}
