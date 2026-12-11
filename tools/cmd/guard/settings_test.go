package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
