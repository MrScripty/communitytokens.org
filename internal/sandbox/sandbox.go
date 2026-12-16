// Package sandbox runs plugins in wazero. A plugin is a WASI preview 1 command module: each call
// runs in a fresh instance with the call's arguments as JSON on stdin, its result as UTF-8 text on
// stdout, a memory cap, a deadline and a cap on its output. The guest gets the wall clock, the
// monotonic clock, sleep and a random source. Its one way out is the host module "ct", whose
// fetch hands one request JSON to the call's Fetcher (docs/adr/0022-plugin-interface.md).
package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"github.com/past5/communitytokens.org/internal/plugin"
)

// Fetcher answers one request JSON with one response JSON. A nil Fetcher refuses every request.
type Fetcher interface {
	Fetch(ctx context.Context, req []byte) []byte
}

// Result is the text of one call. IsError marks a tool error: the plugin exited 1 and Text is its
// message.
type Result struct {
	Text    string
	IsError bool
}

// The failures of a call that gives no Result.
var (
	ErrTimeout  = errors.New("sandbox: the call ran past its deadline")
	ErrTooLarge = errors.New("sandbox: the result is larger than its cap")
	ErrCrashed  = errors.New("sandbox: the plugin failed")
)

const (
	// pagesPerMiB is the number of 64 KiB WebAssembly pages in one MiB.
	pagesPerMiB = 16
	// maxRequestBytes bounds the request JSON the host copies out of the guest. The checked
	// fetch takes a body of at most 65 536 bytes, which is 87 384 bytes in base64.
	maxRequestBytes = 1 << 20
	// refused is the response JSON a nil Fetcher gives.
	refused = `{"error":"not_allowed"}`
	// tooLarge is the response JSON held in place of one whose length an int32 cannot carry.
	tooLarge = `{"error":"too_large"}`
)

// features are the WebAssembly 2.0 features without reference types, so a module has no
// table.grow and holds at most one table (ADR 0022).
var features = api.CoreFeaturesV2.SetEnabled(api.CoreFeatureReferenceTypes, false)

// Cache holds compiled code shared by every plugin a process loads, and the modules a load is
// compiling into it.
type Cache struct {
	cc        wazero.CompilationCache
	mu        sync.Mutex
	compiling map[[sha256.Size]byte]chan struct{} // closed when that module's compile ends
	// setupHook, when set, runs with setupBegin and setupEnd around each load's compile. Tests
	// read the order.
	setupHook func(event string)
}

// The events Cache.setupHook receives.
const (
	setupBegin = "begin"
	setupEnd   = "end"
)

// NewCache returns an empty in-memory cache.
func NewCache() *Cache { return &Cache{cc: wazero.NewCompilationCache()} }

// claim waits until no other load is compiling wasm, then marks this load as compiling it, and
// returns the function that ends the mark. A load that gave up at its deadline holds its mark
// until its compile ends, so the next load of the module reads the compiled code from the cache
// and starts no second compile beside the first. claim answers ctx's error when ctx ends first.
func (c *Cache) claim(ctx context.Context, wasm []byte) (release func(), err error) {
	sum := sha256.Sum256(wasm)
	for {
		c.mu.Lock()
		busy, ok := c.compiling[sum]
		if !ok {
			if c.compiling == nil {
				c.compiling = map[[sha256.Size]byte]chan struct{}{}
			}
			done := make(chan struct{})
			c.compiling[sum] = done
			c.mu.Unlock()
			return func() {
				c.mu.Lock()
				delete(c.compiling, sum)
				c.mu.Unlock()
				close(done)
			}, nil
		}
		c.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *Cache) hook(event string) {
	if c.setupHook != nil {
		c.setupHook(event)
	}
}

// NewCacheDir returns a cache that also keeps compiled code in dir, so a later process that loads
// the same module with the same wazero version skips the compile. wazero writes each entry to a
// temporary file and renames it, so processes may share dir.
func NewCacheDir(dir string) (*Cache, error) {
	cc, err := wazero.NewCompilationCacheWithDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sandbox: cache folder: %w", err)
	}
	return &Cache{cc: cc}, nil
}

// Plugin is one wazero runtime with the plugin's memory cap, and its compiled module. life ends
// when Close begins, and every running call ends with it.
type Plugin struct {
	rt      wazero.Runtime
	mod     wazero.CompiledModule
	timeout time.Duration
	maxOut  int

	life   context.Context //nolint:containedctx // the plugin's lifetime: Close cancels it to end every running call
	end    context.CancelFunc
	mu     sync.Mutex
	closed bool
	calls  sync.WaitGroup
}

// Load builds a runtime under lim's memory cap, instantiates WASI and the ct host module in it,
// and compiles wasm. It refuses a module without _start, one that imports anything other than
// WASI preview 1 functions and ct.fetch and ct.fetch_read, and one whose table passes
// maxTableEntries.
//
// Load ends when ctx ends, with an error that wraps ctx.Err(). wazero's compile does not read ctx,
// so the compile runs on in the background to its end, fills the cache, and its runtime is then
// closed. A load of a module that another load is compiling waits for that compile first.
func Load(ctx context.Context, cache *Cache, wasm []byte, lim plugin.Limits) (*Plugin, error) {
	if lim.TimeoutMS <= 0 || lim.MemoryMB <= 0 || lim.MaxResultBytes <= 0 {
		return nil, fmt.Errorf("sandbox: limits need a positive timeout, memory and result cap: %+v", lim)
	}
	if lim.MemoryMB > math.MaxUint32/pagesPerMiB {
		return nil, fmt.Errorf("sandbox: memory limit %d MiB is too large", lim.MemoryMB)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sandbox: load: %w", err)
	}
	release, err := cache.claim(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("sandbox: load: %w", err)
	}
	cfg := wazero.NewRuntimeConfig().
		WithCoreFeatures(features).
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(uint32(lim.MemoryMB * pagesPerMiB)).
		WithCompilationCache(cache.cc)
	cctx := context.WithoutCancel(ctx)
	rt := wazero.NewRuntimeWithConfig(cctx, cfg)
	type built struct {
		p   *Plugin
		err error
	}
	done := make(chan built, 1)
	go func() {
		cache.hook(setupBegin)
		p, err := setup(cctx, rt, wasm)
		cache.hook(setupEnd)
		release()
		done <- built{p, err}
	}()
	var b built
	select {
	case b = <-done:
	case <-ctx.Done():
		go func() {
			<-done
			_ = rt.Close(cctx)
		}()
		return nil, fmt.Errorf("sandbox: load: %w", ctx.Err())
	}
	if b.err == nil && ctx.Err() != nil {
		b.err = fmt.Errorf("sandbox: load: %w", ctx.Err())
	}
	if b.err != nil {
		_ = rt.Close(cctx)
		return nil, b.err
	}
	p := b.p
	p.timeout = time.Duration(lim.TimeoutMS) * time.Millisecond
	p.maxOut = lim.MaxResultBytes
	p.life, p.end = context.WithCancel(context.Background())
	return p, nil
}

func setup(ctx context.Context, rt wazero.Runtime, wasm []byte) (*Plugin, error) {
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return nil, fmt.Errorf("sandbox: wasi: %w", err)
	}
	i32 := []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}
	_, err := rt.NewHostModuleBuilder("ct").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostFetch), i32, i32[:1]).Export("fetch").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostFetchRead), i32, i32[:1]).Export("fetch_read").
		Instantiate(ctx)
	if err != nil {
		return nil, fmt.Errorf("sandbox: host module: %w", err)
	}
	mod, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("sandbox: compile: %w", err)
	}
	if err := checkSections(wasm); err != nil {
		return nil, fmt.Errorf("sandbox: module: %w", err)
	}
	if _, ok := mod.ExportedFunctions()["_start"]; !ok {
		return nil, errors.New("sandbox: module: exports no _start")
	}
	return &Plugin{rt: rt, mod: mod}, nil
}

// Close ends every running call with ErrCrashed, waits for them to return, and then releases the
// runtime and the compiled module. Every later call answers ErrCrashed. A call ends through its
// context, the path wazero keeps free of races, so a call asleep or inside its Fetcher wakes too.
func (p *Plugin) Close(ctx context.Context) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	p.end()
	p.calls.Wait()
	return p.rt.Close(ctx)
}

// begin registers one call. It reports false once Close has begun.
func (p *Plugin) begin() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.calls.Add(1)
	return true
}

// Call runs one fresh instance with args on stdin under the plugin's deadline and caps. f answers
// the guest's fetches; it travels in the context with the response the instance holds.
func (p *Plugin) Call(ctx context.Context, args []byte, f Fetcher) (Result, error) {
	if !p.begin() {
		return Result{}, ErrCrashed
	}
	defer p.calls.Done()
	callCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	// A guest that writes past the cap is stopped there: the writer cancels runCtx. Close
	// cancels it too.
	runCtx, stop := context.WithCancel(callCtx)
	defer stop()
	defer context.AfterFunc(p.life, stop)() //nolint:contextcheck // the plugin's lifetime ends the call alongside the caller's context, which runCtx inherits
	out := &cappedWriter{max: p.maxOut, over: stop}
	cfg := wazero.NewModuleConfig().
		WithName("").
		WithStdin(bytes.NewReader(args)).
		WithStdout(out).
		WithStderr(io.Discard).
		WithSysWalltime().
		WithSysNanotime().
		WithNanosleep(func(ns int64) { sleep(runCtx, ns) }).
		WithRandSource(rand.Reader)
	runCtx = context.WithValue(runCtx, callKey{}, &callState{fetcher: f})
	mod, err := p.rt.InstantiateModule(runCtx, p.mod, cfg)
	if mod != nil {
		_ = mod.Close(ctx)
	}
	// The contexts decide first, whether or not the instance returned an error. A deadline, Close or
	// the caller can cut a fetch, and the guest can then exit cleanly with the cut fetch's answer
	// before the instance is closed; that result does not stand. The exit error decides neither
	// timeout nor cancellation: a guest can exit with wazero's reserved codes, which match the
	// context errors. On a normal call only the capped writer cancels runCtx before this point, and
	// its overflow is read first; the deferred stop runs after.
	switch {
	case out.overflow:
		return Result{}, ErrTooLarge
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return Result{}, ErrTimeout
	case runCtx.Err() != nil:
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, ErrCrashed
	}
	code := uint32(0)
	if err != nil {
		var exit *sys.ExitError
		if !errors.As(err, &exit) {
			return Result{}, ErrCrashed
		}
		code = exit.ExitCode()
	}
	text := out.buf.Bytes()
	if code > 1 || !utf8.Valid(text) {
		return Result{}, ErrCrashed
	}
	return Result{Text: string(text), IsError: code == 1}, nil
}

// sleep is the guest's nanosleep. It returns early when ctx ends, since an instance asleep in a
// host function reaches no check of its context.
func sleep(ctx context.Context, ns int64) {
	t := time.NewTimer(time.Duration(ns))
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// cappedWriter keeps at most max bytes. A write past it keeps nothing more, marks the overflow and
// stops the instance.
type cappedWriter struct {
	buf      bytes.Buffer
	max      int
	overflow bool
	over     context.CancelFunc
}

func (w *cappedWriter) Write(b []byte) (int, error) {
	if w.overflow || w.buf.Len()+len(b) > w.max {
		w.overflow = true
		w.over()
		return 0, ErrTooLarge
	}
	return w.buf.Write(b)
}

type callKey struct{}

// callState is one instance's view of the host: its Fetcher and the response it holds.
type callState struct {
	fetcher Fetcher
	held    []byte
	holding bool
}

// hostFetch is ct.fetch(req, reqLen) -> int32. It copies the request JSON out of the guest's
// memory, hands it to the call's Fetcher, holds the response and returns its length. An
// unreadable request returns -1 and reaches no Fetcher.
func hostFetch(ctx context.Context, m api.Module, stack []uint64) {
	st, _ := ctx.Value(callKey{}).(*callState)
	ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
	stack[0] = api.EncodeI32(-1)
	if st == nil || n == 0 || n > maxRequestBytes {
		return
	}
	view, ok := m.Memory().Read(ptr, n)
	if !ok {
		return
	}
	req := bytes.Clone(view)
	resp := []byte(refused)
	if st.fetcher != nil {
		resp = st.fetcher.Fetch(ctx, req)
	}
	if len(resp) > math.MaxInt32 {
		resp = []byte(tooLarge)
	}
	st.held, st.holding = resp, true
	stack[0] = api.EncodeI32(int32(len(resp))) //nolint:gosec // G115: len(resp) is at most MaxInt32, checked above
}

// hostFetchRead is ct.fetch_read(out, outCap) -> int32. It copies the held response into the
// guest's memory and returns its length. It returns -1 when none is held, when outCap is smaller
// than the response, or when the range lies outside the guest's memory; the response stays held
// until a copy succeeds.
func hostFetchRead(ctx context.Context, m api.Module, stack []uint64) {
	st, _ := ctx.Value(callKey{}).(*callState)
	ptr, capacity := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
	stack[0] = api.EncodeI32(-1)
	if st == nil || !st.holding || uint64(len(st.held)) > uint64(capacity) {
		return
	}
	if !m.Memory().Write(ptr, st.held) {
		return
	}
	stack[0] = api.EncodeI32(int32(len(st.held))) //nolint:gosec // G115: hostFetch holds at most MaxInt32 bytes
	st.held, st.holding = nil, false
}
