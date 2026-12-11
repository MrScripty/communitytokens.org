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
	//nolint:gosec // G204: git on the test's scratch repository
	cmd := exec.CommandContext(r.t.Context(), "git", append([]string{"-C", r.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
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
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", r.home)
	t.Setenv("XDG_CONFIG_HOME", r.home)
	r.git("init", "-q", "-b", "feat/x")
	if withHooks {
		if err := os.MkdirAll(filepath.Join(r.dir, ".githooks"), 0o750); err != nil {
			t.Fatal(err)
		}
		for _, h := range hookNames {
			//nolint:gosec // G306: a hook runs only with its execute bit
			if err := os.WriteFile(filepath.Join(r.dir, ".githooks", h), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		r.git("config", "core.hooksPath", ".githooks")
	}
	if err := os.WriteFile(filepath.Join(r.dir, "seed"), []byte("seed\n"), 0o600); err != nil {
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
	raw, err := os.ReadFile(cfg) //nolint:gosec // G304: the scratch repository's .git/config
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, l := range strings.Split(string(raw), "\n") {
		if !strings.Contains(strings.ToLower(l), "hookspath") {
			kept = append(kept, l)
		}
	}
	//nolint:gosec // G306, G703: the scratch repository's .git/config, as git wrote it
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
	//nolint:gosec // G302: the test takes the hook's execute bit away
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

// TestStateCheckCheckout runs the round-4 branch rules on a real
// repository: checkout switches only to a branch the reader sees, a path
// restore keeps the branch, and only && carries a new branch.
func TestStateCheckCheckout(t *testing.T) {
	r := newRealRepo(t, true)
	r.git("branch", "main")
	if err := os.MkdirAll(filepath.Join(r.dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "docs", "a.md"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "docs")
	g := newGitReader()
	if ok, err := g.LocalBranch(r.dir, "main"); err != nil || !ok {
		t.Errorf("LocalBranch main: %v %v", ok, err)
	}
	if ok, err := g.LocalBranch(r.dir, "docs"); err != nil || ok {
		t.Errorf("LocalBranch docs: %v %v", ok, err)
	}
	r.expect("checkout of a local branch", "git checkout main && git push origin HEAD", "G8")
	r.expect("checkout of a directory", "git checkout docs && git push -u origin HEAD", "G8")
	r.expect("checkout of the top", "git checkout . && git push -u origin HEAD", "")
	r.expect("checkout of a path after --", "git checkout -- docs && git push -u origin HEAD", "")
	r.expect("setter then newline", "git checkout -b feat/y\ngit push -u origin HEAD", "G8")
	r.expect("setter then &&", "git checkout -b feat/y && git push -u origin HEAD", "")
}

// TestStateCheckGitWrites runs the round-4 G4 writes on a real repository,
// whose temporary path resolves through a symlink on macOS.
func TestStateCheckGitWrites(t *testing.T) {
	r := newRealRepo(t, true)
	r.expect("git rm of a hook", "git rm .githooks/pre-commit && git commit -m x", "G4")
	r.expect("git mv of the hooks", "git mv .githooks hooks-off && git push -u origin HEAD", "G4")
	r.expect("restore from the index", "git restore . && git commit -m x", "")
	r.expect("restore from a revision", "git restore --source=HEAD~1 . && git commit -m x", "G4")
	r.expect("find into the hooks", "find .githooks -type f -exec chmod -x {} + && git commit -m x", "G4")
	r.expect("absolute path", "git rm "+filepath.Join(r.dir, ".githooks", "pre-push")+" && git push -u origin HEAD", "G4")
}

// TestStateCheckLinkedWorktree runs G4 in a linked worktree, where .git is a
// file and git reads the config in the common directory (final review,
// finding 4).
func TestStateCheckLinkedWorktree(t *testing.T) {
	r := newRealRepo(t, true)
	wt := filepath.Join(filepath.Dir(r.dir), "wt")
	r.git("worktree", "add", "-q", "-b", "feat/wt", wt)
	w := realRepo{t: t, dir: wt, home: r.home}
	common := w.git("rev-parse", "--path-format=absolute", "--git-common-dir")
	w.expect("hooks on in the worktree", "git commit -m x", "")
	w.expect("common config edited in the same input", "sed -i '' /hooksPath/d "+filepath.Join(common, "config")+" && git commit -m x", "G4")
	w.expect("common config through rev-parse", `sed -i '' /hooksPath/d "$(git rev-parse --git-common-dir)/config" && git commit -m x`, "G4")
	w.expect("gitfile rewritten", "echo 'gitdir: /tmp/x' > .git && git commit -m x", "G4")
	if g, c, err := newGitReader().GitDirs(wt); err != nil || c != common || !strings.HasPrefix(g, common+"/worktrees/") {
		t.Errorf("GitDirs: %q %q %v", g, c, err)
	}
}

// TestStateCheckReaders exercises the push readers on a real remote: @{push},
// remote.<r>.mirror, remote.<r>.push and a detached HEAD.
func TestStateCheckReaders(t *testing.T) {
	r := newRealRepo(t, true)
	remote := filepath.Join(filepath.Dir(r.dir), "remote.git")
	//nolint:gosec // G204: git on the test's scratch remote
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", "--bare", remote).CombinedOutput(); err != nil {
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
