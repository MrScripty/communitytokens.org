#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Deploys dist/, as scripts/build.sh made it from a clean pushed commit, to the gateway host named in
# deploy/aws/infra.env, then checks https://communitytokens.org from this computer.
#
# Usage: deploy/deploy.sh [--allow-unpushed] [--demo-day-override]
#        deploy/deploy.sh --rollback [--demo-day-override]
#        deploy/deploy.sh --status
#
# Before it touches the host it refuses: 2026-12-16 in Vancouver (the demo) without
# --demo-day-override; a working tree with changes; a commit not on origin, unless --allow-unpushed;
# a dist/ that fails its SHA256SUMS, holds another install.sh, or was built from another commit.
# Then, over SSH with the host key pinned in deploy/aws/known_hosts, it uploads the release and
# deploy/remote.sh, takes the host's lock /run/ct-deploy.lock, and runs remote.sh setup (sqlite3,
# the users ct and caddy, folders, the pinned Caddy, both units, the Caddyfile; each only when
# missing or changed) and remote.sh release (SQLite backup of the database, a new folder in
# /opt/ct-releases, an atomic switch of /opt/ct, restart, health checks on the host, a switch back
# on failure). Last it checks the site from here, and switches back when that fails.
#
# --rollback switches /opt/ct to the previous release and restarts. --status prints the host's state.
#
# SSH is ubuntu@ELASTIC_IP with ~/.ssh/id_rsa (CT_SSH_KEY names another key). The security group
# admits SSH only from the operator's address: when this computer's address has changed, SSH fails,
# and the security group stays as it is.
# bash 3.2 (macOS) or later.
set -euo pipefail

readonly DEMO_DAY=2026-12-16
readonly DOMAIN=communitytokens.org
readonly AGENTS="ct-agent-darwin-arm64 ct-agent-darwin-amd64 ct-agent-linux-arm64 ct-agent-linux-amd64"

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "${here}/.." && pwd)
dist=${root}/dist

mode=deploy
allow_unpushed=0
demo_day_override=0
for arg in "$@"; do
	case ${arg} in
	--allow-unpushed) allow_unpushed=1 ;;
	--demo-day-override) demo_day_override=1 ;;
	--rollback) mode=rollback ;;
	--status) mode=status ;;
	-h | --help)
		sed -n '3,/^# bash 3.2/s/^# \{0,1\}//p' "$0"
		exit 0
		;;
	*)
		echo "deploy.sh: unknown argument ${arg} (see deploy/deploy.sh --help)" >&2
		exit 2
		;;
	esac
done

step() { printf '\n== %s\n' "$*"; }
say() { printf '  %s\n' "$*"; }
die() {
	printf 'deploy.sh: %s\n' "$*" >&2
	exit 1
}

# infra.env: KEY=VALUE lines, read without running them.
ELASTIC_IP=
SSH_USER=
while IFS='=' read -r key value; do
	case ${key} in
	ELASTIC_IP | SSH_USER) printf -v "${key}" '%s' "${value}" ;;
	*) ;;
	esac
done <"${here}/aws/infra.env"
[[ "${ELASTIC_IP}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "deploy/aws/infra.env has no ELASTIC_IP"
[[ "${SSH_USER}" =~ ^[a-z_][a-z0-9_-]*$ ]] || die "deploy/aws/infra.env has no SSH_USER"
target=${SSH_USER}@${ELASTIC_IP}

today=$(TZ=America/Vancouver date +%F)
if [[ "${today}" = "${DEMO_DAY}" && "${demo_day_override}" = 0 ]]; then
	die "today is the demo (${DEMO_DAY} in Vancouver): deploys are refused without --demo-day-override"
fi

# SSH: one connection for the whole run, the host key pinned, no prompts.
ctl=$(mktemp -d "${TMPDIR:-/tmp}/ct-deploy.XXXXXX")
ssh_opts=(-i "${CT_SSH_KEY:-${HOME}/.ssh/id_rsa}" -o IdentitiesOnly=yes -o BatchMode=yes
	-o StrictHostKeyChecking=yes -o "UserKnownHostsFile=${here}/aws/known_hosts"
	-o ConnectTimeout=10 -o ServerAliveInterval=15 -o ControlMaster=auto
	-o "ControlPath=${ctl}/ssh" -o ControlPersist=300)
on_host() { # on_host COMMAND [ARG...]: run COMMAND on the host, each argument quoted for its shell
	local line='' quoted a
	for a in "$@"; do
		printf -v quoted '%q' "${a}"
		line="${line} ${quoted}"
	done
	# shellcheck disable=SC2029 # line is quoted for the remote shell above
	ssh "${ssh_opts[@]}" "${target}" "${line}"
}

staging=
remote=/usr/local/lib/ct/deploy-remote.sh
lock_id=
cleanup() {
	local status=$?
	if [[ -n "${lock_id}" ]]; then
		on_host sudo bash "${remote}" unlock "${lock_id}" ||
			echo "deploy.sh: could not release the lock; remove it with: ssh ${target} sudo rm /run/ct-deploy.lock" >&2
	fi
	if [[ -n "${staging}" ]]; then on_host rm -rf "${staging}" || true; fi
	ssh "${ssh_opts[@]}" -O exit "${target}" 2>/dev/null || true
	rm -rf "${ctl}"
	exit "${status}"
}
trap cleanup EXIT

connect() {
	step "SSH to ${target}"
	if ! on_host true; then
		local address
		address=$(curl -fsS --max-time 5 https://checkip.amazonaws.com || echo unknown)
		die "SSH to ${target} failed. This computer's public address is ${address}; the security group admits SSH only from the operator's address. Stop here and report; leave the security group as it is."
	fi
	say "connected; host key matches deploy/aws/known_hosts"
}

take_lock() {
	local host
	host=$(hostname -s)
	lock_id="deploy of ${1} from ${host} pid $$ at $(date -u +%FT%TZ)"
	if ! on_host sudo bash "${remote}" lock "${lock_id}"; then
		lock_id=
		die "the host's deploy lock is taken"
	fi
}

case ${mode} in
status)
	connect
	step "Host state"
	on_host sudo bash "${remote}" status
	exit 0
	;;
rollback)
	connect
	step "Lock"
	take_lock rollback
	step "Roll back on the host"
	on_host sudo bash "${remote}" rollback
	;;
deploy)
	step "Checks on this computer"
	cd "${root}"
	changes=$(git status --porcelain)
	[[ -z "${changes}" ]] || die "the working tree has changes: commit them, push, run scripts/build.sh, then deploy"
	rev=$(git rev-parse --short=7 HEAD)
	git fetch --quiet origin || die "could not fetch origin to check that ${rev} is pushed"
	on_origin=$(git branch -r --contains HEAD)
	if [[ -n "${on_origin}" ]]; then
		say "commit ${rev} is on origin"
	elif [[ "${allow_unpushed}" = 1 ]]; then
		say "WARNING: commit ${rev} is on no branch of origin; deploying it because of --allow-unpushed"
	else
		die "commit ${rev} is on no branch of origin: push it first"
	fi

	for f in ct-gateway-linux-arm64 ${AGENTS} install.sh SHA256SUMS; do
		[[ -f "${dist}/${f}" ]] || die "dist/${f} is missing: run scripts/build.sh"
	done
	(cd "${dist}" && shasum -a 256 --check --quiet SHA256SUMS) || die "dist/ does not match dist/SHA256SUMS: run scripts/build.sh"
	cmp -s "${dist}/install.sh" "${here}/install.sh" || die "dist/install.sh is not deploy/install.sh: run scripts/build.sh"
	version=$(sed -n 's/^[[:space:]]*Version[[:space:]]*= "\([^"]*\)"$/\1/p' internal/agent/agent.go)
	os=$(uname -s | tr '[:upper:]' '[:lower:]')
	arch=$(uname -m)
	case ${arch} in
	x86_64) arch=amd64 ;;
	aarch64) arch=arm64 ;;
	*) ;;
	esac
	said=$("${dist}/ct-agent-${os}-${arch}" version)
	[[ "${said}" = "ct-agent ${version} (${rev})" ]] ||
		die "dist/ct-agent-${os}-${arch} says '${said}' where HEAD needs 'ct-agent ${version} (${rev})': run scripts/build.sh"
	say "dist/ matches SHA256SUMS and was built from ${rev} (${said})"

	connect

	step "Upload"
	staging=$(on_host mktemp -d /tmp/ct-deploy.XXXXXX)
	files=()
	for f in ct-gateway-linux-arm64 ${AGENTS} install.sh SHA256SUMS; do files+=("${dist}/${f}"); done
	for f in remote.sh Caddyfile ct-gateway.service caddy.service; do files+=("${here}/${f}"); done
	scp -q "${ssh_opts[@]}" "${files[@]}" "${target}:${staging}/"
	say "uploaded ${#files[@]} files to ${target}:${staging}"
	remote=${staging}/remote.sh

	step "Lock"
	take_lock "${rev}"

	step "Setup on the host"
	on_host sudo bash "${remote}" setup "${staging}"

	step "Release on the host"
	on_host sudo bash "${remote}" release "${staging}" "${rev}"
	;;
*) die "unknown mode ${mode}" ;;
esac

step "Checks from this computer"
site_answers() { curl -fsS -o /dev/null --max-time 10 "https://${DOMAIN}/api/boxes"; }
served_matches() { # served_matches PATH FILE: https://DOMAIN/PATH has FILE's bytes
	local got
	got=$(mktemp "${ctl}/served.XXXXXX")
	curl -fsS --max-time 30 -o "${got}" "https://${DOMAIN}/$1" && cmp -s "${got}" "$2"
}
healthy=1
ok=0
for _ in $(seq 30); do
	if site_answers 2>/dev/null; then
		ok=1
		break
	fi
	sleep 2
done
if [[ "${ok}" = 1 ]]; then say "https://${DOMAIN}/api/boxes answers"; else
	site_answers || true
	say "https://${DOMAIN}/api/boxes does not answer from here"
	healthy=0
fi
if [[ "${mode}" = deploy && "${healthy}" = 1 ]]; then
	for pair in install.sh:install.sh dl/SHA256SUMS:SHA256SUMS; do
		if served_matches "${pair%%:*}" "${dist}/${pair#*:}"; then
			say "https://${DOMAIN}/${pair%%:*} is dist/${pair#*:}"
		else
			say "https://${DOMAIN}/${pair%%:*} differs from dist/${pair#*:}"
			healthy=0
		fi
	done
fi
if [[ "${healthy}" = 0 ]]; then
	if [[ "${mode}" = deploy ]]; then
		step "Roll back on the host"
		on_host sudo bash "${remote}" rollback || true
	fi
	die "the site failed its checks from this computer"
fi

step "Done"
on_host sudo bash "${remote}" status
