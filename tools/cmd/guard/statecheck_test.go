package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realRepo is a temporary repository on feat/x with the three hooks in
// .githooks and core.hooksPath set, as ./check.sh setup leaves it. HOME
// points into the test directory so the user's git config stays out.
type realRepo struct {
	t    *testing.T
	dir  string
	home string
}

func (r realRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(readerEnv(), "HOME="+r.home, "XDG_CONFIG_HOME="+r.home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRealRepo(t *testing.T, withHooks bool) realRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	tmp := t.TempDir()
	r := realRepo{t: t, dir: filepath.Join(tmp, "repo"), home: filepath.Join(tmp, "home")}
	for _, d := range []string{r.dir, r.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", r.home)
	t.Setenv("XDG_CONFIG_HOME", r.home)
	r.git("init", "-q", "-b", "feat/x")
	if withHooks {
		if err := os.MkdirAll(filepath.Join(r.dir, ".githooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, h := range hookNames {
			if err := os.WriteFile(filepath.Join(r.dir, ".githooks", h), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		r.git("config", "core.hooksPath", ".githooks")
	}
	if err := os.WriteFile(filepath.Join(r.dir, "seed"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "seed")
	return r
}

func (r realRepo) decide(cmd string) *denial {
	return decide(cmd, r.dir, &env{repo: newGitReader(), stat: os.Stat, home: r.home})
}

func (r realRepo) expect(name, cmd, rule string) {
	r.t.Helper()
	d := r.decide(cmd)
	got := ""
	if d != nil {
		got = d.rule
	}
	if got != rule {
		r.t.Errorf("%s: %q want %q, got %q (%v)", name, cmd, rule, got, d)
	}
}

func TestStateCheckHooksOn(t *testing.T) {
	r := newRealRepo(t, true)
	r.expect("hooks on", "git commit -m x", "")
	r.expect("hooks on, push", "git push -u origin HEAD", "")
	r.expect("chmod and commit in one input", "chmod -x .githooks/pre-commit && git commit -m x", "G4")
	r.expect("hook truncated by a redirect in the same input", ": > .githooks/commit-msg; git commit -m x", "G4")
	r.expect("config edited in the same input", "sed -i.bak /hooksPath/d .git/config && git commit -m x", "G4")
}

func TestStateCheckHooksPathUnset(t *testing.T) {
	r := newRealRepo(t, true)
	r.git("config", "--unset", "core.hooksPath")
	r.expect("hooksPath unset", "git commit -m x", "G4")
	r.expect("hooksPath unset, merge", "git merge feat/x", "G4")
	r.expect("hooksPath unset, Tier F", "git status", "")
	r.expect("the restore the denial names", "git config core.hooksPath .githooks", "")
}

func TestStateCheckConfigEditedBySed(t *testing.T) {
	r := newRealRepo(t, true)
	cfg := filepath.Join(r.dir, ".git", "config")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, l := range strings.Split(string(raw), "\n") {
		if !strings.Contains(strings.ToLower(l), "hookspath") {
			kept = append(kept, l)
		}
	}
	if err := os.WriteFile(cfg, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	r.expect("config edited by sed in an earlier call", "git commit -m x", "G4")
	r.git("config", "core.hooksPath", "/dev/null")
	r.expect("hooksPath pointed elsewhere", "git push -u origin HEAD", "G4")
	r.git("config", "core.hooksPath", filepath.Join(r.git("rev-parse", "--show-toplevel"), ".githooks"))
	r.expect("hooksPath absolute to .githooks", "git commit -m x", "")
}

func TestStateCheckChmod(t *testing.T) {
	r := newRealRepo(t, true)
	if err := os.Chmod(filepath.Join(r.dir, ".githooks", "pre-push"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.expect("pre-push not executable", "git push -u origin HEAD", "G4")
	r.expect("pre-push not executable, revert", "git revert --no-edit HEAD", "G4")
}

func TestStateCheckHookRemoved(t *testing.T) {
	r := newRealRepo(t, true)
	if err := os.Remove(filepath.Join(r.dir, ".githooks", "commit-msg")); err != nil {
		t.Fatal(err)
	}
	r.expect("commit-msg removed", "git commit -m x", "G4")
}

func TestStateCheckNoGithooks(t *testing.T) {
	r := newRealRepo(t, false)
	r.expect("no .githooks", "git commit -m x", "")
	r.expect("no .githooks, rebase", "git rebase feat/x", "")
}

// TestStateCheckReaders exercises the push readers on a real remote: @{push},
// remote.<r>.mirror, remote.<r>.push and a detached HEAD.
func TestStateCheckReaders(t *testing.T) {
	r := newRealRepo(t, true)
	remote := filepath.Join(filepath.Dir(r.dir), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	r.git("remote", "add", "origin", remote)
	r.git("push", "-q", "-u", "origin", "HEAD")
	g := newGitReader()
	if b, err := g.Branch(r.dir); err != nil || b != "feat/x" {
		t.Errorf("Branch: %q %v", b, err)
	}
	if p, err := g.PushRef(r.dir); err != nil || p != "refs/remotes/origin/feat/x" {
		t.Errorf("PushRef: %q %v", p, err)
	}
	r.expect("bare push", "git push", "")
	r.expect("bare push to the remote", "git push origin", "")
	r.expect("forced bare push", "git push --force-with-lease", "")
	r.expect("named branch", "git push origin feat/x", "")

	r.git("config", "remote.origin.push", "refs/heads/feat/x:refs/heads/main")
	if specs, err := newGitReader().RemotePush(r.dir, "origin"); err != nil || len(specs) != 1 {
		t.Errorf("RemotePush: %q %v", specs, err)
	}
	r.expect("bare push with remote.origin.push", "git push", "G6")
	r.expect("bare branch with remote.origin.push", "git push origin feat/x", "G5")
	r.expect("HEAD with remote.origin.push", "git push -u origin HEAD", "")
	r.git("config", "--unset", "remote.origin.push")

	r.git("config", "remote.origin.mirror", "true")
	if m, err := newGitReader().RemoteMirror(r.dir, "origin"); err != nil || !m {
		t.Errorf("RemoteMirror: %v %v", m, err)
	}
	r.expect("bare push to a mirror", "git push", "G6")
	r.git("config", "--unset", "remote.origin.mirror")

	r.git("checkout", "-q", "--detach")
	r.expect("detached HEAD", "git push origin HEAD", "G8")
}
