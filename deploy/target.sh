#!/bin/bash
# shellcheck disable=SC2034 # the scripts that source this file read the variables it sets
# Says which gateway a deploy script works on (ADR 0062, ADR 0097). deploy.sh, admin.sh,
# restore-check.sh and the create scripts in aws/ source it; it runs nothing by itself, and each
# script brings its own die.
#
# A gateway's facts are KEY=VALUE lines, read without being run. Every gateway is reached by its
# DNS name (SSH_HOST), never by an IP address. Non-AWS hosts live in deploy/targets/ (hub.env for
# the hub, NAME.env for another gateway) and need no Amazon id. AWS hosts live in deploy/aws/
# (infra.env for the hub, NAME.env for another gateway). A target's domain is NAME.communitytokens.org:
# a target file that gives another domain is refused, so no target can take the hub's address.
# bash 3.2 (macOS) or later.

readonly HUB_DOMAIN=communitytokens.org
readonly HUB_ALIAS=vancouver.communitytokens.org # the hub's second address, in ct-gateway.service
readonly HUB_NAMES="www gateway vancouver"       # labels under HUB_DOMAIN that the hub answers
# Two or more ASCII DNS labels whose last label starts with a letter: refuses IPv4, IPv6 and numeric spellings.
readonly DNS_HOST_RE='^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*\.[A-Za-z]([A-Za-z0-9-]*[A-Za-z0-9])?$'

target_name= # empty for the hub
target_file=
target_backup=
target_alert=
target_known_hosts=
name_target() { # name_target NAME AWS_DIR: check NAME ("" is the hub) and set its files
	local aws_dir=$2 targets_dir
	targets_dir=$(cd "${aws_dir}/.." && pwd)/targets
	target_name=$1
	target_file=${aws_dir}/infra.env
	target_backup=${aws_dir}/backup.env
	target_alert=${aws_dir}/alert.env
	target_known_hosts=${aws_dir}/known_hosts
	if [[ -z "${target_name}" ]]; then
		if [[ -f "${targets_dir}/hub.env" ]]; then
			target_file=${targets_dir}/hub.env
			if [[ -f "${targets_dir}/hub.backup.env" ]]; then target_backup=${targets_dir}/hub.backup.env; fi
			if [[ -f "${targets_dir}/hub.alert.env" ]]; then target_alert=${targets_dir}/hub.alert.env; fi
			if [[ -f "${targets_dir}/known_hosts" ]]; then target_known_hosts=${targets_dir}/known_hosts; fi
		fi
		return 0
	fi
	[[ "${target_name}" =~ ^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$ ]] || die "${target_name} is not a target's name: lowercase letters, digits and hyphens"
	[[ " ${HUB_NAMES} " != *" ${target_name} "* ]] || die "${target_name}.${HUB_DOMAIN} belongs to the hub: leave --target out to work on the hub"
	if [[ -f "${targets_dir}/${target_name}.env" ]]; then
		target_file=${targets_dir}/${target_name}.env
		target_backup=${targets_dir}/${target_name}.backup.env
		if [[ -f "${targets_dir}/known_hosts" ]]; then target_known_hosts=${targets_dir}/known_hosts; fi
		return 0
	fi
	target_file=${aws_dir}/${target_name}.env
	target_backup=${aws_dir}/${target_name}.backup.env
	[[ -f "${target_file}" ]] || die "there is no ${target_file}"
}

DOMAIN=
GATEWAY_NAME=
REGION=
INSTANCE_ID=
SSH_HOST=
SSH_PORT=
SSH_USER=
load_target() { # load_target NAME AWS_DIR: name_target, then read the target's facts and check its domain
	local key value
	DOMAIN=
	GATEWAY_NAME=
	REGION=
	INSTANCE_ID=
	SSH_HOST=
	SSH_PORT=
	SSH_USER=
	name_target "$1" "$2"
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		case ${key} in
		DOMAIN | GATEWAY_NAME | REGION | INSTANCE_ID | SSH_HOST | SSH_PORT | SSH_USER) printf -v "${key}" '%s' "${value}" ;;
		*) ;;
		esac
	done <"${target_file}"
	SSH_PORT=${SSH_PORT:-22}
	if [[ -z "${target_name}" ]]; then
		DOMAIN=${HUB_DOMAIN}
		return 0
	fi
	[[ -n "${DOMAIN}" ]] || die "${target_file} names no DOMAIN"
	[[ "${DOMAIN}" = "${target_name}.${HUB_DOMAIN}" ]] ||
		die "${target_file} gives the domain ${DOMAIN}, and it must be ${target_name}.${HUB_DOMAIN}"
	# The rule of ct-gateway's gateway name, in ASCII without the apostrophe: it goes into a unit file.
	[[ "${GATEWAY_NAME}" =~ ^[A-Za-z0-9]([A-Za-z0-9\ -]{0,38}[A-Za-z0-9])?$ ]] || die "${target_file} has no usable GATEWAY_NAME"
}

# need_server: the target has a server reached by DNS name over SSH, or stop.
need_server() {
	if [[ -z "${SSH_HOST}" ]]; then
		if [[ -n "${target_name}" && -n "${REGION}" ]]; then
			die "${target_file} has no SSH_HOST: make the server first, with deploy/aws/create-infra.sh --target ${target_name}"
		fi
		die "${target_file} has no SSH_HOST: set SSH_HOST to the server's DNS name"
	fi
	if [[ ! "${SSH_HOST}" =~ ${DNS_HOST_RE} ]]; then
		die "${target_file} has SSH_HOST=${SSH_HOST}: set SSH_HOST to a DNS name"
	fi
	if [[ ! "${SSH_PORT}" =~ ^[1-9][0-9]{0,4}$ || "${SSH_PORT}" -gt 65535 ]]; then
		die "${target_file} has no usable SSH_PORT"
	fi
	[[ "${SSH_USER}" =~ ^[a-z_][a-z0-9_-]*$ ]] || die "${target_file} has no SSH_USER"
}
