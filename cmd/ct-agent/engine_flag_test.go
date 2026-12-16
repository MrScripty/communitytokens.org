package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
)

// TestRunEngineFlag: run takes --engine as enroll and configure do, a port or a loopback URL, and
// hands it to the agent, which serves from it for that run only. status takes no --engine.
func TestRunEngineFlag(t *testing.T) {
	var seen []agent.Env
	runAgent = func(_ context.Context, env agent.Env) error {
		seen = append(seen, env)
		return nil
	}
	t.Cleanup(func() { runAgent = agent.Run })
	config := filepath.Join(t.TempDir(), "config.json")
	for _, v := range []string{"8080", ":8080", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		seen = nil
		var out, errOut bytes.Buffer
		if code := run(context.Background(), []string{"run", "--engine", v, "--config", config}, &out, &errOut); code != 0 ||
			len(seen) != 1 || seen[0].EngineURL != v {
			t.Errorf("run --engine %s: exit %d, agent got %+v, stderr %q", v, code, seen, errOut.String())
		}
	}
	seen = nil
	if code := run(context.Background(), []string{"run", "--config", config}, io.Discard, io.Discard); code != 0 ||
		len(seen) != 1 || seen[0].EngineURL != "" {
		t.Errorf("run without --engine: exit %d, agent got %+v", code, seen)
	}
	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"status", "--engine", "8080"}, io.Discard, &errOut); code != 2 ||
		!strings.Contains(errOut.String(), "flag provided but not defined: -engine") {
		t.Errorf("status --engine: exit %d, stderr %q", code, errOut.String())
	}
	var out bytes.Buffer
	if code := run(context.Background(), []string{"run", "--help"}, &out, io.Discard); code != 0 ||
		!strings.Contains(out.String(), "Usage: ct-agent run [--keep-alive DURATION] [--engine URL] [--config PATH]") ||
		!strings.Contains(out.String(), "-engine port or URL") ||
		!strings.Contains(strings.Join(strings.Fields(out.String()), " "), "for this run only; config.json keeps the saved address") {
		t.Errorf("run --help: exit %d\n%s", code, out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"help"}, &out, io.Discard); code != 0 ||
		!strings.Contains(out.String(), "ct-agent run [--keep-alive DURATION] [--engine URL]") {
		t.Errorf("help: exit %d\n%s", code, out.String())
	}
}
