package gateway

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// partialConn is the gateway's side of one node connection. Once armed, it passes all but the last
// byte of the next write to the node and then holds that write until the connection closes, as a
// node does that reads len(frame)-1 bytes and stops reading.
type partialConn struct {
	net.Conn
	mu        sync.Mutex
	armed     bool
	stalled   chan struct{} // closed once a write has been cut short
	closed    chan struct{} // closed by Close
	closeOnce sync.Once
}

func (c *partialConn) arm() {
	c.mu.Lock()
	c.armed = true
	c.mu.Unlock()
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
// test can stall, and returns that connection.
func partialNode(e *toolEnv, name string) *partialConn {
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
	ne.connect(name, tok, true, card(proto.NodePlugin{Name: toolName, SHA256: toolSHA}))
	select {
	case sc := <-l.conns:
		return sc
	default:
		e.t.Fatal("the node's connection did not pass the stalling listener")
		return nil
	}
}

// TestPartialCallFrameEndsTheCall keeps the Mythos review's M2: a node that has read part of a
// call frame has seen the arguments near its front, so a send that fails after the write began
// fails over to no other node, and the one ledger row names the node that stalled.
func TestPartialCallFrameEndsTheCall(t *testing.T) {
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
			a := partialNode(e, "node-a")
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

// TestCallOnClosedConnectionIsOffline: a call frame that starts after the hub has closed the
// connection sends no byte, so the call answers ErrNodeOffline and can fail over.
func TestCallOnClosedConnectionIsOffline(t *testing.T) {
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
