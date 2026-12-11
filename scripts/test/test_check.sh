#!/usr/bin/env bash
# Self-test for check.sh. Each case plants one defect in a throwaway copy of
# the work tree and asserts that the stage it targets fails on it; the clean
# copy passes every stage tested here. It also feeds each fixture under
# testdata/secrets/ to gitleaks to prove each project rule fires.
#
# Usage: scripts/test/test_check.sh
# The copy reuses the installed tools (TOOLS_DIR) and the Go caches, so a warm
# run takes about two minutes. Commits inside the copy bypass the copy's own
# hooks on purpose: they plant secrets in a scratch history.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/test_check.XXXXXX")
repo="${work}/repo"
nohooks="${work}/nohooks"
out="${work}/out.txt"
export TOOLS_DIR="${root}/.tools"
case_name=setup
passed=0
rc=0

cleanup() { rm -rf "${work}"; }
trap cleanup EXIT

g() {
  git -C "${repo}" -c user.name=test_check -c user.email=test-check@example.invalid \
    -c commit.gpgsign=false -c core.hooksPath="${nohooks}" "$@"
}

fail_case() {
  echo "FAIL ${case_name}: $*"
  sed 's/^/    /' "${out}" | tail -n 60
  exit 1
}

ok() {
  passed=$((passed + 1))
  echo "ok ${case_name}"
}

# run_check <stage...>: runs the copy's check.sh, output to ${out}, status to ${rc}.
run_check() {
  rc=0
  (cd "${repo}" && ./check.sh "$@") >"${out}" 2>&1 || rc=$?
}

must_pass() { [[ "${rc}" -eq 0 ]] || fail_case "expected exit 0, got ${rc}"; }
must_fail() { [[ "${rc}" -ne 0 ]] || fail_case "expected a failure, got exit 0"; }
must_show() { grep -q -F -- "${1}" "${out}" || fail_case "output lacks: ${1}"; }

make_copy() {
  local f dir
  mkdir -p "${repo}" "${nohooks}"
  git -C "${root}" ls-files -z -co --exclude-standard >"${work}/files"
  while IFS= read -r -d '' f; do
    [[ -f "${root}/${f}" ]] || continue
    dir=.
    if [[ "${f}" == */* ]]; then dir=${f%/*}; fi
    mkdir -p "${repo}/${dir}"
    cp -p "${root}/${f}" "${repo}/${f}"
  done <"${work}/files"
  g init -q -b main
  g add -A
  g commit -q -m "base"
  g tag base
}

reset_copy() {
  g reset -q --hard base
  g clean -qfdx
  g config core.hooksPath .githooks
  g update-ref refs/remotes/origin/main base
}

plant() { # plant <path>: writes stdin to <path> in the copy
  mkdir -p "${repo}/${1%/*}"
  cat >"${repo}/${1}"
}

# --- runner ---------------------------------------------------------------

case_runner_reports_each_stage() {
  case_name=runner_reports_each_stage
  reset_copy
  printf 'package proto\n\nfunc plantedFmt( ) {\n}\n' | plant internal/proto/zz_planted.go
  run_check fmt hygiene
  must_fail
  must_show "PASS hygiene"
  must_show "FAIL fmt"
  must_show "zz_planted.go"
  ok
}

case_unknown_stage_exits_2() {
  case_name=unknown_stage_exits_2
  reset_copy
  run_check no-such-stage
  [[ "${rc}" -eq 2 ]] || fail_case "expected exit 2, got ${rc}"
  ok
}

# --- fmt ------------------------------------------------------------------

case_fmt_clean() {
  case_name=fmt_clean
  reset_copy
  run_check fmt
  must_pass
  ok
}

case_fmt_unformatted_file() {
  case_name=fmt_unformatted_file
  reset_copy
  printf 'package proto\n\nfunc plantedFmt( ) {\n}\n' | plant internal/proto/zz_planted.go
  run_check fmt
  must_fail
  must_show "zz_planted.go"
  ok
}

case_fmt_goimports_grouping() {
  case_name=fmt_goimports_grouping
  reset_copy
  printf 'package proto\n\nimport (\n\t"fmt"\n\t"github.com/coder/websocket"\n)\n\nvar (\n\t_ = fmt.Sprint\n\t_ websocket.MessageType\n)\n' | plant internal/proto/zz_planted.go
  run_check fmt
  must_fail
  must_show "zz_planted.go"
  ok
}

# --- hygiene --------------------------------------------------------------

case_hygiene_clean() {
  case_name=hygiene_clean
  reset_copy
  run_check hygiene
  must_pass
  ok
}

case_hygiene_nolint_without_reason() {
  case_name=hygiene_nolint_without_reason
  reset_copy
  printf 'package proto\n\nimport "os"\n\nfunc plantedNolint() {\n\tos.Remove("a") //nolint:errcheck\n\tos.Remove("b") //nolint\n}\n' | plant internal/proto/zz_planted.go
  run_check hygiene
  must_fail
  must_show "internal/proto/zz_planted.go:6"
  must_show "internal/proto/zz_planted.go:7"
  ok
}

case_hygiene_nolint_with_reason() {
  case_name=hygiene_nolint_with_reason
  reset_copy
  printf 'package proto\n\nimport "os"\n\nfunc plantedNolint() {\n\tos.Remove("a") //nolint:errcheck // planted: a reason is given\n}\n' | plant internal/proto/zz_planted.go
  run_check hygiene
  must_pass
  ok
}

unquoted_echo() {
  cat <<'EOF'
echo $1
EOF
}

case_hygiene_shellcheck_directive_without_reason() {
  case_name=hygiene_shellcheck_directive_without_reason
  reset_copy
  # The directive is built from fragments so this file passes its own hygiene scan.
  { printf '#!/usr/bin/env bash\nset -eu\n\n# shellcheck %s\n' disable=SC2086; unquoted_echo; } |
    plant scripts/planted.sh
  run_check hygiene
  must_fail
  must_show "scripts/planted.sh:4"
  ok
}

case_hygiene_hooks_path_unset() {
  case_name=hygiene_hooks_path_unset
  reset_copy
  g config --unset core.hooksPath
  run_check hygiene
  must_fail
  must_show "core.hooksPath"
  ok
}

# --- lint -----------------------------------------------------------------

case_lint_clean() {
  case_name=lint_clean
  reset_copy
  run_check lint
  must_pass
  ok
}

case_lint_new_go_finding() {
  case_name=lint_new_go_finding
  reset_copy
  printf 'package proto\n\nimport "os"\n\nfunc plantedLint() {\n\tos.Remove("x")\n}\n' | plant internal/proto/zz_planted.go
  run_check lint
  must_fail
  must_show "internal/proto/zz_planted.go:6"
  must_show "errcheck"
  ok
}

case_lint_nolint_without_reason() {
  case_name=lint_nolint_without_reason
  reset_copy
  printf 'package proto\n\nimport "os"\n\nfunc plantedNolint() {\n\tos.Remove("x") //nolint:errcheck\n}\n' | plant internal/proto/zz_planted.go
  run_check lint
  must_fail
  must_show "nolintlint"
  ok
}

case_lint_shellcheck_finding() {
  case_name=lint_shellcheck_finding
  reset_copy
  { printf '#!/usr/bin/env bash\nset -eu\n'; unquoted_echo; } | plant scripts/planted.sh
  run_check lint
  must_fail
  must_show "scripts/planted.sh"
  must_show "SC2086"
  ok
}

workflow() { # workflow <uses-line>
  printf 'name: planted\non: push\npermissions:\n  contents: read\njobs:\n  planted:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: %s\n' "${1}"
}

case_lint_unpinned_action() {
  case_name=lint_unpinned_action
  reset_copy
  workflow 'actions/checkout@v4' | plant .github/workflows/planted.yml
  run_check lint
  must_fail
  must_show "actions/checkout@v4"
  ok
}

case_lint_third_party_action() {
  case_name=lint_third_party_action
  reset_copy
  workflow 'docker/login-action@74a5d142397b4f367a81961eba4e8cd7edddf772 # v3.4.0' | plant .github/workflows/planted.yml
  run_check lint
  must_fail
  must_show "docker/login-action"
  ok
}

case_lint_pinned_action() {
  case_name=lint_pinned_action
  reset_copy
  workflow 'actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683 # v4.2.2' | plant .github/workflows/planted.yml
  run_check lint
  must_pass
  ok
}

# --- types ----------------------------------------------------------------

case_types_clean() {
  case_name=types_clean
  reset_copy
  run_check types
  must_pass
  ok
}

case_types_linux_only_error() {
  case_name=types_linux_only_error
  reset_copy
  printf 'package proto\n\nvar plantedLinux int = "x"\n' | plant internal/proto/zz_planted_linux.go
  run_check types
  must_fail
  must_show "zz_planted_linux.go"
  must_show "linux/amd64"
  ok
}

# --- test -----------------------------------------------------------------

sandbox_probe() {
  cat <<'EOF'
package zzsandbox

import (
	"errors"
	"net"
	"syscall"
	"testing"
)

func TestSandboxedNetwork(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on loopback: %v", err)
	}
	defer l.Close()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatalf("dial own loopback listener: %v", err)
	}
	c.Close()
	for _, addr := range []string{"127.0.0.1:11434", "127.0.0.1:1234", "1.1.1.1:443"} {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
		}
		if !errors.Is(err, syscall.EPERM) {
			t.Errorf("dial %s: %v, want EPERM from the sandbox", addr, err)
		}
	}
}
EOF
}

case_test_clean_and_sandboxed() {
  case_name=test_clean_and_sandboxed
  reset_copy
  local os
  os=$(uname -s)
  if [[ "${os}" != Darwin ]]; then
    run_check test
    must_pass
    ok
    return
  fi
  sandbox_probe | plant internal/zzsandbox/sandbox_test.go
  run_check test
  must_pass
  must_show "internal/zzsandbox"
  # Control: the same probe outside the sandbox does not see EPERM.
  rc=0
  (cd "${repo}" && go test -count=1 ./internal/zzsandbox/) >"${out}" 2>&1 || rc=$?
  [[ "${rc}" -ne 0 ]] || fail_case "the probe passed outside the sandbox, so it proves nothing"
  ok
}

case_test_failing_test() {
  case_name=test_failing_test
  reset_copy
  printf 'package proto\n\nimport "testing"\n\nfunc TestPlantedFailure(t *testing.T) {\n\tt.Fatal("planted failure")\n}\n' | plant internal/proto/zz_planted_test.go
  run_check test
  must_fail
  must_show "planted failure"
  ok
}

case_test_coverage_floor() {
  case_name=test_coverage_floor
  reset_copy
  printf '100.0\n' >"${repo}/scripts/coverage-floor"
  run_check test
  must_fail
  must_show "below the floor"
  ok
}

# --- secrets --------------------------------------------------------------

case_secrets_rules_fire_on_fixtures() {
  case_name=secrets_rules_fire_on_fixtures
  local gitleaks pair fixture rule scan
  gitleaks=$("${root}/scripts/tools.sh" path gitleaks)
  scan="${work}/scan"
  for pair in \
    ct-consumer-key.txt:ct-consumer-key \
    ct-box-token.txt:ct-box-token \
    ct-box-token-long.txt:ct-box-token \
    ct-enrollment-secret.txt:ct-enrollment-secret \
    ct-invite.txt:ct-invite \
    aws-access-key.txt:aws-access-token; do
    fixture=${pair%%:*}
    rule=${pair#*:}
    rm -rf "${scan}"
    mkdir -p "${scan}"
    # Outside testdata/secrets/ the path allowlist no longer applies.
    cp "${root}/testdata/secrets/${fixture}" "${scan}/${fixture}"
    rc=0
    "${gitleaks}" dir --config "${root}/.gitleaks.toml" --no-banner --no-color --exit-code 1 \
      --report-format json --report-path "${work}/report.json" "${scan}" >"${out}" 2>&1 || rc=$?
    [[ "${rc}" -eq 1 ]] || fail_case "${fixture}: gitleaks exit ${rc}, want 1"
    grep -q -E "\"RuleID\": *\"${rule}\"" "${work}/report.json" ||
      { cp "${work}/report.json" "${out}"; fail_case "${fixture}: rule ${rule} did not fire"; }
  done
  ok
}

case_secrets_clean() {
  case_name=secrets_clean
  reset_copy
  run_check secrets
  must_pass
  ok
}

case_secrets_token_in_work_tree() {
  case_name=secrets_token_in_work_tree
  reset_copy
  cp "${repo}/testdata/secrets/ct-consumer-key.txt" "${repo}/docs/planted-key.txt"
  run_check secrets
  must_fail
  must_show "docs/planted-key.txt"
  must_show "ct-consumer-key"
  ok
}

case_secrets_allowlist_only_at_root() {
  case_name=secrets_allowlist_only_at_root
  reset_copy
  mkdir -p "${repo}/internal/proto/testdata/secrets"
  cp "${repo}/testdata/secrets/ct-consumer-key.txt" "${repo}/internal/proto/testdata/secrets/key.txt"
  run_check secrets
  must_fail
  must_show "internal/proto/testdata/secrets/key.txt"
  ok
}

case_secrets_token_in_commit_range() {
  case_name=secrets_token_in_commit_range
  reset_copy
  # A fixture committed under testdata/secrets/ stays allowlisted in history.
  cp "${repo}/testdata/secrets/ct-invite.txt" "${repo}/testdata/secrets/planted-extra.txt"
  g add testdata/secrets/planted-extra.txt
  g commit -q -m "test: planted fixture"
  run_check secrets
  must_pass
  # A token committed elsewhere and deleted again is still caught in the range.
  cp "${repo}/testdata/secrets/ct-consumer-key.txt" "${repo}/docs/planted-key.txt"
  g add docs/planted-key.txt
  g commit -q -m "docs: planted key"
  g rm -q docs/planted-key.txt
  g commit -q -m "docs: remove planted key"
  run_check secrets
  must_fail
  must_show "ct-consumer-key"
  ok
}

# --- vulns ----------------------------------------------------------------

case_vulns_clean() {
  case_name=vulns_clean
  reset_copy
  run_check vulns
  must_pass
  ok
}

# --- precommit ------------------------------------------------------------

case_precommit_clean() {
  case_name=precommit_clean
  reset_copy
  run_check precommit
  must_pass
  ok
}

case_precommit_staged_token() {
  case_name=precommit_staged_token
  reset_copy
  cp "${repo}/testdata/secrets/ct-consumer-key.txt" "${repo}/docs/planted-key.txt"
  g add docs/planted-key.txt
  run_check precommit
  must_fail
  must_show "ct-consumer-key"
  ok
}

case_precommit_staged_unformatted_go() {
  case_name=precommit_staged_unformatted_go
  reset_copy
  printf 'package proto\n\nfunc plantedFmt( ) {\n}\n' | plant internal/proto/zz_planted.go
  g add internal/proto/zz_planted.go
  run_check precommit
  must_fail
  must_show "internal/proto/zz_planted.go"
  ok
}

# --- commit-msg -----------------------------------------------------------

msg_case() { # msg_case <expect pass|fail> <must-show or ""> <message>
  printf '%s\n' "${3}" >"${work}/msg"
  run_check commit-msg "${work}/msg"
  if [[ "${1}" = pass ]]; then must_pass; else must_fail; fi
  if [[ -n "${2}" ]]; then must_show "${2}"; fi
}

case_commit_msg() {
  case_name=commit_msg
  reset_copy
  msg_case pass "" "build: check.sh, test.sh, lint and secret configs"
  msg_case pass "" "$(printf 'fix(gateway): close the socket on shutdown\n\nThe body explains why.\n# Please enter the commit message for your changes.\n# Co-Authored-By: lines in comments are stripped by git.')"
  msg_case fail "Co-Authored-By" "$(printf 'feat: add the ledger\n\nCo-Authored-By: Someone <someone@example.invalid>')"
  msg_case fail "generated" "$(printf 'feat: add the ledger\n\nGenerated with a tool')"
  msg_case fail "subject" "update the ledger"
  msg_case fail "subject" "feature: add the ledger"
  msg_case fail "72" "feat: $(printf '%067d' 0)"
  local token_line
  token_line=$(tail -n 1 "${repo}/testdata/secrets/ct-consumer-key.txt")
  msg_case fail "ct-consumer-key" "$(printf 'feat: add the ledger\n\n%s' "${token_line}")"
  ok
}

main() {
  make_copy
  case_runner_reports_each_stage
  case_unknown_stage_exits_2
  case_fmt_clean
  case_fmt_unformatted_file
  case_fmt_goimports_grouping
  case_hygiene_clean
  case_hygiene_nolint_without_reason
  case_hygiene_nolint_with_reason
  case_hygiene_shellcheck_directive_without_reason
  case_hygiene_hooks_path_unset
  case_lint_clean
  case_lint_new_go_finding
  case_lint_nolint_without_reason
  case_lint_shellcheck_finding
  case_lint_unpinned_action
  case_lint_third_party_action
  case_lint_pinned_action
  case_types_clean
  case_types_linux_only_error
  case_test_clean_and_sandboxed
  case_test_failing_test
  case_test_coverage_floor
  case_secrets_rules_fire_on_fixtures
  case_secrets_clean
  case_secrets_token_in_work_tree
  case_secrets_allowlist_only_at_root
  case_secrets_token_in_commit_range
  case_vulns_clean
  case_precommit_clean
  case_precommit_staged_token
  case_precommit_staged_unformatted_go
  case_commit_msg
  echo "test_check.sh: ${passed} cases passed"
}

main "$@"
