#!/usr/bin/env bash
# Tests for scripts/repo-settings.sh check. A fake gh on PATH serves fixture
# JSON, so no test touches the network. Usage: scripts/test/test_repo_settings.sh
# Functions here return a status and are called in conditions on purpose, and the
# explicit checks after each call replace set -e, so SC2310 and SC2312 are off.
# shellcheck disable=SC2310,SC2312
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
script="${here}/../repo-settings.sh"
work=$(mktemp -d)
trap 'rm -rf "${work}"' EXIT
passed=0
failed=0

# Fake gh: `gh api <url> [--jq <filter>]`. The fixture for a url is the file
# fix/<url with / as _>; a file named <that>.err holds an error message and
# makes gh exit 1, as the real one does.
mkdir -p "${work}/bin"
cat >"${work}/bin/gh" <<'FAKE'
#!/usr/bin/env bash
url=$2
filter=""
if [[ "${3:-}" = "--jq" ]]; then filter=$4; fi
name=$(printf '%s' "${url}" | tr / _)
if [[ -f "${FIX}/${name}.err" ]]; then
  cat "${FIX}/${name}.err" >&2
  exit 1
fi
[[ -f "${FIX}/${name}" ]] || { echo "gh: no fixture ${name}" >&2; exit 1; }
if [[ -n "${filter}" ]]; then jq -r "${filter}" "${FIX}/${name}"; else cat "${FIX}/${name}"; fi
FAKE
chmod +x "${work}/bin/gh"

# good_fixtures <dir>: every setting at its wanted value.
good_fixtures() {
  local d=$1 p="repos_economyofwisdom_communitytokens.org"
  rm -rf "${d}"
  mkdir -p "${d}"
  printf '%s' '{"allow_squash_merge":true,"allow_merge_commit":false,"allow_rebase_merge":false,"allow_auto_merge":false,"delete_branch_on_merge":true,"squash_merge_commit_title":"PR_TITLE","squash_merge_commit_message":"PR_BODY"}' >"${d}/${p}"
  printf '%s' '{"enabled":true,"allowed_actions":"selected","sha_pinning_required":true}' >"${d}/${p}_actions_permissions"
  printf '%s' '{"github_owned_allowed":true,"verified_allowed":false,"patterns_allowed":[]}' >"${d}/${p}_actions_permissions_selected-actions"
  printf '%s' '{"default_workflow_permissions":"read","can_approve_pull_request_reviews":false}' >"${d}/${p}_actions_permissions_workflow"
  printf '' >"${d}/${p}_vulnerability-alerts"
  printf '%s' '{"enabled":true,"paused":false}' >"${d}/${p}_automated-security-fixes"
  printf '%s' '{"enabled":true,"enforced_by_owner":false}' >"${d}/${p}_immutable-releases"
}

pfx="repos_economyofwisdom_communitytokens.org"

# run_check <fixture dir>: sets out and rc.
run_check() {
  rc=0
  out=$(PATH="${work}/bin:${PATH}" FIX="$1" "${script}" check 2>&1) || rc=$?
}

pass() { passed=$((passed + 1)); }
fail() {
  failed=$((failed + 1))
  echo "FAIL $*"
}

# All good.
good_fixtures "${work}/good"
run_check "${work}/good"
if [[ "${rc}" -eq 0 && "${out}" == *"matches"* ]]; then pass; else fail "all good: rc ${rc}: ${out}"; fi

# One drift: merge commits turned on. Exactly that setting is named.
good_fixtures "${work}/drift"
sed -i.bak 's/"allow_merge_commit":false/"allow_merge_commit":true/' "${work}/drift/${pfx}"
run_check "${work}/drift"
if [[ "${rc}" -eq 1 && "${out}" == *"DRIFT merge commits allowed: expected false, found true"* && "${out}" != *"DRIFT squash"* ]]; then
  pass
else
  fail "one drift: rc ${rc}: ${out}"
fi

# Dependabot alerts off: the 404 body names it disabled.
good_fixtures "${work}/vuln"
printf '%s' '{"message":"Vulnerability alerts are disabled."} (HTTP 404)' >"${work}/vuln/${pfx}_vulnerability-alerts.err"
run_check "${work}/vuln"
if [[ "${rc}" -eq 1 && "${out}" == *"DRIFT Dependabot alerts: expected on, found off"* ]]; then pass; else fail "alerts off: rc ${rc}: ${out}"; fi

# An API error fails closed: a 500 on the Actions policy is drift, not a pass.
good_fixtures "${work}/err"
printf '%s' 'gh: Server Error (HTTP 500)' >"${work}/err/${pfx}_actions_permissions.err"
run_check "${work}/err"
if [[ "${rc}" -eq 1 && "${out}" == *"DRIFT allowed actions: UNREADABLE"*"HTTP 500"* ]]; then pass; else fail "api error: rc ${rc}: ${out}"; fi

# A missing fixture (gh itself failing) also fails closed.
good_fixtures "${work}/gone"
rm "${work}/gone/${pfx}_immutable-releases"
run_check "${work}/gone"
if [[ "${rc}" -ne 0 ]]; then pass; else fail "missing read passed: ${out}"; fi

# A token that cannot read the Actions settings: exit 3 and the limitation, not 0.
good_fixtures "${work}/token"
printf '%s' 'gh: Resource not accessible by integration (HTTP 403)' >"${work}/token/${pfx}_actions_permissions.err"
run_check "${work}/token"
if [[ "${rc}" -eq 3 && "${out}" == *"UNREAD allowed actions"* && "${out}" == *"could not be read"* ]]; then pass; else fail "403: rc ${rc}: ${out}"; fi

# Drift outranks an unreadable setting.
printf '%s' 'gh: Resource not accessible by integration (HTTP 403)' >"${work}/drift/${pfx}_actions_permissions.err"
run_check "${work}/drift"
if [[ "${rc}" -eq 1 ]]; then pass; else fail "drift and 403: rc ${rc}: ${out}"; fi

# No subcommand is a usage error.
rc=0
"${script}" >/dev/null 2>&1 || rc=$?
if [[ "${rc}" -ne 0 ]]; then pass; else fail "no subcommand passed"; fi

echo "test_repo_settings: ${passed} passed, ${failed} failed"
[[ "${failed}" -eq 0 ]]
