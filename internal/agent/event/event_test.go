package event

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFieldNames pins every JSON line's type and keys: a supervisor reads them by name, so a
// rename breaks it. A new field is added here and to docs/architecture/3-components-agent.md
// together; a field is never renamed or removed while the schema version stays 1.
func TestFieldNames(t *testing.T) {
	head := []string{"v", "type", "time"}
	one, two := 1, 2
	for _, tc := range []struct {
		ev   Event
		typ  string
		keys []string // besides v, type and time, with every optional field set
	}{
		{&Starting{Models: []string{"m"}}, "starting", []string{"box", "server", "config", "agent_version", "engine_url", "models"}},
		{&EngineDetected{}, "engine_detected", []string{"engine", "models", "capabilities", "recovered"}},
		{&EngineLost{}, "engine_lost", []string{"engine_url", "reason"}},
		{&Connected{}, "connected", []string{"box", "api", "models"}},
		{&ModelsChanged{}, "models_changed", []string{"models", "count"}},
		{&Disconnected{}, "disconnected", []string{"reason", "was_connected", "token_refused", "retry_in_ms"}},
		{&Call{Request: 3, Model: "m", Status: 200, Error: "e", TokensIn: &one, TokensOut: &two}, "call",
			[]string{"request", "endpoint", "model", "status", "outcome", "error", "tokens_in", "tokens_out", "duration_ms"}},
		{&ShuttingDown{DrainTimeoutMS: 1}, "shutting_down", []string{"mode", "in_flight", "drain_timeout_ms"}},
		{&Stopped{}, "stopped", []string{"box", "reason"}},
		{&Version{}, "version", []string{"version", "revision"}},
		{&Status{BoxStatusError: "e"}, "status", []string{"box", "server", "api", "models", "allow_tools", "allow_endpoints",
			"vouched_only", "engine", "box_status", "box_status_error", "box_token_source", "config"}},
		{&Configured{}, "configured", []string{"box", "config", "engine", "models", "allow_tools", "allow_endpoints", "vouched_only"}},
		{&Confirm{}, "confirm", []string{"confirm_code", "expires_at"}},
		{&Enrolled{}, "enrolled", []string{"box", "server", "api", "card", "config", "engine", "models", "allow_tools",
			"allow_endpoints", "vouched_only"}},
		{&Failure{}, "error", []string{"command", "error", "message", "exit_code"}},
	} {
		if got := tc.ev.Kind(); got != tc.typ {
			t.Errorf("%T: type %q, want %q", tc.ev, got, tc.typ)
		}
		var buf bytes.Buffer
		w := NewWriter(&buf, func() time.Time { return time.Date(2026, 12, 15, 21, 4, 5, 6e6, time.UTC) })
		if err := w.Write(tc.ev); err != nil {
			t.Fatal(err)
		}
		line := buf.String()
		if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
			t.Errorf("%s: not one line: %q", tc.typ, line)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%s: %v", tc.typ, err)
		}
		want := append(slices.Clone(head), tc.keys...)
		slices.Sort(want)
		got := slices.Sorted(maps.Keys(m))
		if !slices.Equal(got, want) {
			t.Errorf("%s: keys %q, want %q", tc.typ, got, want)
		}
		if string(m["v"]) != "1" || string(m["type"]) != `"`+tc.typ+`"` || string(m["time"]) != `"2026-12-15T21:04:05.006Z"` {
			t.Errorf("%s: head %s %s %s", tc.typ, m["v"], m["type"], m["time"])
		}
	}
}

// TestNestedFieldNames pins the keys of the engine objects inside status and the other lines.
func TestNestedFieldNames(t *testing.T) {
	for _, tc := range []struct {
		v    any
		keys []string
	}{
		{Engine{Version: "1"}, []string{"name", "version", "url"}},
		{StatusEngine{Name: "n", Version: "1", Missing: []string{"m"}, Error: "e"},
			[]string{"url", "answering", "name", "version", "missing", "error"}},
	} {
		b, _ := json.Marshal(tc.v)
		var m map[string]json.RawMessage
		_ = json.Unmarshal(b, &m)
		got, want := slices.Sorted(maps.Keys(m)), slices.Sorted(slices.Values(tc.keys))
		if !slices.Equal(got, want) {
			t.Errorf("%T: keys %q, want %q", tc.v, got, want)
		}
	}
}

// TestOptionalFieldsLeftOut: a call the engine gave no token counts for carries none, rather than
// 0, as the ledger leaves a missing count empty. Lists stay arrays, never null.
func TestOptionalFieldsLeftOut(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, time.Now)
	_ = w.Write(&Call{Endpoint: "/v1/chat/completions", Outcome: OutcomeCancelled})
	_ = w.Write(&Connected{Box: "b"})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	for _, k := range []string{"tokens_in", "tokens_out", "status", "model", "error", "request"} {
		if strings.Contains(lines[0], `"`+k+`"`) {
			t.Errorf("call without %s carries it: %s", k, lines[0])
		}
	}
	if !strings.Contains(lines[1], `"models":[]`) {
		t.Errorf("connected without models: %s", lines[1])
	}
}

// TestModelsChanged: a models_changed line names the shared models and counts them; with none
// left the list is an empty array and the count 0.
func TestModelsChanged(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, time.Now)
	_ = w.Write(&ModelsChanged{Models: []string{"alpha", "beta"}, Count: 2})
	_ = w.Write(&ModelsChanged{})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	for i, want := range []string{`"type":"models_changed"`, `"models":["alpha","beta"]`, `"count":2`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("%d: %s lacks %s", i, lines[0], want)
		}
	}
	if !strings.Contains(lines[1], `"models":[]`) || !strings.Contains(lines[1], `"count":0`) {
		t.Errorf("none left: %s", lines[1])
	}
}

// TestWriterKeepsLinesWhole: calls finish on many goroutines at once, and each line stays whole.
func TestWriterKeepsLinesWhole(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, time.Now)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			_ = w.Write(&Call{Request: int64(i), Endpoint: "/v1/chat/completions", Outcome: OutcomeCompleted})
		})
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 50 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Fatalf("broken line %q", l)
		}
	}
}

// TestExitCodes: each error code has its exit code, and an unknown code is 1.
func TestExitCodes(t *testing.T) {
	for code, want := range map[string]int{
		CodeUsage: 2, CodeNotEnrolled: 3, CodeConfigInvalid: 3, CodeEngineAddress: 4, CodeEngineUnavailable: 4,
		CodeModelUnavailable: 4, CodeGatewayUnreachable: 5, CodeGatewayRefused: 5, CodeTokenRefused: 5, CodeBoxDisabled: 5,
		CodeConfirmTimeout: 5, CodeLocked: 6, CodeStopped: 1, CodeInternal: 1, "": 0, "something new": 1,
	} {
		if got := ExitCode(code); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", code, got, want)
		}
	}
}
