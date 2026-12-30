#!/bin/bash
# shellcheck disable=SC2310,SC2312 # check compares what a command printed, so a failed read shows as the wrong text
# Tests deploy/firewall.sh, the server firewall script for bare-metal and on-premises hosts
# (ADR 0097): ports 80 and 443 open to all, SSH open only to operator CIDRs, lock-out-safe rule
# order, --dry-run, --reset, custom --ssh-port, and refusal of missing or malformed arguments.
#
# Usage: scripts/test/test_firewall.sh
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-firewall-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT
mkdir -p "${work}/bin"

cat >"${work}/bin/ufw" <<'SH'
#!/bin/bash
printf 'ufw %s\n' "$*" >>"${STUB_DIR}/ufw.log"
SH
cat >"${work}/bin/id" <<'SH'
#!/bin/bash
if [[ "${1:-}" = -u ]]; then
	echo "${FAKE_UID:-0}"
	exit 0
fi
exec /usr/bin/id "$@"
SH
chmod 755 "${work}/bin/ufw" "${work}/bin/id"

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	if [[ -f "${work}/out" ]]; then sed 's/^/      /' "${work}/out"; fi
	failed=$((failed + 1))
}
check() { # check NAME WANT GOT
	if [[ "$3" = "$2" ]]; then pass "$1"; else fail "$1: got '$3', want '$2'"; fi
}
says() { # says NAME TEXT
	if grep -Fq -- "$2" "${work}/out"; then pass "$1"; else fail "$1: the output lacks '$2'"; fi
}
run() { # run [ENV=VALUE...] ARG...
	: >"${work}/ufw.log"
	rc=0
	env PATH="${work}/bin:${PATH}" STUB_DIR="${work}" "$@" >"${work}/out" 2>&1 || rc=$?
}
fw() { run "${fw_env[@]}" bash "${root}/deploy/firewall.sh" "$@"; }
fw_env=(FAKE_UID=0)

# Dry run prints every ufw command and calls ufw zero times, even without root.
fw_env=(FAKE_UID=1000)
fw --dry-run --ssh-from 198.51.100.7/32
check "dry run works without root" 0 "${rc}"
check "dry run calls ufw zero times" "" "$(cat "${work}/ufw.log")"
for text in "ufw allow proto tcp from 198.51.100.7/32 to any port 22" \
	"ufw allow 80/tcp" "ufw allow 443/tcp" "ufw default deny incoming" "ufw --force enable"; do
	says "dry run prints ${text}" "${text}"
done

# Apply without root is refused before calling ufw.
fw --ssh-from 198.51.100.7/32
check "apply without root is refused" "1 " "${rc} $(cat "${work}/ufw.log")"

# Apply as root sets SSH allow BEFORE default deny incoming and ufw enable (lock-out safe).
fw_env=(FAKE_UID=0)
fw --ssh-from 198.51.100.7/32 --ssh-from 2001:db8::1/128 --ssh-port 2222
check "apply with IPv4 and IPv6 CIDRs and custom SSH port succeeds" 0 "${rc}"
ssh_line=$(grep -n "ufw allow proto tcp from 198.51.100.7/32 to any port 2222" "${work}/ufw.log" | cut -d: -f1)
deny_line=$(grep -n "ufw default deny incoming" "${work}/ufw.log" | cut -d: -f1)
enable_line=$(grep -n "ufw --force enable" "${work}/ufw.log" | cut -d: -f1)
if [[ -n "${ssh_line}" && -n "${deny_line}" && -n "${enable_line}" && "${ssh_line}" -lt "${deny_line}" && "${deny_line}" -lt "${enable_line}" ]]; then
	pass "SSH allow precedes default deny incoming and enable"
else
	fail "SSH allow precedes default deny incoming and enable"
fi
for line in \
	"ufw allow proto tcp from 198.51.100.7/32 to any port 2222 comment operator" \
	"ufw allow proto tcp from 2001:db8::1/128 to any port 2222 comment operator" \
	"ufw allow 80/tcp comment http" \
	"ufw allow 443/tcp comment https" \
	"ufw default deny incoming" \
	"ufw default allow outgoing" \
	"ufw default deny routed" \
	"ufw --force enable"; do
	if grep -Fxq -- "${line}" "${work}/ufw.log"; then pass "ran: ${line}"; else fail "ran: ${line}"; fi
done

# --reset resets ufw before re-adding SSH, 80, and 443.
fw --reset --ssh-from 198.51.100.7/32
check "--reset succeeds" 0 "${rc}"
check "--reset runs ufw --force reset first" "ufw --force reset" "$(head -n 1 "${work}/ufw.log")"

# Refusals: missing --ssh-from, malformed CIDRs, bad ports, unknown flags.
fw
check "missing --ssh-from is refused" "1 " "${rc} $(cat "${work}/ufw.log")"
says "missing --ssh-from says why" "--ssh-from"

for bad in "198.51.100.7" "999.1.1.1/32" "198.51.100.7/33" "0.0.0.0/0" "::/0" "any" "198.51.100.7/32;rm" "example.org/32"; do
	fw --ssh-from "${bad}"
	check "bad CIDR '${bad}' is refused" "1 " "${rc} $(cat "${work}/ufw.log")"
done

for bad_port in 0 65536 abc -1; do
	fw --ssh-from 198.51.100.7/32 --ssh-port "${bad_port}"
	check "bad SSH port '${bad_port}' is refused" "1 " "${rc} $(cat "${work}/ufw.log")"
done

fw --bogus
check "unknown flag is refused" "2 " "${rc} $(cat "${work}/ufw.log")"

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]

