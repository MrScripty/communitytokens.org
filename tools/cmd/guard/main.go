// Command guard is the Claude Code PreToolUse hook for the Bash tool. It reads
// the hook JSON on stdin, parses tool_input.command as bash, and denies the
// commands that skip the gates or change main by another route. A denial
// prints the PreToolUse decision JSON and exits 0; an allowed command prints
// nothing. Any failure of the guard itself exits 2 with the reason on stderr,
// which Claude Code treats as a block.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

type hookInput struct {
	Cwd       string `json:"cwd"`
	ToolInput struct {
		Command *string `json:"command"`
	} `json:"tool_input"`
}

type decisionOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func denyJSON(reason string) []byte {
	var d decisionOutput
	d.HookSpecificOutput.HookEventName = "PreToolUse"
	d.HookSpecificOutput.PermissionDecision = "deny"
	d.HookSpecificOutput.PermissionDecisionReason = reason
	b, err := json.Marshal(d)
	if err != nil {
		return nil
	}
	return append(b, '\n')
}

// run returns what to print and the exit code.
func run(stdin io.Reader, branchOf func(string) string) (out []byte, code int) {
	defer func() {
		if r := recover(); r != nil {
			out, code = []byte(fmt.Sprintf("guard: internal error: %v\n", r)), 2
		}
	}()
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return []byte("guard: cannot read stdin: " + err.Error() + "\n"), 2
	}
	var in hookInput
	if err := json.Unmarshal(raw, &in); err != nil || in.ToolInput.Command == nil {
		return denyJSON("guard could not read tool_input.command from the hook input"), 0
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd = "."
	}
	if reason := decide(*in.ToolInput.Command, cwd, branchOf); reason != "" {
		return denyJSON(reason), 0
	}
	return nil, 0
}

func main() {
	// A guard that hangs would be a non-blocking error; fail closed instead.
	time.AfterFunc(30*time.Second, func() {
		fmt.Fprintln(os.Stderr, "guard: timed out")
		os.Exit(2)
	})
	out, code := run(os.Stdin, gitBranch)
	if code != 0 {
		fmt.Fprint(os.Stderr, string(out))
		os.Exit(code)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintln(os.Stderr, "guard: cannot write the decision:", err)
		os.Exit(2)
	}
}
