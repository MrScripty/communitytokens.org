#!/usr/bin/env bash
# Stop and SubagentStop hook: when the work tree has changes, runs
# ./check.sh default and blocks the stop if it fails. Skipped when
# stop_hook_active is true (Claude is already continuing because of this hook).
set -uo pipefail

input=$(cat)
active=false
cwd=""
jq=${JQ:-/usr/bin/jq} # JQ lets the test run the python3 fallback
if [[ -x "${jq}" ]]; then
  active=$("${jq}" -r '.stop_hook_active // false' <<<"${input}" 2>/dev/null) || active=false
  cwd=$("${jq}" -r 'if (.cwd | type) == "string" then .cwd else "" end' <<<"${input}" 2>/dev/null) || cwd=""
elif command -v python3 >/dev/null 2>&1; then
  active=$(python3 -I -c 'import json, sys; print(str(bool(json.load(sys.stdin).get("stop_hook_active"))).lower())' <<<"${input}" 2>/dev/null) || active=false
  cwd=$(python3 -I -c 'import json, sys
c = json.load(sys.stdin).get("cwd")
sys.stdout.write(c if isinstance(c, str) else "")' <<<"${input}" 2>/dev/null) || cwd=""
fi
if [[ "${active}" == true ]]; then exit 0; fi

# The session can work in a worktree other than the one it started in, so the
# input's cwd decides which tree to check; CLAUDE_PROJECT_DIR is the fallback.
if [[ -z "${cwd}" || ! -d "${cwd}" ]]; then cwd=${CLAUDE_PROJECT_DIR:-.}; fi
cd "${cwd}" 2>/dev/null || exit 0
project=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
cd "${project}" || exit 0

changes=$(git status --porcelain 2>/dev/null)
if [[ -z "${changes}" ]]; then exit 0; fi

rc=0
out=$(./check.sh default 2>&1) || rc=$?
if [[ "${rc}" -eq 0 ]]; then exit 0; fi

stages=$(grep -E '^check\.sh: failed: ' <<<"${out}" | tail -n 1 | sed 's/^check\.sh: failed: //' | tr -cd 'a-z0-9 -')
if [[ -z "${stages}" ]]; then stages="exit ${rc}"; fi
# Stage names are plain words, so the reason needs no JSON escaping.
printf '{"decision":"block","reason":"./check.sh failed: %s; fix before stopping"}\n' "${stages}"
exit 0
