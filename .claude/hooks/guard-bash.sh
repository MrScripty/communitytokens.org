#!/usr/bin/env bash
# PreToolUse hook for the Bash tool: a thin launcher for the Go guard in
# tools/cmd/guard, which parses the command as bash and decides. The binary is
# built into .tools/guard-<hash of its sources> when missing, and smoke-run
# before every use (an empty command must be allowed and a --no-verify commit denied); one that
# fails the run is removed and rebuilt. The guard runs as a child, never by
# exec, and every failure of the launcher or the guard exits 2 with the reason
# on stderr, which Claude Code treats as a block. Exit 1 would not block, so
# the launcher never exits 1.
set -Eeuo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
tmpbin=""
errfile=""

# shellcheck disable=SC2329 # invoked through the EXIT trap
cleanup() {
  if [[ -n "${tmpbin}" ]]; then rm -f "${tmpbin}"; fi
  if [[ -n "${errfile}" ]]; then rm -f "${errfile}"; fi
}
trap 'cleanup' EXIT

fail() {
  echo "guard-bash: $*" >&2
  exit 2
}
trap 'fail "unexpected launcher error at line ${LINENO}"' ERR

command -v go >/dev/null 2>&1 || fail "go is not on PATH, so the guard cannot be built"
command -v shasum >/dev/null 2>&1 || fail "shasum is not on PATH"

input=$(cat)
errfile=$(mktemp "${TMPDIR:-/tmp}/guard-bash.XXXXXX") || fail "cannot create a temporary file"

sources=("${root}"/tools/cmd/guard/*.go "${root}/tools/go.mod" "${root}/tools/go.sum")
sum=$(cat "${sources[@]}" | shasum -a 256) || fail "cannot hash the guard sources"
bin="${root}/.tools/guard-${sum%% *}"

# smoke <binary>: sets works to 1 when the binary allows an empty command with
# no output and denies a commit with --no-verify. (An empty or script-like file
# would run as a shell script and print nothing, so allowing alone proves little.)
smoke() {
  local out rc=0
  works=0
  [[ -x "${1}" ]] || return 0
  out=$(printf '%s' '{"tool_input":{"command":""}}' | "${1}" 2>/dev/null) || rc=$?
  if [[ "${rc}" -ne 0 || -n "${out}" ]]; then return 0; fi
  out=$(printf '%s' '{"tool_input":{"command":"git commit --no-verify -m x"}}' | "${1}" 2>/dev/null) || rc=$?
  if [[ "${rc}" -eq 0 && "${out}" == *'"permissionDecision":"deny"'* ]]; then works=1; fi
}

works=0
smoke "${bin}"
if [[ "${works}" -ne 1 ]]; then
  rm -f "${bin}"
  mkdir -p "${root}/.tools" || fail "cannot create .tools"
  tmpbin=$(mktemp "${root}/.tools/guard-build.XXXXXX") || fail "cannot create a build file"
  # The environment must not steer the build: no cross-compiling, no workspace.
  if ! log=$(env -u GOOS -u GOARCH -u GOARM -u GOAMD64 -u GOFLAGS -u GOEXPERIMENT \
    GOWORK=off CGO_ENABLED=0 go -C "${root}/tools" build -o "${tmpbin}" ./cmd/guard 2>&1); then
    fail "building the guard failed: ${log}"
  fi
  chmod +x "${tmpbin}" || fail "cannot make the guard executable"
  smoke "${tmpbin}"
  if [[ "${works}" -ne 1 ]]; then fail "the guard built but fails its smoke run"; fi
  mv -f "${tmpbin}" "${bin}" || fail "cannot install the guard binary"
  tmpbin=""
fi

rc=0
out=$(printf '%s' "${input}" | "${bin}" 2>"${errfile}") || rc=$?
if [[ "${rc}" -ne 0 ]]; then
  err=$(cat "${errfile}")
  fail "the guard exited ${rc}: ${err}"
fi
if [[ -n "${out}" ]]; then printf '%s\n' "${out}"; fi
exit 0
