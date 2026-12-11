package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// claudeSettings is the part of .claude/settings.json the guard depends on.
type claudeSettings struct {
	Permissions struct {
		Deny []string `json:"deny"`
	} `json:"permissions"`
	Hooks struct {
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"PreToolUse"`
	} `json:"hooks"`
}

func loadSettings(t *testing.T) claudeSettings {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s claudeSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf(".claude/settings.json: %v", err)
	}
	return s
}

// guardHook returns the PreToolUse entry that runs guard-bash.sh.
func guardHook(t *testing.T, s claudeSettings) (matcher, command string) {
	t.Helper()
	for _, e := range s.Hooks.PreToolUse {
		for _, h := range e.Hooks {
			if strings.Contains(h.Command, "/.claude/hooks/guard-bash.sh") {
				return e.Matcher, h.Command
			}
		}
	}
	t.Fatal(".claude/settings.json has no PreToolUse hook running guard-bash.sh")
	return "", ""
}

// TestSettingsGuardCoversShellTools: the guard's matcher, a regular
// expression over the tool name, takes every tool that runs a shell
// command: Bash, and Monitor, whose command runs in the same shell (final
// review, finding 8).
func TestSettingsGuardCoversShellTools(t *testing.T) {
	matcher, _ := guardHook(t, loadSettings(t))
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	if err != nil {
		t.Fatalf("matcher %q: %v", matcher, err)
	}
	for _, tool := range []string{"Bash", "Monitor"} {
		if !re.MatchString(tool) {
			t.Errorf("the guard's matcher %q does not take the %s tool", matcher, tool)
		}
	}
	for _, tool := range []string{"Edit", "Write", "Read"} {
		if re.MatchString(tool) {
			t.Errorf("the guard's matcher %q takes the %s tool, which runs no shell command", matcher, tool)
		}
	}
}

// TestSettingsGuardFailsClosed runs the hook command as Claude Code does,
// through sh -c, against project directories whose launcher is missing,
// not executable or exits 1: each must exit 2, which blocks the tool call,
// where 127, 126 and 1 would let it run (final review, finding 7).
func TestSettingsGuardFailsClosed(t *testing.T) {
	_, command := guardHook(t, loadSettings(t))
	if !strings.HasSuffix(strings.TrimSpace(command), "|| exit 2") {
		t.Errorf("the guard hook command should end with || exit 2: %q", command)
	}
	deny := `{"hookSpecificOutput":{"permissionDecision":"deny"}}`
	cases := []struct {
		name   string
		script string // "" leaves the launcher out
		mode   os.FileMode
		code   int
		out    string
	}{
		{"missing", "", 0, 2, ""},
		{"not executable", "#!/bin/sh\nexit 0\n", 0o644, 2, ""},
		{"exits 1", "#!/bin/sh\nexit 1\n", 0o755, 2, ""},
		{"denies", "#!/bin/sh\nprintf '%s\\n' '" + deny + "'\n", 0o755, 0, deny},
		{"allows", "#!/bin/sh\nexit 0\n", 0o755, 0, ""},
	}
	for _, c := range cases {
		dir := t.TempDir()
		hooks := filepath.Join(dir, ".claude", "hooks")
		if err := os.MkdirAll(hooks, 0o750); err != nil {
			t.Fatal(err)
		}
		if c.script != "" {
			//nolint:gosec // G306: the test sets the launcher's execute bit per case
			if err := os.WriteFile(filepath.Join(hooks, "guard-bash.sh"), []byte(c.script), c.mode); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", command) //nolint:gosec // G204: the hook command from .claude/settings.json
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+dir)
		cmd.Stdin = strings.NewReader(`{"tool_input":{"command":"git status"}}`)
		out, err := cmd.Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != c.code || strings.TrimSpace(string(out)) != c.out {
			t.Errorf("%s: the hook command exits %d with %q, want %d with %q", c.name, code, out, c.code, c.out)
		}
	}
}

// TestSettingsDenyReadingSecrets: the Read tool has its own deny rules for
// the two secret paths C9 guards in commands (gates design, gate 17).
func TestSettingsDenyReadingSecrets(t *testing.T) {
	s := loadSettings(t)
	for _, rule := range []string{"Read(~/.communitytokens/**)", "Read(~/.ssh/ct_release_ed25519*)"} {
		if !slices.Contains(s.Permissions.Deny, rule) {
			t.Errorf(".claude/settings.json permissions.deny lacks %s: %q", rule, s.Permissions.Deny)
		}
	}
}
