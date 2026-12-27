package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// wsPair opens one websocket over a loopback test server and returns the server's side, wrapped
// as a hub holds it, and the peer's side. Both close when the test ends.
func wsPair(t *testing.T) (*wsConn, *websocket.Conn) {
	t.Helper()
	server := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		server <- ws
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	peer, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.CloseNow() })
	var ws *websocket.Conn
	select {
	case ws = <-server:
	case <-ctx.Done():
		t.Fatal("the test server accepted no websocket within 5 s")
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return newWSConn(ws, "node", "node test-node", 2<<20), peer
}

// peerText stands for anything a peer can put in an error: a close reason or bytes in a frame.
const peerText = "peer-secret-text"

func TestWSConnCloseOnce(t *testing.T) {
	t.Parallel()
	c, peer := wsPair(t)
	if c.ended() {
		t.Fatal("ended before any close")
	}
	c.closeWith("first reason")
	c.closeWith("second reason")
	if !c.ended() {
		t.Fatal("not ended after closeWith returned")
	}
	if got := c.closeReason(io.EOF); got != "first reason" {
		t.Fatalf("close reason %q, want the first close's", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, _, err := peer.Read(ctx); err == nil {
		t.Fatal("the peer read a message from a closed connection")
	}
}

func TestWSConnCloseReason(t *testing.T) {
	t.Parallel()
	c := &wsConn{peer: "agent", limit: 4 << 20}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"close frame", websocket.CloseError{Code: websocket.StatusNormalClosure, Reason: peerText},
			"the agent closed it with status StatusNormalClosure"},
		{"wrapped close frame", fmt.Errorf("read: %w", websocket.CloseError{Code: websocket.StatusGoingAway, Reason: peerText}),
			"the agent closed it with status StatusGoingAway"},
		{"end of stream", fmt.Errorf("%s: %w", peerText, io.EOF), "the connection ended without a close frame"},
		{"short stream", io.ErrUnexpectedEOF, "the connection ended without a close frame"},
		{"frame too big", fmt.Errorf("%s: %w", peerText, websocket.ErrMessageTooBig), "the agent sent a frame over the 4 MiB limit"},
		{"bad JSON", &json.SyntaxError{}, "the agent sent a frame the gateway cannot read"},
		{"wrong JSON type", &json.UnmarshalTypeError{Value: peerText}, "the agent sent a frame the gateway cannot read"},
		{"reader ended", nil, "the reader ended"},
		{"other", errors.New(peerText), "reading from the agent failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := c.closeReason(tc.err)
			if got != tc.want {
				t.Fatalf("closeReason(%v) = %q, want %q", tc.err, got, tc.want)
			}
			if strings.Contains(got, peerText) {
				t.Fatalf("closeReason(%v) = %q holds the peer's text", tc.err, got)
			}
		})
	}
}

func TestWSConnSendAfterClose(t *testing.T) {
	t.Parallel()
	c, _ := wsPair(t)
	c.closeWith("closed by the test")
	wrote := false
	err := c.send(t.Context(), time.Second, "ping", func(ctx context.Context) error {
		wrote = true
		return c.ws.Write(ctx, websocket.MessageText, []byte(`{"t":"ping"}`))
	})
	if err == nil || !wrote {
		t.Fatalf("send after close: wrote %v, err %v; want the write tried and failed", wrote, err)
	}
	if got := c.closeReason(nil); got != "closed by the test" {
		t.Fatalf("close reason %q after a failed send, want the first close's", got)
	}
}

func TestWSConnSendFailureCloses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want string // close reason; "" leaves the connection open
	}{
		{"timeout", context.DeadlineExceeded, "a ping frame took longer than the 1s send timeout"},
		{"write error", errors.New(peerText), "sending a ping frame failed"},
		{"encode error", &json.UnsupportedValueError{Str: peerText}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := wsPair(t)
			err := c.send(t.Context(), time.Second, "ping", func(context.Context) error { return tc.err })
			if !errors.Is(err, tc.err) {
				t.Fatalf("send returned %v, want %v", err, tc.err)
			}
			if c.ended() != (tc.want != "") {
				t.Fatalf("ended %v after a send that failed with %v", c.ended(), tc.err)
			}
			if tc.want != "" {
				if got := c.closeReason(nil); got != tc.want {
					t.Fatalf("close reason %q, want %q", got, tc.want)
				}
			}
		})
	}
}

// TestWSConnSendTimeoutReasonBeforeClose: a write that outlasts the send timeout has its reason
// recorded before the socket closes. The reader wakes when the socket closes and writes the close
// line straight away, so a reason recorded after the close loses to "reading from the peer
// failed".
func TestWSConnSendTimeoutReasonBeforeClose(t *testing.T) {
	t.Parallel()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var c atomic.Pointer[wsConn]
	atClose := make(chan string, 1)
	sl := &stallListener{Listener: l, closing: func() {
		if cur := c.Load(); cur != nil {
			atClose <- cur.closeReason(nil)
		}
	}}
	accepted := make(chan *wsConn, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- newWSConn(ws, "agent", "box test-stall", 2<<20)
		<-r.Context().Done()
	}))
	_ = srv.Listener.Close()
	srv.Listener = sl
	srv.Start()
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	peer, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.CloseNow() })
	select {
	case ac := <-accepted:
		c.Store(ac)
		t.Cleanup(func() { _ = ac.ws.CloseNow() })
	case <-ctx.Done():
		t.Fatal("the test server accepted no websocket within 5 s")
	}
	ac := c.Load()
	sl.stalled.Store(true)
	err = ac.send(t.Context(), 50*time.Millisecond, "ping", func(ctx context.Context) error {
		return ac.ws.Write(ctx, websocket.MessageText, []byte(`{"t":"ping"}`))
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("send on a stalled socket returned %v, want a deadline error", err)
	}
	const want = "a ping frame took longer than the 50ms send timeout"
	select {
	case got := <-atClose:
		if got != want {
			t.Fatalf("close reason %q as the socket closed, want %q", got, want)
		}
	case <-ctx.Done():
		t.Fatal("the socket did not close within 5 s")
	}
}

// beatRun starts c's heartbeat on fc and returns a channel closed when it returns, and the pings
// it sent.
func beatRun(c *wsConn, fc *fakeClock, recheck func() string) (stopped <-chan struct{}, pings <-chan struct{}) {
	end, ping := make(chan struct{}), make(chan struct{}, 16)
	go func() {
		defer close(end)
		c.heartbeat(pulse{every: 15 * time.Second, offline: 45 * time.Second, now: fc.Now, after: fc.After}, recheck,
			func() error { ping <- struct{}{}; return nil })
	}()
	return end, ping
}

func TestWSConnHeartbeatDropsSilentPeer(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	c, _ := wsPair(t)
	c.touch(fc.Now())
	stopped, pings := beatRun(c, fc, func() string { return "" })
	for i := 1; i <= 3; i++ {
		waitFor(t, "heartbeat timer", func() bool { return fc.Pending() == 1 })
		fc.Advance(15 * time.Second)
		if i < 3 {
			select {
			case <-pings:
			case <-time.After(5 * time.Second):
				t.Fatalf("no ping %d within 5 s of its interval", i)
			}
		}
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("heartbeat still running 45 s after the peer's last frame")
	}
	if got := c.closeReason(nil); got != "no heartbeat: no frame from the node for 45s" {
		t.Fatalf("close reason %q", got)
	}
}

func TestWSConnHeartbeatKeepsLivePeer(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	c, _ := wsPair(t)
	c.touch(fc.Now())
	stopped, pings := beatRun(c, fc, func() string { return "" })
	for i := 1; i <= 4; i++ {
		waitFor(t, "heartbeat timer", func() bool { return fc.Pending() == 1 })
		fc.Advance(15 * time.Second)
		select {
		case <-pings:
		case <-time.After(5 * time.Second):
			t.Fatalf("no ping %d within 5 s of its interval", i)
		}
		c.touch(fc.Now()) // the peer's pong
	}
	if c.ended() {
		t.Fatalf("a peer that answers was closed: %s", c.closeReason(nil))
	}
	close(c.done)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("heartbeat still running after the connection ended")
	}
}

func TestWSConnHeartbeatRecheck(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	c, _ := wsPair(t)
	c.touch(fc.Now())
	stopped, pings := beatRun(c, fc, func() string { return "the node was disabled" })
	waitFor(t, "heartbeat timer", func() bool { return fc.Pending() == 1 })
	fc.Advance(15 * time.Second)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("heartbeat still running after the recheck refused the connection")
	}
	select {
	case <-pings:
		t.Fatal("pinged a connection the recheck refused")
	default:
	}
	if got := c.closeReason(nil); got != "the node was disabled" {
		t.Fatalf("close reason %q", got)
	}
}
