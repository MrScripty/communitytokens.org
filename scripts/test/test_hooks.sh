#!/usr/bin/env bash
# Self-test for the git hooks and the Claude Code hooks. guard-bash.sh and
# stop-check.sh get sample hook JSON on stdin; the git hooks run in a scratch
# repository. Usage: scripts/test/test_hooks.sh
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/test_hooks.XXXXXX")
export TOOLS_DIR="${root}/.tools"
guard="${root}/.claude/hooks/guard-bash.sh"
stopper="${root}/.claude/hooks/stop-check.sh"
passed=0
failed=0

cleanup() { rm -rf "${work}"; }
trap cleanup EXIT

pass() { passed=$((passed + 1)); }
fail() {
  failed=$((failed + 1))
  echo "FAIL $*"
}

g() {
  git -C "${1}" -c user.name=test_hooks -c user.email=test-hooks@example.invalid \
    -c commit.gpgsign=false "${@:2}"
}

# mkrepo <dir> <branch>: a repository with one commit on <branch>, no hooks.
mkrepo() {
  mkdir -p "${1}"
  git init -q -b "${2}" "${1}"
  g "${1}" config core.hooksPath "${work}/nohooks"
  : >"${1}/seed"
  g "${1}" add seed
  g "${1}" commit -q -m seed
}

mkrepo "${work}/feat" feat/x
mkrepo "${work}/main" main

# --- guard-bash.sh -----------------------------------------------------------

# run_guard <cwd> <command>: sets guard_out and guard_rc.
run_guard() {
  local json
  json=$(jq -n --arg c "${2}" --arg d "${1}" '{tool_name:"Bash",cwd:$d,tool_input:{command:$c}}')
  guard_rc=0
  guard_out=$(printf '%s' "${json}" | "${guard}" 2>/dev/null) || guard_rc=$?
}

# classify: sets verdict to deny when the last guard run printed a well-formed denial.
classify() {
  verdict=other
  if [[ "${guard_rc}" -eq 0 ]] &&
    jq -e '.hookSpecificOutput.hookEventName == "PreToolUse"
      and .hookSpecificOutput.permissionDecision == "deny"
      and (.hookSpecificOutput.permissionDecisionReason | length > 0)' \
      <<<"${guard_out}" >/dev/null 2>&1; then
    verdict=deny
  fi
}

allow() { # allow <command> [cwd]
  run_guard "${2:-${work}/feat}" "${1}"
  if [[ "${guard_rc}" -eq 0 && -z "${guard_out}" ]]; then pass; else fail "should allow: ${1} (rc ${guard_rc}: ${guard_out})"; fi
}

deny() { # deny <command> [cwd]
  run_guard "${2:-${work}/feat}" "${1}"
  classify
  if [[ "${verdict}" == deny ]]; then pass; else fail "should deny: ${1} (rc ${guard_rc}: ${guard_out})"; fi
}

# --no-verify and -n
deny 'git commit --no-verify -m x'
deny 'git commit -m x --no-verify'
deny 'git commit -n -m x'
deny 'git commit -anm x'
deny 'git commit --no-verif -m x'
deny 'git -C /tmp commit -n -m x'
deny 'git push --no-verify'
deny 'git push --no-verify origin feat/x'
allow 'git commit -m x'
allow 'git commit -am "x"'
allow 'git commit -m "docs: the --no-verify rule"'
allow 'git commit -m "note on -n"'
allow 'git commit -mnote'
allow 'echo "git commit --no-verify"'
allow "git log --grep 'git push origin main'"

# push to main
deny 'git push origin main'
deny 'git push origin HEAD:main'
deny 'git push origin refs/heads/main'
deny 'git push origin :main'
deny 'git push origin feat/x:main'
deny 'git push origin feat/x:refs/heads/main'
deny 'git push -u origin main'
deny 'git push origin +feat/x:main'
deny 'git push --delete origin main'
deny 'git push --all'
deny 'git push --mirror'
deny 'git push' "${work}/main"
deny 'git push origin' "${work}/main"
deny 'git push origin HEAD' "${work}/main"
allow 'git push'
allow 'git push origin'
allow 'git push origin HEAD'
allow 'git push -u origin feat/x'
allow 'git push origin feat/x'
allow 'git push origin HEAD:feat/x'
allow 'git push origin feat/main'
allow 'git push origin main-fix'
allow 'git push origin :other'
allow 'git push --delete origin other'
allow 'echo "git push origin main"'

# force pushes
deny 'git push --force origin other'
deny 'git push -f origin other'
deny 'git push --force-with-lease origin other'
deny 'git push --force-with-lease=other:abc origin other'
deny 'git push origin +other'
deny 'git push origin +feat/x:other'
deny 'git push --force origin main'
deny 'git push -f origin HEAD:main'
deny 'git push -fu origin other'
deny 'git push --force' "${work}/main"
allow 'git push --force origin feat/x'
allow 'git push -f origin feat/x'
allow 'git push --force-with-lease'
allow 'git push --force-with-lease origin feat/x'
allow 'git push origin +feat/x'
allow 'git push --force origin HEAD'

# gh pr merge and gh api writes
deny 'gh pr merge 5'
deny 'gh pr merge --squash'
deny 'gh pr merge 5 --auto'
deny 'gh -R o/r pr merge 5'
deny 'gh --repo o/r pr merge 5'
deny 'gh api -X PUT repos/o/r/contents/f'
deny 'gh api --method=DELETE repos/o/r/git/refs/heads/x'
deny 'gh api --method POST repos/o/r/git/refs'
deny 'gh api -XPATCH repos/o/r/git/refs/heads/x'
deny 'gh api repos/o/r/git/refs -f ref=refs/heads/x'
deny 'gh api repos/o/r/contents/f -F content=@f'
deny 'gh api -X put repos/o/r/contents/f'
allow 'gh pr create --title t --body b'
allow 'gh pr view 5'
allow 'gh pr checks 5'
allow 'echo "gh pr merge 5"'
allow 'grep -n "gh pr merge" notes.txt'
allow 'gh api repos/o/r/contents/f'
allow 'gh api repos/o/r/git/refs/heads/x'
allow 'gh api -X GET repos/o/r/contents/f -f ref=main'
allow 'gh api -X POST repos/o/r/issues -f title=x'
allow 'gh api repos/o/r/pulls -f title=x'
allow 'gh api -X PUT repos/o/r/actions/secrets/x'

# chained, wrapped and quoted forms
deny 'echo hi && git push origin main'
deny 'ls; git commit -n -m x'
deny 'false || git push origin main'
deny 'true | git push origin main'
deny 'git status
git push origin main'
deny 'bash -c "git push origin main"'
deny "bash -c 'git push origin main'"
deny "sh -c 'gh pr merge 3'"
deny "bash -lc 'echo a; git commit --no-verify -m x'"
deny "bash -c \"bash -c 'git push origin main'\""
deny 'FOO=1 git push origin main'
deny 'env X=1 git push origin main'
deny 'sudo -n git push origin main'
deny 'time git push origin main'
deny '/usr/bin/git push origin main'
deny '(git push origin main)'
# shellcheck disable=SC2016 # the dollar signs are literal test input, not expansions
deny 'x=$(git push origin main)'
# shellcheck disable=SC2016 # the backticks are literal test input
deny 'echo `git push origin main`'
# shellcheck disable=SC2016 # literal test input
deny 'echo "$(git push origin main)"'
deny 'git push origin "main"'
deny "git push origin 'HEAD:main'"
deny 'git push origin ma\in'
deny 'if true; then git push origin main; fi'
deny 'eval "git push origin main"'
deny 'git push origin main 2>&1'
allow 'echo hi && git push origin feat/x'
allow 'git commit -m x && git push origin feat/x'
allow "bash -c 'git status'"
allow 'bash script.sh'
allow 'ls | grep main'
allow 'git status'
allow ''

# input the guard cannot parse is denied
for bad in 'not json' '{}' '{"tool_input":{}}' '{"tool_input":{"command":5}}' ''; do
  guard_rc=0
  guard_out=$(printf '%s' "${bad}" | "${guard}" 2>/dev/null) || guard_rc=$?
  classify
  if [[ "${verdict}" == deny ]]; then pass; else fail "should deny unparseable input: ${bad} (rc ${guard_rc}: ${guard_out})"; fi
done
run_guard "${work}/feat" "git commit -m 'unterminated"
classify
if [[ "${verdict}" == deny ]]; then pass; else fail "should deny an unterminated quote"; fi

# --- stop-check.sh -----------------------------------------------------------

stoprepo="${work}/stop"
mkrepo "${stoprepo}" feat/x
cat >"${stoprepo}/check.sh" <<'EOF'
#!/usr/bin/env bash
echo "ran: $*" >>"${PWD}/check.calls"
if [[ -f "${PWD}/make-fail" ]]; then
  echo "FAIL lint (1 s)"
  echo "check.sh: failed: lint test"
  exit 1
fi
echo "check.sh: 7 stages passed"
EOF
chmod +x "${stoprepo}/check.sh"
printf 'check.calls\nmake-fail\n' >"${stoprepo}/.git/info/exclude"
g "${stoprepo}" add check.sh
g "${stoprepo}" commit -q -m stub

# run_stop <json>: sets stop_out, stop_rc, and calls (the stub's call count).
run_stop() {
  stop_rc=0
  rm -f "${stoprepo}/check.calls"
  stop_out=$(printf '%s' "${1}" | CLAUDE_PROJECT_DIR="${stoprepo}" "${stopper}" 2>/dev/null) || stop_rc=$?
  calls=0
  if [[ -f "${stoprepo}/check.calls" ]]; then calls=$(grep -c '' "${stoprepo}/check.calls"); fi
}

expect_stop() { # expect_stop <label> <calls> <blocked: yes|no>
  local blocked=no
  if [[ -n "${stop_out}" ]] && jq -e '.decision == "block"' <<<"${stop_out}" >/dev/null 2>&1; then blocked=yes; fi
  if [[ "${stop_rc}" -eq 0 && "${calls}" == "${2}" && "${blocked}" == "${3}" ]]; then
    pass
  else
    fail "stop-check ${1}: rc ${stop_rc}, calls ${calls}, blocked ${blocked}, out ${stop_out}"
  fi
}

run_stop '{"hook_event_name":"Stop","stop_hook_active":false}'
expect_stop "clean tree skips the check" 0 no
echo change >"${stoprepo}/dirty"
run_stop '{"hook_event_name":"Stop","stop_hook_active":false}'
expect_stop "dirty tree passes" 1 no
run_stop '{"hook_event_name":"SubagentStop"}'
expect_stop "SubagentStop on a dirty tree runs the check" 1 no
touch "${stoprepo}/make-fail"
run_stop '{"hook_event_name":"Stop","stop_hook_active":true}'
expect_stop "stop_hook_active skips the check" 0 no
run_stop '{"hook_event_name":"Stop","stop_hook_active":false}'
expect_stop "dirty tree failing blocks" 1 yes
reason=$(jq -r '.reason' <<<"${stop_out}")
if [[ "${reason}" == "./check.sh failed: lint test; fix before stopping" ]]; then
  pass
else
  fail "stop-check reason: ${stop_out}"
fi
run_stop '{"hook_event_name":"SubagentStop","stop_hook_active":false}'
expect_stop "SubagentStop failing blocks" 1 yes
rm -f "${stoprepo}/dirty" "${stoprepo}/make-fail"

# --- git hooks in a scratch repository ---------------------------------------

hooks="${root}/.githooks"
for h in pre-commit commit-msg pre-push; do
  if [[ -x "${hooks}/${h}" ]]; then pass; else fail ".githooks/${h} is not executable"; fi
done

# githook_repo <dir>: a repository on feat/y that uses the real hooks and the
# real check.sh (with the installed tools).
githook_repo() {
  local d=${1} f
  mkdir -p "${d}/scripts" "${d}/.githooks"
  git init -q -b feat/y "${d}"
  for f in check.sh .gitleaks.toml .golangci.yml go.mod go.sum scripts/tools.sh scripts/tools.lock; do
    cp -p "${root}/${f}" "${d}/${f}"
  done
  cp -p "${hooks}"/* "${d}/.githooks/"
  mkdir -p "${d}/testdata/secrets"
  git -C "${d}" config core.hooksPath .githooks
  git -C "${d}" config user.name test_hooks
  git -C "${d}" config user.email test-hooks@example.invalid
  git -C "${d}" config commit.gpgsign false
}

gr="${work}/gr"
githook_repo "${gr}"
cp "${root}/testdata/secrets/ct-consumer-key.txt" "${gr}/leak.txt"
git -C "${gr}" add leak.txt
rc=0
out=$(git -C "${gr}" commit -m "chore: add a file" 2>&1) || rc=$?
if [[ "${rc}" -ne 0 ]] && grep -q -i -E 'gitleaks|secret' <<<"${out}"; then
  pass
else
  fail "pre-commit should block a staged ctk_ token (rc ${rc}): ${out}"
fi
if [[ -z "$(git -C "${gr}" rev-parse -q --verify HEAD 2>/dev/null || true)" ]]; then pass; else fail "the blocked commit landed"; fi

git -C "${gr}" rm -q -f --cached leak.txt
rm -f "${gr}/leak.txt"
echo hello >"${gr}/hello.txt"
git -C "${gr}" add hello.txt
rc=0
out=$(git -C "${gr}" commit -m "chore: add hello" 2>&1) || rc=$?
if [[ "${rc}" -eq 0 ]]; then pass; else fail "a clean commit should pass the hooks (rc ${rc}): ${out}"; fi

echo more >>"${gr}/hello.txt"
git -C "${gr}" add hello.txt
rc=0
out=$(git -C "${gr}" commit -m "chore: more" -m "Co-Authored-By: Someone <a@example.invalid>" 2>&1) || rc=$?
if [[ "${rc}" -ne 0 ]] && grep -q -i 'co-authored-by' <<<"${out}"; then
  pass
else
  fail "commit-msg should block a Co-Authored-By line (rc ${rc}): ${out}"
fi
rc=0
out=$(git -C "${gr}" commit -m "wip stuff" 2>&1) || rc=$?
if [[ "${rc}" -ne 0 ]]; then pass; else fail "commit-msg should block a subject without a type"; fi

# pre-push, with a stub check.sh that records its arguments.
pp="${work}/pp"
mkdir -p "${pp}/.githooks"
git init -q -b feat/y "${pp}"
cp -p "${hooks}/pre-push" "${pp}/.githooks/pre-push"
printf '#!/usr/bin/env bash\necho "$*" >>"%s/pp.calls"\n[[ ! -f "%s/pp.fail" ]]\n' "${work}" "${work}" >"${pp}/check.sh"
chmod +x "${pp}/check.sh"
zero=0000000000000000000000000000000000000000
sha=1111111111111111111111111111111111111111

# run_prepush <stdin lines>: sets pp_rc, pp_out and pp_calls.
run_prepush() {
  pp_rc=0
  rm -f "${work}/pp.calls"
  pp_out=$(cd "${pp}" && printf '%b' "${1}" | .githooks/pre-push origin file:///x 2>&1) || pp_rc=$?
  pp_calls=0
  if [[ -f "${work}/pp.calls" ]]; then pp_calls=$(grep -c '' "${work}/pp.calls"); fi
}

run_prepush "refs/heads/feat/y ${sha} refs/heads/main ${zero}\n"
if [[ "${pp_rc}" -ne 0 && "${pp_calls}" -eq 0 ]] && grep -q 'pull request' <<<"${pp_out}"; then
  pass
else
  fail "pre-push should refuse main with a pull-request message (rc ${pp_rc}, calls ${pp_calls}): ${pp_out}"
fi
run_prepush "refs/heads/a ${sha} refs/heads/feat/y ${zero}\nrefs/heads/b ${sha} refs/heads/main ${sha}\n"
if [[ "${pp_rc}" -ne 0 && "${pp_calls}" -eq 0 ]]; then pass; else fail "pre-push should refuse when any ref is main (rc ${pp_rc}, calls ${pp_calls})"; fi
run_prepush "${zero} ${zero} refs/heads/main ${sha}\n"
if [[ "${pp_rc}" -ne 0 ]]; then pass; else fail "pre-push should refuse deleting main"; fi
run_prepush "refs/heads/feat/y ${sha} refs/heads/feat/y ${zero}\n"
if [[ "${pp_rc}" -eq 0 && "${pp_calls}" -eq 1 ]] && grep -q '^default$' "${work}/pp.calls"; then
  pass
else
  fail "pre-push should run ./check.sh default once (rc ${pp_rc}, calls ${pp_calls})"
fi
run_prepush "(delete) ${zero} refs/heads/old ${sha}\n"
if [[ "${pp_rc}" -eq 0 ]]; then pass; else fail "pre-push should allow deleting a branch (rc ${pp_rc}): ${pp_out}"; fi
run_prepush "refs/heads/a ${sha} refs/heads/a ${zero}\nrefs/heads/b ${sha} refs/heads/b ${zero}\n"
if [[ "${pp_rc}" -eq 0 && "${pp_calls}" -eq 1 ]]; then pass; else fail "pre-push should run the check once for two refs (calls ${pp_calls})"; fi
touch "${work}/pp.fail"
run_prepush "refs/heads/a ${sha} refs/heads/a ${zero}\n"
if [[ "${pp_rc}" -ne 0 ]]; then pass; else fail "pre-push should fail when check.sh fails"; fi
rm -f "${work}/pp.fail"

echo "test_hooks: ${passed} passed, ${failed} failed"
[[ "${failed}" -eq 0 ]]
