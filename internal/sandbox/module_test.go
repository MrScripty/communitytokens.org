package sandbox

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The hand-written modules below are the smallest that show one property of Load or Call. Each
// is built from its sections, so a test names what the module declares.

// uleb is the unsigned LEB128 encoding of v.
func uleb(v uint32) []byte {
	var b []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b = append(b, c|0x80)
			continue
		}
		return append(b, c)
	}
}

// sleb is the signed LEB128 encoding of v.
func sleb(v int32) []byte {
	var b []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if (v == 0 && c&0x40 == 0) || (v == -1 && c&0x40 != 0) {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

func cat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func section(id byte, body ...[]byte) []byte {
	c := cat(body...)
	return cat([]byte{id}, uleb(uint32(len(c))), c) //nolint:gosec // G115: test sections are a few bytes long
}

func name(s string) []byte { return cat(uleb(uint32(len(s))), []byte(s)) } //nolint:gosec // G115: test names are short

func module(sections ...[]byte) []byte {
	return cat([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}, cat(sections...))
}

var (
	typeVoid    = section(1, []byte{0x01, 0x60, 0x00, 0x00})                                     // type 0: () -> ()
	typesFetch  = section(1, []byte{0x02, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f, 0x60, 0x00, 0x00}) // type 0: (i32, i32) -> i32; type 1: () -> ()
	oneFunc     = section(3, []byte{0x01, 0x00})                                                 // one function of type 0
	onePage     = section(5, []byte{0x01, 0x00, 0x01})                                           // memory, min 1 page
	exportStart = section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x00})                   // _start is function 0
	emptyBody   = section(10, []byte{0x01, 0x02, 0x00, 0x0b})                                    // function 0 does nothing
	tableMin    = func(n uint32) []byte { return section(4, []byte{0x01, 0x70, 0x00}, uleb(n)) }
	tableMinMax = func(lo, hi uint32) []byte { return section(4, []byte{0x01, 0x70, 0x01}, uleb(lo), uleb(hi)) }
	importFunc0 = func(mod, field string) []byte {
		return section(2, []byte{0x01}, name(mod), name(field), []byte{0x00, 0x00})
	}
	emptyModule  = module(typeVoid, oneFunc, onePage, exportStart, emptyBody)
	reactorStyle = module(typeVoid, oneFunc, onePage, section(7, []byte{0x01}, name("run"), []byte{0x00, 0x00}), emptyBody)
)

// growTableModule declares a one-entry table with no maximum, and its _start grows the table by
// 2^27 entries with table.grow.
var growTableModule = module(typeVoid, oneFunc, tableMin(1), onePage, exportStart,
	section(10, []byte{0x01, 0x0e, 0x00, 0xd0, 0x70, 0x41, 0x80, 0x80, 0x80, 0xc0, 0x00, 0xfc, 0x0f, 0x00, 0x1a, 0x0b}))

// growMemoryModule's _start grows its memory by pages and traps when the grow fails.
func growMemoryModule(pages int32) []byte {
	body := cat([]byte{0x00, 0x41}, sleb(pages), []byte{0x40, 0x00, 0x41, 0x7f, 0x46, 0x04, 0x40, 0x00, 0x0b, 0x0b})
	return module(typeVoid, oneFunc, onePage, exportStart,
		section(10, []byte{0x01}, uleb(uint32(len(body))), body)) //nolint:gosec // G115: the body is a few bytes
}

// noMemoryModule imports ct.fetch, defines no memory, and its _start calls fetch(0, 8).
var noMemoryModule = module(typesFetch, importFunc0("ct", "fetch"), section(3, []byte{0x01, 0x01}),
	section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x01}),
	section(10, []byte{0x01, 0x09, 0x00, 0x41, 0x00, 0x41, 0x08, 0x10, 0x00, 0x1a, 0x0b}))

func TestLoadRefusesModules(t *testing.T) {
	tests := []struct {
		name string
		wasm []byte
	}{
		{"table.grow past the memory cap", growTableModule},
		{"a table of 2^27 entries", module(typeVoid, oneFunc, tableMin(1<<27), onePage, exportStart, emptyBody)},
		{"a table minimum one past the bound", module(typeVoid, oneFunc, tableMin(maxTableEntries+1), onePage, exportStart, emptyBody)},
		{"a table maximum one past the bound", module(typeVoid, oneFunc, tableMinMax(1, maxTableEntries+1), onePage, exportStart, emptyBody)},
		{"two tables", module(typeVoid, oneFunc, section(4, []byte{0x02, 0x70, 0x00, 0x01, 0x70, 0x00, 0x01}), onePage, exportStart, emptyBody)},
		{"an import from another module", module(typesFetch, importFunc0("env", "fetch"), section(3, []byte{0x01, 0x01}), onePage,
			section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x01}), section(10, []byte{0x01, 0x02, 0x00, 0x0b}))},
		{"another ct function", module(typesFetch, importFunc0("ct", "exec"), section(3, []byte{0x01, 0x01}), onePage,
			section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x01}), section(10, []byte{0x01, 0x02, 0x00, 0x0b}))},
		{"an imported memory", module(typeVoid, section(2, []byte{0x01}, name("wasi_snapshot_preview1"), name("memory"), []byte{0x02, 0x00, 0x01}),
			oneFunc, exportStart, emptyBody)},
		{"no _start", reactorStyle},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Load(context.Background(), sharedCache, tc.wasm, limits())
			if err == nil {
				_ = p.Close(context.Background())
				t.Fatal("Load accepted the module")
			}
		})
	}
}

// A cache with a folder writes the compiled code there, and a second cache on the same folder,
// as a later process makes, loads the module from it and runs it.
func TestCacheDirKeepsCompiledCode(t *testing.T) {
	dir := t.TempDir()
	first, err := NewCacheDir(dir)
	if err != nil {
		t.Fatalf("NewCacheDir: %v", err)
	}
	p, err := Load(context.Background(), first, emptyModule, limits())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_ = p.Close(context.Background())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("the cache folder holds no compiled code after a load")
	}
	second, err := NewCacheDir(dir)
	if err != nil {
		t.Fatalf("NewCacheDir again: %v", err)
	}
	p, err = Load(context.Background(), second, emptyModule, limits())
	if err != nil {
		t.Fatalf("Load from the folder: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()
	if got := mustText(t, p, `{}`, nil); got != "" {
		t.Fatalf("result %q, want empty", got)
	}
}

func TestLoadAcceptsBoundedTable(t *testing.T) {
	p := load(t, module(typeVoid, oneFunc, tableMinMax(maxTableEntries, maxTableEntries), onePage, exportStart, emptyBody), limits())
	if got := mustText(t, p, `{}`, nil); got != "" {
		t.Fatalf("result %q, want empty", got)
	}
	if err := checkSections(testPluginWasm); err != nil {
		t.Fatalf("the Go test plugin fails the section checks: %v", err)
	}
	load(t, emptyModule, limits())
}

func TestCheckSectionsTruncated(t *testing.T) {
	full := module(typeVoid, importFunc0("ct", "fetch"), tableMinMax(1, 2))
	// Every prefix ends cleanly on a section boundary or fails as truncated, with no panic.
	for n := range len(full) {
		if err := checkSections(full[:n]); err != nil && !errors.Is(err, errTruncated) {
			t.Fatalf("prefix %d: %v, want nil or errTruncated", n, err)
		}
	}
	if err := checkSections(module(section(4, []byte{0x01, 0x70, 0x01}, uleb(1)))); !errors.Is(err, errTruncated) {
		t.Fatalf("table with a missing maximum: %v, want errTruncated", err)
	}
	if err := checkSections(module([]byte{0x04, 0xff, 0xff, 0xff, 0xff, 0x7f})); !errors.Is(err, errTruncated) {
		t.Fatalf("section length past the end: %v, want errTruncated", err)
	}
}

// TestCallMemoryCapBound pins the cap to the page: memory_mb 32 is 512 pages, and the module
// starts with 1.
func TestCallMemoryCapBound(t *testing.T) {
	lim := limits()
	lim.MemoryMB = 32
	under := load(t, growMemoryModule(511), lim)
	if _, err := call(t, under, `{}`, nil); err != nil {
		t.Fatalf("growing to the cap: %v, want a result", err)
	}
	over := load(t, growMemoryModule(512), lim)
	if _, err := call(t, over, `{}`, nil); !errors.Is(err, ErrCrashed) {
		t.Fatalf("growing one page past the cap: %v, want ErrCrashed", err)
	}
}

// TestCallNoMemoryModule: a module with no memory that calls ct.fetch fails the call, reaches no
// Fetcher, and leaves the plugin usable.
func TestCallNoMemoryModule(t *testing.T) {
	p := load(t, noMemoryModule, limits())
	rec := &recorder{answer: okAnswer([]byte("ok"))}
	for i := range 2 {
		done := make(chan error, 1)
		go func() {
			_, err := p.Call(context.Background(), nil, rec)
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrCrashed) {
				t.Fatalf("call %d: %v, want ErrCrashed", i, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("call %d never returned within 20 s", i)
		}
	}
	if len(rec.reqs) != 0 {
		t.Fatalf("the Fetcher saw %d requests, want 0", len(rec.reqs))
	}
}

// exitModule imports WASI's proc_exit, and its _start calls proc_exit(code).
func exitModule(code uint32) []byte {
	body := cat([]byte{0x00, 0x41}, sleb(int32(code)), []byte{0x10, 0x00, 0x0b}) //nolint:gosec // G115: the exit code is passed to the guest as its i32 bits
	return module(
		section(1, []byte{0x02, 0x60, 0x01, 0x7f, 0x00, 0x60, 0x00, 0x00}), // type 0: (i32) -> (); type 1: () -> ()
		section(2, []byte{0x01}, name("wasi_snapshot_preview1"), name("proc_exit"), []byte{0x00, 0x00}),
		section(3, []byte{0x01, 0x01}),
		onePage,
		section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x01}),
		section(10, []byte{0x01}, uleb(uint32(len(body))), body), //nolint:gosec // G115: the body is a few bytes
	)
}

// TestCallForgedExitCode: a guest that exits at once with one of wazero's reserved exit codes,
// under a 10 s deadline, answers ErrCrashed. Only the call's own deadline answers ErrTimeout.
func TestCallForgedExitCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		code uint32
	}{
		{"the deadline code 0xefffffff", 0xefffffff},
		{"the cancel code 0xffffffff", 0xffffffff},
		{"exit 2", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := load(t, exitModule(tc.code), limits())
			_, _, err := callWithin(t, p, `{}`, nil, 20*time.Second)
			if !errors.Is(err, ErrCrashed) {
				t.Fatalf("err = %v, want ErrCrashed", err)
			}
		})
	}
}

// TestCheckSectionsClosedImports: the import check holds a closed list. A WASI preview 1 name off
// the list, a name from another WASI module and a ct name off the list are refused; every name on
// the list passes, the sock_* names included.
func TestCheckSectionsClosedImports(t *testing.T) {
	refused := []struct{ mod, field string }{
		{"wasi_snapshot_preview1", "fd_frobnicate"},
		{"wasi_snapshot_preview1", ""},
		{"wasi_snapshot_preview1", "FD_WRITE"},
		{"wasi_snapshot_preview1", "thread_spawn"},
		{"wasi_unstable", "fd_write"},
		{"wasi", "fd_write"},
		{"ct", "exec"},
		{"env", "fetch"},
	}
	for _, tc := range refused {
		if err := checkSections(module(typeVoid, importFunc0(tc.mod, tc.field))); err == nil {
			t.Errorf("import %q from %q accepted", tc.field, tc.mod)
		}
	}
	if len(preview1Imports) != 46 {
		t.Errorf("the preview 1 list holds %d names, want the 46 of the specification", len(preview1Imports))
	}
	for field := range preview1Imports {
		if err := checkSections(module(typeVoid, importFunc0("wasi_snapshot_preview1", field))); err != nil {
			t.Errorf("preview 1 import %q refused: %v", field, err)
		}
	}
	for _, field := range []string{"sock_accept", "sock_recv", "sock_send", "sock_shutdown"} {
		if !preview1Imports[field] {
			t.Errorf("%s is off the list", field)
		}
	}
	for field := range hostImports {
		if err := checkSections(module(typeVoid, importFunc0("ct", field))); err != nil {
			t.Errorf("ct import %q refused: %v", field, err)
		}
	}
}

// TestLoadRefusesUnknownPreview1Import: Load refuses a module that imports a preview 1 name off the
// list, with an error that names the module and the function.
func TestLoadRefusesUnknownPreview1Import(t *testing.T) {
	wasm := module(typesFetch, importFunc0("wasi_snapshot_preview1", "fd_frobnicate"), section(3, []byte{0x01, 0x01}), onePage,
		section(7, []byte{0x01}, name("_start"), []byte{0x00, 0x01}), section(10, []byte{0x01, 0x02, 0x00, 0x0b}))
	_, err := Load(context.Background(), sharedCache, wasm, limits())
	if err == nil || !strings.Contains(err.Error(), "fd_frobnicate") || !strings.Contains(err.Error(), "wasi_snapshot_preview1") {
		t.Fatalf("Load: %v, want an error naming wasi_snapshot_preview1 and fd_frobnicate", err)
	}
}
