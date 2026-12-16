//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// tokenPipe returns the number of a descriptor that reads what was written to a pipe, as a
// supervisor passes one to its child. The descriptor is a duplicate, so run may close it without
// touching a file the test holds.
func tokenPipe(t *testing.T, content string) int {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(content); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	fd, err := syscall.Dup(int(r.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return fd
}

// TestTokenFD: run --token-fd N reads the box token from the first line of descriptor N and closes
// it. Standard output and error are refused, as is a descriptor that is not open, and no message
// repeats what the descriptor held.
func TestTokenFD(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		name   string
		fd     func() int
		code   int
		token  string
		errOut string
	}{
		{"pipe", func() int { return tokenPipe(t, "ctt_fromfd\n") }, 0, "ctt_fromfd", ""},
		{"trimmed", func() int { return tokenPipe(t, " ctt_fromfd\t\r\nmore\n") }, 0, "ctt_fromfd", ""},
		{"empty", func() int { return tokenPipe(t, "") }, 1, "", "--token-fd: descriptor"},
		{"no token", func() int { return tokenPipe(t, "hunter2\n") }, 1, "", "box tokens start with ctt_"},
		{"standard output", func() int { return 1 }, 2, "", "--token-fd 1 is standard output or standard error"},
		{"standard error", func() int { return 2 }, 2, "", "--token-fd 2 is standard output or standard error"},
		{"negative", func() int { return -5 }, 2, "", "--token-fd must be a descriptor number"},
		{"not open", func() int { fd := tokenPipe(t, ""); _ = syscall.Close(fd); return fd }, 1, "", ": descriptor is not open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := stubAgents(t, strings.NewReader(""))
			fd := tc.fd()
			var out, errOut bytes.Buffer
			code := run(context.Background(), []string{"run", "--token-fd", strconv.Itoa(fd), "--config", config}, &out, &errOut)
			if code != tc.code || !strings.Contains(errOut.String(), tc.errOut) {
				t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out.String(), errOut.String())
			}
			if tc.code == 0 && (len(*seen) != 1 || (*seen)[0].Token != tc.token) {
				t.Fatalf("agent got %+v", *seen)
			}
			if tc.code != 0 && len(*seen) != 0 {
				t.Fatal("the agent ran")
			}
			if strings.Contains(out.String()+errOut.String(), "ctt_fromfd") || strings.Contains(errOut.String(), "hunter2") {
				t.Fatal("output repeats the descriptor's content")
			}
		})
	}

	// Run closes the descriptor once it has read the line: the supervisor's end of the pipe, kept
	// open, then has no reader left.
	seen := stubAgents(t, strings.NewReader(""))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	fd, err := syscall.Dup(int(r.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if _, err := w.WriteString("ctt_fromfd\n"); err != nil {
		t.Fatal(err)
	}
	if code := run(context.Background(), []string{"run", "--token-fd", strconv.Itoa(fd), "--config", config}, io.Discard, io.Discard); code != 0 ||
		len(*seen) != 1 || (*seen)[0].Token != "ctt_fromfd" {
		t.Fatalf("exit %d, agent got %+v", code, *seen)
	}
	if _, err := w.WriteString("x"); !errors.Is(err, syscall.EPIPE) {
		t.Fatalf("writing after run read the token: %v; want EPIPE, since run closes its descriptor", err)
	}
}
