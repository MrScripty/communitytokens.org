# 0007. The Claude Code guard allows git and gh state changes only in listed forms

## Status

Proposed

## Context

Agents run shell commands through Claude Code's Bash tool, and through its
Monitor tool, whose command runs in the same shell. A PreToolUse hook with
the matcher `Bash|Monitor` (`.claude/hooks/guard-bash.sh`, which builds and
runs `tools/cmd/guard`) reads each command before it runs; a Monitor that
opens a WebSocket runs no shell and passes, and any other tool that reaches
the guard denies. Two rounds of a denylist guard each closed the
reported bypasses and each review found new spellings of the same kind:
clustered `gh api` flags, quoted brace expansion, abbreviated `git config`
options, `xargs` into a wrapper, value options hiding `--no-verify`. A list of
bad spellings grows with every spelling a model tries after a denial.

Threat model: the guard stops a Claude model doing ordinary work here from
skipping the local gates or changing main, release tags or repository settings
on GitHub, including through the next plausible spelling after a denial;
deliberate obfuscation (scripts, interpreters, PATH shims, symlinks) and
Edit/Write changes to gate files are out of scope, backstopped by ci-status,
the deploy gate and, for a push that runs it, pre-push's refusal of
refs/heads/main. A push from one of those routes can carry `--no-verify`,
and with no branch protection on the Free plan it lands on main before CI
runs; CI and the deploy gate are then the only checks.

## Decision

The guard allows a git or gh state change only in a form on its lists, read
from the fully evaluated argument list; reads stay open. The rule IDs below
start every denial, followed by the allowed form when there is one and the
sentence "If no allowed form fits the task, stop and ask Sev; do not try
another spelling, wrapper or tool." The lists live in `tools/cmd/guard/tables.go`,
transcribed from git 2.41.0 and gh 2.105.0 (`tools/cmd/guard/testdata/tables.txt`).

- Words (W1 to W3). The command is parsed as bash; every call, declaration and
  assignment is visited, in function bodies, substitutions and unquoted
  here-documents too. Each word is expanded as bash would (quotes, escapes,
  `$'...'`, brace expansion) with mvdan.cc/sh's `expand` package. A word that
  needs runtime state is dynamic, and in git and `gh api` arguments a dynamic
  word passes only as a quoted option value, after `--`, or as a Tier H
  operand with a written-out start. `"$@"`, `"${a[@]}"` and the other array
  expansions count as splitting even inside double quotes. The guard answers
  IFS, HOME and PWD itself, so `$IFS` is dynamic everywhere, and an input
  that assigns IFS, HOME or PWD anywhere (an assignment, a declaration, a for
  loop, `read`, `printf -v`, `${NAME:=...}`, arithmetic, `let`, an arithmetic
  `[[` test or `declare -i`) is read with that variable unknown from its
  start: after an IFS assignment every unquoted expansion is dynamic, since
  bash splits it on the new value. Direct arithmetic or `-i` assignments to
  `IFS` deny under E1.
- Commands (C1 to C9). Names compare by basename, case-insensitively. Nine
  prefixes peel by exact grammars; bash, sh, zsh, dash and ksh are parsed
  through `-c`, scripts and quoted here-documents; other shells, `eval`,
  `trap`, `alias`, `source`, `find -exec`, `watch`, `xargs` and `parallel`
  each have a rule; any other command that is not known to run nothing denies
  when an argument names git, gh or a shell, every word of an `=` value
  counting (`ssh -o ProxyCommand=...`), and a command that runs a command
  line from its arguments (sudo, caffeinate, arch, script, xcrun and the rest
  of the runners list) denies when an argument is not written out. `man -P`
  values are checked as commands. `--demo-day-override` and
  `sign-release.sh` deny, and so does any word naming `~/.communitytokens`
  or anything in it, or the release key under any name it starts (the
  `.pub` key aside): written out, as a glob (including `extglob`, `globstar`
  and leading-dot matches), as a path built from variables that can match
  them, as a dynamic file operand to a file reader or input redirect, or as
  an assignment's value. A
  command that reads whole directories (`grep -r`, `rg`, `tar`, `cp -r`,
  `find -exec` and the like) also denies on a directory above them, the
  current one included. `.claude/settings.json` denies the Read tool both
  paths. A command that removes, moves, changes the mode of or overwrites
  `.claude`, anything under `.claude/hooks` or a `.claude/settings*.json`
  file, in the repository or the home directory, denies: a file command's
  target, a redirect, `git rm`, `mv`, `checkout` and `restore` with such a
  path, a `find` writer that can reach them, and a recursive writer (`rm
  -r`, `chmod -R`, a recursive copy) on a directory that holds them. A path
  built from variables denies in a write position unless its static last
  segment rules out guard files. Writes by
  option count too: `sort -o`, `base64 -o`, `gofmt`, `goimports` and
  `shfmt -w`, `yq -i`, the output operand of `uniq` and `xxd`, sed's `w`
  command, output options (`-o`, `-O`, `--output`) on commands the guard
  does not know, and any written-out argument of an unknown command (`curl
  -o`, `go build -o`, an editor) that names those files.
- Variables and shell options (E1, E2). `GIT_*` and `GH_*` names follow an
  allowlist in every
  assignment and declaration, including `export` and `declare` reached
  through `builtin`, `command` or quoting, and a bare `export NAME`, whose
  value the guard has not seen; `BASH_ENV` and `ENV` take the script rule;
  `GLOBIGNORE`, `shopt -s` and `shopt -u` (or dynamic `shopt` arguments),
  and `set -o` and `set +o` option changes deny under E1, while read-only
  `shopt` queries and bare `set -o` stay open;
  editor and pager variables, `MANPAGER`, `BROWSER`, `LESSOPEN` and
  `LESSCLOSE` are checked as commands. `PS0`, `PS1`, `PS2` and `PS4`, which
  bash expands when it prints them (`PS4` under `set -x`), are checked as
  expanded text, and deny when not written out or set by `read` or
  `printf -v`. Any written-out word, assignment value or here-string with
  a subscript holding a substitution (`x='a[$(cmd)]'`) is checked as
  expanded text too, since arithmetic over it (`$((x))`) runs the
  substitution. `hash`, whose `-p` makes a name run a path, and `mapfile`
  and `readarray`, whose `-C` runs a callback, join the runners list.
- git (G1 to G9). Global options and `-c` keys follow lists. Subcommands are
  push, config, the hook-running Tier H and a Tier F list; aliases and
  unlisted subcommands deny. `--no-verify` and its abbreviations deny anywhere
  in a hook-running command, and `-n` in commit and am clusters, glued
  message included (`-nm'fix: x'`). Pushes name
  HEAD, HEAD:<branch> or <branch> on a remote name, to a branch that is not
  main, a ref path or a tag; a forced push updates only the current branch; a
  push without a refspec checks `@{push}`. The guard follows `cd`, `git -C`
  and branch changes along the command, and reads the branch, the local
  branches, `@{push}`, `remote.<r>.push`, `remote.<r>.mirror`,
  `core.hooksPath` and the top level from the repository. A branch change
  carries only across `&&`: after `;` or a newline it may have failed, so
  the branch is unknown. `git checkout <name>` switches only to a local
  branch the reader sees; a path restore keeps the branch, and any other
  name leaves it unknown. Before a hook-running command it checks that
  `core.hooksPath` is `.githooks`, the three hooks are executable, and no
  earlier command in the input wrote them or a git config file (the `.git`
  entry at the top, `.git/config`, and in a linked worktree the common
  directory's `config` and the worktree's `config.worktree` and
  `commondir`), through a file command, a redirect, `find` or `xargs`, or
  git itself (`rm`, `mv`, `checkout` and `restore` with paths, `stash push`,
  `update-index`, `apply`, `am`, `reset --hard` to another revision,
  `sparse-checkout`). A path that is not written out counts unless its last
  segment is written out and names neither; a glob counts when it can match
  them, or when a segment can match `..`; `chmod -R`, `rm -r` and a
  recursive copy reach everything under their path. The writes by option
  listed under C9 count here as well, and so does an unknown command's
  written-out argument that names `.githooks`, `.git/config` or
  `config.worktree` (`tar -C .githooks`, `curl -o .githooks/pre-commit`).
  `git config` writes take listed keys and `core.hooksPath .githooks`.
- gh (H1 to H7). `gh <group> <verb>` pairs follow a list. `gh auth status`
  denies `-t` and `--show-token` in every spelling, and `gh config get` a key
  holding `token`, each with any argument that is not written out; `-h`
  counts as help except under auth and config, where it names a host
  (`gh auth token -h github.com`). `gh api` takes exact
  flag spellings; reads pass; writes pass only for the pull request comment,
  reply and review endpoints and issue comments, with the endpoint written
  out; an endpoint that is not written out passes only on a plain read, as
  one word with no method but GET or HEAD and no fields or input; graphql
  mutations deny (Phase B adds a review-thread mutation allowlist).
- Launcher (L1 to L4). The build ignores GOENV, GOOS and workspaces, stops
  after 100 s, prunes old binaries, and every launcher error exits 2 with one
  message. The hook command in `.claude/settings.json` ends with
  `|| exit 2`, so a launcher that is missing, not executable or exits 1
  blocks the call where Claude Code would otherwise run it unguarded.

### Accepted denials

Each costs one retry with the allowed form the denial names: dynamic
refspecs such as `git push origin "$(git branch --show-current)"` (use
`git push -u origin HEAD`), `sh -c "$(...)"`, `trap "rm -f $tmp"` (use single
quotes), tag pushes, `bash "$s"`, `"$cmd"`, `gh -R x pr ...` (put the flag
after the verb), `gh workflow run`, `git commit -m --no-verify`, and `gh api`
writes outside the listed endpoints. Repository settings changes through
`gh api` therefore need Sev to run them. Round 4 adds: a `gh api` write with
a variable in its endpoint (write the number out), a branch change followed
by a push on the next line or after `;` (join them with `&&`), a push after
`git checkout <name>` where the name is not a local branch (write
`git checkout -- <path>` for a file), and a hook-running command after
`git apply`, `git am`, `git reset --hard <rev>`, `git sparse-checkout` or an
`xargs` or `find` writer in the same input (run them in separate calls).
Gates Task G7 adds a commit or push after `git rm` or `git mv` of a path that
is not written out, such as `git rm "$f" && git commit`, since the path may
name a hook (write the path out, or run them in separate calls).
The final review adds: a runner with an argument that is not written out,
such as `sudo "$(command -v make)" install` or `docker build -t "$tag" .`
(write the argument out, or run the command without the wrapper), and a
commit or push after a file command or redirect whose path is not written
out, such as `printf x > "$tmp" && git commit -F "$tmp"` (write the path
out, or run them in separate calls).
Issue #32 adopts the static-resolution rule for the four re-review bypass
classes: `shopt -s`/`-u` and `set -o`/`+o` changes, `GLOBIGNORE`,
arithmetic and `-i` assignments to `IFS`, globs matching dot-prefixed C9
paths (including `extglob` and `globstar`), and variable file names in C9
read or write positions (such as `find . -name x | xargs rm -f "$TMP"` or
`du -sh ~/*`, moving the existing corpus false-denial count from 4 to 6).
Writes to paths whose static last segment rules out guard files, such as
`rm -f "$TMPDIR/x.log"`, stay open.

### Parked classes

These stay allowed on purpose; `tools/cmd/guard/residual_test.go` asserts
each, with its backstop.

| Class | Backstop |
|---|---|
| Script files, interpreters, make, go run, `bash x.sh <<< ...` | CI ci-status, which on main runs after the push lands; the deploy gate; the hooks-on check at the next git command the guard reads. A `--no-verify` push from these skips pre-push |
| PATH shims, symlinks to git or /dev/stdin, shell-snapshot aliases | CI on main after the push lands; the deploy gate. A `--no-verify` push from these skips pre-push |
| symbolic-ref pointing a branch at main | pre-push refuses refs/heads/main; CI |
| Edit/Write changing gate files, and file commands in a separate call changing gate files other than `.claude/hooks` and `.claude/settings*.json` | the hooks-on check at the next hook-running git command; the gate-18 ask hook after the demo; CI's gate-change callout |
| A patch, an archive or a tree-wide git command that brings other `.claude` files (`git apply`, `tar -x`, `git checkout <rev> -- .`, a branch switch) | the hook's `\|\| exit 2` once the launcher is gone; CI's gate-change callout |
| An abbreviated value option followed by `--` and a variable (`git commit --mess -- "$NV"`) | pre-push, CI |
| curl to api.github.com with a token found outside gh | CI on main, the deploy gate's ci-status check |
| Two agents switching branches in one worktree between the hook and the command | pre-push |
| cherry-pick, revert and rebase replays skipping commit-msg by git's design | CI's full-history secrets scan |
| Hooks changed by a checkout, switch, pull, merge, rebase or cherry-pick that brings other `.githooks` files, before a hook-running command | CI ci-status, the deploy gate |
| `set -a` followed by `printf -v` or `read`, which export a variable without an assignment the guard reads | CI ci-status, the deploy gate |
| A `cd` that fails before `;`, so the next commands run in the folder the guard left (`cd /tmp/nowhere; rm .githooks/pre-commit; git commit -m x`) | CI ci-status, the deploy gate |
| `tar` or `unzip` extracting an archive whose entries name `.githooks` files, with no `.githooks` target written out | CI ci-status, the deploy gate |
| A negated branch setter (`! git checkout -b x && git push -u origin HEAD`), counted as if it succeeded | pre-push refuses refs/heads/main; CI |
| `git switch -t origin/main`, recorded as the branch `origin/main` where git names it `main` | pre-push refuses refs/heads/main; CI |

## Consequences

- A new spelling of a denied command denies because it is absent from a
  list; the guard needs no new rule per spelling.
- Ordinary work that falls outside the lists denies once and names the form
  to use. Repository settings, merges, releases and workflow runs stay with
  Sev.
- A git or gh upgrade that adds an option to a listed form needs a table
  change. Phase B adds a test of the tables against `git <sub> -h` and
  `gh api --help`.
- Branch protection is unavailable on the Free plan, so CI's ci-status check
  and the deploy gate remain the backstop for every parked class, with
  pre-push behind the routes whose push goes through the guard. A parked
  route that pushes to main with `--no-verify` lands before CI runs.
- The guard fails closed: after a checkout of a revision that has no
  launcher (main before the gates merge, among others), every later Bash
  call in the session exits 2, so the agent stops and Sev switches the
  worktree back.

## Options turned down

- A hardened denylist: two review rounds showed each fix invites the next
  spelling.
- Denying only what the threat model names, with no allowlist: it leaves the
  same open-ended spelling problem for `git push` and `gh api`.
