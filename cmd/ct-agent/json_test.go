package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/agent/event"
)

// jsonLines decodes stdout as JSON lines.
func jsonLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var ms []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q (all: %q)", l, out)
		}
		ms = append(ms, m)
	}
	return ms
}

// TestJSONOutput: with --json, standard output holds JSON lines only, and the last is the result or
// an error with a stable code, a message and the exit code the process ends with. Human text goes
// to standard error.
func TestJSONOutput(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "config.json")
	bad := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args   []string
		code   int
		typ    string
		errorC string // the error code when typ is error
		errOut string
	}{
		{[]string{"version", "--json"}, 0, "version", "", ""},
		{[]string{"status", "--json", "--config", missing}, 3, "error", event.CodeNotEnrolled, "Not enrolled"},
		{[]string{"status", "--config", bad, "--json"}, 3, "error", event.CodeConfigInvalid, "ct-agent: reading"},
		{[]string{"configure", "--json", "--model", "m", "--config", missing}, 3, "error", event.CodeNotEnrolled, "ct-agent: not enrolled"},
		{[]string{"serve", "--json"}, 2, "error", event.CodeUsage, `unknown command "serve"`},
		{[]string{"status", "--json", "--bogus"}, 2, "error", event.CodeUsage, "flag provided but not defined: -bogus"},
		{[]string{"status", "--json", "extra"}, 2, "error", event.CodeUsage, "Usage: ct-agent status"},
		{[]string{"enroll", "CODE", "--json", "--model", "m", "--server", "http://example.com", "--config", missing}, 2, "error",
			event.CodeUsage, "must use https"},
		{[]string{"enroll", "CODE", "--json", "--engine", "8080", "--config", missing}, 2, "error", event.CodeUsage,
			"--json needs --model"},
		{[]string{"configure", "--json", "--config", missing}, 2, "error", event.CodeUsage, "--json needs --model"},
		{[]string{"enroll", "CODE", "--json", "--model", "m", "--engine", "http://192.168.1.5:8080", "--config", missing}, 4,
			"error", event.CodeEngineAddress, "127.0.0.1"},
		{[]string{"run", "--events", "json", "--config", missing}, 3, "error", event.CodeNotEnrolled, "ct-agent: not enrolled"},
		{[]string{"run", "--events=json", "--slots", "5", "--config", missing}, 2, "error", event.CodeUsage, "--slots must be between 0 and 2"},
		{[]string{"run", "--events", "xml", "--config", missing}, 2, "", "", `--events takes json`},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), tc.args, &out, &errOut)
		if code != tc.code || !strings.Contains(errOut.String(), tc.errOut) {
			t.Errorf("%q: exit %d, want %d\nstdout %q\nstderr %q", tc.args, code, tc.code, out.String(), errOut.String())
			continue
		}
		if tc.typ == "" {
			continue
		}
		ms := jsonLines(t, out.String())
		last := ms[len(ms)-1]
		if len(ms) != 1 || last["type"] != tc.typ || last["v"] != 1.0 {
			t.Errorf("%q: stdout %q", tc.args, out.String())
		}
		if tc.typ == "error" && (last["error"] != tc.errorC || last["exit_code"] != float64(tc.code) || last["message"] == "" ||
			last["command"] != tc.args[0]) {
			t.Errorf("%q: error line %v", tc.args, last)
		}
	}
	var out bytes.Buffer
	_ = run(context.Background(), []string{"version", "--json"}, &out, &bytes.Buffer{})
	if v := jsonLines(t, out.String())[0]; v["version"] != agent.Version || v["revision"] != agent.Revision {
		t.Errorf("version %v", v)
	}
}

// TestHumanExitCodesUnchanged: without --json the exit codes stay 0, 1 and 2, as install.sh and
// scripts written for them expect.
func TestHumanExitCodesUnchanged(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"status", "--config", missing}, 1},
		{[]string{"run", "--config", missing}, 1},
		{[]string{"enroll", "CODE", "--engine", "http://192.168.1.5:8080", "--config", missing}, 1},
	} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), tc.args, &out, &errOut); code != tc.code || strings.Contains(out.String(), "{") {
			t.Errorf("%q: exit %d, want %d; stdout %q", tc.args, code, tc.code, out.String())
		}
	}
}

// TestRunEventsFlag: run --events json hands the agent a JSON writer on standard output and moves
// its human lines to standard error; --drain-timeout reaches it, 30s by default, and SIGTERM's
// drain channel goes along. An error the agent returns becomes the last line, with its code.
func TestRunEventsFlag(t *testing.T) {
	var seen []agent.Env
	runAgent = func(_ context.Context, env agent.Env) error {
		seen = append(seen, env)
		_, _ = env.Out.Write([]byte("a human line\n"))
		if env.Events != nil {
			_ = env.Events.Write(&event.Stopped{Box: "sevslaptop", Reason: event.ReasonStopped})
		}
		return nil
	}
	drain := make(chan struct{})
	termDrain = drain
	t.Cleanup(func() { runAgent, termDrain = agent.Run, nil })
	config := filepath.Join(t.TempDir(), "config.json")

	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"run", "--events", "json", "--config", config}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if ms := jsonLines(t, out.String()); len(ms) != 1 || ms[0]["type"] != "stopped" {
		t.Errorf("stdout %q", out.String())
	}
	if errOut.String() != "a human line\n" {
		t.Errorf("stderr %q", errOut.String())
	}
	if env := seen[0]; env.DrainTimeout != 30*time.Second || env.Drain != (<-chan struct{})(drain) {
		t.Errorf("env %+v", env)
	}

	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"run", "--drain-timeout", "2m", "--config", config}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if env := seen[1]; env.DrainTimeout != 2*time.Minute || env.Events != nil || out.String() != "a human line\n" {
		t.Errorf("without --events: env %+v stdout %q", env, out.String())
	}
	for _, bad := range []string{"-1s", "soon"} {
		if code := run(context.Background(), []string{"run", "--drain-timeout", bad, "--config", config}, &out, &errOut); code != 2 {
			t.Errorf("--drain-timeout %s: exit %d", bad, code)
		}
	}

	runAgent = func(context.Context, agent.Env) error {
		return errors.New("something broke")
	}
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"run", "--events", "json", "--config", config}, &out, &errOut); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if ms := jsonLines(t, out.String()); ms[0]["error"] != event.CodeInternal || ms[0]["message"] != "something broke" {
		t.Errorf("stdout %q", out.String())
	}
}

// TestJSONAsksNothing: enroll and configure with --json never read a terminal or standard input.
func TestJSONAsksNothing(t *testing.T) {
	opened := false
	openTTY = func() (*os.File, error) {
		opened = true
		return nil, errors.New("no terminal")
	}
	t.Cleanup(func() { openTTY = defaultOpenTTY })
	missing := filepath.Join(t.TempDir(), "config.json")
	for _, args := range [][]string{
		{"configure", "--json", "--model", "m", "--config", missing},
		{"enroll", "CODE", "--json", "--model", "m", "--engine", "http://192.168.1.5:8080", "--config", missing},
	} {
		_ = run(context.Background(), args, &bytes.Buffer{}, &bytes.Buffer{})
	}
	if opened {
		t.Error("--json opened the terminal")
	}
	_ = run(context.Background(), []string{"configure", "--model", "m", "--config", missing}, &bytes.Buffer{}, &bytes.Buffer{})
	if !opened {
		t.Error("configure without --json did not look for the terminal")
	}
}

// TestWatchSignals: Ctrl-C stops at once. SIGTERM asks run to drain, and a second signal then stops
// at once; other commands stop at once on SIGTERM too. Once stopped, the signals go back to their
// default action, so another ends the program.
func TestWatchSignals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drains  bool
		sigs    []os.Signal
		drained bool
		stopped bool
	}{
		{"Ctrl-C on run", true, []os.Signal{os.Interrupt}, false, true},
		{"SIGTERM on run", true, []os.Signal{syscall.SIGTERM}, true, false},
		{"SIGTERM then Ctrl-C on run", true, []os.Signal{syscall.SIGTERM, os.Interrupt}, true, true},
		{"SIGTERM twice on run", true, []os.Signal{syscall.SIGTERM, syscall.SIGTERM}, true, true},
		{"SIGTERM on enroll", false, []os.Signal{syscall.SIGTERM}, false, true},
	} {
		sigs := make(chan os.Signal, 4)
		drain := make(chan struct{})
		stoppedC := make(chan struct{})
		reset := make(chan struct{})
		go watchSignals(sigs, tc.drains, drain, func() { close(stoppedC) }, func() { close(reset) })
		for _, s := range tc.sigs {
			sigs <- s
		}
		isClosed := func(c chan struct{}) bool {
			select {
			case <-c:
				return true
			case <-time.After(200 * time.Millisecond):
				return false
			}
		}
		if got := isClosed(drain); got != tc.drained {
			t.Errorf("%s: drained %v, want %v", tc.name, got, tc.drained)
		}
		if got := isClosed(stoppedC); got != tc.stopped {
			t.Errorf("%s: stopped %v, want %v", tc.name, got, tc.stopped)
		}
		if got := isClosed(reset); got != tc.stopped {
			t.Errorf("%s: signals reset %v, want %v", tc.name, got, tc.stopped)
		}
	}
}

// TestUsageNamesJSON: the usage text and each command's synopsis name the new flags.
func TestUsageNamesJSON(t *testing.T) {
	var out bytes.Buffer
	_ = run(context.Background(), []string{"help"}, &out, &bytes.Buffer{})
	for _, s := range []string{"--json", "--events json", "--drain-timeout DURATION", "SIGTERM"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("usage lacks %q:\n%s", s, out.String())
		}
	}
	for cmd, s := range map[string]string{
		"status":    "Usage: ct-agent status [--json] [--config PATH]",
		"configure": "Usage: ct-agent configure [--engine URL] [--model NAME] [--engine-key-fd N] [--json] [--config PATH]",
		"enroll":    "Usage: ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME] [--no-save-token] [--token-stdin | --token-fd N] [--engine-key-fd N] [--json] [--config PATH]",
		"run":       "Usage: ct-agent run [--keep-alive DURATION] [--rescan-every DURATION] [--token-stdin | --token-fd N] [--engine-key-fd N] [--events json] [--drain-timeout DURATION] [--config PATH]",
	} {
		out.Reset()
		if code := run(context.Background(), []string{cmd, "--help"}, &out, &bytes.Buffer{}); code != 0 || !strings.Contains(out.String(), s) {
			t.Errorf("%s --help: exit %d\n%s", cmd, code, out.String())
		}
	}
}
