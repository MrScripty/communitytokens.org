#!/bin/bash
# Tests deploy/Caddyfile with a local Caddy: the whole file validates and is formatted, and its
# global log block keeps secrets out of the logs. A local site proxies to a closed port, so each
# request is a proxy error that http.log.error records, and the request carries every secret
# header and a `code` query parameter. With the block, no secret value and no secret header name
# reaches the log, while other headers and query parameters stay; without it (the control), the
# secrets appear, which shows this test can see them.
#
# Usage: CADDY=/path/to/caddy scripts/test/test_caddy_logs.sh   (default: caddy on PATH)
# Caddy v2.11.9, the version deploy/remote.sh installs. bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
caddy=${CADDY:-}
if [[ -z "${caddy}" ]]; then caddy=$(command -v caddy || true); fi
if [[ -z "${caddy}" || ! -x "${caddy}" ]]; then
	echo "test_caddy_logs.sh: needs Caddy v2.11.9; set CADDY=/path/to/caddy" >&2
	exit 2
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-caddy-test.XXXXXX")
caddy_pid=
cleanup() {
	if [[ -n "${caddy_pid}" ]]; then
		kill "${caddy_pid}" 2>/dev/null || true
		wait "${caddy_pid}" 2>/dev/null || true
	fi
	rm -rf "${work}"
}
trap cleanup EXIT
export HOME=${work} XDG_DATA_HOME=${work}/data XDG_CONFIG_HOME=${work}/config

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	failed=$((failed + 1))
}
expect() { # expect NAME COMMAND...: pass when COMMAND succeeds
	local name=$1
	shift
	if "$@"; then pass "${name}"; else fail "${name}"; fi
}

version=$("${caddy}" version)
printf 'caddy %s\n' "${version%% *}"

validates() {
	if "${caddy}" validate --config "${root}/deploy/Caddyfile" --adapter caddyfile >"${work}/validate.log" 2>&1; then return 0; fi
	cat "${work}/validate.log"
	return 1
}
formatted() {
	local out file
	out=$("${caddy}" fmt "${root}/deploy/Caddyfile")
	file=$(cat "${root}/deploy/Caddyfile")
	[[ "${out}" = "${file}" ]]
}
expect "deploy/Caddyfile validates" validates
expect "deploy/Caddyfile is formatted as caddy fmt formats it" formatted

# The global log block, as deploy/Caddyfile writes it: from "\tlog {" to the next "\t}".
block=$(awk '/^\tlog \{$/ { on = 1 } on { print } on && /^\t\}$/ { exit }' "${root}/deploy/Caddyfile")
expect "deploy/Caddyfile has a global log block" test -n "${block}"

free_port() { python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }

# Each value is unique, so finding it anywhere in the log means it leaked.
browser_secret=cts_browserSECRETk7q2mzx4
redeem_secret=cts_redeemSECRETvbn6p5jw
bearer=ctk_bearerSECRET0ra9hcd3
enroll_code=enrollcodeSECRETtx8ue2
query_code=querycodeSECRETw4lm9s
secrets="${browser_secret} ${redeem_secret} ${bearer} ${enroll_code} ${query_code}"

entry= # the logged entry for the request with the secrets
logfile=
# run_case NAME BLOCK: Caddy with BLOCK in its global options, proxying to a closed port; sends one
# request with every secret and sets entry and logfile.
run_case() {
	local name=$1 log_block=$2 port closed code
	port=$(free_port)
	closed=$(free_port)
	logfile=${work}/${name}.log
	cat >"${work}/${name}.Caddyfile" <<EOF
{
	admin off
	auto_https off
${log_block}
}

http://127.0.0.1:${port} {
	reverse_proxy 127.0.0.1:${closed} {
		flush_interval -1
	}
}
EOF
	"${caddy}" run --config "${work}/${name}.Caddyfile" --adapter caddyfile >"${logfile}" 2>&1 &
	caddy_pid=$!
	code=
	for _ in $(seq 50); do
		code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${port}/ready" || true)
		if [[ "${code}" = 502 ]]; then break; fi
		sleep 0.1
	done
	code=$(curl -s -o /dev/null -w '%{http_code}' \
		-H "X-Browser-Secret: ${browser_secret}" -H "X-Redeem-Secret: ${redeem_secret}" \
		-H "Authorization: Bearer ${bearer}" -H "X-Enroll-Code: ${enroll_code}" -H "X-Visible: kept-header" \
		"http://127.0.0.1:${port}/api/enroll/status?code=${query_code}&box=kept-param" || true)
	sleep 0.5
	kill "${caddy_pid}"
	wait "${caddy_pid}" 2>/dev/null || true
	caddy_pid=
	expect "${name}: the request is a proxy error (502)" test "${code}" = 502
	entry=$(grep -F 'kept-param' "${logfile}" || true)
}

leaked() { # leaked: names each secret value found anywhere in the log; prints nothing when none is
	local s
	for s in ${secrets}; do
		if grep -Fq -- "${s}" "${logfile}"; then printf '%s ' "${s}"; fi
	done
}
leaks() { # succeeds when a secret reached the log
	local found
	found=$(leaked)
	if [[ -n "${found}" ]]; then printf '      found %s\n' "${found}"; fi
	[[ -n "${found}" ]]
}
no_leaks() { # succeeds when no secret reached the log
	local found
	found=$(leaked)
	if [[ -n "${found}" ]]; then printf '      leaked %s\n' "${found}"; fi
	[[ -z "${found}" ]]
}
names_absent() {
	local h
	for h in X-Browser-Secret X-Redeem-Secret Authorization X-Enroll-Code; do
		if grep -Fq -- "\"${h}\"" <<<"${entry}"; then
			printf '      header %s is in the entry\n' "${h}"
			return 1
		fi
	done
}
contains() { grep -Fq -- "$1" <<<"${entry}"; }

run_case filtered "${block}"
expect "filtered: http.log.error records the request" contains '"logger":"http.log.error"'
expect "filtered: no secret value anywhere in the log" no_leaks
expect "filtered: no secret header name in the entry" names_absent
expect "filtered: other headers stay (X-Visible)" contains 'kept-header'
expect "filtered: other query parameters stay (box=kept-param)" contains 'box=kept-param'
printf '      the entry: %s\n' "${entry}"

run_case control ""
expect "control (no log block): the secrets reach the log" leaks

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
