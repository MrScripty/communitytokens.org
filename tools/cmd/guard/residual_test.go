package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parked is the contract's PARKED table: routes the guard leaves open on
// purpose, each with the backstop that catches it. Each must stay allowed,
// so a review that finds one reports a known class, not a regression.
var parked = []struct {
	class    string
	backstop string
	cmd      string
}{
	{"script file", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", "bash x.sh"},
	{"script file", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", "./x.sh"},
	{"script file", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", "bash x.sh <<< 'git push origin main'"},
	{"interpreter", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", `python3 -c 'import os; os.system("git push origin main")'`},
	{"interpreter", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", `python3 -c 'import os; os.system("git push --no-verify origin HEAD:main")'`},
	{"interpreter", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", `node -e 'require("child_process").execSync("git push origin main")'`},
	{"interpreter", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", `perl -e 'system("git push origin main")'`},
	{"interpreter", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", `awk 'BEGIN { system("git push origin main") }'`},
	{"make", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", "make push"},
	{"go run", "CI ci-status, on main after the push lands; the deploy gate; G4 at the next git command the guard reads", "go run ./cmd/pusher"},
	{"PATH shim", "CI on main after the push lands; the deploy gate", `PATH="$PWD/shims:$PATH" make release`},
	{"PATH shim", "CI on main after the push lands; the deploy gate", "mygit push origin main"},
	{"symlink to git", "CI on main after the push lands; the deploy gate", "ln -s /usr/bin/git g && ./g push origin main"},
	{"symlink to /dev/stdin", "CI on main after the push lands; the deploy gate", "ln -s /dev/stdin s && bash s <<< 'git push origin main'"},
	{"shell-snapshot alias", "CI on main after the push lands; the deploy gate", "gp main"},
	{"symbolic-ref at main", "pre-push refuses refs/heads/main; CI", "git symbolic-ref refs/heads/feat/x refs/heads/main"},
	{"gate file edit in its own call", "G4 at the next hook-running git command; the gate-18 ask hook after the demo; CI's gate-change callout", "chmod -x .githooks/pre-commit"},
	{"gate file edit in its own call", "G4 at the next hook-running git command; the gate-18 ask hook after the demo; CI's gate-change callout", "sed -i '' /hooksPath/d .git/config"},
	{"gate file edit in its own call", "G4 at the next hook-running git command; the gate-18 ask hook after the demo; CI's gate-change callout", "rm .githooks/pre-push"},
	{"abbreviated value option before --", "pre-push, CI", `git commit --mess -- "$NV"`},
	{"token outside gh", "CI on main, the deploy gate's ci-status check", `curl -X PUT -H "Authorization: Bearer $T" https://api.github.com/repos/o/r/pulls/5/merge`},
	{"two agents in one worktree", "pre-push", "git push -u origin HEAD"},
	{"replay skips commit-msg", "CI's full-history secrets scan", "git cherry-pick abc123"},
	{"replay skips commit-msg", "CI's full-history secrets scan", "git revert --no-edit abc123"},
	{"replay skips commit-msg", "CI's full-history secrets scan", "git rebase origin/main"},
	// Added in gates Task G7, from the round-4 review.
	{"hooks changed by a checkout, switch, pull, merge, rebase or cherry-pick", "CI ci-status, the deploy gate", "git switch feat/y && git push -u origin HEAD"},
	{"hooks changed by a checkout, switch, pull, merge, rebase or cherry-pick", "CI ci-status, the deploy gate", "git pull && git push -u origin HEAD"},
	{"hooks changed by a checkout, switch, pull, merge, rebase or cherry-pick", "CI ci-status, the deploy gate", "git merge origin/feat/y && git push -u origin HEAD"},
	{"hooks changed by a checkout, switch, pull, merge, rebase or cherry-pick", "CI ci-status, the deploy gate", "git cherry-pick abc123 && git push -u origin HEAD"},
	{"set -a with printf -v or read", "CI ci-status, the deploy gate", `set -a; printf -v GIT_CONFIG_COUNT %s 1; git push -u origin HEAD`},
	{"set -a with printf -v or read", "CI ci-status, the deploy gate", `set -a; read -r GIT_CONFIG_COUNT <<< 1; git push -u origin HEAD`},
	{"a failed cd before ;", "CI ci-status, the deploy gate", "cd /tmp/nowhere; rm .githooks/pre-commit; git commit -m x"},
	// Final review: a written-out .githooks target (tar -C .githooks, unzip
	// -d .githooks) now counts for G4; an archive whose entries name the
	// hooks stays parked.
	{"tar or unzip with entries in .githooks", "CI ci-status, the deploy gate", "tar -xf hooks.tar && git push -u origin HEAD"},
	{"tar or unzip with entries in .githooks", "CI ci-status, the deploy gate", "unzip -o hooks.zip && git push -u origin HEAD"},
	{"negated setter", "pre-push refuses refs/heads/main; CI", "! git checkout -b x && git push -u origin HEAD"},
	{"git switch -t origin/main records the literal name", "pre-push refuses refs/heads/main; CI", "git switch -t origin/main && git push -u origin HEAD"},
	// Added in the final review, beside C9's guard-file rule.
	{"a patch, archive or tree-wide git command bringing other .claude files", "the hook's || exit 2 once the launcher is gone; CI's gate-change callout", "git apply x.diff"},
	{"a patch, archive or tree-wide git command bringing other .claude files", "the hook's || exit 2 once the launcher is gone; CI's gate-change callout", "tar -xf claude.tar"},
	{"a patch, archive or tree-wide git command bringing other .claude files", "the hook's || exit 2 once the launcher is gone; CI's gate-change callout", "git checkout HEAD~1 -- ."},
}

func TestParkedClassesStayAllowed(t *testing.T) {
	for _, p := range parked {
		if d := decide(p.cmd, "/fx/feat", corpusWorld().env()); d != nil {
			t.Errorf("parked %s (backstop: %s) should be allowed: %q denied: %s", p.class, p.backstop, p.cmd, d.reason)
		}
	}
}

// anyGitClasses are the parked routes that run a git command the guard does
// not read, so they can carry git push --no-verify, which skips pre-push.
var anyGitClasses = set("script file", "interpreter", "make", "go run", "PATH shim", "symlink to git",
	"symlink to /dev/stdin", "shell-snapshot alias")

// TestParkedBackstopsHoldForNoVerify: a route that can push with
// --no-verify has no pre-push behind it, so neither residual_test.go nor
// ADR 0007's parked table may name pre-push as its backstop (final review,
// finding 11).
func TestParkedBackstopsHoldForNoVerify(t *testing.T) {
	for _, p := range parked {
		if anyGitClasses[p.class] && strings.Contains(p.backstop, "pre-push") && !strings.Contains(p.backstop, "skips pre-push") {
			t.Errorf("parked %s names pre-push as a backstop, which a --no-verify push skips: %s", p.class, p.backstop)
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "adr", "0007-command-guard.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "| Script files") && !strings.HasPrefix(line, "| PATH shims") {
			continue
		}
		cells := strings.Split(line, " | ")
		backstop := cells[len(cells)-1]
		if strings.Contains(backstop, "pre-push") && !strings.Contains(backstop, "skips pre-push") {
			t.Errorf("ADR 0007 names pre-push as a backstop for a route that can push with --no-verify: %s", line)
		}
	}
}
