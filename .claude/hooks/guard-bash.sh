#!/usr/bin/env bash
# PreToolUse hook for the Bash tool: a thin launcher for the Go guard in
# tools/cmd/guard, which parses the command as bash and decides. The binary is
# built into .tools/guard-<hash of its sources> when missing. Any failure here
# (no go, a build error) exits 2 with the reason on stderr, which Claude Code
# treats as a block: the guard never fails open.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

fail() {
  echo "guard-bash: $*" >&2
  exit 2
}

command -v go >/dev/null 2>&1 || fail "go is not on PATH, so the guard cannot be built"
command -v shasum >/dev/null 2>&1 || fail "shasum is not on PATH"

sources=("${root}"/tools/cmd/guard/*.go "${root}/tools/go.mod" "${root}/tools/go.sum")
sum=$(cat "${sources[@]}" | shasum -a 256) || fail "cannot hash the guard sources"
bin="${root}/.tools/guard-${sum%% *}"

if [[ ! -x "${bin}" ]]; then
  mkdir -p "${root}/.tools" || fail "cannot create .tools"
  tmpbin=$(mktemp "${root}/.tools/guard-build.XXXXXX") || fail "cannot create a build file"
  if ! log=$(CGO_ENABLED=0 go -C "${root}/tools" build -o "${tmpbin}" ./cmd/guard 2>&1); then
    rm -f "${tmpbin}"
    fail "building the guard failed: ${log}"
  fi
  chmod +x "${tmpbin}"
  mv -f "${tmpbin}" "${bin}" || fail "cannot install the guard binary"
fi

exec "${bin}"
