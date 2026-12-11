#!/usr/bin/env bash
# PreToolUse hook for the Bash and Monitor tools: a thin launcher for the Go guard in
# tools/cmd/guard, which parses the command as bash and decides. The binary is
# built into .tools/guard-<hash of its sources> when missing, within a
# deadline, and smoke-run before every use (an empty command must be allowed
# and a --no-verify commit denied); one that fails the run is removed and
# rebuilt, and older guard binaries are pruned after a build. The guard runs
# as a child, never by exec, and every failure of the launcher or the guard
# exits 2 with one reason on stderr, which Claude Code treats as a block.
# Exit 1 would not block, so the launcher never exits 1. The hook command in
# .claude/settings.json ends with `|| exit 2`, so a launcher that is missing
# or not executable (sh exits 127 or 126) blocks too.
set -Eeuo pipefail

tmpbin=""
errfile=""
buildlog=""

# shellcheck disable=SC2329 # invoked through the EXIT trap
on_exit() {
  local rc=$?
  if [[ -n "${tmpbin}" ]]; then rm -f "${tmpbin}"; fi
  if [[ -n "${errfile}" ]]; then rm -f "${errfile}"; fi
  if [[ -n "${buildlog}" ]]; then rm -f "${buildlog}"; fi
  if [[ "${rc}" -ne 0 && "${rc}" -ne 2 ]]; then exit 2; fi
  exit "${rc}"
}
trap 'on_exit' EXIT

fail() {
  echo "guard-bash: $*" >&2
  exit 2
}

# set -E carries ERR into functions and $(...); only the top-level shell
# prints, so one failure gives one message.
trap 'if [[ "${BASH_SUBSHELL}" -eq 0 ]]; then echo "guard-bash: unexpected launcher error at line ${LINENO} of .claude/hooks/guard-bash.sh" >&2; fi; exit 2' ERR

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
tools="${root}/.tools"
deadline=${GUARD_BUILD_DEADLINE:-100} # seconds; the hook's own timeout is 120
if [[ ! "${deadline}" =~ ^[0-9]+$ ]]; then deadline=100; fi

command -v go >/dev/null 2>&1 || fail "go is not on PATH, so the guard cannot be built"
command -v shasum >/dev/null 2>&1 || fail "shasum is not on PATH"

input=$(cat)
errfile=$(mktemp "${TMPDIR:-/tmp}/guard-bash.XXXXXX") || fail "cannot create a temporary file"

sources=("${root}"/tools/cmd/guard/*.go "${root}/tools/go.mod" "${root}/tools/go.sum")
sum=$(cat "${sources[@]}" | shasum -a 256)
sum=${sum%% *}
bin="${tools}/guard-${sum}"
if [[ -d "${bin}" ]]; then fail "${bin} is a directory where the guard binary belongs; remove it"; fi

# smoke <binary>: sets works to 1 when the binary allows an empty command with
# no output and denies a commit with --no-verify. (An empty or script-like file
# would run as a shell script and print nothing, so allowing alone proves little.)
smoke() {
  local out rc=0
  works=0
  [[ -f "${1}" && -x "${1}" ]] || return 0
  out=$(printf '%s' '{"tool_input":{"command":""}}' | "${1}" 2>/dev/null) || rc=$?
  if [[ "${rc}" -ne 0 || -n "${out}" ]]; then return 0; fi
  out=$(printf '%s' '{"tool_input":{"command":"git commit --no-verify -m x"}}' | "${1}" 2>/dev/null) || rc=$?
  if [[ "${rc}" -eq 0 && "${out}" == *'"permissionDecision":"deny"'* ]]; then works=1; fi
}

# build: compiles the guard into tmpbin within the deadline. The environment
# must not steer the build: no GOENV file, no cross-compiling, no workspace.
build() {
  local pid rc=0 ticks=0
  mkdir -p "${tools}" 2>/dev/null || fail "cannot create ${tools}"
  [[ -w "${tools}" ]] || fail "${tools} is not writable, so the guard cannot be built there"
  tmpbin=$(mktemp "${tools}/guard-build.XXXXXX") || fail "cannot create a build file in ${tools}"
  buildlog=$(mktemp "${TMPDIR:-/tmp}/guard-build-log.XXXXXX") || fail "cannot create a temporary file"
  env -u GOOS -u GOARCH -u GOARM -u GOAMD64 -u GOFLAGS -u GOEXPERIMENT \
    GOENV=off GOWORK=off CGO_ENABLED=0 go -C "${root}/tools" build -o "${tmpbin}" ./cmd/guard >"${buildlog}" 2>&1 &
  pid=$!
  while kill -0 "${pid}" 2>/dev/null; do
    if [[ "${ticks}" -ge $((deadline * 10)) ]]; then
      pkill -TERM -P "${pid}" 2>/dev/null || true
      kill -TERM "${pid}" 2>/dev/null || true
      wait "${pid}" 2>/dev/null || true
      fail "building the guard took longer than ${deadline} s; run go -C tools build ./cmd/guard to see why"
    fi
    sleep 0.1
    ticks=$((ticks + 1))
  done
  wait "${pid}" || rc=$?
  if [[ "${rc}" -ne 0 ]]; then fail "building the guard failed: $(cat "${buildlog}" 2>/dev/null || true)"; fi
  chmod +x "${tmpbin}"
}

# prune: removes guard binaries for other sources that are over a minute old
# (a younger one may belong to a launcher still running).
prune() {
  local f name hex='^[0-9a-f]{64}$'
  for f in "${tools}"/guard-*; do
    name=${f##*/guard-}
    if [[ "${name}" =~ ${hex} && "${name}" != "${sum}" && -f "${f}" ]]; then
      if [[ -n "$(find "${f}" -prune -mmin +1 2>/dev/null || true)" ]]; then rm -f "${f}" || true; fi
    fi
  done
}

works=0
smoke "${bin}"
if [[ "${works}" -ne 1 ]]; then
  rm -f "${bin}"
  build
  smoke "${tmpbin}"
  if [[ "${works}" -ne 1 ]]; then fail "the guard built but fails its smoke run"; fi
  mv -f "${tmpbin}" "${bin}" || fail "cannot install the guard binary at ${bin}"
  tmpbin=""
  prune
fi

rc=0
out=$(printf '%s' "${input}" | "${bin}" 2>"${errfile}") || rc=$?
if [[ "${rc}" -ne 0 ]]; then
  err=$(cat "${errfile}")
  fail "the guard exited ${rc}: ${err}"
fi
if [[ -n "${out}" ]]; then printf '%s\n' "${out}"; fi
exit 0
