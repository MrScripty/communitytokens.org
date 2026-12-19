//go:build darwin || linux || windows

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
)

// secretPipe returns the number of a descriptor (on Windows, a handle's value) that reads what was
// written to a pipe, as a supervisor passes one to its child, and the pipe's write end, still
// open. The descriptor is a duplicate, so run may close it without touching a file the test holds.
func secretPipe(t *testing.T, content string) (int, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	if _, err := w.WriteString(content); err != nil {
		t.Fatal(err)
	}
	fd := dupFD(t, r)
	_ = r.Close()
	return fd, w
}

// closedPipe returns a descriptor holding content whose write end is closed, so a read ends.
func closedPipe(t *testing.T, content string) int {
	fd, w := secretPipe(t, content)
	_ = w.Close()
	return fd
}

// fdFlags are the flags that read a secret from an inherited descriptor, with the secret each
// hands the agent.
var fdFlags = []struct {
	flag, noun string
	got        func(agent.Env) string
}{
	{"--token-fd", "box token", func(e agent.Env) string { return e.Token }},
	{"--engine-key-fd", "engine key", func(e agent.Env) string { return e.EngineKey }},
}

// TestSecretFD: run FLAG N reads the secret from the first line of descriptor N, hands it to the
// agent and closes the descriptor, for each descriptor flag. Standard output and error, negative
// numbers and descriptors that are not open are refused, and no message repeats what the
// descriptor held.
func TestSecretFD(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	stdout, stderr := stdFDs()
	for _, f := range fdFlags {
		for _, tc := range []struct {
			name   string
			fd     func() int
			code   int
			want   string
			errOut string
		}{
			{"first line", func() int { return closedPipe(t, "ctt_fromfd\nignored\n") }, 0, "ctt_fromfd", ""},
			{"no newline", func() int { return closedPipe(t, "ctt_fromfd") }, 0, "ctt_fromfd", ""},
			{"empty", func() int { return closedPipe(t, "") }, 1, "", f.flag + ": " + fdWord},
			{"blank line", func() int { return closedPipe(t, "\nctt_second\n") }, 1, "", "held no " + f.noun + " on its first line"},
			{"control character", func() int { return closedPipe(t, "ctt_a\x01b\n") }, 1, "", "is no " + f.noun + "; "},
			{"standard output", func() int { return stdout }, 2, "", f.flag + " " + strconv.Itoa(stdout) + " is standard output or standard error"},
			{"standard error", func() int { return stderr }, 2, "", f.flag + " " + strconv.Itoa(stderr) + " is standard output or standard error"},
			{"negative", func() int { return -5 }, 2, "", f.flag + " must be a descriptor number, 0 or more"},
			{"not open", func() int { fd := closedPipe(t, ""); closeFD(fd); return fd }, 1, "", ": " + fdWord + " is not open"},
		} {
			t.Run(f.flag+"/"+tc.name, func(t *testing.T) {
				seen := stubAgents(t, strings.NewReader(""))
				fd := tc.fd()
				var out, errOut bytes.Buffer
				code := run(context.Background(), []string{"run", f.flag, strconv.Itoa(fd), "--config", config}, &out, &errOut)
				if code != tc.code || !strings.Contains(errOut.String(), tc.errOut) {
					t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out.String(), errOut.String())
				}
				if tc.code == 0 && (len(*seen) != 1 || f.got((*seen)[0]) != tc.want) {
					t.Fatalf("agent got %+v", *seen)
				}
				if tc.code != 0 && len(*seen) != 0 {
					t.Fatal("the agent ran")
				}
				for _, s := range []string{"ctt_fromfd", "ctt_second", "ctt_a"} {
					if strings.Contains(out.String()+errOut.String(), s) {
						t.Fatalf("output repeats the descriptor's content: %q %q", out.String(), errOut.String())
					}
				}
			})
		}

		// Run closes the descriptor once it has read the line: the supervisor's end of the pipe,
		// kept open, then has no reader left.
		t.Run(f.flag+"/closes", func(t *testing.T) {
			seen := stubAgents(t, strings.NewReader(""))
			fd, w := secretPipe(t, "ctt_fromfd\n")
			if code := run(context.Background(), []string{"run", f.flag, strconv.Itoa(fd), "--config", config}, io.Discard, io.Discard); code != 0 ||
				len(*seen) != 1 || f.got((*seen)[0]) != "ctt_fromfd" {
				t.Fatalf("exit %d, agent got %+v", code, *seen)
			}
			if _, err := w.WriteString("x"); !readerGone(err) {
				t.Fatalf("writing after run read the secret: %v; want a closed pipe, since run closes its descriptor", err)
			}
		})
	}
}

// TestSecretFDShapes: the two secrets differ in shape. A box token is trimmed and must start with
// ctt_; an engine key keeps its spaces, so one with a space inside is refused, and it may be any
// visible ASCII.
func TestSecretFDShapes(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		flag, in string
		code     int
		want     string
		errOut   string
	}{
		{"--token-fd", " ctt_fromfd\t\r\nmore\n", 0, "ctt_fromfd", ""},
		{"--token-fd", "hunter2\n", 1, "", "is no box token; box tokens start with ctt_"},
		{"--engine-key-fd", "ek_secret-Key.1\r\nignored\n", 0, "ek_secret-Key.1", ""},
		{"--engine-key-fd", "has space\n", 1, "", "is no engine key; a key is visible ASCII with no spaces"},
		{"--engine-key-fd", " ek_lead\n", 1, "", "is no engine key"},
	} {
		seen := stubAgents(t, strings.NewReader(""))
		var out, errOut bytes.Buffer
		code := run(context.Background(), []string{"run", tc.flag, strconv.Itoa(closedPipe(t, tc.in)), "--config", config}, &out, &errOut)
		if code != tc.code || !strings.Contains(errOut.String(), tc.errOut) {
			t.Errorf("%s %q: exit %d, stderr %q", tc.flag, tc.in, code, errOut.String())
			continue
		}
		if tc.code == 0 && (len(*seen) != 1 || (*seen)[0].Token+(*seen)[0].EngineKey != tc.want) {
			t.Errorf("%s %q: agent got %+v", tc.flag, tc.in, *seen)
		}
		for _, s := range []string{"hunter2", "has space", "ek_"} {
			if strings.Contains(out.String()+errOut.String(), s) {
				t.Errorf("%s: output repeats %q: %q", tc.flag, s, errOut.String())
			}
		}
	}
}

// TestSecretFDOnStatus: status probes without either secret and takes neither descriptor flag.
func TestSecretFDOnStatus(t *testing.T) {
	for _, f := range fdFlags {
		var errOut bytes.Buffer
		if code := run(context.Background(), []string{"status", f.flag, "3"}, io.Discard, &errOut); code != 2 ||
			!strings.Contains(errOut.String(), "flag provided but not defined: -"+strings.TrimPrefix(f.flag, "--")) {
			t.Errorf("status %s: exit %d, stderr %q", f.flag, code, errOut.String())
		}
	}
}
