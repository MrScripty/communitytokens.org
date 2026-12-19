#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Tests the order of the two renames in each of deploy/remote.sh's switches: the /opt/ct link and the
# PREVIOUS file. A job killed between them leaves the first one done. The forward switch records
# PREVIOUS first; the switch back after a failed release and the rollback switch /opt/ct first.
#
# The test sources remote.sh for its functions, points them at a temporary layout, and runs each
# switch with mv replaced by a rename that SIGKILLs the shell before its Nth call. For every kill
# point it checks the state left behind: /opt/ct names the release that was healthy or the
# rollback's target, and PREVIOUS never names a release two back while the new one is current.
# It also checks that start-rollback and rollback refuse when /opt/ct is not the release they expect,
# and that the units and Caddyfile go back with the release: after a failed health check, after a
# deploy that fails before its switch, and after a rollback, in whole deploy and rollback jobs run
# on a scratch host. The same jobs check that a release's dl/ holds the agent and ct-exec downloads
# and that an upload whose SHA256SUMS lacks the ct-exec files is refused before the switch.
#
# Usage: scripts/test/test_remote_switch.sh
# bash 3.2 (macOS) or later; python3 does the renames, as rename(2) over a symlink.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-switch-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT

# shellcheck source=deploy/remote.sh
source "${root}/deploy/remote.sh" # functions only: remote.sh runs main when executed
RELEASES=${work}/opt/ct-releases
CURRENT=${work}/opt/ct
PREVIOUS=${RELEASES}/PREVIOUS
O=${RELEASES}/20261201T000000Z-0000001 # two back
P=${RELEASES}/20261202T000000Z-0000002 # previous, healthy
R=${RELEASES}/20261203T000000Z-0000003 # the new release
mkdir -p "${O}" "${P}" "${R}"
for d in "${O}" "${P}" "${R}"; do printf '#!/bin/sh\n' >"${d}/ct-gateway" && chmod 755 "${d}/ct-gateway"; done

# The host's parts a switch does not exercise.
backup() { :; }
restart_gateway() { :; }
healthy() { return 0; }
say() { :; }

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

layout() { # layout CURRENT PREVIOUS: /opt/ct links to CURRENT, PREVIOUS holds PREVIOUS
	ln -sfn "$1" "${CURRENT}"
	printf '%s\n' "$2" >"${PREVIOUS}"
}
state() { # prints "current=<name> previous=<name>" with names O, P, R
	local c p
	c=$(readlink "${CURRENT}")
	p=$(cat "${PREVIOUS}" 2>/dev/null || echo none)
	c=${c/#${O}/O}
	c=${c/#${P}/P}
	c=${c/#${R}/R}
	p=${p/#${O}/O}
	p=${p/#${P}/P}
	p=${p/#${R}/R}
	printf 'current=%s previous=%s' "${c}" "${p}"
}

# killed_at N COMMAND...: run COMMAND in a subshell whose mv SIGKILLs it before mv call N (0: never).
# Prints the state left behind.
killed_at() {
	local n=$1
	shift
	(
		calls=0
		# shellcheck disable=SC2329 # remote.sh's switches call it
		mv() { # the renames remote.sh's switches make, killed before call number n
			local src dst
			calls=$((calls + 1))
			if [[ "${calls}" -eq "${n}" ]]; then sh -c 'kill -KILL "${PPID}"'; fi
			while [[ $# -gt 2 ]]; do shift; done
			src=$1
			dst=$2
			python3 -I -c 'import os, sys; os.replace(sys.argv[1], sys.argv[2])' "${src}" "${dst}"
		}
		"$@" >/dev/null 2>&1
	) || true
	state
}

check() { # check NAME WANT GOT
	if [[ "$3" = "$2" ]]; then pass "$1: $3"; else fail "$1: $3, want $2"; fi
}

# The forward switch, from P (PREVIOUS O) to R: PREVIOUS first, then /opt/ct.
for kill_at in 1 2 0; do
	layout "${P}" "${O}"
	got=$(killed_at "${kill_at}" forward_switch "${R}" "${P}")
	case ${kill_at} in
	1) want="current=P previous=O" ;;
	2) want="current=P previous=P" ;;
	*) want="current=R previous=P" ;;
	esac
	check "forward switch, killed before rename ${kill_at/#0/(none)}" "${want}" "${got}"
done

# The switch back after a failed release, from R (PREVIOUS P) to P with PREVIOUS O restored:
# /opt/ct first, then PREVIOUS. Killed between, /opt/ct is on the healthy P; with R current,
# PREVIOUS still names P, so a rollback from R lands on P and never on O.
for kill_at in 1 2 0; do
	layout "${R}" "${P}"
	got=$(killed_at "${kill_at}" switch_back "${P}" "${O}")
	case ${kill_at} in
	1) want="current=R previous=P" ;;
	2) want="current=P previous=P" ;;
	*) want="current=P previous=O" ;;
	esac
	check "switch back, killed before rename ${kill_at/#0/(none)}" "${want}" "${got}"
done

# A rollback from R (PREVIOUS P), expecting R: /opt/ct first, then PREVIOUS. Killed between, the
# rollback has happened; PREVIOUS never equals R while R is current, so the target is never lost.
for kill_at in 1 2 0; do
	layout "${R}" "${P}"
	got=$(killed_at "${kill_at}" rollback "${R}")
	case ${kill_at} in
	1) want="current=R previous=P" ;;
	2) want="current=P previous=P" ;;
	*) want="current=P previous=R" ;;
	esac
	check "rollback, killed before rename ${kill_at/#0/(none)}" "${want}" "${got}"
done

# rollback and start-rollback refuse when /opt/ct is not the release they expect. Each runs in its
# own bash through run.sh, which sources remote.sh, points it at the layout and stubs the host parts.
cat >"${work}/run.sh" <<'SH'
#!/bin/bash
set -euo pipefail
source "$1"
RELEASES=$2
CURRENT=$3
PREVIOUS=$4
shift 4
backup() { :; }
refuse_if_locked() { :; }
launch() { rm -rf "$2"; echo "launch $3 $4"; }
"$@"
SH
on_layout() { bash "${work}/run.sh" "${root}/deploy/remote.sh" "${RELEASES}" "${CURRENT}" "${PREVIOUS}" "$@"; }
refused() { # refused MESSAGE COMMAND...: COMMAND exits non-zero, saying MESSAGE, and renames nothing
	local message=$1 out before after
	shift
	before=$(state)
	if out=$(on_layout "$@" 2>&1); then return 1; fi
	after=$(state)
	[[ "${before}" = "${after}" ]] || return 1
	grep -Fq -- "${message}" <<<"${out}"
}
expect_refused() {
	local name=$1
	shift
	if refused "$@"; then pass "${name}"; else fail "${name}"; fi
}
layout "${R}" "${P}"
expect_refused "rollback refuses when /opt/ct is another release than expected" \
	"where the rollback expected" rollback "${P}"
expect_refused "start-rollback refuses when /opt/ct is another release than expected" \
	"where the rollback expected" start_rollback "${P}"
expect_refused "start-rollback refuses a path outside the releases folder" \
	"is not a release in" start_rollback /etc
started=$(on_layout start_rollback "${R}" 2>&1 || true)
check "start-rollback with the current release starts a rollback job expecting it" "launch rollback ${R}" "${started}"
layout "${R}" "${R}"
expect_refused "rollback refuses when PREVIOUS is the current release" \
	"nothing to roll back to" rollback "${R}"

# The units and the Caddyfile go back with the release. A deploy job installs the uploaded
# ct-gateway.service, caddy.service and Caddyfile before the health check; a failed health check
# (the switch back), a deploy that fails before it switches, and a later rollback each leave the
# old release running under the units and Caddyfile it ran under, so a flag only the new binary
# knows never reaches the old one. Each job runs in its own bash through job.sh, which sources
# remote.sh, points every host path at a scratch host and stubs the parts that need root, systemd,
# Caddy or SQLite.
cat >"${work}/job.sh" <<'SH'
#!/bin/bash
# job.sh REMOTE HOST BAD COMMAND...: COMMAND with remote.sh's functions on the scratch HOST; the
# release of revision BAD fails its health check.
set -euo pipefail
source "$1"
host=$2
bad=$3
shift 3
RELEASES=${host}/opt/ct-releases
CURRENT=${host}/opt/ct
PREVIOUS=${RELEASES}/PREVIOUS
JOBS=${host}/jobs
UNITS=${host}/etc/systemd/system
CADDY_ETC=${host}/etc/caddy
CADDY_HOME=${host}/var/lib/caddy
LIBDIR=${host}/usr/local/lib/ct
STATE=${host}/var/lib/ct
DB=${STATE}/ct.db
BACKUPS=${STATE}/backups
uname() { echo aarch64; }
sqlite3() { :; }
ensure_user() { :; }
install_caddy() { caddy_changed=0; }
take_lock() { :; }
backup() { :; }
as_caddy() { :; }
systemd-analyze() { :; }
sha256sum() { :; }
systemctl() { printf 'systemctl %s\n' "$*" >>"${host}/calls"; }
restart_gateway() { printf 'restart ct-gateway\n' >>"${host}/calls"; }
healthy() { [[ -z "${bad}" || "$1" != *-"${bad}" ]]; }
install() { # install without the owner flags, which need root
	local a=()
	while [[ $# -gt 0 ]]; do
		case $1 in
		-o | -g) shift 2 ;;
		*)
			a+=("$1")
			shift
			;;
		esac
	done
	command install "${a[@]}"
}
mv() { # the rename mv -T makes; macOS mv has no -T
	while [[ $# -gt 2 ]]; do shift; done
	python3 -I -c 'import os, sys; os.replace(sys.argv[1], sys.argv[2])' "$1" "$2"
}
"$@"
SH

# new_host DIR: a host where the release P is live under the old units and Caddyfile, and O is the
# release before it.
new_host() {
	local h=$1 d
	mkdir -p "${h}/opt/ct-releases" "${h}/etc/systemd/system" "${h}/etc/caddy" "${h}/jobs"
	for d in 20261201T000000Z-0000001 20261202T000000Z-0000002; do
		mkdir -p "${h}/opt/ct-releases/${d}"
		printf '#!/bin/sh\n' >"${h}/opt/ct-releases/${d}/ct-gateway"
		chmod 755 "${h}/opt/ct-releases/${d}/ct-gateway"
	done
	ln -s "${h}/opt/ct-releases/20261202T000000Z-0000002" "${h}/opt/ct"
	printf '%s\n' "${h}/opt/ct-releases/20261201T000000Z-0000001" >"${h}/opt/ct-releases/PREVIOUS"
	printf 'ExecStart=/opt/ct/ct-gateway\n' >"${h}/etc/systemd/system/ct-gateway.service"
	printf 'caddy unit, old\n' >"${h}/etc/systemd/system/caddy.service"
	printf 'old site\n' >"${h}/etc/caddy/Caddyfile"
}
# upload HOST ID REV [BUILT]: the deploy job folder ID as deploy.sh uploads it for REV, with a unit
# whose ExecStart passes a flag the old binary lacks, a new caddy.service and a new Caddyfile.
# BUILT is the revision BUILDINFO names (REV unless given).
upload() {
	local j=$1/jobs/$2 rev=$3 built=${4:-$3} f
	mkdir -p "${j}"
	cp "${root}/deploy/remote.sh" "${j}/remote.sh"
	printf 'ExecStart=/opt/ct/ct-gateway --new-flag\n' >"${j}/ct-gateway.service"
	printf 'caddy unit, new\n' >"${j}/caddy.service"
	printf 'new site\n' >"${j}/Caddyfile"
	printf '#!/bin/sh\necho "ct-gateway 0.1.0 (%s)"\n' "${rev}" >"${j}/ct-gateway-linux-arm64"
	chmod 755 "${j}/ct-gateway-linux-arm64"
	: >"${j}/SHA256SUMS"
	for f in ct-gateway-linux-arm64 ct-agent-darwin-arm64 ct-agent-darwin-amd64 ct-agent-linux-arm64 \
		ct-agent-linux-amd64 ct-agent-windows-amd64.exe ct-agent-windows-arm64.exe ct-exec-darwin-arm64 ct-exec-darwin-amd64 ct-exec-linux-arm64 ct-exec-linux-amd64 \
		install.sh; do
		if [[ -n "${NO_EXEC:-}" && "${f}" = ct-exec-* ]]; then continue; fi
		if [[ ! -e "${j}/${f}" ]]; then printf '%s\n' "${f}" >"${j}/${f}"; fi
		printf '0  %s\n' "${f}" >>"${j}/SHA256SUMS"
	done
	printf 'revision %s\ngo version go1.27.5 linux/arm64\n' "${built}" >"${j}/BUILDINFO"
}
on_host() { # on_host HOST BAD COMMAND...: COMMAND through job.sh; its output goes to HOST/out
	local h=$1
	shift
	bash "${work}/job.sh" "${root}/deploy/remote.sh" "${h}" "$@" >"${h}/out" 2>&1
}
config() { # config HOST: the installed unit, caddy unit and Caddyfile, on one line
	local unit caddy_unit caddyfile
	unit=$(cat "$1/etc/systemd/system/ct-gateway.service")
	caddy_unit=$(cat "$1/etc/systemd/system/caddy.service")
	caddyfile=$(cat "$1/etc/caddy/Caddyfile")
	printf '%s | %s | %s' "${unit}" "${caddy_unit}" "${caddyfile}"
}
old_config='ExecStart=/opt/ct/ct-gateway | caddy unit, old | old site'
new_config='ExecStart=/opt/ct/ct-gateway --new-flag | caddy unit, new | new site'
expect_config() { # expect_config NAME HOST WANT_CONFIG WANT_CURRENT
	local got current
	got=$(config "$2")
	current=$(readlink "$2/opt/ct")
	if [[ "${got}" = "$3" && "${current##*/}" = "$4" ]]; then
		pass "$1"
	else
		fail "$1: units and Caddyfile '${got}', current ${current##*/}; want '$3', current $4"
		sed 's/^/      /' "$2/out"
	fi
}

h=${work}/host-health
new_host "${h}"
upload "${h}" 20261211T000001Z-aaaaaaa aaaaaaa
on_host "${h}" aaaaaaa job 20261211T000001Z-aaaaaaa deploy aaaaaaa || true
expect_config "a failed health check switches back and restores the units and Caddyfile" \
	"${h}" "${old_config}" 20261202T000000Z-0000002
# Between the restart of the new release and the restart of the old one: systemd reloads the old
# unit, and Caddy restarts on its old unit.
between=$(awk '/^restart ct-gateway$/ { n++; next } n == 1' "${h}/calls" | tr '\n' ';')
verdict=$(cat "${h}/jobs/20261211T000001Z-aaaaaaa/exit")
if [[ "${between}" = "systemctl daemon-reload;systemctl restart caddy.service;" && "${verdict}" != 0 ]]; then
	pass "the switch back reloads systemd and restarts Caddy before the old release starts, and the job fails"
else
	fail "the switch back reloads systemd and restarts Caddy before the old release starts, and the job fails: '${between}', exit ${verdict}"
fi

h=${work}/host-early
new_host "${h}"
upload "${h}" 20261211T000002Z-bbbbbbb bbbbbbb ccccccc
on_host "${h}" "" job 20261211T000002Z-bbbbbbb deploy bbbbbbb || true
expect_config "a deploy that fails before its switch restores the units and Caddyfile" \
	"${h}" "${old_config}" 20261202T000000Z-0000002

h=${work}/host-noexec
new_host "${h}"
NO_EXEC=1 upload "${h}" 20261211T000006Z-eeeeeee eeeeeee
on_host "${h}" "" job 20261211T000006Z-eeeeeee deploy eeeeeee || true
expect_config "an upload whose SHA256SUMS lacks a ct-exec file is refused before the switch" \
	"${h}" "${old_config}" 20261202T000000Z-0000002

h=${work}/host-rollback
new_host "${h}"
upload "${h}" 20261211T000003Z-ddddddd ddddddd
on_host "${h}" "" job 20261211T000003Z-ddddddd deploy ddddddd || true
live=$(readlink "${h}/opt/ct")
expect_config "a healthy deploy keeps its new units and Caddyfile" "${h}" "${new_config}" "${live##*/}"
dl_files=$(find "${live}/dl" -type f -exec basename {} \; 2>/dev/null | LC_ALL=C sort | tr '\n' ' ')
want_dl="SHA256SUMS ct-agent-darwin-amd64 ct-agent-darwin-arm64 ct-agent-linux-amd64 ct-agent-linux-arm64 ct-agent-windows-amd64.exe ct-agent-windows-arm64.exe ct-exec-darwin-amd64 ct-exec-darwin-arm64 ct-exec-linux-amd64 ct-exec-linux-arm64 install.sh "
if [[ "${dl_files}" = "${want_dl}" ]]; then
	pass "a healthy deploy puts the agent and ct-exec downloads into the release's dl/"
else
	fail "a healthy deploy puts the agent and ct-exec downloads into the release's dl/: got '${dl_files}', want '${want_dl}'"
fi
mkdir -p "${h}/jobs/20261211T000004Z-rollback" "${h}/jobs/20261211T000005Z-rollback" # launch makes these
on_host "${h}" "" job 20261211T000004Z-rollback rollback "${live}" || true
expect_config "a rollback restores the units and Caddyfile of the release it returns to" \
	"${h}" "${old_config}" 20261202T000000Z-0000002
on_host "${h}" "" job 20261211T000005Z-rollback rollback "${h}/opt/ct-releases/20261202T000000Z-0000002" || true
expect_config "a second rollback brings back the new release's units and Caddyfile" \
	"${h}" "${new_config}" "${live##*/}"

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
