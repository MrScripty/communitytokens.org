// Command guard is the Claude Code PreToolUse hook for the Bash and Monitor
// tools. It reads the hook JSON on stdin, parses tool_input.command as bash,
// and denies every git or gh state change that is not one of its listed
// forms, with the
// shells, wrappers and runners that could hide one (rules and threat model:
// docs/adr/0007-command-guard.md). A denial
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
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Command *string         `json:"command"`
		WS      json.RawMessage `json:"ws"`
	} `json:"tool_input"`
}

// shellTools are the tools whose tool_input.command runs in a shell: Bash,
// and Monitor, which streams a command's output (or a WebSocket's frames,
// with no shell).
var shellTools = set("Bash", "Monitor")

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
func run(stdin io.Reader, e *env) (out []byte, code int) {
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
	if err := json.Unmarshal(raw, &in); err != nil {
		return denyJSON("W1: the guard could not read tool_input.command from the hook input. " + r0), 0
	}
	if in.ToolName != "" && !shellTools[in.ToolName] {
		return denyJSON("W1: the guard reads the commands of the Bash and Monitor tools, and " + in.ToolName + " reached it. " + r0), 0
	}
	if in.ToolInput.Command == nil {
		if in.ToolName == "Monitor" && len(in.ToolInput.WS) > 0 && string(in.ToolInput.WS) != "null" {
			return nil, 0 // a WebSocket monitor runs no shell command
		}
		return denyJSON("W1: the guard could not read tool_input.command from the hook input. " + r0), 0
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd = "."
	}
	if d := decide(*in.ToolInput.Command, cwd, e); d != nil {
		return denyJSON(d.reason), 0
	}
	return nil, 0
}

func main() {
	// A guard that hangs would be a non-blocking error; fail closed instead.
	time.AfterFunc(30*time.Second, func() {
		fmt.Fprintln(os.Stderr, "guard: timed out")
		os.Exit(2)
	})
	out, code := run(os.Stdin, liveEnv())
	if code != 0 {
		fmt.Fprint(os.Stderr, string(out))
		os.Exit(code)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintln(os.Stderr, "guard: cannot write the decision:", err)
		os.Exit(2)
	}
}
