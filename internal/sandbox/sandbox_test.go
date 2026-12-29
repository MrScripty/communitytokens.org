package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/fetch"
	"github.com/past5/communitytokens.org/internal/plugin"
)

// A fetch.Session is the Fetcher a node hands each call. The assertion lives here so the fetch
// package and its tests import no sandbox.
var _ Fetcher = (*fetch.Session)(nil)

// The test plugin is built once per test binary, from testdata, with the standard toolchain. It
// holds the raw cases (testdata/testplugin/raw.go) too, since each module costs wazero a compile.
// sharedCache keeps the compiled code in the user's cache folder between runs, as the Go build
// cache keeps packages: under -race the test plugin's compile takes about 11 s, and a warm run
// loads it in well under a second.
var (
	testPluginWasm []byte
	sharedCache    *Cache
)

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "sandbox-guests-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: temp dir:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if testPluginWasm, err = buildGuest(dir, "./testdata/testplugin"); err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: building the test plugin:", err)
		return 1
	}
	if sharedCache, err = testCache(); err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: the compile cache:", err)
		return 1
	}
	return m.Run()
}

// testCache is the cache the tests share: its folder is the one internal/execnode's tests use, so
// either package's run compiles the test plugin for both.
func testCache() (*Cache, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return NewCacheDir(filepath.Join(base, "communitytokens.org", "wazero"))
}

func buildGuest(dir, pkg string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out := filepath.Join(dir, filepath.Base(pkg)+".wasm")
	// -buildvcs=false keeps the commit out of the module, so its bytes and its compile cache entry
	// stay the same from one commit to the next.
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", out, pkg) //nolint:gosec // G204: pkg is the testdata guest runMain names
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, msg)
	}
	return os.ReadFile(out) //nolint:gosec // G304: out is the file go build wrote in the test's own temporary directory
}

func limits() plugin.Limits {
	return plugin.Limits{TimeoutMS: 10000, MemoryMB: 64, MaxResultBytes: 262144, MaxRequests: 16, MaxResponseBytes: 4194304}
}

func load(t *testing.T, wasm []byte, lim plugin.Limits) *Plugin {
	t.Helper()
	p, err := Load(context.Background(), sharedCache, wasm, lim)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	return p
}

// shared is one plugin under the default limits, for the tests that need no other limits. A
// Plugin keeps no state between calls (TestFreshInstancePerCall), so the tests can share it.
var shared = sync.OnceValues(func() (*Plugin, error) {
	return Load(context.Background(), sharedCache, testPluginWasm, limits())
})

func sharedPlugin(t *testing.T) *Plugin {
	t.Helper()
	p, err := shared()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return p
}

func call(t *testing.T, p *Plugin, args string, f Fetcher) (Result, error) {
	t.Helper()
	return p.Call(context.Background(), []byte(args), f)
}

func mustText(t *testing.T, p *Plugin, args string, f Fetcher) string {
	t.Helper()
	r, err := call(t, p, args, f)
	if err != nil {
		t.Fatalf("Call(%s): %v", args, err)
	}
	if r.IsError {
		t.Fatalf("Call(%s): tool error %q", args, r.Text)
	}
	return r.Text
}

func TestCallEcho(t *testing.T) {
	p := sharedPlugin(t)
	if got := mustText(t, p, `{"do":"echo","text":"héllo"}`, nil); got != "héllo" {
		t.Fatalf("echo = %q, want %q", got, "héllo")
	}
}

func TestCallToolError(t *testing.T) {
	p := sharedPlugin(t)
	r, err := call(t, p, `{"do":"fail","text":"no such city"}`, nil)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !r.IsError || r.Text != "no such city" {
		t.Fatalf("result = %+v, want IsError with the message", r)
	}
}

func TestCallCrash(t *testing.T) {
	p := sharedPlugin(t)
	for _, do := range []string{"exit3", "panic"} {
		_, err := call(t, p, `{"do":"`+do+`"}`, nil)
		if !errors.Is(err, ErrCrashed) {
			t.Errorf("%s: err = %v, want ErrCrashed", do, err)
		}
	}
}

func TestCallNotUTF8(t *testing.T) {
	p := sharedPlugin(t)
	for _, do := range []string{"not_utf8", "not_utf8_error"} {
		if _, err := call(t, p, `{"do":"`+do+`"}`, nil); !errors.Is(err, ErrCrashed) {
			t.Errorf("%s: err = %v, want ErrCrashed", do, err)
		}
	}
}

func TestCallDeadline(t *testing.T) {
	lim := limits()
	lim.TimeoutMS = 200
	p := load(t, testPluginWasm, lim)
	start := time.Now()
	_, err := call(t, p, `{"do":"spin"}`, nil)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("spin returned after %v, want within 5 s", took)
	}
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

// callWithin runs one call and fails the test when it has not returned within limit.
func callWithin(t *testing.T, p *Plugin, args string, f Fetcher, limit time.Duration) (Result, time.Duration, error) {
	t.Helper()
	type outcome struct {
		r   Result
		err error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		r, err := p.Call(context.Background(), []byte(args), f)
		done <- outcome{r, err}
	}()
	select {
	case o := <-done:
		return o.r, time.Since(start), o.err
	case <-time.After(limit):
		t.Fatalf("Call(%s) never returned within %v", args, limit)
		return Result{}, 0, nil
	}
}

// A guest asleep in poll_oneoff reaches no check of the context, so the sleep itself ends at
// the call's deadline, and the plugin answers its next call.
func TestCallDeadlineWhileAsleep(t *testing.T) {
	lim := limits()
	lim.TimeoutMS = 200
	p := load(t, testPluginWasm, lim)
	_, took, err := callWithin(t, p, `{"do":"sleep","n":20000}`, nil, 10*time.Second)
	if took > 5*time.Second {
		t.Fatalf("a 20 s sleep under a 200 ms deadline returned after %v, want within 5 s", took)
	}
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	// The deadline covers the whole call: the instance's start, the guest's Go runtime start and
	// its main. Under -race on a slow runner a call with no sleep at all takes 80 ms to 1.1 s, so
	// the next call runs under the default deadline: it checks that the plugin answers after a cut
	// sleep, and leaves the 200 ms budget to the cut alone.
	p.timeout = time.Duration(limits().TimeoutMS) * time.Millisecond
	if got := mustText(t, p, `{"do":"sleep","n":1}`, nil); got != "woke" {
		t.Fatalf("a short sleep after the timeout = %q, want woke", got)
	}
}

// A deadline that cuts a fetch ends the call with ErrTimeout, also when the guest exits cleanly
// with the cut fetch's answer before the instance is closed. The twin of TestCloseDuringCall's
// fetch row.
func TestCallDeadlineInAFetch(t *testing.T) {
	lim := limits()
	lim.TimeoutMS = 200
	p := load(t, testPluginWasm, lim)
	b := make(blocker, 1)
	_, _, err := callWithin(t, p, `{"do":"fetch","request":{"method":"GET","url":"https://api.test.example/"}}`, b, 10*time.Second)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

// signal is a Fetcher that reports its first request on a channel and refuses it.
type signal chan struct{}

func (s signal) Fetch(context.Context, []byte) []byte {
	select {
	case s <- struct{}{}:
	default:
	}
	return []byte(`{"error":"not_allowed"}`)
}

// blocker is a Fetcher that reports its first request on a channel and answers when the call's
// context ends.
type blocker chan struct{}

func (b blocker) Fetch(ctx context.Context, _ []byte) []byte {
	select {
	case b <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return []byte(`{"error":"timeout"}`)
}

// Closing a plugin while a call runs in it ends the call with ErrCrashed, promptly: inside guest
// code, asleep in poll_oneoff, and waiting in ct.fetch. The guest's sleep and spin begin after
// the Fetcher's signal, so Close runs while the guest makes its WASI calls. Run under -race.
func TestCloseDuringCall(t *testing.T) {
	const req = `"request":{"method":"GET","url":"https://api.test.example/"}`
	tests := []struct {
		name   string
		args   string
		signal func() (Fetcher, <-chan struct{})
	}{
		{"spinning", `{"do":"fetch_spin",` + req + `}`, func() (Fetcher, <-chan struct{}) { s := make(signal, 1); return s, s }},
		{"asleep", `{"do":"fetch_sleep","n":60000,` + req + `}`, func() (Fetcher, <-chan struct{}) { s := make(signal, 1); return s, s }},
		{"in a fetch", `{"do":"fetch",` + req + `}`, func() (Fetcher, <-chan struct{}) { b := make(blocker, 1); return b, b }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lim := limits()
			lim.TimeoutMS = 30000
			p, err := Load(context.Background(), sharedCache, testPluginWasm, lim)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			f, started := tc.signal()
			done := make(chan error, 1)
			go func() {
				_, err := p.Call(context.Background(), []byte(tc.args), f)
				done <- err
			}()
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("the call never reached its fetch within 10 s")
			}
			closed := make(chan error, 1)
			go func() { closed <- p.Close(context.Background()) }()
			select {
			case err := <-closed:
				if err != nil {
					t.Fatalf("Close: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Close never returned within 5 s, under a 30 s call deadline")
			}
			select {
			case err := <-done:
				if !errors.Is(err, ErrCrashed) {
					t.Fatalf("the call closed under it: %v, want ErrCrashed", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the call never returned within 5 s of Close")
			}
			if _, err := p.Call(context.Background(), []byte(`{"do":"echo","text":"x"}`), nil); !errors.Is(err, ErrCrashed) {
				t.Fatalf("a call after Close: %v, want ErrCrashed", err)
			}
		})
	}
}

// Close among many calls that start, run and end: each call answers its result or ErrCrashed.
// Run under -race.
func TestCloseAmongCalls(t *testing.T) {
	p, err := Load(context.Background(), sharedCache, testPluginWasm, limits())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	first := make(chan struct{})
	var once sync.Once
	var wg sync.WaitGroup
	errs := make(chan error, 8*12)
	for range 8 {
		wg.Go(func() {
			for range 12 {
				r, err := p.Call(context.Background(), []byte(`{"do":"echo","text":"x"}`), nil)
				once.Do(func() { close(first) })
				if err == nil && (r.Text != "x" || r.IsError) {
					errs <- fmt.Errorf("wrong result %+v", r)
				} else if err != nil && !errors.Is(err, ErrCrashed) {
					errs <- err
				}
			}
		})
	}
	select {
	case <-first:
	case <-time.After(20 * time.Second):
		t.Fatal("no call ended within 20 s")
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestCallCallerCancel(t *testing.T) {
	p := sharedPlugin(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := p.Call(ctx, []byte(`{"do":"spin"}`), nil)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestCallMemoryCap(t *testing.T) {
	lim := limits()
	lim.MemoryMB = 32
	lim.TimeoutMS = 60_000 // the memory has to end the call, also on a busy computer
	p := load(t, testPluginWasm, lim)
	if _, err := call(t, p, `{"do":"hog"}`, nil); !errors.Is(err, ErrCrashed) {
		t.Fatalf("hog: err = %v, want ErrCrashed", err)
	}
	if got := mustText(t, p, `{"do":"echo","text":"after"}`, nil); got != "after" {
		t.Fatalf("echo after hog = %q", got)
	}
}

func TestCallResultCap(t *testing.T) {
	lim := limits()
	lim.MaxResultBytes = 4096
	p := load(t, testPluginWasm, lim)
	if _, err := call(t, p, `{"do":"big","n":4097}`, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte past the cap: err = %v, want ErrTooLarge", err)
	}
	if got := mustText(t, p, `{"do":"big","n":4096}`, nil); len(got) != 4096 {
		t.Fatalf("at the cap: %d bytes, want 4096", len(got))
	}
}

func TestGuestHasNoAmbientAccess(t *testing.T) {
	p := sharedPlugin(t)
	if got := mustText(t, p, `{"do":"readfile","path":"/etc/passwd"}`, nil); !strings.HasPrefix(got, "error: ") {
		t.Errorf("readfile /etc/passwd = %q, want an error", got)
	}
	if got := mustText(t, p, `{"do":"env","name":"HOME"}`, nil); got != "|0|0" {
		t.Errorf("env = %q, want an empty HOME, no environment and no arguments", got)
	}
	if got := mustText(t, p, `{"do":"dial","addr":"127.0.0.1:80"}`, nil); !strings.HasPrefix(got, "error: ") {
		t.Errorf("dial = %q, want an error", got)
	}
}

// TestGuestHasNoListener: the guest calls sock_accept on fds 3 to 8, where a preopened listener
// would sit, and each call returns EBADF. The test fails if the module config ever hands the guest a socket.
func TestGuestHasNoListener(t *testing.T) {
	p := sharedPlugin(t)
	fields := strings.Fields(mustText(t, p, `{"do":"sock_accept"}`, nil))
	if len(fields) != 6 {
		t.Fatalf("sock_accept results = %q, want one errno for each of fds 3 to 8", fields)
	}
	for i, f := range fields {
		if f != "8" { // EBADF
			t.Errorf("sock_accept on fd %d returned errno %s, want 8 (EBADF)", i+3, f)
		}
	}
}

func TestGuestClock(t *testing.T) {
	p := sharedPlugin(t)
	before := time.Now().Add(-time.Minute)
	got, err := time.Parse(time.RFC3339Nano, mustText(t, p, `{"do":"time"}`, nil))
	if err != nil {
		t.Fatalf("time: %v", err)
	}
	if got.Before(before) {
		t.Fatalf("guest clock reads %v, want the wall clock", got)
	}
}

func TestFreshInstancePerCall(t *testing.T) {
	p := sharedPlugin(t)
	for i := range 3 {
		if got := mustText(t, p, `{"do":"counter"}`, nil); got != "1" {
			t.Fatalf("call %d: counter = %q, want 1", i, got)
		}
	}
}

func TestConcurrentCalls(t *testing.T) {
	p := sharedPlugin(t)
	var wg sync.WaitGroup
	errs := make(chan error, 32*10)
	for g := range 32 {
		wg.Go(func() {
			for i := range 10 {
				want := fmt.Sprintf("g%d-%d", g, i)
				r, err := p.Call(context.Background(), []byte(`{"do":"echo","text":"`+want+`"}`), nil)
				if err != nil || r.IsError || r.Text != want {
					errs <- fmt.Errorf("%s: %+v: %w", want, r, err)
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// recorder is a Fetcher that keeps every request it receives and answers each with one response.
type recorder struct {
	mu     sync.Mutex
	reqs   [][]byte
	answer []byte
}

func (r *recorder) Fetch(_ context.Context, req []byte) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, bytes.Clone(req))
	return r.answer
}

func okAnswer(body []byte) []byte {
	return []byte(`{"status":200,"content_type":"text/plain","body":"` + base64.StdEncoding.EncodeToString(body) + `"}`)
}

func TestFetchBridge(t *testing.T) {
	p := sharedPlugin(t)
	body := bytes.Repeat([]byte("abcdefgh"), 100*1024/8)
	rec := &recorder{answer: okAnswer(body)}
	args := `{"do":"fetch","request":{"method":"POST","url":"https://api.test.example/q?x=1","headers":{"Accept":"application/json"},"body":"hi"}}`
	got := mustText(t, p, args, rec)
	want := `{"method":"POST","url":"https://api.test.example/q?x=1","headers":{"Accept":"application/json"},"body":"aGk="}`
	if len(rec.reqs) != 1 || string(rec.reqs[0]) != want {
		t.Fatalf("Fetcher received %q, want one request %q", rec.reqs, want)
	}
	if got != "200 "+string(body) {
		t.Fatalf("guest received %d bytes, want the 100 KiB body intact", len(got))
	}

	// A refusal reaches the guest as plugkit's *FetchError with the Fetcher's code.
	refuse := &recorder{answer: []byte(`{"error":"address_refused"}`)}
	if got := mustText(t, p, `{"do":"fetch","request":{"method":"GET","url":"https://api.test.example/"}}`, refuse); got != "address_refused" {
		t.Fatalf("refused fetch: guest saw %q, want address_refused", got)
	}

	// A nil Fetcher refuses every request.
	if got := mustText(t, p, `{"do":"fetch","request":{"method":"GET","url":"https://api.test.example/"}}`, nil); got != "not_allowed" {
		t.Fatalf("nil Fetcher: guest saw %q, want not_allowed", got)
	}
}

func TestFetchBridgeSeveralRequests(t *testing.T) {
	p := sharedPlugin(t)
	rec := &recorder{answer: okAnswer([]byte("ok"))}
	got := mustText(t, p, `{"do":"fetch_n","n":3,"request":{"method":"GET","url":"https://api.test.example/"}}`, rec)
	if got != "200 ok" || len(rec.reqs) != 3 {
		t.Fatalf("fetch_n 3: guest saw %q and the Fetcher %d requests, want \"200 ok\" and 3", got, len(rec.reqs))
	}
	// Each call has its own held response: the next call starts with none.
	if got := mustText(t, p, `{"do":"read_none"}`, rec); got != "-1" {
		t.Fatalf("fetch_read with nothing held = %q, want -1", got)
	}
}

// TestHostFunctionArguments drives fetch and fetch_read with offsets and lengths a hostile guest
// controls. Each refusal is -1 and leaves the instance running.
func TestHostFunctionArguments(t *testing.T) {
	p := sharedPlugin(t)
	answer := okAnswer([]byte("ok"))
	n := fmt.Sprint(len(answer))
	tests := []struct {
		do       string
		want     string
		requests int
	}{
		// The buffer one byte short is refused and the response stays held, so the guest can read
		// it with a large enough buffer and no second request goes out.
		{"read_small", n + " -1 " + n, 1},
		{"read_twice", n + " " + n + " -1", 1},
		{"read_out_of_range", n + " -1 -1", 1},
		{"request_out_of_range", "-1 -1 -1", 0},
		{"request_too_large", "-1", 0},
	}
	for _, tc := range tests {
		t.Run(tc.do, func(t *testing.T) {
			rec := &recorder{answer: answer}
			if got := mustText(t, p, `{"do":"`+tc.do+`"}`, rec); got != tc.want {
				t.Fatalf("returns = %q, want %q", got, tc.want)
			}
			if len(rec.reqs) != tc.requests {
				t.Fatalf("Fetcher saw %d requests, want %d", len(rec.reqs), tc.requests)
			}
		})
	}
}

func TestStderrIsDiscarded(t *testing.T) {
	p := sharedPlugin(t)
	r, err := call(t, p, `{"do":"panic"}`, nil)
	const marker = "testplugin panic"
	if strings.Contains(r.Text, marker) || (err != nil && strings.Contains(err.Error(), marker)) {
		t.Fatalf("the panic text leaked: result %+v, err %v", r, err)
	}
	if !errors.Is(err, ErrCrashed) {
		t.Fatalf("err = %v, want ErrCrashed", err)
	}
}

func TestLoadRefuses(t *testing.T) {
	bad := limits()
	bad.MemoryMB = 0
	if _, err := Load(context.Background(), sharedCache, testPluginWasm, bad); err == nil {
		t.Error("Load accepted a zero memory limit")
	}
	bad = limits()
	bad.TimeoutMS = 0
	if _, err := Load(context.Background(), sharedCache, testPluginWasm, bad); err == nil {
		t.Error("Load accepted a zero timeout")
	}
	bad = limits()
	bad.MaxResultBytes = 0
	if _, err := Load(context.Background(), sharedCache, testPluginWasm, bad); err == nil {
		t.Error("Load accepted a zero result cap")
	}
	if _, err := Load(context.Background(), sharedCache, []byte("not wasm"), limits()); err == nil {
		t.Error("Load accepted bytes that are no module")
	}
}

// A load whose context has already ended loads nothing and answers the context's error.
func TestLoadCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := Load(ctx, NewCache(), testPluginWasm, limits())
	if p != nil {
		_ = p.Close(context.Background())
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Load with a cancelled context = %v, want context.Canceled", err)
	}
}

// compileHold is how long holdSetup holds a compile at most: far past every short deadline below,
// so a load that ignored its deadline would answer only after it.
const compileHold = 2 * time.Second

// holdSetup gives a setup hook that holds each compile at its start until release runs,
// compileHold passes or the test ends. A tiny module's compile is then still running at any
// short deadline, and the test compiles nothing large: a fresh compile of the test plugin runs
// on in the background after Load gives up, and on a 2-CPU runner under -race those compiles
// took most of the package's 120 s.
func holdSetup(t *testing.T) (hook func(event string), release func()) {
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	timer := time.AfterFunc(compileHold, release)
	t.Cleanup(func() {
		timer.Stop()
		release()
	})
	return func(event string) {
		if event == setupBegin {
			<-gate
		}
	}, release
}

// A load ends at its context's deadline while the module compiles. The setup hook holds the
// compile far past the 1 ms deadline; Load answers within 500 ms.
func TestLoadShortDeadline(t *testing.T) {
	c := NewCache()
	c.setupHook, _ = holdSetup(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	start := time.Now()
	p, err := Load(ctx, c, emptyModule, limits())
	took := time.Since(start)
	if p != nil {
		_ = p.Close(context.Background())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Load with a 1 ms deadline = %v after %v, want context.DeadlineExceeded", err, took)
	}
	if took > 500*time.Millisecond {
		t.Fatalf("Load with a 1 ms deadline answered after %v, want within 500 ms", took)
	}
}

// A load of a module whose compile is still running, for a load that gave up at its deadline,
// waits for that compile and then loads from the cache it filled: it starts no second compile
// beside the first. The setup hook holds the first compile until both short loads have ended.
func TestLoadWaitsForRunningCompile(t *testing.T) {
	c := NewCache()
	var mu sync.Mutex
	var events []string
	hold, release := holdSetup(t)
	c.setupHook = func(event string) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		hold(event)
	}
	short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if p, err := Load(short, c, emptyModule, limits()); !errors.Is(err, context.DeadlineExceeded) {
		if p != nil {
			_ = p.Close(context.Background())
		}
		t.Fatalf("the first load = %v, want context.DeadlineExceeded", err)
	}
	// A load that waits for the compile still ends at its own deadline.
	waiting, cancel1 := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel1()
	start := time.Now()
	if p, err := Load(waiting, c, emptyModule, limits()); !errors.Is(err, context.DeadlineExceeded) {
		if p != nil {
			_ = p.Close(context.Background())
		}
		t.Fatalf("a load that waits = %v, want context.DeadlineExceeded", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("a load that waits answered after %v, want within 500 ms", took)
	}
	release()
	ctx, cancel2 := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel2()
	p, err := Load(ctx, c, emptyModule, limits())
	if err != nil {
		t.Fatalf("the second load: %v", err)
	}
	_ = p.Close(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if want := []string{setupBegin, setupEnd, setupBegin, setupEnd}; !slices.Equal(events, want) {
		t.Fatalf("setup events %v, want %v: the second load compiled beside the first", events, want)
	}
}
