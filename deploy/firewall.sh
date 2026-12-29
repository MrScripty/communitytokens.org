#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Sets up a host firewall with ufw matching the AWS security group rules (ADR 0097): TCP 80 and 443
# open to IPv4 and IPv6, SSH open only to operator CIDR blocks, default deny incoming and routed,
# and default allow outgoing.
#
# Run on the gateway server (Ubuntu 24.04) before or after the first deploy:
#
#   sudo deploy/firewall.sh --ssh-from 198.51.100.7/32
#   deploy/firewall.sh --dry-run --ssh-from 198.51.100.7/32
#
# Usage: deploy/firewall.sh --ssh-from CIDR [--ssh-from CIDR...] [--ssh-port PORT]
#                           [--reset] [--dry-run]
#
#   --ssh-from CIDR  operator IPv4 or IPv6 CIDR allowed to reach SSH (required; repeatable; /0 refused)
#   --ssh-port PORT  TCP port for SSH (default 22)
#   --reset          clear existing ufw rules first, then add SSH, 80 and 443 before enabling
#   --dry-run        print every ufw command without running ufw (works without root)
#
# SSH allow rules are always added before setting default deny incoming and enabling ufw.
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

dry_run=0
do_reset=0
ssh_port=22
ssh_from=()

say() { printf '  %s\n' "$*"; }
die() {
	printf 'firewall.sh: %s\n' "$*" >&2
	exit 1
}

valid_ipv4_cidr() { # valid_ipv4_cidr CIDR: IPv4/1..32, each octet 0..255
	local cidr=$1 o1 o2 o3 o4 prefix o
	if [[ ! "${cidr}" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})/([0-9]{1,2})$ ]]; then
		return 1
	fi
	o1=${BASH_REMATCH[1]}
	o2=${BASH_REMATCH[2]}
	o3=${BASH_REMATCH[3]}
	o4=${BASH_REMATCH[4]}
	prefix=${BASH_REMATCH[5]}
	for o in "${o1}" "${o2}" "${o3}" "${o4}"; do
		if [[ "${#o}" -gt 1 && "${o}" = 0* ]]; then return 1; fi
		if [[ "$((10#${o}))" -gt 255 ]]; then return 1; fi
	done
	if [[ "${#prefix}" -gt 1 && "${prefix}" = 0* ]]; then return 1; fi
	[[ "$((10#${prefix}))" -ge 1 && "$((10#${prefix}))" -le 32 ]]
}

valid_ipv6_cidr() { # valid_ipv6_cidr CIDR: IPv6/1..128, valid hex groups, at most one ::
	local cidr=$1 addr prefix rest double_count group IFS=':'
	local -a groups=()
	if [[ ! "${cidr}" =~ ^([0-9A-Fa-f:]+)/([0-9]{1,3})$ ]]; then
		return 1
	fi
	addr=${BASH_REMATCH[1]}
	prefix=${BASH_REMATCH[2]}
	[[ "${addr}" = *:* ]] || return 1
	if [[ "${#prefix}" -gt 1 && "${prefix}" = 0* ]]; then return 1; fi
	[[ "$((10#${prefix}))" -ge 1 && "$((10#${prefix}))" -le 128 ]] || return 1
	[[ "${addr}" != *:::* ]] || return 1
	rest=${addr#*::}
	if [[ "${rest}" != "${addr}" ]]; then
		[[ "${rest}" != *::* ]] || return 1
		double_count=1
	else
		double_count=0
	fi
	read -r -a groups <<<"${addr}"
	if [[ "${double_count}" -eq 0 && "${#groups[@]}" -ne 8 ]]; then return 1; fi
	if [[ "${double_count}" -eq 1 && "${#groups[@]}" -gt 8 ]]; then return 1; fi
	for group in "${groups[@]}"; do
		if [[ -n "${group}" && ! "${group}" =~ ^[0-9A-Fa-f]{1,4}$ ]]; then return 1; fi
	done
	return 0
}

valid_cidr() {
	valid_ipv4_cidr "$1" || valid_ipv6_cidr "$1"
}

run_ufw() {
	if [[ "${dry_run}" = 1 ]]; then
		printf 'ufw'
		printf ' %s' "$@"
		printf '\n'
		return 0
	fi
	ufw "$@"
}

main() {
	local cidr uid
	while [[ $# -gt 0 ]]; do
		case $1 in
		--ssh-from)
			[[ $# -ge 2 && -n "$2" ]] || die "--ssh-from needs a CIDR, such as 198.51.100.7/32"
			ssh_from+=("$2")
			shift
			;;
		--ssh-port)
			[[ $# -ge 2 && -n "$2" ]] || die "--ssh-port needs a port number"
			ssh_port=$2
			shift
			;;
		--reset) do_reset=1 ;;
		--dry-run) dry_run=1 ;;
		-h | --help)
			sed -n '3,/^# bash 3.2/s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"
			exit 0
			;;
		*)
			printf 'firewall.sh: unknown argument %s (see deploy/firewall.sh --help)\n' "$1" >&2
			exit 2
			;;
		esac
		shift
	done

	[[ "${#ssh_from[@]}" -gt 0 ]] || die "give at least one --ssh-from CIDR so SSH stays reachable"
	if [[ ! "${ssh_port}" =~ ^[1-9][0-9]{0,4}$ || "${ssh_port}" -gt 65535 ]]; then
		die "${ssh_port} is not a valid TCP port (1 to 65535)"
	fi
	for cidr in "${ssh_from[@]}"; do
		valid_cidr "${cidr}" || die "${cidr} is not a valid non-zero IPv4 or IPv6 CIDR (use e.g. 198.51.100.7/32)"
	done

	if [[ "${dry_run}" = 0 ]]; then
		uid=$(id -u)
		[[ "${uid}" = 0 ]] || die "run as root (sudo), or pass --dry-run"
		command -v ufw >/dev/null 2>&1 || die "ufw is not installed (sudo apt-get install -y ufw)"
	fi

	if [[ "${do_reset}" = 1 ]]; then
		run_ufw --force reset
	fi
	# Add SSH rules before default deny incoming and enable so the active session is never locked out.
	for cidr in "${ssh_from[@]}"; do
		run_ufw allow proto tcp from "${cidr}" to any port "${ssh_port}" comment operator
	done
	run_ufw allow 80/tcp comment http
	run_ufw allow 443/tcp comment https
	run_ufw default deny incoming
	run_ufw default allow outgoing
	run_ufw default deny routed
	run_ufw --force enable
	if [[ "${dry_run}" = 0 ]]; then
		say "firewall enabled: 80/tcp, 443/tcp, and ${ssh_port}/tcp from ${#ssh_from[@]} operator CIDR(s)"
	fi
}

if [[ "${BASH_SOURCE[0]}" = "$0" ]]; then main "$@"; fi

