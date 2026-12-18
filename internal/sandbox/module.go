package sandbox

import (
	"errors"
	"fmt"
)

// maxTableEntries bounds the one table a module may declare. A table entry is 8 bytes of host
// memory outside the memory cap, so the bound holds a table to 512 KiB. The Go test plugin
// declares 7 310 entries with no maximum; with reference types off no instruction grows a table,
// so its minimum is its size.
const maxTableEntries = 1 << 16

// hostImports are the functions of the host module "ct" a plugin may import.
var hostImports = map[string]bool{"fetch": true, "fetch_read": true}

// preview1Imports are the functions of the module "wasi_snapshot_preview1" a plugin may import:
// the 46 functions of the WASI preview 1 specification
// (https://github.com/WebAssembly/WASI/blob/main/legacy/preview1/docs.md), the same names wazero
// registers in internal/wasip1 (v1.12.0). The sock_* names stay on the list since any Go guest
// that links net imports them; the module config gives the guest no socket, so each fails
// (TestGuestHasNoListener).
var preview1Imports = map[string]bool{
	"args_get":                true,
	"args_sizes_get":          true,
	"clock_res_get":           true,
	"clock_time_get":          true,
	"environ_get":             true,
	"environ_sizes_get":       true,
	"fd_advise":               true,
	"fd_allocate":             true,
	"fd_close":                true,
	"fd_datasync":             true,
	"fd_fdstat_get":           true,
	"fd_fdstat_set_flags":     true,
	"fd_fdstat_set_rights":    true,
	"fd_filestat_get":         true,
	"fd_filestat_set_size":    true,
	"fd_filestat_set_times":   true,
	"fd_pread":                true,
	"fd_prestat_dir_name":     true,
	"fd_prestat_get":          true,
	"fd_pwrite":               true,
	"fd_read":                 true,
	"fd_readdir":              true,
	"fd_renumber":             true,
	"fd_seek":                 true,
	"fd_sync":                 true,
	"fd_tell":                 true,
	"fd_write":                true,
	"path_create_directory":   true,
	"path_filestat_get":       true,
	"path_filestat_set_times": true,
	"path_link":               true,
	"path_open":               true,
	"path_readlink":           true,
	"path_remove_directory":   true,
	"path_rename":             true,
	"path_symlink":            true,
	"path_unlink_file":        true,
	"poll_oneoff":             true,
	"proc_exit":               true,
	"proc_raise":              true,
	"random_get":              true,
	"sched_yield":             true,
	"sock_accept":             true,
	"sock_recv":               true,
	"sock_send":               true,
	"sock_shutdown":           true,
}

const (
	sectionImport = 2
	sectionTable  = 4

	importFunc = 0x00

	limitsMin    = 0x00
	limitsMinMax = 0x01
)

var errTruncated = errors.New("truncated module")

// checkSections reads the import and table sections of a module that wazero has compiled. It
// refuses an import other than a function on preview1Imports or ct.fetch and ct.fetch_read, more than
// one table, and a table whose minimum or maximum passes maxTableEntries.
func checkSections(wasm []byte) error {
	r := reader{b: wasm}
	if _, ok := r.bytes(8); !ok { // magic and version, which the compile checked
		return errTruncated
	}
	for !r.done() {
		id, ok := r.byte()
		if !ok {
			return errTruncated
		}
		size, ok := r.u32()
		if !ok {
			return errTruncated
		}
		body, ok := r.bytes(int(size))
		if !ok {
			return errTruncated
		}
		var err error
		switch id {
		case sectionImport:
			err = checkImports(reader{b: body})
		case sectionTable:
			err = checkTables(reader{b: body})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func checkImports(r reader) error {
	n, ok := r.u32()
	if !ok {
		return errTruncated
	}
	for range n {
		mod, ok1 := r.name()
		field, ok2 := r.name()
		kind, ok3 := r.byte()
		if !ok1 || !ok2 || !ok3 {
			return errTruncated
		}
		if kind != importFunc {
			return fmt.Errorf("imports a non-function from %q", mod)
		}
		if _, ok := r.u32(); !ok {
			return errTruncated
		}
		if !allowedImport(mod, field) {
			return fmt.Errorf("imports %q from %q", field, mod)
		}
	}
	return nil
}

// allowedImport reports whether a plugin may import field from mod: a function of WASI preview 1
// or one of the host module's own.
func allowedImport(mod, field string) bool {
	switch mod {
	case "wasi_snapshot_preview1":
		return preview1Imports[field]
	case "ct":
		return hostImports[field]
	}
	return false
}

func checkTables(r reader) error {
	n, ok := r.u32()
	if !ok {
		return errTruncated
	}
	if n > 1 {
		return fmt.Errorf("declares %d tables, at most 1", n)
	}
	for range n {
		if _, ok := r.byte(); !ok { // the element type
			return errTruncated
		}
		flag, ok := r.byte()
		if !ok {
			return errTruncated
		}
		if flag != limitsMin && flag != limitsMinMax {
			return fmt.Errorf("table limits flag %#x", flag)
		}
		minimum, ok := r.u32()
		if !ok {
			return errTruncated
		}
		if minimum > maxTableEntries {
			return fmt.Errorf("table minimum %d is over %d", minimum, maxTableEntries)
		}
		if flag == limitsMinMax {
			maximum, ok := r.u32()
			if !ok {
				return errTruncated
			}
			if maximum > maxTableEntries {
				return fmt.Errorf("table maximum %d is over %d", maximum, maxTableEntries)
			}
		}
	}
	return nil
}

// reader walks the bytes of one module or section.
type reader struct {
	b []byte
	i int
}

func (r *reader) done() bool { return r.i >= len(r.b) }

func (r *reader) byte() (byte, bool) {
	if r.i >= len(r.b) {
		return 0, false
	}
	c := r.b[r.i]
	r.i++
	return c, true
}

func (r *reader) bytes(n int) ([]byte, bool) {
	if n < 0 || n > len(r.b)-r.i {
		return nil, false
	}
	s := r.b[r.i : r.i+n]
	r.i += n
	return s, true
}

// u32 reads an unsigned LEB128 value of at most 32 bits.
func (r *reader) u32() (uint32, bool) {
	var v uint32
	for shift := 0; shift < 35; shift += 7 {
		c, ok := r.byte()
		if !ok {
			return 0, false
		}
		if shift == 28 && c > 0x0f {
			return 0, false
		}
		v |= uint32(c&0x7f) << shift
		if c&0x80 == 0 {
			return v, true
		}
	}
	return 0, false
}

func (r *reader) name() (string, bool) {
	n, ok := r.u32()
	if !ok {
		return "", false
	}
	b, ok := r.bytes(int(n))
	return string(b), ok
}
