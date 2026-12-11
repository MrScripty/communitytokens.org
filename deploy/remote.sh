#!/usr/bin/env bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# The server side of deploy/deploy.sh, run as root on the gateway host (Ubuntu 24.04, arm64).
# deploy.sh uploads it with each release; setup also installs it as
# /usr/local/lib/ct/deploy-remote.sh, so the operator can run status and rollback over SSH.
#
#   remote.sh lock ID           take the deploy lock /run/ct-deploy.lock, writing ID in it
#   remote.sh unlock ID         remove the lock when it holds ID
#   remote.sh setup DIR         sqlite3, the users ct and caddy, folders, the pinned Caddy, both
#                               units and the Caddyfile from DIR; restarts or reloads Caddy on change
#   remote.sh release DIR REV   check DIR against its SHA256SUMS and the gateway's revision, back up
#                               the database, install DIR as a new release, switch /opt/ct to it,
#                               restart, check health; on failure switch back and restart
#   remote.sh rollback          switch /opt/ct to the previous release, restart, check health
#   remote.sh status            releases, backups, services, versions, listening ports
set -euo pipefail
umask 022
export LC_ALL=C
cd /

readonly CADDY_VERSION=2.11.9
# caddy_2.11.9_linux_arm64.tar.gz from github.com/caddyserver/caddy/releases/tag/v2.11.9: the
# SHA-256 is the release asset's digest on GitHub, the SHA-512 its line in the release's
# caddy_2.11.9_checksums.txt. Both must match before the binary is installed.
readonly CADDY_SHA256=5e377cff994fc9362a6fcf695c53f226cfca3a3ef85bd3a3687cf252d6310165
readonly CADDY_SHA512=9e5e76d7888542924de2c25353ae87c5f77e2a22c5b1198633cae13688922282e05383d142599205c88d8d80eee5e967d291214d7abce4835329a191b20dd6e0
readonly DOMAIN=communitytokens.org
readonly LOCK=/run/ct-deploy.lock
readonly RELEASES=/opt/ct-releases
readonly CURRENT=/opt/ct
readonly PREVIOUS=${RELEASES}/PREVIOUS
readonly STATE=/var/lib/ct
readonly DB=${STATE}/ct.db
readonly BACKUPS=${STATE}/backups
readonly KEEP_RELEASES=5
readonly KEEP_BACKUPS=20
readonly AGENTS="ct-agent-darwin-arm64 ct-agent-darwin-amd64 ct-agent-linux-arm64 ct-agent-linux-amd64"

say() { printf '  %s\n' "$*"; }
die() {
	printf 'remote.sh: %s\n' "$*" >&2
	exit 1
}
utc() { date -u +%Y%m%dT%H%M%SZ; }

retry() { # retry SECONDS COMMAND...: run COMMAND each second until it succeeds; the last try's error shows
	local seconds=$1 i
	shift
	for ((i = 1; i < seconds; i++)); do
		if "$@" 2>/dev/null; then return 0; fi
		sleep 1
	done
	"$@"
}

lock() {
	local id=$1 holder
	if (
		set -C
		printf '%s\n' "${id}" >"${LOCK}"
	) 2>/dev/null; then
		say "took the deploy lock ${LOCK}"
		return 0
	fi
	holder=$(cat "${LOCK}" 2>/dev/null || true)
	die "another deploy holds ${LOCK} (${holder}). If that deploy is no longer running, remove the lock: sudo rm ${LOCK}"
}

unlock() {
	local id=$1 holder
	holder=$(cat "${LOCK}" 2>/dev/null || true)
	if [[ "${holder}" = "${id}" ]]; then
		rm -f "${LOCK}"
		say "released the deploy lock"
	else
		say "left ${LOCK} alone: another deploy holds it"
	fi
}

put_changed=0
put() { # put SRC DEST MODE: install SRC as DEST, owned by root, when they differ; sets put_changed
	put_changed=0
	if [[ -f "$2" ]] && cmp -s "$1" "$2"; then return 0; fi
	install -m "$3" -o root -g root "$1" "$2"
	put_changed=1
	say "installed $2"
}

as_caddy() {
	runuser -u caddy -- env XDG_DATA_HOME=/var/lib XDG_CONFIG_HOME=/var/lib/caddy/config /usr/local/bin/caddy "$@"
}

ensure_user() { # ensure_user NAME HOME: a system user and group with no login
	if id -u "$1" >/dev/null 2>&1; then return 0; fi
	useradd --system --user-group --home-dir "$2" --no-create-home --shell /usr/sbin/nologin "$1"
	say "created the system user $1"
}

caddy_changed=0
install_caddy() {
	local have='' tmp url
	caddy_changed=0
	if [[ -x /usr/local/bin/caddy ]]; then have=$(/usr/local/bin/caddy version 2>/dev/null || true); fi
	if [[ "${have}" = "v${CADDY_VERSION} "* ]]; then
		say "caddy v${CADDY_VERSION} is installed"
		return 0
	fi
	tmp=$(mktemp -d)
	url=https://github.com/caddyserver/caddy/releases/download/v${CADDY_VERSION}/caddy_${CADDY_VERSION}_linux_arm64.tar.gz
	curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 -o "${tmp}/caddy.tar.gz" "${url}"
	if ! printf '%s  %s\n' "${CADDY_SHA256}" "${tmp}/caddy.tar.gz" | sha256sum --check --quiet --strict -; then
		rm -rf "${tmp}"
		die "the Caddy download does not match the pinned SHA-256; nothing installed"
	fi
	if ! printf '%s  %s\n' "${CADDY_SHA512}" "${tmp}/caddy.tar.gz" | sha512sum --check --quiet --strict -; then
		rm -rf "${tmp}"
		die "the Caddy download does not match the release's SHA-512; nothing installed"
	fi
	tar -xzf "${tmp}/caddy.tar.gz" -C "${tmp}" caddy
	install -m 0755 -o root -g root "${tmp}/caddy" /usr/local/bin/caddy
	rm -rf "${tmp}"
	have=$(/usr/local/bin/caddy version)
	say "installed caddy ${have%% *} in /usr/local/bin, checked against the pinned SHA-256 and SHA-512"
	caddy_changed=1
}

setup() {
	local dir=$1 machine units_changed=0 caddyfile_changed=0 caddy_unit_changed=0 errors
	machine=$(uname -m)
	[[ "${machine}" = aarch64 ]] || die "this host is ${machine}; the gateway build is linux/arm64"

	if ! command -v sqlite3 >/dev/null; then
		DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get -qq -o DPkg::Lock::Timeout=120 update
		DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get -qq -o DPkg::Lock::Timeout=120 install -y sqlite3 >/dev/null
		say "installed sqlite3 (database backups)"
	fi
	ensure_user ct "${STATE}"
	ensure_user caddy /var/lib/caddy
	install -d -m 0755 -o root -g root "${RELEASES}" /etc/caddy /usr/local/lib/ct
	install -d -m 0700 -o ct -g ct "${STATE}" "${BACKUPS}"
	install -d -m 0700 -o caddy -g caddy /var/lib/caddy
	install_caddy

	put "${dir}/remote.sh" /usr/local/lib/ct/deploy-remote.sh 0755
	put "${dir}/ct-gateway.service" /etc/systemd/system/ct-gateway.service 0644
	units_changed=${put_changed}
	put "${dir}/caddy.service" /etc/systemd/system/caddy.service 0644
	caddy_unit_changed=${put_changed}
	if [[ "$((units_changed + caddy_unit_changed))" -gt 0 ]]; then systemctl daemon-reload; fi
	if ! errors=$(systemd-analyze verify /etc/systemd/system/caddy.service 2>&1); then
		die "systemd-analyze verify caddy.service: ${errors}"
	fi
	say "systemd-analyze verify caddy.service: clean"

	# The Caddyfile is validated by Caddy, as the caddy user, before it replaces the running one.
	install -m 0644 -o root -g root "${dir}/Caddyfile" /etc/caddy/Caddyfile.new
	if ! errors=$(as_caddy validate --config /etc/caddy/Caddyfile.new --adapter caddyfile 2>&1); then
		rm -f /etc/caddy/Caddyfile.new
		die "the Caddyfile does not validate: ${errors}"
	fi
	if cmp -s /etc/caddy/Caddyfile.new /etc/caddy/Caddyfile; then
		rm -f /etc/caddy/Caddyfile.new
	else
		mv /etc/caddy/Caddyfile.new /etc/caddy/Caddyfile
		caddyfile_changed=1
		say "installed /etc/caddy/Caddyfile (validated)"
	fi

	systemctl enable --quiet caddy.service ct-gateway.service
	if [[ "$((caddy_changed + caddy_unit_changed))" -gt 0 ]]; then
		systemctl restart caddy.service
		say "restarted caddy"
	elif [[ "${caddyfile_changed}" = 1 ]]; then
		if systemctl reload caddy.service; then say "reloaded caddy"; else
			systemctl restart caddy.service
			say "restarted caddy (reload failed)"
		fi
	elif ! systemctl is-active --quiet caddy.service; then
		systemctl start caddy.service
		say "started caddy"
	else
		say "caddy is running with this Caddyfile"
	fi
}

backup() { # backup REV: copy the database with SQLite's online backup, then check the copy
	local rev=$1 file check
	if [[ ! -f "${DB}" ]]; then
		say "no database yet, so nothing to back up"
		return 0
	fi
	file=${BACKUPS}/ct-$(utc)-before-${rev}.db
	runuser -u ct -- sqlite3 "${DB}" ".timeout 10000" ".backup '${file}'"
	chmod 0600 "${file}"
	check=$(runuser -u ct -- sqlite3 "${file}" "PRAGMA integrity_check;")
	[[ "${check}" = ok ]] || die "the backup ${file} fails its integrity check (${check}); nothing switched"
	say "backed up the database to ${file} (integrity check ok)"
	last_backup=${file}
}

switch() { # switch RELEASE: point /opt/ct at RELEASE in one rename
	ln -sfn "$1" "${CURRENT}.new"
	mv -T "${CURRENT}.new" "${CURRENT}"
	say "switched ${CURRENT} to $1"
}

restart_gateway() { # clears a failed state first, so a crash loop never blocks the restart
	systemctl reset-failed ct-gateway.service 2>/dev/null || true
	systemctl restart ct-gateway.service
	say "restarted ct-gateway"
}

gateway_answers() { curl -fsS -o /dev/null --max-time 5 -H "Host: ${DOMAIN}" http://127.0.0.1:8080/api/boxes; }
caddy_answers() { curl -fsS -o /dev/null --max-time 5 --resolve "${DOMAIN}:443:127.0.0.1" "https://${DOMAIN}/api/boxes"; }

healthy() { # healthy RELEASE: ct-gateway runs RELEASE's binary and answers, directly and through Caddy
	local rel=$1 pid exe later errors
	if ! retry 30 systemctl is-active --quiet ct-gateway.service; then
		say "ct-gateway is not active"
		journalctl -u ct-gateway.service -n 20 --no-pager || true
		return 1
	fi
	pid=$(systemctl show --property MainPID --value ct-gateway.service)
	exe=$(readlink "/proc/${pid}/exe" || true)
	if [[ "${exe}" != "${rel}/ct-gateway" ]]; then
		say "ct-gateway runs ${exe:-nothing}, expected ${rel}/ct-gateway"
		return 1
	fi
	sleep 3
	later=$(systemctl show --property MainPID --value ct-gateway.service)
	if [[ "${later}" != "${pid}" ]]; then
		say "ct-gateway restarted on its own (pid ${pid}, then ${later})"
		journalctl -u ct-gateway.service -n 20 --no-pager || true
		return 1
	fi
	say "ct-gateway is active, pid ${pid}, running ${exe}"
	if ! errors=$(systemd-analyze verify /etc/systemd/system/ct-gateway.service 2>&1); then
		say "systemd-analyze verify ct-gateway.service: ${errors}"
		return 1
	fi
	say "systemd-analyze verify ct-gateway.service: clean"
	if ! retry 20 gateway_answers; then
		say "the gateway does not answer /api/boxes on 127.0.0.1:8080"
		return 1
	fi
	say "the gateway answers /api/boxes on 127.0.0.1:8080"
	if ! retry 120 caddy_answers; then
		say "Caddy does not answer https://${DOMAIN}/api/boxes on this host"
		return 1
	fi
	say "Caddy answers https://${DOMAIN}/api/boxes on this host, with a certificate curl accepts"
}

prune() { # keep the newest releases (and the current and previous ones) and backups
	local current previous r i
	local -a all
	current=$(readlink "${CURRENT}" || true)
	previous=$(cat "${PREVIOUS}" 2>/dev/null || true)
	shopt -s nullglob
	all=("${RELEASES}"/2*) # named by UTC time, so the glob lists them oldest first
	for ((i = 0; i < ${#all[@]} - KEEP_RELEASES; i++)); do
		r=${all[i]}
		if [[ "${r}" = "${current}" || "${r}" = "${previous}" ]]; then continue; fi
		rm -rf "${r}"
		say "removed the old release ${r}"
	done
	all=("${BACKUPS}"/ct-*.db)
	shopt -u nullglob
	for ((i = 0; i < ${#all[@]} - KEEP_BACKUPS; i++)); do
		rm -f "${all[i]}"
		say "removed the old backup ${all[i]}"
	done
}

last_backup=
release() {
	local dir=$1 rev=$2 said name rel prev old_previous f now
	[[ "${rev}" =~ ^[0-9a-f]{7}$ ]] || die "revision ${rev} is not a 7-character commit"
	cd "${dir}"
	sha256sum --check --quiet --strict SHA256SUMS || die "the uploaded files do not match SHA256SUMS; nothing switched"
	for f in ct-gateway-linux-arm64 ${AGENTS} install.sh; do
		grep -q "  ${f}\$" SHA256SUMS || die "SHA256SUMS does not list ${f}; nothing switched"
	done
	said=$(./ct-gateway-linux-arm64 version)
	[[ "${said}" = "ct-gateway "*" (${rev})" ]] || die "the uploaded gateway says '${said}' where revision ${rev} was expected; nothing switched"
	say "the upload matches SHA256SUMS; the gateway says: ${said}"

	name=$(utc)-${rev}
	rel=${RELEASES}/${name}
	install -d -m 0755 -o root -g root "${rel}" "${rel}/dl"
	install -m 0755 -o root -g root ct-gateway-linux-arm64 "${rel}/ct-gateway"
	for f in ${AGENTS} install.sh SHA256SUMS; do install -m 0644 -o root -g root "${f}" "${rel}/dl/${f}"; done
	now=$(date -u +%FT%TZ)
	printf 'revision %s\ninstalled %s\n%s\n' "${rev}" "${now}" "${said}" >"${rel}/RELEASE"
	say "installed the release ${rel}"
	cd /

	prev=$(readlink "${CURRENT}" || true)
	old_previous=$(cat "${PREVIOUS}" 2>/dev/null || true)
	backup "${rev}"
	switch "${rel}"
	if [[ -n "${prev}" ]]; then printf '%s\n' "${prev}" >"${PREVIOUS}"; fi
	restart_gateway
	if healthy "${rel}"; then
		prune
		say "release ${name} is live; previous release: ${prev:-none}; database backup: ${last_backup:-none}"
		return 0
	fi
	if [[ -z "${prev}" ]]; then die "the health check failed, and there is no previous release to go back to"; fi
	say "the health check failed: switching back to ${prev}"
	switch "${prev}"
	if [[ -n "${old_previous}" ]]; then printf '%s\n' "${old_previous}" >"${PREVIOUS}"; else rm -f "${PREVIOUS}"; fi
	restart_gateway
	rm -rf "${rel}"
	if healthy "${prev}"; then die "the health check failed; rolled back to ${prev} and removed ${rel}"; fi
	die "the health check failed, and failed again after rolling back to ${prev}"
}

rollback() {
	local current previous
	current=$(readlink "${CURRENT}" || true)
	previous=$(cat "${PREVIOUS}" 2>/dev/null || true)
	[[ -n "${previous}" && -x "${previous}/ct-gateway" ]] || die "there is no previous release to roll back to"
	backup rollback
	switch "${previous}"
	printf '%s\n' "${current}" >"${PREVIOUS}"
	restart_gateway
	healthy "${previous}" || die "the previous release ${previous} is not healthy either"
	say "rolled back to ${previous}; ${current} is now the previous release, so a second rollback returns to it"
}

status() {
	local current previous gateway caddy gateway_state caddy_state
	current=$(readlink "${CURRENT}" || true)
	previous=$(cat "${PREVIOUS}" 2>/dev/null || true)
	gateway=$("${CURRENT}/ct-gateway" version 2>/dev/null || true)
	caddy=$(/usr/local/bin/caddy version 2>/dev/null || true)
	printf 'current release:  %s\nprevious release: %s\ngateway:          %s\ncaddy:            %s\n' \
		"${current:-none}" "${previous:-none}" "${gateway:-none}" "${caddy%% *}"
	gateway_state=$(systemctl is-active ct-gateway.service || true)
	caddy_state=$(systemctl is-active caddy.service || true)
	printf 'services:         ct-gateway %s, caddy %s\n' "${gateway_state}" "${caddy_state}"
	printf 'releases:\n'
	find "${RELEASES}" -mindepth 1 -maxdepth 1 -type d -name '2*' | sort | sed 's/^/  /'
	printf 'backups:\n'
	find "${BACKUPS}" -mindepth 1 -maxdepth 1 -type f -name 'ct-*.db' | sort | sed 's/^/  /'
	printf 'listening:\n'
	ss -Htlnp | sed 's/^/  /'
}

uid=$(id -u)
[[ "${uid}" = 0 ]] || die "run as root (sudo)"
cmd=${1:-}
case ${cmd} in
lock | unlock)
	[[ $# -eq 2 ]] || die "usage: remote.sh ${cmd} ID"
	"${cmd}" "$2"
	;;
setup)
	[[ $# -eq 2 ]] || die "usage: remote.sh setup DIR"
	setup "$2"
	;;
release)
	[[ $# -eq 3 ]] || die "usage: remote.sh release DIR REV"
	release "$2" "$3"
	;;
rollback | status)
	[[ $# -eq 1 ]] || die "usage: remote.sh ${cmd}"
	"${cmd}"
	;;
*) die "usage: remote.sh lock ID | unlock ID | setup DIR | release DIR REV | rollback | status" ;;
esac
