//go:build wasip1

package main

// The raw cases call the host module's fetch and fetch_read imports directly, with offsets and
// lengths plugkit never sends, so the sandbox tests can check the host functions against a guest
// that controls their arguments. Each case prints the return values it saw, separated by spaces.

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"
)

//go:wasmimport ct fetch
func rawFetch(req uint32, reqLen uint32) int32

//go:wasmimport ct fetch_read
func rawFetchRead(out uint32, outCap uint32) int32

//go:wasmimport wasi_snapshot_preview1 sock_accept
func rawSockAccept(fd uint32, flags uint32, roFd uint32) uint32

const rawRequest = `{"method":"GET","url":"https://api.test.example/raw"}`

// addr is the offset of b's first byte in the guest's linear memory.
func addr(b []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&b[0]))) }

func fetchRaw() int32 {
	b := []byte(rawRequest)
	return rawFetch(addr(b), uint32(len(b)))
}

// rawCase runs one raw case. ok is false when do names none.
func rawCase(do string) (text string, ok bool, err error) {
	var got []int32
	buf := make([]byte, 1<<20)
	switch do {
	case "not_utf8":
		return "a\xffb", true, nil
	case "not_utf8_error":
		return "", true, errors.New("a\xffb")
	case "read_none":
		got = append(got, rawFetchRead(addr(buf), uint32(len(buf))))
	case "read_small":
		n := fetchRaw()
		got = append(got, n, rawFetchRead(addr(buf), uint32(n-1)), rawFetchRead(addr(buf), uint32(n)))
		if !strings.HasPrefix(string(buf[:n]), `{"status":200`) {
			return "", true, fmt.Errorf("fetch_read copied %q", buf[:n])
		}
	case "read_twice":
		n := fetchRaw()
		got = append(got, n, rawFetchRead(addr(buf), uint32(n)), rawFetchRead(addr(buf), uint32(n)))
	case "read_out_of_range":
		n := fetchRaw()
		got = append(got, n, rawFetchRead(0xffffff00, uint32(n)), rawFetchRead(0xfffffff0, 0xffffffff))
	case "request_out_of_range":
		got = append(got, rawFetch(0xffffff00, 512), rawFetch(1, 0xffffffff), rawFetch(addr(buf), 0))
	case "request_too_large":
		big := make([]byte, 1<<20+1)
		got = append(got, rawFetch(addr(big), uint32(len(big))))
	case "sock_accept":
		// A listener would sit on a preopened fd after stdio (0 to 2), where Go finds it. The
		// guest reports the errno of sock_accept on fds 3 to 8; zero would mean a connection.
		var out [4]byte
		for fd := uint32(3); fd <= 8; fd++ {
			got = append(got, int32(rawSockAccept(fd, 0, addr(out[:]))))
		}
	default:
		return "", false, nil
	}
	parts := make([]string, len(got))
	for i, n := range got {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, " "), true, nil
}
