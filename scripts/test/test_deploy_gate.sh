#!/bin/bash
# shellcheck disable=SC2310 # the test calls the gate and its helpers in conditions to read their status
# Tests deploy/deploy.sh's release gate: a deploy goes ahead only when the commit has at least one
# ci-status check run and every one of them completed with success. A stub gh on PATH answers the
# check-runs read as `gh api ... --jq` prints it (one "<status> <conclusion> <url>" line per run)
# and records its arguments, so the test also checks the call is a read of the right endpoint.
# local_checks runs with git and origin stubbed: a refused gate stops it, and a passed gate lets it
# go on to its dist/ checks.
#
# Usage: scripts/test/test_deploy_gate.sh
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-deploy-gate-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT

# shellcheck source=deploy/deploy.sh
source "${root}/deploy/deploy.sh" # functions only: deploy.sh runs main when executed
set +e

sha=0123456789abcdef0123456789abcdef01234567
bin=${work}/bin
mkdir -p "${bin}" "${work}/empty" # empty: a PATH without gh
cat >"${bin}/gh" <<'EOF'
#!/bin/bash
# Stub gh: records its arguments, prints STUB_RUNS, exits STUB_RC.
printf '%s\n' "$@" >"${STUB_ARGS}"
if [[ -n "${STUB_RUNS}" ]]; then printf '%s\n' "${STUB_RUNS}"; fi
exit "${STUB_RC:-0}"
EOF
chmod 755 "${bin}/gh"
export STUB_ARGS=${work}/gh-args STUB_RUNS='' STUB_RC=0
path_with_gh=${bin}:${PATH}

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	sed 's/^/      /' "${work}/out"
	failed=$((failed + 1))
}

gate() { # gate RUNS [RC]: ci_green on sha with the stub answering RUNS and exiting RC
	STUB_RUNS=$1 STUB_RC=${2:-0} PATH=${path_with_gh} ci_green "${sha}" >"${work}/out" 2>&1
}
says() { grep -q -F -- "$1" "${work}/out"; }

url=https://github.com/economyofwisdom/communitytokens.org/runs
if gate "completed success ${url}/1"; then pass "one successful run passes"; else fail "one successful run passes"; fi
if gate "completed success ${url}/1
completed success ${url}/2"; then pass "two successful runs pass"; else fail "two successful runs pass"; fi
if ! gate "completed success ${url}/1
completed failure ${url}/2" && says "${url}/2" && says "failure"; then
	pass "a failed run among successful ones refuses and names it"
else
	fail "a failed run among successful ones refuses and names it"
fi
if ! gate "in_progress none ${url}/3" && says "${url}/3"; then
	pass "a run still in progress refuses"
else
	fail "a run still in progress refuses"
fi
if ! gate "completed cancelled ${url}/4"; then pass "a cancelled run refuses"; else fail "a cancelled run refuses"; fi
if ! gate "" && says "no ci-status check run"; then
	pass "no run at all refuses"
else
	fail "no run at all refuses"
fi
if ! gate "" 1 && says "could not read"; then pass "a failed gh call refuses"; else fail "a failed gh call refuses"; fi
if ! PATH=${work}/empty ci_green "${sha}" >"${work}/out" 2>&1 && says "gh is not installed"; then
	pass "a missing gh refuses"
else
	fail "a missing gh refuses"
fi

# The call is a read: gh api on the commit's ci-status check runs, with no method, field or input flag.
gate "completed success ${url}/1" >/dev/null 2>&1
want="repos/economyofwisdom/communitytokens.org/commits/${sha}/check-runs?check_name=ci-status&filter=latest&per_page=100"
first=$(sed -n 1p "${STUB_ARGS}")
if [[ "${first}" = api ]] && grep -q -x -F -- "${want}" "${STUB_ARGS}" &&
	! grep -q -E -- '^(-X|--method|-f|-F|--field|--raw-field|--input)' "${STUB_ARGS}"; then
	pass "the gate reads the commit's ci-status check runs with a GET"
else
	cp "${STUB_ARGS}" "${work}/out"
	fail "the gate reads the commit's ci-status check runs with a GET"
fi

# local_checks: a clean tree at a pushed commit. The gate decides whether it reaches dist/.
local_check_run() { # local_check_run RUNS: local_checks in a subshell with git and origin stubbed
	(
		git() {
			case "$1" in
			status) return 0 ;;
			rev-parse) if [[ "$*" = *--short* ]]; then echo "${sha:0:7}"; else echo "${sha}"; fi ;;
			*) command git "$@" ;;
			esac
		}
		origin_branch() { echo build/demo; }
		dist=${work}/no-dist
		STUB_RUNS=$1 PATH=${path_with_gh} local_checks
	) >"${work}/out" 2>&1
}
if ! local_check_run "completed failure ${url}/5" && says "ci-status" && ! says "dist/"; then
	pass "local_checks stops at a refused gate, before dist/"
else
	fail "local_checks stops at a refused gate, before dist/"
fi
if ! local_check_run "completed success ${url}/6" && says "dist/ct-gateway-linux-arm64 is missing"; then
	pass "local_checks goes on to dist/ once the gate passes"
else
	fail "local_checks goes on to dist/ once the gate passes"
fi

printf '%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
