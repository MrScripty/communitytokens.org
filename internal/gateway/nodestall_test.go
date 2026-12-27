package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// partialConn is the gateway's side of one node connection. Once armed, it passes all but the last
// byte of the next write to the node and then holds that write until the connection closes, as a
// node does that reads len(frame)-1 bytes and stops reading. holdClose lets a test stop the
// socket's close part way.
type partialConn struct {
	net.Conn
	mu        sync.Mutex
	armed     bool
	closeGate chan struct{} // when set, Close waits for it after closed is closed
	stalled   chan struct{} // closed once a write has been cut short
	closed    chan struct{} // closed by Close
	closeOnce sync.Once
}

func (c *partialConn) arm() {
	c.mu.Lock()
	c.armed = true
	c.mu.Unlock()
}

// holdClose makes Close wait, once closed is closed, until the returned release runs. The test
// registers release with t.Cleanup too, so every exit path lets the handler end.
func (c *partialConn) holdClose(t *testing.T) (release func()) {
	gate := make(chan struct{})
	c.mu.Lock()
	c.closeGate = gate
	c.mu.Unlock()
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return release
}

func (c *partialConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	armed := c.armed
	c.armed = false
	c.mu.Unlock()
	if !armed || len(p) < 2 {
		return c.Conn.Write(p)
	}
	n, err := c.Conn.Write(p[:len(p)-1])
	if err != nil {
		return n, err
	}
	close(c.stalled)
	<-c.closed
	return n, net.ErrClosed
}

func (c *partialConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	c.mu.Lock()
	gate := c.closeGate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return c.Conn.Close()
}

// partialListener wraps each accepted connection in a partialConn and hands it to the test.
type partialListener struct {
	net.Listener
	conns chan *partialConn
}

func (l *partialListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	sc := &partialConn{Conn: c, stalled: make(chan struct{}), closed: make(chan struct{})}
	l.conns <- sc
	return sc, nil
}

// partialNode connects node name to the hub through a server of its own whose connection the
// test can stall, and returns that connection and the node's side of it.
func partialNode(e *toolEnv, name string) (*partialConn, *fakeNode) {
	e.t.Helper()
	tok := e.nodes.addNode(name)
	e.mustAdmin("vouch", "node", name)
	mux := http.NewServeMux()
	mux.HandleFunc("/exec/connect", e.nodes.hub.ServeNode)
	srv := httptest.NewUnstartedServer(mux)
	l := &partialListener{Listener: srv.Listener, conns: make(chan *partialConn, 1)}
	srv.Listener = l
	srv.Start()
	e.t.Cleanup(srv.Close)
	ne := *e.nodes
	ne.srv = srv
	fn := ne.connect(name, tok, true, card(proto.NodePlugin{Name: toolName, SHA256: toolSHA, ManifestSHA256: plugin.ManifestHash([]byte(toolManifest(toolName, false)))}))
	select {
	case sc := <-l.conns:
		return sc, fn
	default:
		e.t.Fatal("the node's connection did not pass the stalling listener")
		return nil, nil
	}
}

// hubConn is the hub's connection for node.
func (e *toolEnv) hubConn(node string) *nodeConn {
	e.t.Helper()
	e.nodes.hub.mu.Lock()
	defer e.nodes.hub.mu.Unlock()
	nc := e.nodes.hub.nodes[node]
	if nc == nil {
		e.t.Fatalf("%s has no connection on the hub", node)
	}
	return nc
}

// TestPartialCallFrameEndsTheCall: a node that has read part of a call frame has seen the
// arguments near its front, so a send that fails after the write began ends the call there.
func TestPartialCallFrameEndsTheCall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		sendTimeout time.Duration
		end         func(sc *partialConn) // what ends the stalled write, besides the send timeout
	}{
		// The hub's send timeout closes the connection under the write.
		{name: "stalled past the send timeout", sendTimeout: 200 * time.Millisecond, end: func(*partialConn) {}},
		// The connection ends under the write, long before the timeout.
		{name: "cut off by the connection closing", sendTimeout: time.Minute, end: func(sc *partialConn) { _ = sc.Close() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newToolEnv(t)
			e.nodes.hub.SendTimeout = tc.sendTimeout // set before any node connects
			a, _ := partialNode(e, "node-a")
			b := e.node("node-b", toolSHA, toolName)
			m, err := e.gw.manifestOf(store.Plugin{Name: toolName, ManifestJSON: toolManifest(toolName, false), SHA256: toolSHA})
			if err != nil {
				t.Fatal(err)
			}
			caller := mcpCaller{keyed: true, key: store.Key{ID: toolKeyID, Label: "ol01"}}
			a.arm()
			res := make(chan *mcp.CallToolResult, 1)
			go func() {
				res <- e.gw.forwardToolCall(t.Context(), caller, m, json.RawMessage(goodArgs), []string{"node-a", "node-b"}, e.clock.Now())
			}()
			select {
			case <-a.stalled:
			case <-time.After(5 * time.Second):
				t.Fatal("the call frame to node-a was not cut short within 5 s")
			}
			tc.end(a)
			select {
			case r := <-res:
				if !r.IsError {
					t.Fatalf("answer %+v, want the tool-unavailable error", r)
				}
			case f := <-b.calls:
				t.Fatalf("node-b got call %d after node-a read part of its frame", f.ID)
			case <-time.After(5 * time.Second):
				t.Fatal("forwardToolCall did not return within 5 s")
			}
			select {
			case f := <-b.calls:
				t.Fatalf("node-b got call %d after node-a read part of its frame", f.ID)
			default:
			}
			if rows := e.toolCallRows(); len(rows) != 1 {
				t.Fatalf("ledger %+v, want one row", rows)
			}
			e.wantLastRow("node-a", store.ToolNodeError)
		})
	}
}

// TestDecodeErrorDuringCallEndsTheCall: the node sends a frame the gateway cannot decode after a
// call passed add and before it reads ended. The reader has finished, and the socket may still be
// open, so a send that fails then may have reached the node, and the call ends there.
func TestDecodeErrorDuringCallEndsTheCall(t *testing.T) {
	t.Parallel()
	e := newToolEnv(t)
	var hook atomic.Pointer[func()]
	fc := e.nodes.clock
	e.nodes.hub.After = func(d time.Duration) <-chan time.Time { // set before any node connects
		if f := hook.Swap(nil); f != nil {
			(*f)() // Call sets its deadline between add and ended
		}
		return fc.After(d)
	}
	a, an := partialNode(e, "node-a")
	b := e.node("node-b", toolSHA, toolName)
	nc := e.hubConn("node-a")
	m, err := e.gw.manifestOf(store.Plugin{Name: toolName, ManifestJSON: toolManifest(toolName, false), SHA256: toolSHA})
	if err != nil {
		t.Fatal(err)
	}
	release := a.holdClose(t)
	a.arm()
	inject := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := an.ws.Write(ctx, websocket.MessageText, []byte("{not a frame")); err != nil {
			t.Errorf("sending the bad frame: %v", err)
			return
		}
		// The handler has run failAll (done) or begun closing the socket (closed), whichever
		// comes first in its order.
		select {
		case <-nc.done:
		case <-a.closed:
		case <-time.After(5 * time.Second):
			t.Error("the hub neither ended the connection nor began closing it within 5 s of the bad frame")
		}
	}
	hook.Store(&inject)
	caller := mcpCaller{keyed: true, key: store.Key{ID: toolKeyID, Label: "ol01"}}
	res := make(chan *mcp.CallToolResult, 1)
	go func() {
		res <- e.gw.forwardToolCall(t.Context(), caller, m, json.RawMessage(goodArgs), []string{"node-a", "node-b"}, e.clock.Now())
	}()
	select {
	case r := <-res:
		if !r.IsError {
			t.Fatalf("answer %+v, want the tool-unavailable error", r)
		}
	case f := <-b.calls:
		t.Fatalf("node-b got call %d after node-a's reader ended under the call", f.ID)
	case <-time.After(5 * time.Second):
		t.Fatal("forwardToolCall did not return within 5 s")
	}
	release()
	select {
	case f := <-b.calls:
		t.Fatalf("node-b got call %d after node-a's reader ended under the call", f.ID)
	default:
	}
	if rows := e.toolCallRows(); len(rows) != 1 {
		t.Fatalf("ledger %+v, want one row", rows)
	}
	e.wantLastRow("node-a", store.ToolNodeError)
}

// TestCallAfterCloseWithFailsOver pins ended's one branch: once closeWith has returned, a call
// frame sends no byte, though the reader has not yet finished, and the call answers ErrNodeOffline.
func TestCallAfterCloseWithFailsOver(t *testing.T) {
	t.Parallel()
	e := newToolEnv(t)
	// The reader stamps each frame it decodes with the hub's clock; the test holds it there, after
	// its websocket read has returned, so closing the socket does not wait on it.
	var hold atomic.Pointer[chan struct{}]
	entered, gate := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	t.Cleanup(release)
	fc := e.nodes.clock
	e.nodes.hub.now = func() time.Time { // set before any node connects
		if g := hold.Swap(nil); g != nil {
			close(entered)
			<-*g
		}
		return fc.Now()
	}
	an := e.node("node-a", toolSHA, toolName)
	b := e.node("node-b", toolSHA, toolName)
	nc := e.hubConn("node-a")
	m, err := e.gw.manifestOf(store.Plugin{Name: toolName, ManifestJSON: toolManifest(toolName, false), SHA256: toolSHA})
	if err != nil {
		t.Fatal(err)
	}
	hold.Store(&gate)
	an.send(proto.ToolFrame{T: "pong"})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("node-a's reader did not reach the hub's clock within 5 s of its frame")
	}
	nc.closeWith("closed by the test")
	nc.mu.Lock()
	readerDone := nc.closed
	nc.mu.Unlock()
	if readerDone {
		t.Fatal("the reader finished while its reads were held")
	}
	caller := mcpCaller{keyed: true, key: store.Key{ID: toolKeyID, Label: "ol01"}}
	res := make(chan *mcp.CallToolResult, 1)
	go func() {
		res <- e.gw.forwardToolCall(t.Context(), caller, m, json.RawMessage(goodArgs), []string{"node-a", "node-b"}, e.clock.Now())
	}()
	f := b.nextCall()
	b.send(proto.ToolFrame{T: "result", ID: f.ID, Text: "from node-b"})
	select {
	case r := <-res:
		if text, ok := r.Content[0].(*mcp.TextContent); !ok || text.Text != "from node-b" || r.IsError {
			t.Fatalf("answer %+v, want node-b's text", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("forwardToolCall did not return within 5 s")
	}
	rows := e.toolCallRows()
	if len(rows) != 1 || rows[0].Node != "node-b" || rows[0].Status != store.ToolOK {
		t.Fatalf("ledger %+v, want one ok row naming node-b", rows)
	}
}

// TestCallOnClosedConnectionIsOffline: a call frame that starts after the hub has closed the
// connection sends no byte, so the call answers ErrNodeOffline and can fail over.
func TestCallOnClosedConnectionIsOffline(t *testing.T) {
	t.Parallel()
	e := newNodeEnv(t, newFakeClock(), noHeartbeat)
	e.connect("node-a", e.addNode("node-a"), true, card(weather))
	e.hub.mu.Lock()
	nc := e.hub.nodes["node-a"]
	e.hub.mu.Unlock()
	nc.closeWith("closed by the test")
	if _, _, err := e.hub.Call(t.Context(), "node-a", testCall("call-closed")); !errors.Is(err, ErrNodeOffline) {
		t.Fatalf("a call after the hub closed the connection: %v, want ErrNodeOffline", err)
	}
}
