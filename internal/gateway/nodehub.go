package gateway

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// Errors Call returns when the node did not run the call to an end. ErrNodeOffline means the call
// frame was never written, so the node saw nothing; ErrNodeLost means the write of the frame began
// and the connection ended before a result, so the node may have read the arguments and run the
// call. ErrNodeFailed covers every code but busy and timeout, unknown_plugin and hash_mismatch
// among them: the node received the arguments.
var (
	ErrNodeOffline = errors.New("node offline")
	ErrNodeLost    = errors.New("node connection ended with the call sent")
	ErrNodeBusy    = errors.New("node busy")
	ErrNodeTimeout = errors.New("node timed out")
	ErrNodeFailed  = errors.New("node failed the call")
)

const (
	// nodeReadLimit holds the largest result frame: json.Marshal writes <, >, &, control
	// characters, U+2028 and U+2029 as 6-byte escapes, so a 262144-byte result, the manifest
	// ceiling, can take 1,572,864 bytes before the frame's other fields.
	nodeReadLimit = 2 << 20
	maxNodeCalls  = 64 // the most concurrent calls a hello card may report; more is held to this
)

// NodeHub holds the connected Execution Nodes, the plugins each one reports, and the calls in
// flight on each connection. It follows Hub: one connection per node, a later connection on the
// same token replacing the earlier one, and a heartbeat that also re-reads the node's row.
type NodeHub struct {
	PingEvery    time.Duration // heartbeat interval; 0 turns the heartbeat off
	OfflineAfter time.Duration // silence after which a node is offline and its connection closes
	SendTimeout  time.Duration // deadline for each frame written to a node
	Grace        time.Duration // how long past a call's timeout the hub waits for its result
	// After fires after d on the hub's clock. It drives the hello wait, the heartbeat and each
	// call's deadline, so tests can pair it with the now func passed to NewNodeHub.
	After func(d time.Duration) <-chan time.Time

	st     *store.Store
	now    func() time.Time
	key    ed25519.PrivateKey
	kid    string
	domain string
	logf   func(format string, args ...any) // the hub's lines on node connections; log.Printf outside tests
	nextID atomic.Uint64

	mu     sync.Mutex
	nodes  map[string]*nodeConn   // each node's current connection, from its welcome until it ends
	conns  map[*nodeConn]struct{} // every accepted connection, before and after hello
	closed bool
	wg     sync.WaitGroup // ServeNode handlers and heartbeats
}

// NewNodeHub returns a node hub with the production limits that signs receipts with key for the
// gateway at domain. now is the clock for receipts and the heartbeat.
func NewNodeHub(st *store.Store, now func() time.Time, key ed25519.PrivateKey, domain string) *NodeHub {
	if now == nil {
		now = time.Now
	}
	h := &NodeHub{PingEvery: 15 * time.Second, OfflineAfter: 45 * time.Second, SendTimeout: 10 * time.Second,
		Grace: 2 * time.Second, After: time.After, st: st, now: now, key: key, domain: domain, logf: log.Printf,
		nodes: map[string]*nodeConn{}, conns: map[*nodeConn]struct{}{}}
	h.kid = proto.GatewayKeyID(h.PublicKey())
	return h
}

// PublicKey is the key nodes and third parties verify receipts with.
func (h *NodeHub) PublicKey() ed25519.PublicKey {
	pub, _ := h.key.Public().(ed25519.PublicKey)
	return pub
}

// Close closes every node connection and waits until each ServeNode and heartbeat has returned.
// Calls in flight end with ErrNodeLost; nodes that connect afterwards get 503. It is the
// gateway's shutdown hook, and safe to call more than once.
func (h *NodeHub) Close() {
	h.mu.Lock()
	h.closed = true
	conns := make([]*nodeConn, 0, len(h.conns))
	for nc := range h.conns {
		conns = append(conns, nc)
	}
	h.mu.Unlock()
	for _, nc := range conns {
		nc.closeWith("the gateway is shutting down")
	}
	h.wg.Wait()
}

// Hosting returns the online nodes whose latest hello lists want, sorted: the plugin's name, its
// module hash and its manifest hash, all three equal.
func (h *NodeHub) Hosting(want proto.NodePlugin) []string {
	h.mu.Lock()
	conns := make([]*nodeConn, 0, len(h.nodes))
	for _, nc := range h.nodes {
		conns = append(conns, nc)
	}
	h.mu.Unlock()
	out := []string{}
	for _, nc := range conns {
		if nc.hosts(want) {
			out = append(out, nc.name)
		}
	}
	slices.Sort(out)
	return out
}

// nodeResult is a result frame and whether its message was valid UTF-8. The JSON decoder turns
// invalid bytes into U+FFFD, so the check runs on the message as it arrived.
type nodeResult struct {
	f      proto.ToolFrame
	utf8OK bool
}

// nodeConn is one node's websocket.
type nodeConn struct {
	name        string
	tokenHash   string // the node token it authenticated with
	ws          *websocket.Conn
	codec       *proto.ToolCodec
	done        chan struct{} // closed when the connection has ended
	pongPending atomic.Bool

	mu      sync.Mutex
	card    *proto.NodeCard
	calls   map[uint64]chan nodeResult // calls in flight by frame id; each channel holds one result
	closed  bool
	shut    bool // the hub's CloseNow has returned, so no later write reaches the node
	seen    time.Time
	why     string // why the hub closed the connection, for the close line
	dropped int    // results for calls that had ended, logged once when the connection closes
}

func (nc *nodeConn) closeWith(why string) {
	nc.mu.Lock()
	if nc.why == "" {
		nc.why = why
	}
	nc.mu.Unlock()
	nc.shutNow()
}

// shutNow closes the socket and then records that it is closed.
func (nc *nodeConn) shutNow() {
	_ = nc.ws.CloseNow()
	nc.mu.Lock()
	nc.shut = true
	nc.mu.Unlock()
}

// ended reports whether the hub's CloseNow had returned, so a write that starts now sends no
// byte. A finished reader alone does not count: the socket can still be open, so ServeNode closes
// it first.
func (nc *nodeConn) ended() bool {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return nc.shut
}

// closeReason is why the connection ended: the reason the hub closed it with, or else what ended
// the reader. It names no frame content.
func (nc *nodeConn) closeReason(err error) string {
	nc.mu.Lock()
	why := nc.why
	nc.mu.Unlock()
	if why != "" {
		return why
	}
	var ce websocket.CloseError
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.As(err, &ce):
		return fmt.Sprintf("the node closed it with status %v", ce.Code)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection ended without a close frame"
	case errors.Is(err, websocket.ErrMessageTooBig):
		return fmt.Sprintf("the node sent a frame over the %d MiB limit", nodeReadLimit>>20)
	case errors.As(err, &se), errors.As(err, &te):
		return "the node sent a frame the gateway cannot read"
	case err == nil:
		return "the reader ended"
	}
	return "reading from the node failed"
}

func (nc *nodeConn) touch(t time.Time) {
	nc.mu.Lock()
	nc.seen = t
	nc.mu.Unlock()
}

func (nc *nodeConn) lastSeen() time.Time {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return nc.seen
}

// setCard keeps c's plugins whose name, module hash and manifest hash a manifest could carry, and
// holds MaxCalls to 0 through maxNodeCalls.
func (nc *nodeConn) setCard(c *proto.NodeCard) {
	card := *c
	card.Plugins = nil
	for _, p := range c.Plugins {
		if plugin.ValidName(p.Name) && plugin.ValidSHA256(p.SHA256) && plugin.ValidSHA256(p.ManifestSHA256) {
			card.Plugins = append(card.Plugins, p)
		}
	}
	card.MaxCalls = min(max(card.MaxCalls, 0), maxNodeCalls)
	nc.mu.Lock()
	nc.card = &card
	nc.mu.Unlock()
}

func (nc *nodeConn) hosts(want proto.NodePlugin) bool {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return nc.card != nil && slices.Contains(nc.card.Plugins, want)
}

// add registers a call in flight; false when the connection has ended.
func (nc *nodeConn) add(id uint64) (chan nodeResult, bool) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	if nc.closed {
		return nil, false
	}
	ch := make(chan nodeResult, 1)
	nc.calls[id] = ch
	return ch, true
}

func (nc *nodeConn) remove(id uint64) {
	nc.mu.Lock()
	delete(nc.calls, id)
	nc.mu.Unlock()
}

// route hands r to the call waiting for it. A result no call waits for (the call ended, or the id
// was never one of this connection's) is counted, for one line at close.
func (nc *nodeConn) route(r nodeResult) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	ch := nc.calls[r.f.ID]
	if ch == nil {
		nc.dropped++
		return
	}
	delete(nc.calls, r.f.ID)
	ch <- r // the channel holds one, and the id is gone from the map, so nothing else sends on it
}

// droppedCount is how many results reached no call.
func (nc *nodeConn) droppedCount() int {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return nc.dropped
}

// failAll ends every call in flight on the connection and refuses new ones.
func (nc *nodeConn) failAll() {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	for _, ch := range nc.calls {
		close(ch)
	}
	nc.calls, nc.closed = map[uint64]chan nodeResult{}, true
}

// send writes one frame with its own deadline, as Hub.send does, and closes the connection when
// the write fails.
func (h *NodeHub) send(ctx context.Context, nc *nodeConn, f proto.ToolFrame) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.SendTimeout)
	defer cancel()
	err := nc.codec.Send(ctx, f)
	switch {
	case err == nil, errors.Is(err, net.ErrClosed):
	case errors.Is(err, context.DeadlineExceeded):
		nc.closeWith(fmt.Sprintf("a %s frame took longer than the %v send timeout", f.T, h.SendTimeout))
	default:
		nc.closeWith(fmt.Sprintf("sending a %s frame failed", f.T))
	}
	return err
}

// ServeNode accepts an Execution Node's websocket at /exec/connect. The node authenticates with
// "Authorization: Bearer <node token>" and sends hello with its card within 10 s; the hub answers
// welcome with the node's name and the gateway's public key. The handler returns when the
// connection ends.
func (h *NodeHub) ServeNode(w http.ResponseWriter, r *http.Request) {
	token, ok := bearer(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "node token required")
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	node, err := h.st.ExecNodeByTokenHash(ctx, hashSecret(token))
	if errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "unknown node token")
		return
	}
	if err != nil {
		h.logf("node connect: looking up the token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if node.Disabled {
		writeError(w, http.StatusForbidden, "node disabled")
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "gateway shutting down")
		return
	}
	h.wg.Add(1)
	h.mu.Unlock()
	defer h.wg.Done()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has written the response
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(nodeReadLimit)
	nc := &nodeConn{name: node.Name, tokenHash: node.TokenHash, ws: ws, codec: proto.NewToolCodec(ws),
		done: make(chan struct{}), calls: map[uint64]chan nodeResult{}}
	h.mu.Lock()
	if h.closed { // Close ran between the check above and here
		h.mu.Unlock()
		return
	}
	h.conns[nc] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.conns, nc)
		h.mu.Unlock()
	}()

	hello, ok := h.awaitHello(ctx, nc)
	if !ok {
		_ = ws.Close(websocket.StatusPolicyViolation, "expected hello with a node card")
		return
	}
	nc.setCard(hello.Node)
	if h.send(ctx, nc, proto.ToolFrame{T: "welcome", Name: node.Name, Key: h.PublicKey()}) != nil {
		return
	}
	connected := h.now()
	nc.touch(connected)
	h.mu.Lock()
	old := h.nodes[node.Name]
	h.nodes[node.Name] = nc
	h.mu.Unlock()
	if old != nil { // the node reconnected, or a second node runs on the token; the old reader cleans up
		old.closeWith("replaced by a new connection on the same node token")
	}
	h.logf("node %s: online", node.Name)
	if h.PingEvery > 0 {
		h.wg.Add(1) // this handler's own count is held, so Close cannot be past Wait
		go func() {
			defer h.wg.Done()
			h.heartbeat(context.WithoutCancel(ctx), nc)
		}()
	}

	readErr := h.read(ctx, nc)

	h.mu.Lock()
	if h.nodes[node.Name] == nc {
		delete(h.nodes, node.Name)
	}
	h.mu.Unlock()
	// The socket closes before failAll, so a call that add let through either reads ended as
	// true and sends no byte, or sends on a socket the hub had not closed and counts as begun.
	nc.shutNow()
	nc.failAll() // after the node shows offline, so a caller who sees ErrNodeLost sees it offline
	close(nc.done)
	if n := nc.droppedCount(); n > 0 {
		h.logf("node %s: dropped %d results for calls that had ended", node.Name, n)
	}
	h.logf("node %s: connection closed after %v: %s", node.Name, h.now().Sub(connected).Round(time.Second), nc.closeReason(readErr))
}

// awaitHello reads the node's first frame, which must be hello with a card, within helloTimeout on
// the hub's clock.
func (h *NodeHub) awaitHello(ctx context.Context, nc *nodeConn) (proto.ToolFrame, bool) {
	hctx, hcancel := context.WithCancel(ctx)
	defer hcancel()
	timer := h.After(helloTimeout)
	go func() {
		select {
		case <-timer:
			hcancel()
		case <-hctx.Done():
		}
	}()
	hello, err := nc.codec.Recv(hctx)
	return hello, err == nil && hello.T == "hello" && hello.Node != nil
}

// read routes the node's frames until the connection ends, and returns the error that ended it.
// It is the connection's only reader. It reads each message whole, so a result's UTF-8 check sees
// the bytes the node sent.
func (h *NodeHub) read(ctx context.Context, nc *nodeConn) error {
	for {
		_, b, err := nc.ws.Read(ctx)
		if err != nil {
			return err
		}
		f, err := proto.DecodeToolFrame(b)
		if err != nil {
			return err
		}
		nc.touch(h.now())
		switch f.T {
		case "result":
			nc.route(nodeResult{f: f, utf8OK: utf8.Valid(b)})
		case "ping":
			if nc.pongPending.CompareAndSwap(false, true) {
				go func() {
					_ = h.send(ctx, nc, proto.ToolFrame{T: "pong"}) // a failed write closes the websocket, which ends read
					nc.pongPending.Store(false)
				}()
			}
		case "hello": // a later hello replaces the card
			if f.Node != nil {
				nc.setCard(f.Node)
			}
		}
	}
}

// heartbeat is Hub.heartbeat for nodes: it pings every PingEvery, closes the connection once
// nothing has arrived for OfflineAfter, and closes it when the node's row is gone, disabled or
// holds another token.
func (h *NodeHub) heartbeat(ctx context.Context, nc *nodeConn) {
	lastPing := h.now()
	for {
		wait := h.PingEvery
		if left := nc.lastSeen().Add(h.OfflineAfter).Sub(h.now()); left < wait {
			wait = left
		}
		select {
		case <-nc.done:
			return
		case <-h.After(wait):
		}
		now := h.now()
		if now.Sub(nc.lastSeen()) >= h.OfflineAfter {
			nc.closeWith(fmt.Sprintf("no heartbeat: no frame from the node for %v", h.OfflineAfter))
			return
		}
		if now.Sub(lastPing) < h.PingEvery {
			continue
		}
		lastPing = now
		if n, err := h.st.GetExecNode(ctx, nc.name); errors.Is(err, store.ErrNoRows) || err == nil && (n.Disabled || n.TokenHash != nc.tokenHash) {
			nc.closeWith("the node was disabled, deleted or given another token")
			return
		}
		if h.send(ctx, nc, proto.ToolFrame{T: "ping"}) != nil { // send has closed the connection
			return
		}
	}
}

// NodeCall is one tool call for a node. ID is the tool call's id, which the receipt carries;
// KeyLabel is the caller's key label. Args must be JSON.
type NodeCall struct {
	ID, Tool, KeyLabel string
	SHA256             string // the plugin's approved module hash, which the frame and the receipt carry
	ManifestSHA256     string // the approved manifest hash (plugin.ManifestHash), which the frame and the receipt carry
	Args               json.RawMessage
	Timeout            time.Duration // the plugin's timeout; the hub waits Grace longer
	MaxResultBytes     int
}

// Call signs a receipt for c, sends it to node with the arguments, and waits for the result until
// c.Timeout plus Grace. It returns the result's text and whether the tool reported an error, or
// one of the errors above, ctx's error, or an error for arguments that are not JSON, which reach
// no node.
func (h *NodeHub) Call(ctx context.Context, node string, c NodeCall) (text string, isError bool, err error) {
	switch {
	case c.Timeout <= 0:
		return "", false, errors.New("node call: the timeout must be above 0")
	case c.MaxResultBytes < 1:
		return "", false, errors.New("node call: the result limit must be 1 byte or more")
	case !plugin.ValidSHA256(c.SHA256) || !plugin.ValidSHA256(c.ManifestSHA256):
		return "", false, errors.New("node call: the module and manifest hashes must be 64 lower-case hex characters")
	}
	args, err := wireArgs(c.Args)
	if err != nil {
		return "", false, err
	}
	h.mu.Lock()
	nc := h.nodes[node]
	h.mu.Unlock()
	if nc == nil {
		return "", false, ErrNodeOffline
	}
	sum := sha256.Sum256(args)
	body, sig, err := proto.SignReceipt(h.key, proto.Receipt{V: proto.ReceiptVersion, Gateway: h.domain, KeyID: h.kid, Call: c.ID,
		Node: node, Tool: c.Tool, PluginSHA256: c.SHA256, ManifestSHA256: c.ManifestSHA256, Label: c.KeyLabel, TS: h.now().Unix(), ArgsSHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		return "", false, err
	}
	id := h.nextID.Add(1)
	ch, ok := nc.add(id)
	if !ok {
		return "", false, ErrNodeOffline
	}
	deadline := h.After(c.Timeout + h.Grace) // set before the node can see the call
	// The websocket does not say how much of a failed write went out, and the arguments sit near
	// the frame's front. A send that fails on a connection that had not ended may have reached the
	// node, so it counts as begun: the call goes to no other node.
	ended := nc.ended()
	if h.send(ctx, nc, proto.ToolFrame{T: "call", ID: id, Tool: c.Tool, SHA256: c.SHA256, ManifestSHA256: c.ManifestSHA256,
		Args: args, Receipt: body, Sig: sig}) != nil {
		nc.remove(id)
		if ended {
			return "", false, ErrNodeOffline
		}
		return "", false, ErrNodeLost
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return "", false, ErrNodeLost
		}
		return h.outcome(nc.name, id, c, r)
	case <-deadline:
		nc.remove(id)
		h.logf("node %s: call %d (%s) had no result within %v", nc.name, id, c.Tool, c.Timeout+h.Grace)
		return "", false, ErrNodeTimeout
	case <-ctx.Done():
		nc.remove(id)
		return "", false, ctx.Err()
	}
}

// wireArgs returns the bytes a call frame carries for args: compact, with <, > and & escaped as
// json.Marshal writes a json.RawMessage. The receipt hashes these bytes, so the hash matches the
// Args the node decodes. Empty or null arguments are {}, as plugin.Manifest.CheckArgs counts them.
func wireArgs(args json.RawMessage) (json.RawMessage, error) {
	if t := bytes.TrimSpace(args); len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return json.RawMessage(`{}`), nil
	}
	var compact, escaped bytes.Buffer
	if err := json.Compact(&compact, args); err != nil {
		return nil, fmt.Errorf("node call: the arguments are not JSON: %w", err)
	}
	json.HTMLEscape(&escaped, compact.Bytes())
	return escaped.Bytes(), nil
}

// outcome maps a node's result to Call's return values. Its log lines carry the node, the call's
// frame id and tool, and a reason; a code the hub does not know is named as unknown.
func (h *NodeHub) outcome(node string, id uint64, c NodeCall, r nodeResult) (string, bool, error) {
	switch r.f.Err {
	case "":
	case proto.ToolErrBusy:
		h.logf("node %s: call %d (%s) refused: busy", node, id, c.Tool)
		return "", false, ErrNodeBusy
	case proto.ToolErrTimeout:
		h.logf("node %s: call %d (%s) timed out on the node", node, id, c.Tool)
		return "", false, ErrNodeTimeout
	case proto.ToolErrUnknown, proto.ToolErrHash, proto.ToolErrReceipt, proto.ToolErrSandbox, proto.ToolErrTooLarge:
		h.logf("node %s: call %d (%s) failed: %s", node, id, c.Tool, r.f.Err)
		return "", false, ErrNodeFailed
	default:
		h.logf("node %s: call %d (%s) failed with a code the gateway does not know", node, id, c.Tool)
		return "", false, ErrNodeFailed
	}
	if !r.utf8OK {
		h.logf("node %s: call %d (%s) failed: the result is not UTF-8", node, id, c.Tool)
		return "", false, ErrNodeFailed
	}
	if !plugin.SafeText(r.f.Text) {
		h.logf("node %s: call %d (%s) failed: the result holds a refused character", node, id, c.Tool)
		return "", false, ErrNodeFailed
	}
	if len(r.f.Text) > c.MaxResultBytes {
		h.logf("node %s: call %d (%s) failed: the result's %d bytes pass the %d-byte limit", node, id, c.Tool, len(r.f.Text), c.MaxResultBytes)
		return "", false, ErrNodeFailed
	}
	return r.f.Text, r.f.IsError, nil
}

// gatewayKey answers GET /api/gateway-key: the key nodes and third parties verify receipts with.
func (g *Gateway) gatewayKey(w http.ResponseWriter, _ *http.Request) {
	if g.nodes == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	pub := g.nodes.PublicKey()
	writeJSON(w, http.StatusOK, map[string]string{"alg": "ed25519", "key_id": proto.GatewayKeyID(pub),
		"public_key": base64.StdEncoding.EncodeToString(pub)})
}

// serveNode passes /exec/connect to the node hub, or answers 404 when the gateway has none.
func (g *Gateway) serveNode(w http.ResponseWriter, r *http.Request) {
	if g.nodes == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g.nodes.ServeNode(w, r)
}

// SetNodes gives the gateway its node hub, which serves /exec/connect and GET /api/gateway-key.
// Nil leaves the gateway with the directory tools alone. Call it before the gateway serves.
func (g *Gateway) SetNodes(h *NodeHub) { g.nodes = h }
