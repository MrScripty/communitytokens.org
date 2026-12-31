package gateway

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

const badArgs = `{"city":"a\u0001b"}` // refused by the rule checks: an NSFC refusal

// TestNSFCCoolDown: 3 NSFC refusals on one key within an hour pause that key's plugin tool calls for
// 24 hours. The pause answers the fixed refusal and counts nothing; the directory tools stay open.
//
// Serial: it reads the log, which the whole process shares.
func TestNSFCCoolDown(t *testing.T) {
	type step struct {
		wait time.Duration // the fake clock advances this far before the call
		args string
		key  string
		want string // toolRefused, or the node's "sunny"
	}
	const other, otherSecret = "key_other", "ctk_other"
	cases := []struct {
		name  string
		steps []step
		pause bool // a pause log line is expected
	}{
		{"two refusals pass", []step{
			{0, badArgs, toolKey, toolRefused}, {time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, goodArgs, toolKey, "sunny"},
		}, false},
		{"three within the hour pause", []step{
			{0, badArgs, toolKey, toolRefused}, {10 * time.Minute, badArgs, toolKey, toolRefused},
			{10 * time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, goodArgs, toolKey, toolRefused},
		}, true},
		{"three spread over more than an hour do not", []step{
			{0, badArgs, toolKey, toolRefused}, {31 * time.Minute, badArgs, toolKey, toolRefused},
			{31 * time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, goodArgs, toolKey, "sunny"},
		}, false},
		{"the pause ends after 24 hours", []step{
			{0, badArgs, toolKey, toolRefused}, {time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, badArgs, toolKey, toolRefused},
			{24*time.Hour - time.Second, goodArgs, toolKey, toolRefused},
			{2 * time.Second, goodArgs, toolKey, "sunny"},
		}, true},
		{"another key on the same box is unaffected", []step{
			{0, badArgs, toolKey, toolRefused}, {time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, badArgs, toolKey, toolRefused},
			{time.Minute, goodArgs, otherSecret, "sunny"},
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logged bytes.Buffer
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			e := newToolEnv(t)
			e.addKey(other, otherSecret)
			e.mustAdmin("vouch", "key", other)
			e.node("node-a", toolSHA, toolName).answerAll("sunny")
			for _, s := range c.steps {
				e.clock.Advance(s.wait)
				res := e.call(s.key, toolName, s.args)
				if s.want == toolRefused {
					wantToolText(t, res, toolRefused, true)
				} else {
					wantToolText(t, res, s.want, false)
				}
			}
			if got := strings.Count(logged.String(), "steward: key"); got != map[bool]int{true: 1, false: 0}[c.pause] {
				t.Fatalf("pause log lines %d, want pause=%v; log:\n%s", got, c.pause, logged.String())
			}
			if c.pause {
				line := logged.String()
				if !strings.Contains(line, "tool01") && !strings.Contains(line, "ool01") {
					t.Fatalf("pause line %q lacks the key label", line)
				}
				if strings.Contains(line, "a\\u0001b") || strings.Contains(line, "Vancouver") {
					t.Fatalf("pause line carries arguments: %q", line)
				}
			}
		})
	}
}

// TestNSFCCoolDownCountsOnlyTheRefusals: a paused call is not a new refusal, and the directory
// tools still answer a paused key.
func TestNSFCCoolDownCountsOnlyTheRefusals(t *testing.T) {
	t.Parallel()
	e := newToolEnv(t)
	e.node("node-a", toolSHA, toolName).answerAll("sunny")
	for range 3 {
		wantToolText(t, e.call(toolKey, toolName, badArgs), toolRefused, true)
	}
	for range 2 {
		wantToolText(t, e.call(toolKey, toolName, goodArgs), toolRefused, true)
	}
	if got := e.refusals(); len(got) != 1 || got[0] != "key_tool nsfc 3" {
		t.Fatalf("refusals %v, want only key_tool nsfc 3", got)
	}
	if rows := e.toolCallRows(); len(rows) != 0 {
		t.Fatalf("ledger rows %+v, want none for refused calls", rows)
	}
	res := mcpFrom(t, e.gwEnv, "203.0.113.9", mcpListBody, "Authorization", "Bearer "+toolKey)
	if !strings.Contains(string(res.body), "tools") {
		t.Fatalf("tools/list for a paused key: %s", res.body)
	}
}
