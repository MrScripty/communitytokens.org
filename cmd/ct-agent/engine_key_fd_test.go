//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
)

// keyPipe returns the read end's descriptor of a pipe holding content, closed when the test ends.
func keyPipe(t *testing.T, content string) int {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := w.WriteString(content); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	return int(r.Fd())
}

// TestEngineKeyFD: run, enroll and configure read the engine key from the descriptor's first line
// and hand it to the agent; nothing they print repeats it.
func TestEngineKeyFD(t *testing.T) {
	var seen []agent.Env
	runAgent = func(_ context.Context, env agent.Env) error {
		seen = append(seen, env)
		return nil
	}
	t.Cleanup(func() { runAgent = agent.Run })
	fd := keyPipe(t, "ek_secret-Key.1\nignored\n")
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"run", "--engine-key-fd", strconv.Itoa(fd), "--config", t.TempDir() + "/c.json"}, &out, &errOut)
	if code != 0 || len(seen) != 1 || seen[0].EngineKey != "ek_secret-Key.1" {
		t.Fatalf("exit %d, env %+v, stderr %q", code, seen, errOut.String())
	}
	if strings.Contains(out.String()+errOut.String(), "ek_secret") {
		t.Fatalf("the key was printed: %q %q", out.String(), errOut.String())
	}
}

// TestEngineKeyFDRefusals: each bad descriptor or key is refused with a reason that never repeats
// the descriptor's content, and status, which probes without a key, has no such flag.
func TestEngineKeyFDRefusals(t *testing.T) {
	runAgent = func(context.Context, agent.Env) error { t.Fatal("run started"); return nil }
	t.Cleanup(func() { runAgent = agent.Run })
	cfg := t.TempDir() + "/c.json"
	for _, tc := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"run", "--engine-key-fd", "-1"}, 2, "descriptor number, 0 or more"},
		{[]string{"run", "--engine-key-fd", "1"}, 2, "standard output or standard error"},
		{[]string{"run", "--engine-key-fd", "2"}, 2, "standard output or standard error"},
		{[]string{"run", "--engine-key-fd", "987"}, 1, "--engine-key-fd 987: descriptor is not open"},
		{[]string{"run", "--engine-key-fd", strconv.Itoa(keyPipe(t, "\n"))}, 1, "held no engine key"},
		{[]string{"run", "--engine-key-fd", strconv.Itoa(keyPipe(t, "has space\n"))}, 1, "is no engine key"},
		{[]string{"run", "--engine-key-fd", strconv.Itoa(keyPipe(t, "bad\x01key\n"))}, 1, "is no engine key"},
		{[]string{"status", "--engine-key-fd", "3"}, 2, "flag provided but not defined"},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), append(tc.args, "--config", cfg), &out, &errOut)
		if code != tc.code || !strings.Contains(errOut.String(), tc.msg) {
			t.Errorf("%q: exit %d, stderr %q", tc.args, code, errOut.String())
		}
		if strings.Contains(errOut.String(), "has space") || strings.Contains(errOut.String(), "bad\x01") {
			t.Errorf("%q: the key was repeated: %q", tc.args, errOut.String())
		}
	}
}
