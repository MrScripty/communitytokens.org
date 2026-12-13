package main

import (
	"io/fs"
	"strings"
	"testing"
)

// ruleCase is one command for TestRules; want is "" to allow, else the rule
// ID the denial must start with.
type ruleCase struct {
	cmd  string
	want string
	cwd  string
}

// rules pins each rule of the round-3 contract in both directions. The
// fixture is corpusWorld: /fx/feat on feat/x with the hooks on.
var rules = map[string][]ruleCase{
	"W1": {
		{cmd: "echo ((", want: "W1"},
		{cmd: "git commit -m 'open", want: "W1"},
		{cmd: "# comment with git push origin main\ngit status"},
		{cmd: "cat <<'X'\ngit push origin main\nX"},
		{cmd: "cat <<X\n$(git push origin main)\nX", want: "G5"},
		{cmd: "f() { git push origin main; }", want: "G5"},
		{cmd: "x=$(git push origin main)", want: "G5"},
		{cmd: "export X=$(git push origin main)", want: "G5"},
		{cmd: "echo $(echo $(echo $(echo $(echo $(echo $(echo $(echo hi)))))))"},
	},
	"W2": {
		{cmd: `git push origin {"main",}`, want: "G5"},
		{cmd: `git push origin {main,}`, want: "G5"},
		{cmd: `git commit -m x {'--no-verify',}`, want: "G3"},
		{cmd: `git push origin $'\x6dain'`, want: "G5"},
		{cmd: `git push origin ma\in`, want: "G5"},
		{cmd: `git push origin "ma"'in'`, want: "G5"},
		{cmd: `git push origin ma*`, want: "W3"},
		{cmd: `git push origin "$B"`, want: "W3"},
		{cmd: `git push origin <(echo main)`, want: "W3"},
		{cmd: `gh api repos/{owner}/{repo}/pulls/5/comments`},
		{cmd: `git reset --hard HEAD@{1}`},
		{cmd: `git push origin feat/{a,b}`},
		{cmd: `cat "$HOME/notes" "$PWD/x"`},
		{cmd: "gh api graphql -f query=\"$(cat <<'X'\nquery { viewer { login } }\nX\n)\""},
		{cmd: "gh api graphql -f query=\"$(cat <<'X'\nmutation { x }\nX\n)\"", want: "H7"},
	},
	"W3": {
		{cmd: `git commit -m"$MSG"`},
		{cmd: `git commit --message="$(date)"`},
		{cmd: `git commit -m $MSG`, want: "W3"},
		{cmd: `git commit -- "$F"`},
		{cmd: `git commit src/"$F" -m x`},
		{cmd: `git commit "$F" -m x`, want: "W3"},
		{cmd: `git commit -"$X" -m x`, want: "W3"},
		{cmd: `git commit --"$X" -m x`, want: "W3"},
		{cmd: `git merge -- "$X"`},
		{cmd: `git merge $NV other`, want: "W3"},
		{cmd: `git rebase "$NV" main`, want: "W3"},
		{cmd: `git rebase -x "$CMD" main`, want: "W3"},
		{cmd: `git push origin "$(git branch --show-current)"`, want: "W3"},
		{cmd: `git config "$K" x`, want: "W3"},
		{cmd: `git config user.name "$N"`},
		{cmd: `git "$SUB" x`, want: "W3"},
		{cmd: `gh "$G" view`, want: "W3"},
		{cmd: `gh api -X "$M" user`, want: "W3"},
		// Round-4 ruling: a dynamic gh api endpoint passes only for a read.
		{cmd: `gh api -X POST "repos/o/r/$P" -f a=b`, want: "H4"},
		{cmd: `gh api repos/{owner}/{repo}/issues/"$N"/comments -f body="$B"`, want: "H4"},
		{cmd: `gh api repos/{owner}/{repo}/issues/5/comments -f body="$B"`},
		{cmd: `gh api "repos/$R/issues/5/comments"`},
	},
	"C1": {
		{cmd: "GIT push origin main", want: "G5"},
		{cmd: "/usr/local/bin/Gh pr merge 5", want: "H2"},
		{cmd: "git-push origin main", want: "G5"},
		{cmd: `"$(git --exec-path)/git-push" origin main`, want: "G5"},
		{cmd: `"$ROOT/check.sh" default`},
		{cmd: `$ROOT/check.sh default`, want: "C1"},
		{cmd: `"$cmd" args`, want: "C1"},
		{cmd: `$(echo git) push origin main`, want: "C1"},
		{cmd: `x=(git push); "${x[@]}"`, want: "C1"},
	},
	"C2": {
		{cmd: "command git push origin main", want: "G5"},
		{cmd: "command -v git"},
		{cmd: "command -x git status", want: "C2"},
		{cmd: "builtin eval 'git push origin main'", want: "G5"},
		{cmd: "exec 2>&1"},
		{cmd: "exec -a x git push origin main", want: "G5"},
		{cmd: "exec -z git status", want: "C2"},
		{cmd: "time -p git push origin main", want: "G5"},
		{cmd: "nice -n 5 git push origin main", want: "G5"},
		{cmd: "nice -x 5 git status", want: "C2"},
		{cmd: "nohup git push origin main", want: "G5"},
		{cmd: "timeout -k 5 60 git push origin main", want: "G5"},
		{cmd: "timeout --foreground -v 60 go test ./..."},
		{cmd: "timeout --badopt 60 git status", want: "C2"},
		{cmd: "stdbuf -oL git push origin main", want: "G5"},
		{cmd: "stdbuf --output=L git status", want: "C2"},
		{cmd: "env -i -u X PATH=/bin git push origin main", want: "G5"},
		{cmd: "env -S 'git status'", want: "C2"},
		{cmd: "env -iS 'git status'", want: "C2"},
		{cmd: "env -C /fx/feat git status", want: "C2"},
		{cmd: "env -P /bin git status", want: "C2"},
		{cmd: "env -L x git status", want: "C2"},
		{cmd: "env -v git status", want: "C2"},
		{cmd: "env X=1 go test ./..."},
	},
	"C3": {
		{cmd: "bash -euo pipefail -c 'git push origin main'", want: "G5"},
		{cmd: "bash -lc 'git status'"},
		{cmd: "bash -c", cwd: ""},
		{cmd: `sh -c "$CMD"`, want: "C3"},
		{cmd: "bash --rcfile x", want: "C3"},
		{cmd: "bash -i", want: "C3"},
		{cmd: "zsh --emulate sh", want: "C3"},
		{cmd: "bash -O extglob x.sh", want: "C3"},
		{cmd: "bash x.sh"},
		{cmd: "bash -", want: "C3"},
		{cmd: "bash /dev//stdin", want: "C3"},
		{cmd: "bash /proc/self/fd/0", want: "C3"},
		{cmd: `bash "$S"`, want: "C3"},
		{cmd: `cd "$D" && bash x.sh`, want: "C3"},
		{cmd: "bash <<'X'\ngit status\nX"},
		{cmd: "bash <<'X'\ngit push origin main\nX", want: "G5"},
		{cmd: "bash <<< 'git status'"},
		{cmd: "bash <<X\n$V\nX", want: "C3"},
		{cmd: "echo git status | bash", want: "C3"},
		{cmd: "bash < x.sh", want: "C3"},
		{cmd: "bash x.sh <<< 'git push origin main'"},
		{cmd: "bash --version"},
	},
	"C4": {
		{cmd: "tcsh -c 'git status'", want: "C4"},
		{cmd: "csh", want: "C4"},
		{cmd: "fish --version"},
		{cmd: "pwsh -c x", want: "C4"},
	},
	"C5": {
		{cmd: "eval 'git push origin main'", want: "G5"},
		{cmd: `eval "$X"`, want: "C5"},
		{cmd: "eval echo hi"},
		{cmd: "trap 'rm -f x' EXIT"},
		{cmd: `trap "rm -f $tmp" EXIT`, want: "C5"},
		{cmd: "trap -- 'git push origin main' EXIT", want: "G5"},
		{cmd: "trap - EXIT"},
		{cmd: "trap '' INT"},
		{cmd: "alias ll='ls -la'"},
		{cmd: "alias gp='git push origin'", want: "C5"},
		{cmd: `alias x="$Y"`, want: "C5"},
		{cmd: "source ./env.sh"},
		{cmd: "source /dev/stdin", want: "C5"},
		{cmd: ". <(echo x)", want: "C5"},
	},
	"C6": {
		{cmd: "find . -name '*.go' -exec gofmt -l {} +"},
		{cmd: "find . -exec git push origin main \\;", want: "G5"},
		{cmd: "find . -okdir git status \\;"},
		{cmd: "find . -exec {} \\;", want: "C6"},
		{cmd: "watch -n 2 'git status'"},
		{cmd: "watch 'git push origin main'", want: "G5"},
		{cmd: `watch "$C"`, want: "C6"},
		{cmd: "watch -z ls", want: "C6"},
	},
	"C7": {
		{cmd: "ls | xargs go vet"},
		{cmd: `ls | xargs grep -l "$PAT"`},
		{cmd: "xargs -I{} git add {}"},
		{cmd: "xargs -I% sh -c '%'", want: "C7"},
		{cmd: "xargs -I{} {}", want: "C7"},
		{cmd: "xargs env", want: "C7"},
		{cmd: "xargs sudo", want: "C7"},
		{cmd: "xargs git -C x add", want: "C7"},
		{cmd: "xargs git push origin", want: "C7"},
		{cmd: "xargs git fetch", want: "C7"},
		{cmd: "xargs gh pr view"},
		{cmd: "xargs gh api user", want: "C7"},
		{cmd: `xargs "$CMD"`, want: "C7"},
		{cmd: "xargs --frobnicate echo", want: "C7"},
		{cmd: "parallel", want: "C7"},
		{cmd: "parallel ::: 'git status'", want: "C7"},
		{cmd: "parallel gofmt -l ::: a.go b.go"},
		{cmd: "parallel 'git push origin {}' ::: x", want: "C7"},
	},
	"C8": {
		{cmd: "sudo git push origin main", want: "C8"},
		{cmd: "caffeinate -i git push origin main", want: "C8"},
		{cmd: "script -q /dev/null bash", want: "C8"},
		{cmd: "xcrun git status", want: "C8"},
		{cmd: "flock /tmp/l git status", want: "C8"},
		{cmd: "tool --runner=git x", want: "C8"},
		{cmd: "tool --runner='git push' x", want: "C8"},
		{cmd: "mise exec -- git status", want: "C8"},
		{cmd: "mise exec -- go test ./..."},
		{cmd: "brew bundle exec git status", want: "C8"},
		{cmd: "brew install jq"},
		{cmd: "rg --pre=git x", want: "C8"},
		{cmd: "rg git ."},
		{cmd: "grep -rn git ."},
		{cmd: "make test"},
		{cmd: "sudo make install"},
	},
	"C9": {
		{cmd: "./deploy/deploy.sh --demo-day-override", want: "C9"},
		{cmd: "x --demo-day-override=yes", want: "C9"},
		{cmd: "deploy/sign-release.sh v0.1.0", want: "C9"},
		{cmd: "bash deploy/sign-release.sh v0.1.0", want: "C9"},
		{cmd: "sudo ./sign-release.sh", want: "C9"},
		{cmd: "cat ~/.ssh/ct_release_ed25519", want: "C9"},
		{cmd: "cat /fx/home/.communitytokens/config.json", want: "C9"},
		{cmd: "jq . < ~/.communitytokens/config.json", want: "C9"},
		{cmd: "cd /fx/home/.ssh && cat ./ct_release_ed25519", want: "C9"},
		{cmd: "ls ~/.ssh"},
		{cmd: "cat deploy/sign-release.sh"},
	},
	"E1": {
		{cmd: "GIT_DIR=/x git status", want: "E1"},
		{cmd: "export GIT_SSH_COMMAND=x", want: "E1"},
		{cmd: "env GIT_CONFIG_PARAMETERS=x git status", want: "E1"},
		{cmd: "GIT_CONFIG_GLOBAL=/tmp/x git status", want: "E1"},
		{cmd: "GIT_CONFIG_GLOBAL=/dev/null git status"},
		{cmd: "GIT_AUTHOR_NAME=x GIT_TRACE2_PERF=1 git commit -m x"},
		{cmd: "GH_TOKEN=x gh pr view", want: "E1"},
		{cmd: "GITHUB_TOKEN=x gh pr view", want: "E1"},
		{cmd: "GH_CONFIG_DIR=/x gh pr view", want: "E1"},
		{cmd: "GH_REPO=o/r NO_COLOR=1 gh pr view 5"},
		{cmd: "BASH_ENV=/dev/stdin bash -c true", want: "E1"},
		{cmd: `BASH_ENV="$F" bash -c true`, want: "E1"},
		{cmd: "BASH_ENV=./x.sh bash -c true"},
		{cmd: `declare "$X"`, want: "E1"},
		{cmd: "GIT_DIR=(a b)", want: "E1"},
		// Round 4: the declaration builtins however reached, and a name
		// exported with no value.
		{cmd: "builtin export GIT_DIR=/x", want: "E1"},
		{cmd: "command declare -x GIT_DIR=/x", want: "E1"},
		{cmd: `"export" GIT_DIR=/x`, want: "E1"},
		{cmd: `\typeset GIT_DIR=/x`, want: "E1"},
		{cmd: "read GIT_DIR <<< /x; export GIT_DIR", want: "E1"},
		{cmd: "printf -v GIT_DIR /x; builtin export GIT_DIR", want: "E1"},
		{cmd: "GIT_AUTHOR_NAME+=x", want: ""},
		{cmd: "export GIT_CONFIG_GLOBAL+=x", want: "E1"},
		{cmd: "declare -n r=GIT_DIR", want: "E1"},
		{cmd: "builtin declare -n r=GIT_DIR", want: "E1"},
		{cmd: "declare -n r=OTHER; r=x"},
		{cmd: "export GIT_AUTHOR_NAME GH_REPO"},
		{cmd: "builtin export X=1 Y=2"},
		{cmd: "declare -A m; m[k]=v"},
	},
	"E2": {
		{cmd: "GIT_EDITOR=true git commit"},
		{cmd: "EDITOR='code --wait' git commit"},
		{cmd: "GIT_SEQUENCE_EDITOR=\"sed -i '' 's/^pick/fixup/'\" git rebase -i HEAD~2"},
		{cmd: "GIT_EDITOR='git push origin main' git commit", want: "G5"},
		{cmd: `PAGER="$P" git log`, want: "E2"},
		{cmd: "GH_PAGER='bash -c x' gh pr view"},
		{cmd: "git -c core.editor='sh -c \"git push origin main\"' commit", want: "G5"},
		{cmd: `git -c core.pager="$P" log`, want: "E2"},
	},
	"G1": {
		{cmd: "git -C /fx/feat -c user.name=x -c color.ui=never --no-pager log"},
		{cmd: "git -c core.hooksPath=/dev/null commit -m x", want: "G1"},
		{cmd: "git -c remote.origin.push=HEAD:refs/heads/main push origin", want: "G1"},
		{cmd: "git -c alias.x=push x", want: "G1"},
		{cmd: "git -ccore.hooksPath= commit -m x", want: "G1"},
		{cmd: "git --git-dir=/x status", want: "G1"},
		{cmd: "git --work-tree=/x status", want: "G1"},
		{cmd: "git --exec-path", want: "G1"},
		{cmd: "git --bare status", want: "G1"},
		{cmd: "git -- status", want: "G1"},
		{cmd: "git --version"},
	},
	"G2": {
		{cmd: "git send-pack origin feat/x:main", want: "G2"},
		{cmd: "git st", want: "G2"},
		{cmd: "git commit-tree HEAD^{tree}", want: "G2"},
		{cmd: "git filter-branch", want: "G2"},
		{cmd: "git submodule foreach 'git status'", want: "G2"},
		{cmd: "git fetch --upload-pack=x origin", want: "G2"},
		{cmd: "git clone -u x url", want: "G2"},
		{cmd: "git archive --remote=x HEAD", want: "G2"},
		{cmd: "git pull --upload-pack=x", want: "G2"},
		{cmd: `git fetch "$X" origin`, want: "W3"},
		{cmd: `git clone https://github.com/"$R" dir`},
		{cmd: `git clone url -- "$D"`},
		{cmd: "git bisect run git push origin main", want: "G5"},
		{cmd: "git log --oneline && git diff && git show HEAD && git stash list"},
		{cmd: "git worktree add ../x -b feat/y origin/main"},
		{cmd: "git cherry-pick --no-verify abc"},
	},
	"G3": {
		{cmd: "git commit --no-verify -m x", want: "G3"},
		{cmd: "git commit --no-v -m x", want: "G3"},
		{cmd: "git commit -m x -- --no-verif", want: "G3"},
		{cmd: "git commit -m --no-verify", want: "G3"},
		{cmd: "git commit -an -m x", want: "G3"},
		{cmd: "git am -n x.patch", want: "G3"},
		{cmd: "git commit -mn"},
		{cmd: "git commit -Sn -m x"},
		{cmd: "git commit --no-ve -m x", want: "G3"},
		{cmd: "git merge -e --no-verify other", want: "G3"},
		{cmd: "git pull -S --no-verify", want: "G3"},
		{cmd: "git rebase -S --no-verify main", want: "G3"},
		{cmd: "git am -S --no-verify x.patch", want: "G3"},
		{cmd: "git push --no-verify origin HEAD", want: "G3"},
		{cmd: "git merge -n other"},
		{cmd: "git commit --no-edit --amend"},
		{cmd: "git log --grep --no-verify"},
		// Round 4: -n before a value letter denies whatever the glued value
		// holds; an option's separate value is not an option.
		{cmd: "git commit -nm'fix: x'", want: "G3"},
		{cmd: `git commit -anm"$MSG"`, want: "G3"},
		{cmd: "git am -nS/tmp/k x.mbox", want: "G3"},
		{cmd: "git commit -m'fix: no -n here'"},
		{cmd: `git commit -m "-n flag removed"`},
		{cmd: `git commit --author "-n x <a@example.invalid>" -m x`},
		{cmd: "git commit -m x -- -nfoo", want: "G3"},
	},
	"G5": {
		{cmd: "git push -u origin HEAD"},
		{cmd: "git push origin HEAD:feat/y"},
		{cmd: "git push origin HEAD:refs/heads/feat/y"},
		{cmd: "git push origin feat/y"},
		{cmd: "git push origin --delete feat/old"},
		{cmd: "git push origin :feat/old"},
		{cmd: "git push -quv origin HEAD"},
		{cmd: "git push origin main", want: "G5"},
		{cmd: "git push origin Main", want: "G5"},
		{cmd: "git push origin master", want: "G5"},
		{cmd: "git push origin heads/main", want: "G5"},
		{cmd: "git push origin refs/heads/feat/x", want: "G5"},
		{cmd: "git push origin v1.2.3", want: "G5"},
		{cmd: "git push origin feat/x:feat/x", want: "G5"},
		{cmd: "git push origin 'feat/*'", want: "G5"},
		{cmd: "git push origin HEAD~1:feat/x", want: "G5"},
		{cmd: "git push git@github.com:o/r.git HEAD", want: "G5"},
		{cmd: "git push --mir origin", want: "G5"},
		{cmd: "git push --tags origin", want: "G5"},
		{cmd: "git push -o x origin HEAD", want: "G5"},
		{cmd: "git push -d origin main", want: "G5"},
		{cmd: "git push -dq origin feat/old", want: "G5"},
	},
	"G6": {
		{cmd: "git push"},
		{cmd: "git push origin"},
		{cmd: "git push", cwd: "/fx/main", want: "G6"},
		{cmd: "git push upstream", want: "G6"},
		{cmd: "git checkout -b feat/new && git push", want: "G6"},
	},
	"G7": {
		{cmd: "git push --force-with-lease"},
		{cmd: "git push -f origin HEAD"},
		{cmd: "git push origin +feat/x"},
		{cmd: "git push --force-with-lease=feat/x origin HEAD"},
		{cmd: "git push --force-with-lease=other origin HEAD", want: "G7"},
		{cmd: "git push -f origin feat/y", want: "G7"},
		{cmd: "git push origin +feat/y", want: "G7"},
		{cmd: "git push -f origin HEAD:feat/y", want: "G7"},
	},
	"G8": {
		{cmd: "cd /fx/feat && git push -u origin HEAD", cwd: "/"},
		{cmd: "git -C /fx/feat push origin HEAD", cwd: "/"},
		{cmd: "cd /fx/main && git push origin HEAD", want: "G5"},
		{cmd: "git checkout main && git push origin HEAD", want: "G8"},
		{cmd: "git switch -c feat/n && git push -u origin HEAD"},
		{cmd: "git checkout feat/x || git checkout main; git push origin HEAD", want: "G8"},
		{cmd: "(git checkout main) && git push origin HEAD", want: "G8"},
		{cmd: "(cd /fx/main) && git push origin HEAD"},
		{cmd: "gh pr checkout 5 && git push origin HEAD", want: "G8"},
		{cmd: "git symbolic-ref HEAD refs/heads/main; git push origin HEAD", want: "G8"},
		{cmd: "cd - && git push origin HEAD", want: "G8"},
		{cmd: `cd "$(git rev-parse --show-toplevel)" && git push -u origin HEAD`},
		{cmd: "git push origin HEAD", cwd: "/elsewhere", want: "G8"},
		{cmd: "git push origin feat/y", cwd: "/elsewhere", want: "G5"},
		// Round 4: only && carries a branch a command set.
		{cmd: "git checkout -b feat/n\ngit push -u origin HEAD", cwd: "/fx/main", want: "G8"},
		{cmd: "git switch feat/x; git push -u origin HEAD", cwd: "/fx/main", want: "G8"},
		{cmd: "{ git checkout -b feat/n; git status; } && git push -u origin HEAD", cwd: "/fx/main", want: "G8"},
		{cmd: "{ git status; git checkout -b feat/n; } && git push -u origin HEAD", cwd: "/fx/main"},
		{cmd: "eval 'git checkout -b feat/n' && git push -u origin HEAD", cwd: "/fx/main"},
		{cmd: "if git checkout -b feat/n; then git push -u origin HEAD; fi", cwd: "/fx/main"},
		{cmd: "git checkout -b feat/n && git push -u origin HEAD; git push", cwd: "/fx/main", want: "G8"},
		{cmd: "git status; git push -u origin HEAD"},
		// Round 4: checkout switches only to a branch the reader sees.
		{cmd: "git checkout feat/x && git push -u origin HEAD", cwd: "/fx/main"},
		{cmd: "git checkout docs && git push origin HEAD", cwd: "/fx/main", want: "G8"},
		{cmd: "git checkout origin/feat/x && git push origin HEAD", want: "G8"},
		{cmd: "git checkout . && git push -u origin HEAD"},
		{cmd: "git checkout .env.example && git push -u origin HEAD"},
		{cmd: "git checkout -- docs && git push -u origin HEAD"},
		{cmd: "git checkout HEAD~1 -- docs && git push -u origin HEAD"},
		{cmd: "git checkout HEAD~1 docs && git push -u origin HEAD"},
		{cmd: "git checkout --theirs go.sum && git push -u origin HEAD"},
		{cmd: "git checkout main -- && git push origin HEAD", want: "G8"},
		{cmd: "git checkout --detach && git push origin HEAD", want: "G8"},
		{cmd: "git switch --detach && git push origin HEAD", want: "G8"},
		{cmd: "git switch -c feat/n && git push -u origin HEAD", cwd: "/fx/main"},
		{cmd: "git stash branch feat/n && git push origin HEAD", cwd: "/fx/main", want: "G8"},
	},
	"G9": {
		{cmd: "git config user.email x@example.invalid"},
		{cmd: "git config --global user.name x"},
		{cmd: "git config core.hooksPath .githooks"},
		{cmd: "git config --get remote.origin.url"},
		{cmd: "git config get --all remote.origin.push"},
		{cmd: "git config core.hooksPath /dev/null", want: "G9"},
		{cmd: "git config --unset user.name", want: "G9"},
		{cmd: "git config --rem core", want: "G9"},
		{cmd: "git config --ed", want: "G9"},
		{cmd: "git config --get --add user.name x", want: "G9"},
		{cmd: "git config --replace-all user.name x y", want: "G9"},
		{cmd: "git config push.default matching", want: "G9"},
		{cmd: "git config remote.origin.mirror true", want: "G9"},
		{cmd: "git config user.name $N", want: "W3"},
	},
	"H1": {
		{cmd: "gh -R o/r pr view 5", want: "H1"},
		{cmd: "gh pr -R o/r view 5", want: "H1"},
		{cmd: "gh pr view 5 -R o/r"},
		{cmd: "gh --version"},
		{cmd: "gh pr merge --help"},
	},
	"H2": {
		{cmd: "gh pr merge 5", want: "H2"},
		{cmd: "gh workflow run x", want: "H2"},
		{cmd: "gh auth status --show-token", want: "H2"},
		{cmd: "gh my-alias", want: "H2"},
		{cmd: "gh pr create --fill"},
		{cmd: "gh issue comment 5 --body x"},
		{cmd: "gh search code foo"},
	},
	"H3": {
		{cmd: "gh api -iXPUT repos/o/r/pulls/5/merge", want: "H3"},
		{cmd: "gh api -XPOST repos/o/r/issues/5/comments", want: "H3"},
		{cmd: "gh api -fbody=x repos/o/r/issues/5/comments", want: "H3"},
		{cmd: "gh api --paginate=true user", want: "H3"},
		{cmd: "gh api --hostname x user", want: "H3"},
		{cmd: "gh api -H 'Authorization: x' user", want: "H3"},
		{cmd: "gh api -H 'Accept: application/vnd.github.raw' user"},
		{cmd: "gh api --method=GET --jq .x --paginate --slurp --silent -i user"},
	},
	"H4": {
		{cmd: "gh api -X POST repos/o/r/issues/5//comments -f b=x", want: "H4"},
		{cmd: "gh api -X POST repos/o/r/issues/5/../5/comments -f b=x", want: "H4"},
		{cmd: "gh api -X POST repos/o/r/issues/5/comments%2e -f b=x", want: "H4"},
		{cmd: "gh api -X POST https://evil.example/repos/o/r/issues/5/comments -f b=x", want: "H4"},
		{cmd: "gh api 'https://api.github.com/repos/o/r/issues/5/comments?x=1#y' -f body=x"},
		{cmd: "gh api https://api.github.com/repos/o/r/issues/5/comments?x=1 -f body=x", want: "H4"},
		{cmd: `EP='-X DELETE repos/o/r/git/refs/heads/main'; gh api $EP`, want: "H4"},
		{cmd: `gh api "${a[@]}"`, want: "H4"},
		{cmd: `gh api -X GET "repos/$R/issues" -f state=open`, want: "H4"},
		{cmd: `gh api "$EP" --input body.json`, want: "H4"},
		{cmd: `gh api -X HEAD "repos/$R"`},
		{cmd: "gh api /repos/o/r/issues/5/comments -f body=x"},
		{cmd: "gh api -X post repos/o/r/pulls/5/merge", want: "H6"},
	},
	"H5": {
		{cmd: "gh api repos/o/r/contents/README.md"},
		{cmd: "gh api -X GET repos/o/r/git/refs/heads/main"},
		{cmd: "gh api -X HEAD repos/o/r"},
		{cmd: `gh api "repos/$R/pulls"`},
	},
	"H6": {
		{cmd: "gh api repos/o/r/pulls/5/comments/7/replies -f body=x"},
		{cmd: "gh api repos/o/r/pulls/5/reviews -f event=COMMENT"},
		{cmd: "gh api -X PATCH repos/o/r/issues/comments/7 -f body=x"},
		{cmd: "gh api -X PUT repos/o/r/pulls/5/merge", want: "H6"},
		{cmd: "gh api -X PUT repos/o/r/rulesets/1", want: "H6"},
		{cmd: "gh api -X POST repos/o/r/issues -f title=x", want: "H6"},
		{cmd: "gh api -X DELETE repos/o/r/git/refs/heads/feat/x", want: "H6"},
		{cmd: "gh api repos/o/r/issues/5/comments -f body=$B", want: "W3"},
	},
	"H7": {
		{cmd: "gh api graphql -f query='query { viewer { login } }'"},
		{cmd: "gh api graphql -f query='mutation { resolveReviewThread(input:{}) { x } }'", want: "H7"},
		{cmd: "gh api graphql -F query=@q.graphql", want: "H7"},
		{cmd: "gh api graphql --input q.json", want: "H7"},
		{cmd: `gh api graphql -f query="$Q"`, want: "H7"},
		{cmd: "gh api GraphQL -f query='mutation { x }'", want: "H7"},
	},
}

func TestRules(t *testing.T) {
	for id, cases := range rules {
		t.Run(id, func(t *testing.T) {
			for _, c := range cases {
				cwd := c.cwd
				if cwd == "" {
					cwd = "/fx/feat"
				}
				d := decide(c.cmd, cwd, corpusWorld().env())
				got := ""
				if d != nil {
					got = d.rule
				}
				if got != c.want {
					reason := ""
					if d != nil {
						reason = d.reason
					}
					t.Errorf("%q (cwd %s): want %q, got %q %s", c.cmd, cwd, c.want, got, reason)
				}
			}
		})
	}
}

// nestedShells wraps cmd in n bash -c layers, quoting each one.
func nestedShells(cmd string, n int) string {
	for range n {
		cmd = "bash -c '" + strings.ReplaceAll(cmd, "'", `'\''`) + "'"
	}
	return cmd
}

// TestRuleW1Depth: the input and five re-parses are read; a sixth denies.
func TestRuleW1Depth(t *testing.T) {
	if d := decide(nestedShells("git status", 5), "/fx/feat", corpusWorld().env()); d != nil {
		t.Errorf("five nested shells should be read: %s", d.reason)
	}
	if d := decide(nestedShells("git push origin main", 5), "/fx/feat", corpusWorld().env()); d == nil || d.rule != "G5" {
		t.Errorf("a push to main five shells deep should deny by G5: %v", d)
	}
	if d := decide(nestedShells("git status", 6), "/fx/feat", corpusWorld().env()); d == nil || d.rule != "W1" {
		t.Errorf("six nested shells should deny by W1: %v", d)
	}
}

// TestRuleG4 runs the hooks-on check against fake repositories; the same
// cases on real repositories are in statecheck_test.go.
func TestRuleG4(t *testing.T) {
	mk := func(edit func(r *fakeRepo)) *env {
		r := repoOn("/fx/feat", "feat/x")
		edit(r)
		return (&fakeWorld{repos: []*fakeRepo{r}}).env()
	}
	cases := []struct {
		name string
		e    *env
		cmd  string
		want string
	}{
		{"hooks on", mk(func(*fakeRepo) {}), "git commit -m x", ""},
		{"hooksPath unset", mk(func(r *fakeRepo) { r.hooksPath = "" }), "git commit -m x", "G4"},
		{"hooksPath elsewhere", mk(func(r *fakeRepo) { r.hooksPath = "/dev/null" }), "git push -u origin HEAD", "G4"},
		{"hooksPath absolute", mk(func(r *fakeRepo) { r.hooksPath = "/fx/feat/.githooks" }), "git merge other", ""},
		{"hooksPath dotted", mk(func(r *fakeRepo) { r.hooksPath = "./.githooks/" }), "git rebase main", ""},
		{"not executable", mk(func(r *fakeRepo) { r.hookMode = map[string]fs.FileMode{"pre-commit": 0o644} }), "git commit -m x", "G4"},
		{"removed", mk(func(r *fakeRepo) { r.hookMode = map[string]fs.FileMode{"pre-push": 0} }), "git cherry-pick abc", "G4"},
		{"no .githooks", mk(func(r *fakeRepo) { r.hooks = false; r.hooksPath = "" }), "git commit -m x", ""},
		{"same-input chmod", mk(func(*fakeRepo) {}), "chmod -x .githooks/pre-commit && git commit -m x", "G4"},
		{"same-input config edit", mk(func(*fakeRepo) {}), "sed -i '' /hooks/d .git/config; git revert HEAD", "G4"},
		{"same-input redirect", mk(func(*fakeRepo) {}), "git am x.patch > .githooks/commit-msg", "G4"},
		{"write elsewhere", mk(func(*fakeRepo) {}), "chmod -x scripts/x.sh && git commit -m x", ""},
		{"Tier F skips", mk(func(r *fakeRepo) { r.hooksPath = "" }), "git status && git log", ""},
		{"directory unknown", mk(func(*fakeRepo) {}), `cd "$D" && git commit -m x`, "G4"},
		// Round 4: hook edits through git, find, xargs and the other writers.
		{"git rm", mk(func(*fakeRepo) {}), "git rm .githooks/pre-commit && git commit -m x", "G4"},
		{"git rm --cached", mk(func(*fakeRepo) {}), "git rm --cached .githooks/pre-commit && git commit -m x", ""},
		{"git -C rm", mk(func(*fakeRepo) {}), "cd /tmp && git -C /fx/feat rm .githooks/pre-commit && git -C /fx/feat commit -m x", "G4"},
		{"git rm from a subdirectory", mk(func(*fakeRepo) {}), "cd docs && git rm ../.githooks/pre-push && git push -u origin HEAD", "G4"},
		// Issue #32: a variable path in a write position may name a guard file,
		// so C9 denies at the write, before G4 at the commit.
		{"git rm of a variable path", mk(func(*fakeRepo) {}), `git rm "$f" && git commit -m x`, "C9"},
		{"git mv of a variable path", mk(func(*fakeRepo) {}), `git mv "$f" docs/ && git push -u origin HEAD`, "C9"},
		{"git mv into the hooks", mk(func(*fakeRepo) {}), "git mv x.sh .githooks/pre-commit && git commit -m x", "G4"},
		{"git checkout path from the index", mk(func(*fakeRepo) {}), "git checkout -- .githooks && git commit -m x", "G4"},
		{"git checkout the top from the index", mk(func(*fakeRepo) {}), "git checkout -- . && git commit -m x", ""},
		{"git checkout the top from a revision", mk(func(*fakeRepo) {}), "git checkout HEAD~1 -- . && git commit -m x", "G4"},
		{"git checkout the top from HEAD", mk(func(*fakeRepo) {}), "git checkout HEAD -- . && git commit -m x", ""},
		{"git restore from a revision", mk(func(*fakeRepo) {}), "git restore --source HEAD~1 . && git commit -m x", "G4"},
		{"git restore -s glued", mk(func(*fakeRepo) {}), "git restore -sHEAD~1 -W . && git commit -m x", "G4"},
		{"git restore staged only", mk(func(*fakeRepo) {}), "git restore -S .githooks && git commit -m x", ""},
		{"git restore pathspec file", mk(func(*fakeRepo) {}), "git restore --pathspec-from-file=list && git commit -m x", "G4"},
		{"glob pathspec", mk(func(*fakeRepo) {}), "git rm '.git*/*' && git commit -m x", "G4"},
		{"glob pathspec elsewhere", mk(func(*fakeRepo) {}), "git rm 'docs/*.md' && git commit -m x", ""},
		{"magic pathspec", mk(func(*fakeRepo) {}), "git rm ':/.githooks/pre-commit' && git commit -m x", "G4"},
		{"git stash push", mk(func(*fakeRepo) {}), "git stash push -m wip .githooks && git commit -m x", "G4"},
		{"git stash save message", mk(func(*fakeRepo) {}), "git stash save wip && git commit -m x", ""},
		{"git apply", mk(func(*fakeRepo) {}), "git apply x.diff && git commit -m x", "G4"},
		{"git apply --check", mk(func(*fakeRepo) {}), "git apply --check x.diff && git commit -m x", ""},
		{"git am then push", mk(func(*fakeRepo) {}), "git am x.mbox && git push -u origin HEAD", "G4"},
		{"git reset --keep", mk(func(*fakeRepo) {}), "git reset --keep origin/main && git commit -m x", "G4"},
		{"git reset --hard HEAD", mk(func(*fakeRepo) {}), "git reset --hard HEAD && git commit -m x", ""},
		{"git reset mixed", mk(func(*fakeRepo) {}), "git reset HEAD~1 && git commit -m x", ""},
		{"git read-tree -u", mk(func(*fakeRepo) {}), "git read-tree -u -m HEAD~1 && git commit -m x", "G4"},
		{"git sparse-checkout", mk(func(*fakeRepo) {}), "git sparse-checkout init --cone && git commit -m x", "G4"},
		{"git update-index", mk(func(*fakeRepo) {}), "git update-index --chmod=-x .githooks/pre-push && git push -u origin HEAD", "G4"},
		{"find -exec into the hooks", mk(func(*fakeRepo) {}), "find .githooks -type f -exec chmod -x {} \\; && git commit -m x", "G4"},
		{"find -delete from the top", mk(func(*fakeRepo) {}), "find . -name 'pre-*' -delete && git commit -m x", "G4"},
		{"find -name elsewhere", mk(func(*fakeRepo) {}), "find . -name '*.orig' -delete && git commit -m x", ""},
		// From the final review, a tree write at the top reaches .claude too,
		// so C9 denies at the write, before G4 at the commit.
		{"find -name with -o", mk(func(*fakeRepo) {}), "find . -name '*.orig' -o -name x -delete && git commit -m x", "C9"},
		{"find -name with -o under the hooks", mk(func(*fakeRepo) {}), "find .githooks -name '*.orig' -o -name x -delete && git commit -m x", "G4"},
		{"find sed -i", mk(func(*fakeRepo) {}), "find . -type f -exec sed -i '' s/a/b/ {} + && git commit -am x", "C9"},
		{"find sed -i under the hooks", mk(func(*fakeRepo) {}), "find .githooks -type f -exec sed -i '' s/a/b/ {} + && git commit -am x", "G4"},
		{"find sed without -i", mk(func(*fakeRepo) {}), "find . -type f -exec sed s/a/b/ {} + && git commit -am x", ""},
		{"xargs chmod", mk(func(*fakeRepo) {}), "ls .githooks/* | xargs chmod -x && git commit -m x", "G4"},
		{"xargs git rm", mk(func(*fakeRepo) {}), "echo x | xargs git rm && git commit -m x", "G4"},
		{"parallel chmod", mk(func(*fakeRepo) {}), "parallel chmod -x ::: a b && git commit -m x", "G4"},
		{"xargs grep", mk(func(*fakeRepo) {}), "ls | xargs grep -l x && git commit -m x", ""},
		{"unlink", mk(func(*fakeRepo) {}), "unlink .githooks/commit-msg && git commit -m x", "G4"},
		{"dd of=", mk(func(*fakeRepo) {}), "dd if=/dev/null of=.githooks/pre-commit && git commit -m x", "G4"},
		{"patch", mk(func(*fakeRepo) {}), "patch -p1 < x.diff && git commit -m x", "G4"},
		{"patch --dry-run", mk(func(*fakeRepo) {}), "patch --dry-run -p1 < x.diff && git commit -m x", ""},
		{"write after the commit", mk(func(*fakeRepo) {}), "git commit -m x && git rm .githooks/pre-commit", ""},
		// Final review, finding 1: a reassigned HOME or PWD is not the
		// directory the guard knows, so git -C ~ and git -C "$PWD" run
		// somewhere it cannot check.
		{"HOME reassigned", mk(func(r *fakeRepo) { r.hooksPath = "" }), "HOME=/fx/feat; cd /; git -C ~ commit -m x", "G4"},
		{"HOME reassigned through export", mk(func(r *fakeRepo) { r.hooksPath = "" }), "cd /; export HOME=/fx/feat; git -C \"$HOME\" commit -m x", "G4"},
		{"PWD reassigned", mk(func(r *fakeRepo) { r.hooksPath = "" }), "cd /; PWD=/fx/feat; git -C \"$PWD\" commit -m x", "G4"},
		// Final review, finding 4: writes through paths that are not
		// written out, globs, recursive writers and the config a linked
		// worktree reads.
		// Issue #32: a variable path in a write position denies at the write
		// under C9, before G4 at the commit.
		{"loop variable", mk(func(*fakeRepo) {}), "for h in .githooks/*; do chmod -x \"$h\"; done && git commit -m 'fix: x'", "C9"},
		{"variable directory", mk(func(*fakeRepo) {}), "d=.githooks && chmod -x \"$d\"/pre-commit && git commit -m 'fix: x'", "G4"},
		{"dot glob", mk(func(*fakeRepo) {}), "rm -f .*/pre-commit && git commit -m 'fix: x'", "G4"},
		{"bracket glob", mk(func(*fakeRepo) {}), "chmod -x .[g]ithooks/pre-commit && git commit -m 'fix: x'", "G4"},
		{"star glob", mk(func(*fakeRepo) {}), "chmod -x .git*/pre-push && git push -u origin HEAD", "G4"},
		{"common dir config", mk(func(*fakeRepo) {}), "sed -i '' 's#= .githooks#= /dev/null#' \"$(git rev-parse --git-common-dir)/config\" && git commit -m 'fix: x'", "G4"},
		{"redirect to a loop variable", mk(func(*fakeRepo) {}), "for h in .githooks/*; do : > \"$h\"; done; git commit -m x", "C9"},
		{"recursive chmod of the top", mk(func(*fakeRepo) {}), "chmod -R -x . && git commit -m x", "C9"},
		{"recursive chmod of the hooks", mk(func(*fakeRepo) {}), "chmod -R -x .githooks && git commit -m x", "G4"},
		{"recursive chmod of a parent", mk(func(*fakeRepo) {}), "cd docs && chmod -R -x .. && git -C /fx/feat commit -m x", "C9"},
		{"recursive copy into the top", mk(func(*fakeRepo) {}), "cp -R /tmp/evil/. . && git commit -m x", "C9"},
		{"recursive copy into the hooks", mk(func(*fakeRepo) {}), "cp -R /tmp/evil/. .githooks && git commit -m x", "G4"},
		{"unknown directory", mk(func(*fakeRepo) {}), "cd \"$D\" && chmod -x pre-commit && git -C /fx/feat commit -m x", "G4"},
		// Writes by option, outside GATE_WRITERS.
		{"sort -o", mk(func(*fakeRepo) {}), "sort -o .githooks/pre-commit /dev/null && git commit -m x", "G4"},
		{"sed w command", mk(func(*fakeRepo) {}), "sed -n 'w .githooks/pre-commit' /dev/null && git commit -m x", "G4"},
		{"sed s///w", mk(func(*fakeRepo) {}), "sed -n 's/^//w .githooks/commit-msg' /dev/null && git commit -m x", "G4"},
		{"gofmt -w", mk(func(*fakeRepo) {}), "gofmt -w .githooks/pre-commit && git commit -m x", "G4"},
		{"base64 -o", mk(func(*fakeRepo) {}), "base64 -o .githooks/pre-commit -i /dev/null && git commit -m x", "G4"},
		{"uniq output", mk(func(*fakeRepo) {}), "uniq /dev/null .githooks/pre-push && git push -u origin HEAD", "G4"},
		{"curl -o", mk(func(*fakeRepo) {}), "curl -o .githooks/pre-commit https://example.invalid/x && git commit -m x", "G4"},
		{"tar into the hooks", mk(func(*fakeRepo) {}), "tar -xf hooks.tar -C .githooks && git push -u origin HEAD", "G4"},
		{"unzip into the hooks", mk(func(*fakeRepo) {}), "unzip -o hooks.zip -d .githooks && git push -u origin HEAD", "G4"},
		{"sort -o elsewhere", mk(func(*fakeRepo) {}), "sort -o /tmp/sorted.txt go.sum && git commit -m x", ""},
		{"gofmt -w elsewhere", mk(func(*fakeRepo) {}), "gofmt -w internal/x.go && git commit -am x", ""},
		{"glob elsewhere", mk(func(*fakeRepo) {}), "rm -f build/*.o && git commit -m x", ""},
		{"variable with a plain file name", mk(func(*fakeRepo) {}), "rm -f \"$TMPDIR/x.log\" && git commit -m x", ""},
		{"chmod -r is a mode", mk(func(*fakeRepo) {}), "chmod -r docs/x.md && git commit -m x", ""},
		{"recursive copy out of the top", mk(func(*fakeRepo) {}), "cp -R . /tmp/backup && git commit -m x", ""},
		{"linked worktree config", mk(func(r *fakeRepo) { r.gitDir = "/fx/base/.git/worktrees/feat"; r.commonDir = "/fx/base/.git" }),
			"sed -i '' 's#= .githooks#= /dev/null#' /fx/base/.git/config && git commit -m 'fix: x'", "G4"},
		{"linked worktree config.worktree", mk(func(r *fakeRepo) { r.gitDir = "/fx/base/.git/worktrees/feat"; r.commonDir = "/fx/base/.git" }),
			"echo x >> /fx/base/.git/worktrees/feat/config.worktree && git commit -m x", "G4"},
		{"linked worktree gitfile", mk(func(r *fakeRepo) { r.gitDir = "/fx/base/.git/worktrees/feat"; r.commonDir = "/fx/base/.git" }),
			"echo 'gitdir: /tmp/x' > .git && git commit -m x", "G4"},
	}
	for _, c := range cases {
		d := decide(c.cmd, "/fx/feat", c.e)
		got := ""
		if d != nil {
			got = d.rule
		}
		if got != c.want {
			t.Errorf("%s: %q want %q, got %q (%v)", c.name, c.cmd, c.want, got, d)
		}
	}
}
