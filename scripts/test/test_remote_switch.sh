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
# It also checks that start-rollback and rollback refuse when /opt/ct is not the release they expect.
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

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
