package execnode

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
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/sandbox"
)

// Env is what Run needs from its caller. Dir is the node's directory and Version its version;
// Out receives the node's lines. The other fields are seams with production defaults.
type Env struct {
	Dir, Version string
	Out          io.Writer
	// Now is the node's clock: receipts are checked against it, and the silence limit and the
	// recheck count on it. nil means time.Now.
	Now func() time.Time
	// After waits on Now's clock for the silence limit and the recheck; nil means time.After.
	After func(time.Duration) <-chan time.Time

	// Backoff is the wait before the attempt-th reconnection, counting from 0; nil means 1 s
	// doubling up to 60 s.
	Backoff func(attempt int) time.Duration
	// Silence is how long the connection may go without a frame before it counts as lost; 0
	// means 45 s.
	Silence time.Duration
	// Recheck is how often the node checks its files for a change; 0 means 5 s.
	Recheck time.Duration
	// Cache holds compiled modules; nil means a new one.
	Cache *sandbox.Cache

	// load loads one module; nil means sandbox.Load. Tests replace it.
	load func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error)
	// loadTimeout bounds each load; 0 means loadTimeout. Tests shorten it.
	loadTimeout time.Duration
	// pinHook, when set, runs inside pin at pinAfterStamp and pinAfterLoad. Tests use it to write
	// config.json at those points.
	pinHook func(point string)
}

// The points at which pin calls Env.pinHook.
const (
	pinAfterStamp = "after the stamp"
	pinAfterLoad  = "after the load"
)

const (
	defaultSilence  = 45 * time.Second
	defaultRecheck  = 5 * time.Second
	maxBackoff      = 60 * time.Second
	dialTimeout     = 15 * time.Second
	welcomeTimeout  = 10 * time.Second
	sendTimeout     = 10 * time.Second
	receiptSkew     = 120 * time.Second
	replayWindow    = 5 * time.Minute
	nodeReadLimit   = 1 << 20 // a call frame carries at most 16 384 bytes of arguments and a receipt
	connectPath     = "/exec/connect"
	userAgentPrefix = "ct-exec/"
)

// ErrFatal matches, under errors.Is, every error that ends Run because retrying cannot help until
// the operator acts.
var ErrFatal = errors.New("the node stopped until its operator acts")

// fatalError ends Run: retrying cannot help until the operator acts.
type fatalError struct{ msg string }

func (e *fatalError) Error() string { return e.msg }

func (e *fatalError) Is(target error) bool { return target == ErrFatal }

// Run connects to the gateway in the configuration, serves calls, and reconnects with backoff,
// until ctx ends or a fatal error. It returns nil when ctx ends. A fatal error is a welcome whose
// key differs from the pinned one, a node token the gateway does not know, and a configuration it
// cannot read.
func Run(ctx context.Context, env Env) error {
	if env.Out == nil {
		env.Out = io.Discard
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.After == nil {
		env.After = time.After
	}
	if env.Backoff == nil {
		env.Backoff = backoff
	}
	if env.Silence <= 0 {
		env.Silence = defaultSilence
	}
	if env.Recheck <= 0 {
		env.Recheck = defaultRecheck
	}
	if env.Cache == nil {
		env.Cache = sandbox.NewCache()
	}
	n := &node{env: env, cache: env.Cache, seen: map[string]int64{}}
	defer n.retireAll(ctx)
	if err := n.reload(ctx, true); err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		connected, err := n.session(ctx)
		if fe := (*fatalError)(nil); errors.As(err, &fe) {
			n.printf("stopped: %s", fe.msg)
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if connected {
			attempt = 0
		}
		d := env.Backoff(attempt)
		n.printf("connection lost: %v; dialling again in %v", err, d)
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

func backoff(attempt int) time.Duration {
	d := time.Second
	for range min(attempt, 6) {
		d *= 2
	}
	return min(d, maxBackoff)
}

// node is the state that lasts across connections.
type node struct {
	env   Env
	cache *sandbox.Cache

	mu       sync.Mutex
	cfg      Config
	stamp    string
	plugins  map[string]*held // the plugins calls may use, by name
	late     []string         // enabled plugins whose latest load ran past its deadline, sorted
	seen     map[string]int64 // receipt call ids accepted in the last replayWindow, with the Unix second of the node's clock
	swept    int64            // the Unix second of the latest sweep of seen
	retiring sync.WaitGroup

	reloadMu  sync.Mutex // one reload at a time
	receiptMu sync.Mutex
	outMu     sync.Mutex
	inflight  atomic.Int64
}

// held is one loaded plugin and its calls in flight. Once it leaves the node's set, through a
// reload or a disable, it closes after those calls have ended.
type held struct {
	loadedPlugin
	calls sync.WaitGroup
}

func (n *node) printf(format string, args ...any) {
	n.outMu.Lock()
	defer n.outMu.Unlock()
	_, _ = fmt.Fprintf(n.env.Out, format+"\n", args...)
}

func (n *node) userAgent() string { return userAgentPrefix + n.env.Version }

func (n *node) config() Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

// stampNow describes config.json, secrets.json and the plugin directory with each of its files by
// name, size and modification time. A change in any of them changes the stamp.
func (n *node) stampNow() string {
	var b strings.Builder
	add := func(name string, fi os.FileInfo, err error) {
		if err != nil {
			fmt.Fprintf(&b, "%s:-;", name)
			return
		}
		fmt.Fprintf(&b, "%s:%d:%d;", name, fi.Size(), fi.ModTime().UnixNano())
	}
	for _, f := range []string{configFile, secretsFile, pluginsDir} {
		fi, err := os.Stat(filepath.Join(n.env.Dir, f))
		add(f, fi, err)
	}
	entries, _ := os.ReadDir(filepath.Join(n.env.Dir, pluginsDir))
	for _, e := range entries {
		fi, err := e.Info()
		add(pluginsDir+"/"+e.Name(), fi, err)
	}
	return b.String()
}

// enrolledConfig reads config.json and refuses one with no server or token.
func (n *node) enrolledConfig() (Config, error) {
	cfg, err := LoadConfig(n.env.Dir)
	if errors.Is(err, fs.ErrNotExist) || err == nil && (cfg.Server == "" || cfg.Token == "") {
		err = errors.New("the node is not enrolled: run ct-exec enroll")
	}
	return cfg, err
}

// reload loads the configuration and the plugins again when the files changed, or always when
// force is set, and retires the plugins it replaces. A configuration it cannot read is an error
// on the first load only. It runs at start and on the recheck goroutine, never on the reader, since
// loading compiles modules.
func (n *node) reload(ctx context.Context, force bool) error {
	n.reloadMu.Lock()
	defer n.reloadMu.Unlock()
	stamp := n.stampNow()
	n.mu.Lock()
	same := stamp == n.stamp
	n.mu.Unlock()
	if same && !force {
		return nil
	}
	cfg, err := n.enrolledConfig()
	if err != nil {
		if force {
			return &fatalError{msg: "reading the configuration: " + err.Error()}
		}
		n.printf("reload: reading the configuration: %v; keeping the plugins loaded", err)
		n.mu.Lock()
		n.stamp = stamp
		n.mu.Unlock()
		return nil
	}
	secrets, err := LoadSecrets(n.env.Dir)
	if err != nil {
		n.printf("reload: reading the secrets: %v; plugins that need one are skipped", err)
		secrets = map[string]string{}
	}
	loaded, skipped := loadPlugins(ctx, n.env.Dir, cfg.Enabled, secrets, n.cache, n.userAgent(), n.loadOptions())
	set := map[string]*held{}
	var unused []*held
	names := make([]string, 0, len(loaded))
	n.mu.Lock()
	// config.json is read again under the lock, as follow reads it, so a disable written while the
	// modules loaded is not undone by this swap.
	if cur, err := n.enrolledConfig(); err == nil {
		cfg = cur
	}
	for _, l := range loaded {
		h := &held{loadedPlugin: l}
		if !slices.Contains(cfg.Enabled, l.Manifest.Name) {
			unused = append(unused, h)
			continue
		}
		set[l.Manifest.Name] = h
		names = append(names, l.Manifest.Name)
	}
	old := n.plugins
	n.plugins, n.cfg, n.stamp, n.late = set, cfg, stamp, lateNames(skipped)
	n.mu.Unlock()
	for _, h := range old {
		unused = append(unused, h)
	}
	n.retire(ctx, unused...)
	n.printf("plugins loaded: %d (%s)", len(names), strings.Join(names, ", "))
	for _, s := range skipped {
		n.printf("plugin %s skipped: %s", s.Name, s.Reason)
	}
	return nil
}

// lateNames are the names of the plugins in skipped whose load ran past its deadline.
func lateNames(skipped []skippedPlugin) []string {
	var names []string
	for _, s := range skipped {
		if s.Reason == ReasonLoadTimeout {
			names = append(names, s.Name)
		}
	}
	return names
}

// retryLate loads again the plugins whose latest load ran past its deadline, by then often from
// the cache the compile it gave up on filled, and adds each one that loads to the set. It reports
// whether the set changed. A changed file waits for reload, which loads every plugin.
func (n *node) retryLate(ctx context.Context) bool {
	n.reloadMu.Lock()
	defer n.reloadMu.Unlock()
	n.mu.Lock()
	var names []string
	for _, name := range n.late {
		if slices.Contains(n.cfg.Enabled, name) {
			names = append(names, name)
		}
	}
	n.mu.Unlock()
	if len(names) == 0 {
		return false
	}
	secrets, err := LoadSecrets(n.env.Dir)
	if err != nil {
		n.printf("reload: reading the secrets: %v; plugins that need one are skipped", err)
		secrets = map[string]string{}
	}
	loaded, skipped := loadPlugins(ctx, n.env.Dir, names, secrets, n.cache, n.userAgent(), n.loadOptions())
	var unused []*held
	var added []string
	n.mu.Lock()
	for _, l := range loaded {
		h := &held{loadedPlugin: l}
		name := l.Manifest.Name
		// follow may have switched the plugin off while it loaded.
		if _, have := n.plugins[name]; have || n.plugins == nil || !slices.Contains(n.cfg.Enabled, name) {
			unused = append(unused, h)
			continue
		}
		n.plugins[name] = h
		added = append(added, name)
	}
	n.late = lateNames(skipped)
	n.mu.Unlock()
	n.retire(ctx, unused...)
	for _, name := range added {
		n.printf("plugin %s loaded on a retry", name)
	}
	for _, s := range skipped {
		n.printf("plugin %s skipped: %s", s.Name, s.Reason)
	}
	return len(added) > 0
}

// loadOptions are the default load options with the Env's seams applied.
func (n *node) loadOptions() loadOptions {
	opts := defaultLoadOptions()
	if n.env.load != nil {
		opts.load = n.env.load
	}
	if n.env.loadTimeout > 0 {
		opts.loadTimeout = n.env.loadTimeout
	}
	return opts
}

// retire closes each plugin once its calls in flight have ended. Each one has left the node's set
// under n.mu, so no call adds to its count after the wait begins. The close runs to its end when
// ctx ends.
func (n *node) retire(ctx context.Context, hs ...*held) {
	cctx := context.WithoutCancel(ctx)
	for _, h := range hs {
		n.retiring.Go(func() {
			h.calls.Wait()
			_ = h.Plugin.Close(cctx)
		})
	}
}

// retireAll retires every plugin and waits until each one is closed.
func (n *node) retireAll(ctx context.Context) {
	n.mu.Lock()
	old := n.plugins
	n.plugins = nil
	n.mu.Unlock()
	for _, h := range old {
		n.retire(ctx, h)
	}
	n.retiring.Wait()
}

// card is the hello card for the plugins calls may use.
func (n *node) card() *proto.NodeCard {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := &proto.NodeCard{Version: n.env.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, MaxCalls: n.cfg.maxCalls(), Plugins: []proto.NodePlugin{}}
	for name, h := range n.plugins {
		c.Plugins = append(c.Plugins, proto.NodePlugin{Name: name, SHA256: h.Manifest.SHA256, ManifestSHA256: h.Manifest.ManifestSHA256})
	}
	slices.SortFunc(c.Plugins, func(a, b proto.NodePlugin) int { return strings.Compare(a.Name, b.Name) })
	return c
}

// conn is one connection to the gateway.
type conn struct {
	ws       *websocket.Conn
	codec    *proto.ToolCodec
	name     string            // the node's name from welcome
	key      ed25519.PublicKey // the pinned gateway key
	server   string
	token    string
	lastSeen atomic.Int64 // Unix nanoseconds of the latest frame
	why      atomic.Pointer[string]
}

func (c *conn) send(ctx context.Context, f proto.ToolFrame) error {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	return c.codec.Send(sctx, f)
}

// noRedirectClient dials without following a redirect: the node's token goes to the server in its
// configuration alone, and a 3xx answer is a failed dial.
var noRedirectClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// session dials the gateway, says hello, checks the welcome and serves frames until the
// connection ends. connected reports whether a welcome arrived.
func (n *node) session(ctx context.Context) (connected bool, err error) {
	cfg := n.config()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dctx, dcancel := context.WithTimeout(sctx, dialTimeout)
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	ws, resp, err := websocket.Dial(dctx, strings.TrimRight(cfg.Server, "/")+connectPath, &websocket.DialOptions{HTTPHeader: http.Header{
		"Authorization": {"Bearer " + cfg.Token}, "User-Agent": {n.userAgent()}}, HTTPClient: noRedirectClient})
	dcancel()
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return false, &fatalError{msg: "the gateway does not know this node token (401): run ct-exec enroll with a new token"}
			case http.StatusForbidden:
				return false, errors.New("the gateway refused the node (403): the steward has disabled it")
			}
			return false, fmt.Errorf("dial answered %d", resp.StatusCode)
		}
		return false, errors.New("dial failed")
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(nodeReadLimit)
	c := &conn{ws: ws, codec: proto.NewToolCodec(ws), server: cfg.Server, token: cfg.Token}
	if err := c.send(sctx, proto.ToolFrame{T: "hello", Node: n.card()}); err != nil {
		return false, errors.New("sending hello failed")
	}
	if err := n.welcome(sctx, c); err != nil {
		return false, err
	}
	n.printf("connected to %s as %s", cfg.Server, c.name)
	c.lastSeen.Store(n.env.Now().UnixNano())
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { n.watch(sctx, c) })
	wg.Go(func() { n.recheck(sctx, c, cancel) })
	err = n.serve(sctx, c, cancel)
	if why := c.why.Load(); why != nil {
		err = errors.New(*why)
	} else if ctx.Err() == nil {
		err = errors.New(readReason(err))
	}
	return true, err
}

// readReason names what ended the reader without any frame content.
func readReason(err error) string {
	var ce websocket.CloseError
	switch {
	case errors.As(err, &ce):
		return fmt.Sprintf("the gateway closed it with status %v", ce.Code)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection ended without a close frame"
	}
	return "reading from the gateway failed"
}

// welcome reads the welcome, pins the gateway key on the first one and refuses another key.
func (n *node) welcome(ctx context.Context, c *conn) error {
	wctx, cancel := context.WithTimeout(ctx, welcomeTimeout)
	defer cancel()
	f, err := c.codec.Recv(wctx)
	if err != nil || f.T != "welcome" || f.Name == "" {
		return errors.New("expected a welcome")
	}
	if len(f.Key) != ed25519.PublicKeySize {
		return errors.New("the welcome holds no Ed25519 key")
	}
	got := ed25519.PublicKey(f.Key)
	n.reloadMu.Lock()
	defer n.reloadMu.Unlock()
	n.mu.Lock()
	pinned := n.cfg.GatewayKey
	n.mu.Unlock()
	if pinned != "" {
		want, err := base64.StdEncoding.DecodeString(pinned)
		if err != nil || len(want) != ed25519.PublicKeySize {
			return &fatalError{msg: "the pinned gateway key in config.json does not decode: run ct-exec enroll"}
		}
		if !bytes.Equal(want, got) {
			return &fatalError{msg: fmt.Sprintf("the gateway's key changed from %s to %s; this node runs no call until its operator re-runs ct-exec enroll",
				proto.GatewayKeyID(want), proto.GatewayKeyID(got))}
		}
	} else {
		if err := n.pin(got); err != nil {
			return &fatalError{msg: "saving the gateway key: " + err.Error()}
		}
		n.printf("pinned the gateway key %s", proto.GatewayKeyID(got))
	}
	c.name, c.key = f.Name, got
	return nil
}

// pin saves key into config.json. It holds the directory's lock, which the operator's commands
// take too, so an operator's write lands wholly before the stamp it takes first or wholly after
// the stamp it takes last. reloadMu is held, so no reload in this process runs between them. The
// node's own write triggers no reload; an operator's write on either side still changes the stamp.
func (n *node) pin(key ed25519.PublicKey) error {
	unlock, err := lockDir(n.env.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	before := n.stampNow()
	n.hook(pinAfterStamp)
	cfg, err := LoadConfig(n.env.Dir)
	if err != nil {
		return err
	}
	n.hook(pinAfterLoad)
	cfg.GatewayKey = base64.StdEncoding.EncodeToString(key)
	if err := SaveConfig(n.env.Dir, cfg); err != nil {
		return err
	}
	after := n.stampNow()
	n.mu.Lock()
	n.cfg.GatewayKey = cfg.GatewayKey
	if n.stamp == before {
		n.stamp = after
	}
	n.mu.Unlock()
	return nil
}

func (n *node) hook(point string) {
	if n.env.pinHook != nil {
		n.env.pinHook(point)
	}
}

// watch closes the connection once no frame has arrived for the silence limit, on the node's clock.
func (n *node) watch(ctx context.Context, c *conn) {
	for {
		left := time.Unix(0, c.lastSeen.Load()).Add(n.env.Silence).Sub(n.env.Now())
		if left <= 0 {
			why := fmt.Sprintf("no frame from the gateway for %v", n.env.Silence)
			c.why.Store(&why)
			_ = c.ws.CloseNow()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-n.env.After(left):
		}
	}
}

// recheck reloads on a change every Recheck, on the node's clock. A changed server or token ends
// the connection, so the next one uses them.
func (n *node) recheck(ctx context.Context, c *conn, end context.CancelFunc) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.env.After(n.env.Recheck):
		}
		n.refresh(ctx, c, end)
	}
}

// refresh reloads when the files changed, or else loads again the plugins whose load ran past its
// deadline, and tells the gateway the new card. The loads run outside the connection's context, so
// a connection that ends while modules load leaves the node a whole plugin set for the next one;
// each load keeps its own deadline.
func (n *node) refresh(ctx context.Context, c *conn, end context.CancelFunc) {
	n.mu.Lock()
	stamp := n.stamp
	n.mu.Unlock()
	lctx := context.WithoutCancel(ctx)
	if n.stampNow() == stamp {
		if !n.retryLate(lctx) {
			return
		}
	} else {
		_ = n.reload(lctx, false) // reload reports its own trouble; it returns an error only when forced
		if n.endOnNewServer(c, end) {
			return
		}
	}
	if err := c.send(ctx, proto.ToolFrame{T: "hello", Node: n.card()}); err != nil {
		_ = c.ws.CloseNow()
	}
}

// follow applies config.json before a call, on the reader: it drops the plugins config.json no
// longer enables and ends the connection when the server or token changed. It loads no module, so a
// call waits for no compile; the recheck loads new and changed plugins.
func (n *node) follow(ctx context.Context, c *conn, end context.CancelFunc) {
	n.mu.Lock()
	stamp := n.stamp
	n.mu.Unlock()
	if n.stampNow() == stamp {
		return
	}
	n.mu.Lock()
	cfg, err := n.enrolledConfig() // the recheck reports a configuration it cannot read
	var dropped []*held
	if err == nil {
		for name, h := range n.plugins {
			if !slices.Contains(cfg.Enabled, name) {
				delete(n.plugins, name)
				dropped = append(dropped, h)
			}
		}
		n.cfg = cfg
	}
	n.mu.Unlock()
	if err != nil {
		return
	}
	n.retire(ctx, dropped...)
	for _, h := range dropped {
		n.printf("plugin %s switched off", h.Manifest.Name)
	}
	if n.endOnNewServer(c, end) {
		return
	}
	if len(dropped) > 0 {
		if err := c.send(ctx, proto.ToolFrame{T: "hello", Node: n.card()}); err != nil {
			_ = c.ws.CloseNow()
		}
	}
}

// endOnNewServer ends the connection when the server or token in the configuration differs from
// the connection's, so the next one uses them.
func (n *node) endOnNewServer(c *conn, end context.CancelFunc) bool {
	cfg := n.config()
	if strings.TrimRight(cfg.Server, "/") == strings.TrimRight(c.server, "/") && cfg.Token == c.token {
		return false
	}
	why := "the server or token in config.json changed"
	c.why.Store(&why)
	end()
	return true
}

// serve reads frames until the connection ends. end ends the connection.
func (n *node) serve(ctx context.Context, c *conn, end context.CancelFunc) error {
	for {
		f, err := c.codec.Recv(ctx)
		if err != nil {
			return err
		}
		c.lastSeen.Store(n.env.Now().UnixNano())
		switch f.T {
		case "ping":
			go func() { _ = c.send(ctx, proto.ToolFrame{T: "pong"}) }()
		case "call":
			n.follow(ctx, c, end)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n.admit(ctx, c, f)
		}
	}
}

// admit runs a call's checks in order and starts the call when they pass. It runs on the reader,
// so calls are admitted one at a time.
func (n *node) admit(ctx context.Context, c *conn, f proto.ToolFrame) {
	start := n.env.Now()
	refuse := func(code string) {
		_ = c.send(ctx, proto.ToolFrame{T: "result", ID: f.ID, Err: code})
		n.printf("call %s: %s in %v", logTool(f.Tool), code, n.env.Now().Sub(start).Round(time.Millisecond))
	}
	if n.inflight.Load() >= int64(n.config().maxCalls()) {
		refuse(proto.ToolErrBusy)
		return
	}
	if !n.checkReceipt(c, f) {
		refuse(proto.ToolErrReceipt)
		return
	}
	n.mu.Lock()
	h, ok := n.plugins[f.Tool]
	match := ok && h.Manifest.SHA256 == f.SHA256 && h.Manifest.ManifestSHA256 == f.ManifestSHA256
	if match {
		h.calls.Add(1)
	}
	n.mu.Unlock()
	switch {
	case !ok:
		refuse(proto.ToolErrUnknown)
		return
	case !match:
		refuse(proto.ToolErrHash)
		return
	}
	if err := n.keepReceipt(f); err != nil {
		h.calls.Done()
		n.printf("keeping a receipt failed: %v", err)
		refuse(proto.ToolErrSandbox)
		return
	}
	n.inflight.Add(1)
	go func() {
		defer h.calls.Done()
		defer n.inflight.Add(-1)
		res, err := h.Plugin.Call(ctx, f.Args, h.Guard.Session())
		out := proto.ToolFrame{T: "result", ID: f.ID}
		status := "ok"
		switch {
		case err != nil:
			out.Err = callCode(err)
			status = out.Err
		case !plugin.SafeText(res.Text):
			out.Err = proto.ToolErrSandbox
			status = "sandbox (the result holds a refused character)"
		default:
			out.Text, out.IsError = res.Text, res.IsError
			if res.IsError {
				status = "tool_error"
			}
		}
		if err := c.send(ctx, out); err != nil {
			status += ", result not sent"
		}
		n.printf("call %s: %s in %v", f.Tool, status, n.env.Now().Sub(start).Round(time.Millisecond))
	}()
}

// logTool is the frame's tool name for a log line: a name a manifest could carry, or a mark.
func logTool(tool string) string {
	if plugin.ValidName(tool) {
		return tool
	}
	return "(a name no plugin takes)"
}

// callCode maps a failed sandbox call to its result code. The caller's context ending counts as
// a timeout.
func callCode(err error) string {
	switch {
	case errors.Is(err, sandbox.ErrTimeout), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return proto.ToolErrTimeout
	case errors.Is(err, sandbox.ErrTooLarge):
		return proto.ToolErrTooLarge
	}
	return proto.ToolErrSandbox
}

// checkReceipt verifies the call's receipt under the pinned key: version 1, the key's id, this
// node's name, the frame's tool, plugin hash and manifest hash, the SHA-256 of the frame's
// arguments as they arrived, a time within receiptSkew of now, and a call id unseen in the last
// replayWindow. An accepted call id is remembered.
func (n *node) checkReceipt(c *conn, f proto.ToolFrame) bool {
	r, err := proto.VerifyReceipt(c.key, f.Receipt, f.Sig)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(f.Args)
	now := n.env.Now()
	ts := time.Unix(r.TS, 0)
	if r.V != proto.ReceiptVersion || r.KeyID != proto.GatewayKeyID(c.key) || r.Node != c.name || r.Tool != f.Tool ||
		r.PluginSHA256 != f.SHA256 || r.ManifestSHA256 != f.ManifestSHA256 || r.ArgsSHA256 != hex.EncodeToString(sum[:]) || r.Call == "" ||
		ts.Before(now.Add(-receiptSkew)) || ts.After(now.Add(receiptSkew)) {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	// Ages count whole Unix seconds on the node's clock, with no monotonic reading, and the sweep
	// runs at most once a second.
	if sec := now.Unix(); sec > n.swept {
		n.swept = sec
		for id, at := range n.seen {
			if sec-at > int64(replayWindow/time.Second) {
				delete(n.seen, id)
			}
		}
	}
	if _, dup := n.seen[r.Call]; dup {
		return false
	}
	n.seen[r.Call] = now.Unix()
	return true
}

// keepReceipt appends the call's receipt and signature as one line to receipts.jsonl.
func (n *node) keepReceipt(f proto.ToolFrame) error {
	line, err := json.Marshal(struct {
		Receipt []byte `json:"receipt"`
		Sig     []byte `json:"sig"`
	}{f.Receipt, f.Sig})
	if err != nil {
		return err
	}
	n.receiptMu.Lock()
	defer n.receiptMu.Unlock()
	fh, err := os.OpenFile(filepath.Join(n.env.Dir, receiptsFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := fh.Write(append(line, '\n')); err != nil {
		_ = fh.Close()
		return err
	}
	return fh.Close()
}
