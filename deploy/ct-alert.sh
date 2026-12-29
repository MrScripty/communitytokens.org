#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Sends the mails that tell the steward what waits for the Showcase (ADR 0090, ADR 0097). The
# gateway writes each one as a file into /var/lib/ct-alert/out, and ct-alert.timer looks each
# minute through ct-alert.service, which starts this when the folder holds something. A deploy
# installs it as /usr/local/lib/ct/ct-alert.sh, with its setting in /etc/ct/alert.env
# (deploy/aws/alert.env or deploy/targets/hub.alert.env).
#
# A file's first line is the subject, then comes an empty line, then the text. Two transports are
# supported (choose one in alert.env):
#   1. AWS SNS: ALERT_TOPIC names an SNS topic, signed with the server's instance role.
#   2. SMTP over TLS: ALERT_SMTP_URL names smtps://HOST[:PORT] or smtp://HOST[:PORT] (by DNS name),
#      and ALERT_CREDENTIALS_FILE points to a mode-0600/0400 file on the server holding SMTP_USER,
#      SMTP_PASS, SMTP_TO and SMTP_FROM (or ALERT_SMTP_FROM in alert.env). The steward's address
#      stays out of the repository and logs.
#
# A mail that went is deleted, and last-sent gets its time. When the mail service is busy or the
# connection is lost, the mails stay for the next minute. They stay too when it refuses this
# server, as for a missing right, bad password or missing topic, and the unit fails. A mail
# refused for what it is moves to /var/lib/ct-alert/refused and fails the unit.
#
# Credentials (and SMTP addresses) reach curl on standard input alone. The log gets the status and
# error code alone, and no word of a mail.
set -euo pipefail
export LC_ALL=C
umask 077

# Plain variables, and functions below, so scripts/test/test_alert.sh can replace them.
CONFIG=/etc/ct/alert.env
STATE=/var/lib/ct-alert
METADATA=http://169.254.169.254
SNS_PROTO='=https'
SMTP_PROTO=
SMTP_TLS_FLAGS=(--ssl-reqd --tlsv1.2)
readonly DNS_HOST_RE='[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*\.[A-Za-z]([A-Za-z0-9-]*[A-Za-z0-9])?'
readonly EMAIL_RE='^[A-Za-z0-9._%+-]+@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$'

# The unit keeps notices and worse, so that its runs stay out of the journal and its words go in.
say() { printf '<5>%s\n' "$*"; }
die() {
	printf '<3>ct-alert: %s\n' "$*" >&2
	exit 1
}
sns_endpoint() { printf 'https://sns.%s.amazonaws.com/\n' "${region}"; }
file_mode() { # octal permissions of FILE, portable across Linux and macOS
	if stat -c '%a' "$1" 2>/dev/null; then return 0; fi
	stat -f '%Lp' "$1"
}

ALERT_TOPIC=
ALERT_SMTP_URL=
ALERT_SMTP_FROM=
ALERT_CREDENTIALS_FILE=
region=
transport=
load_config() { # KEY=VALUE lines, read without running them
	local key value smtp_re
	ALERT_TOPIC=
	ALERT_SMTP_URL=
	ALERT_SMTP_FROM=
	ALERT_CREDENTIALS_FILE=
	region=
	transport=
	[[ -f "${CONFIG}" ]] || die "there is no ${CONFIG}"
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		case ${key} in
		ALERT_TOPIC | ALERT_SMTP_URL | ALERT_SMTP_FROM | ALERT_CREDENTIALS_FILE)
			printf -v "${key}" '%s' "${value}"
			;;
		*) ;;
		esac
	done <"${CONFIG}"
	if [[ -n "${ALERT_TOPIC}" && -n "${ALERT_SMTP_URL}" ]]; then
		die "${CONFIG} names both ALERT_TOPIC and ALERT_SMTP_URL: choose one"
	fi
	if [[ -n "${ALERT_TOPIC}" ]]; then
		[[ "${ALERT_TOPIC}" =~ ^arn:aws:sns:([a-z]+(-[a-z]+)+-[0-9]+):[0-9]{12}:[A-Za-z0-9_-]+$ ]] || die "${CONFIG} has no usable ALERT_TOPIC"
		region=${BASH_REMATCH[1]}
		transport=sns
		return 0
	fi
	if [[ -n "${ALERT_SMTP_URL}" ]]; then
		smtp_re="^smtps?://${DNS_HOST_RE}(:[1-9][0-9]{0,4})?$"
		if [[ "${SMTP_PROTO}" = '=smtp' && "${ALERT_SMTP_URL}" =~ ^smtp://127\.0\.0\.1:[1-9][0-9]{0,4}$ ]]; then
			: # loopback test stand-in
		elif [[ ! "${ALERT_SMTP_URL}" =~ ${smtp_re} ]]; then
			die "${CONFIG} has no usable ALERT_SMTP_URL: use smtps://HOST[:PORT] or smtp://HOST[:PORT] with a DNS name"
		fi
		[[ -n "${ALERT_CREDENTIALS_FILE}" && "${ALERT_CREDENTIALS_FILE}" =~ ^/[A-Za-z0-9._/+-]+$ && "${ALERT_CREDENTIALS_FILE}" != *..* ]] ||
			die "${CONFIG} has no usable ALERT_CREDENTIALS_FILE"
		if [[ -n "${ALERT_SMTP_FROM}" && ! "${ALERT_SMTP_FROM}" =~ ${EMAIL_RE} ]]; then
			die "${CONFIG} has no usable ALERT_SMTP_FROM"
		fi
		transport=smtp
		return 0
	fi
}

metadata() { # metadata TOKEN PATH: one IMDSv2 read, its token on standard input
	printf 'header = "X-aws-ec2-metadata-token: %s"\n' "$1" |
		curl -q -sS --fail --noproxy '*' --max-time 10 -K - "${METADATA}/latest/meta-data/iam/security-credentials/$2"
}

role_key=
role_secret=
role_token=
read_role() { # the instance role's credentials, into shell variables that are never exported
	local token role answer
	token=$(curl -q -sS --fail --noproxy '*' --max-time 10 -X PUT -H 'X-aws-ec2-metadata-token-ttl-seconds: 120' \
		"${METADATA}/latest/api/token") || die "the instance metadata address gave no session token"
	[[ "${token}" =~ ^[A-Za-z0-9+/=_-]+$ ]] || die "the instance metadata address gave no usable session token"
	role=$(metadata "${token}" '') || die "the server has no instance role; deploy/aws/create-backup.sh makes one"
	[[ "${role}" =~ ^[A-Za-z0-9+=,.@_-]+$ ]] || die "the server has no instance role; deploy/aws/create-backup.sh makes one"
	answer=$(metadata "${token}" "${role}") || die "the instance metadata address gave no credentials for the role"
	if [[ "${answer}" =~ \"AccessKeyId\"[[:space:]]*:[[:space:]]*\"([A-Za-z0-9]+)\" ]]; then role_key=${BASH_REMATCH[1]}; fi
	if [[ "${answer}" =~ \"SecretAccessKey\"[[:space:]]*:[[:space:]]*\"([A-Za-z0-9+/=]+)\" ]]; then role_secret=${BASH_REMATCH[1]}; fi
	if [[ "${answer}" =~ \"Token\"[[:space:]]*:[[:space:]]*\"([A-Za-z0-9+/=_-]+)\" ]]; then role_token=${BASH_REMATCH[1]}; fi
	[[ -n "${role_key}" && -n "${role_secret}" && -n "${role_token}" ]] || die "the role's credentials are not in the form expected"
}

smtp_user=
smtp_pass=
smtp_from=
smtp_to=
read_smtp_creds() { # read SMTP credentials and addresses from a mode-0600/0400 file, never exported
	local file=${ALERT_CREDENTIALS_FILE} mode key value
	smtp_user=
	smtp_pass=
	smtp_from=${ALERT_SMTP_FROM}
	smtp_to=
	[[ -f "${file}" && ! -L "${file}" && -r "${file}" ]] || die "cannot read SMTP credentials file ${file}"
	mode=$(file_mode "${file}") || die "could not read permissions of ${file}"
	[[ "${mode}" =~ ^[0-7]{3,4}$ ]] || die "could not parse mode ${mode} of ${file}"
	if [[ "$((8#${mode} & 8#077))" -ne 0 ]]; then
		die "SMTP credentials file ${file} has mode ${mode}: tighten it to 0600 or 0400 (chmod 600 ${file})"
	fi
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		value=${value%$'\r'}
		case ${key} in
		SMTP_USER) smtp_user=${value} ;;
		SMTP_PASS) smtp_pass=${value} ;;
		SMTP_TO) smtp_to=${value} ;;
		SMTP_FROM) if [[ -z "${smtp_from}" ]]; then smtp_from=${value}; fi ;;
		*) ;;
		esac
	done <"${file}"
	[[ -n "${smtp_user}" && -n "${smtp_pass}" ]] || die "${file} must set SMTP_USER and SMTP_PASS"
	[[ "${smtp_user}" != *\"* && "${smtp_pass}" != *\"* ]] || die "${file} holds a quote character in SMTP credentials"
	[[ "${smtp_from}" =~ ${EMAIL_RE} ]] || die "SMTP_FROM or ALERT_SMTP_FROM must be a valid email address"
	[[ "${smtp_to}" =~ ${EMAIL_RE} ]] || die "${file} must set SMTP_TO to a valid email address"
}

folder= # this run's copies of a subject and a text
cleanup() {
	local status=$?
	trap - EXIT
	if [[ -n "${folder}" ]]; then rm -rf "${folder}"; fi
	exit "${status}"
}

readable() { # readable FILE: take the mail apart into the folder; 1 when the transport would not take it
	local subject
	IFS= read -r subject <"$1" || return 1
	[[ "${subject}" =~ ^[\ -~]{1,99}$ ]] || return 1
	printf '%s' "${subject}" >"${folder}/subject"
	tail -n +3 "$1" >"${folder}/text"
	[[ -s "${folder}/text" ]]
}

publish_sns() { # publish_sns: one signed POST of the mail in the folder; prints SNS's answer, then its HTTP status
	local endpoint
	endpoint=$(sns_endpoint)
	printf 'user = "%s:%s"\nheader = "x-amz-security-token: %s"\n' "${role_key}" "${role_secret}" "${role_token}" |
		curl -q -sS -K - --proto "${SNS_PROTO}" --noproxy '*' --connect-timeout 10 --max-time 30 \
			--aws-sigv4 "aws:amz:${region}:sns" --data 'Action=Publish&Version=2010-03-31' \
			--data-urlencode "TopicArn=${ALERT_TOPIC}" --data-urlencode "Subject@${folder}/subject" \
			--data-urlencode "Message@${folder}/text" --write-out '\n%{http_code}' "${endpoint}"
}

publish_smtp() { # publish_smtp: one TLS-protected SMTP send; prints the final SMTP code
	local subject now_rfc proto
	subject=$(cat "${folder}/subject")
	now_rfc=$(date -u '+%a, %d %b %Y %H:%M:%S +0000')
	{
		printf 'From: %s\r\n' "${smtp_from}"
		printf 'To: %s\r\n' "${smtp_to}"
		printf 'Subject: %s\r\n' "${subject}"
		printf 'Date: %s\r\n' "${now_rfc}"
		printf 'MIME-Version: 1.0\r\n'
		printf 'Content-Type: text/plain; charset=UTF-8\r\n'
		printf '\r\n'
		awk '{ sub(/\r$/, ""); printf "%s\r\n", $0 }' "${folder}/text"
	} >"${folder}/message"
	proto=${SMTP_PROTO}
	if [[ -z "${proto}" ]]; then
		if [[ "${ALERT_SMTP_URL}" = smtps://* ]]; then proto='=smtps'; else proto='=smtp'; fi
	fi
	printf 'user = "%s:%s"\nmail-from = "%s"\nmail-rcpt = "%s"\n' \
		"${smtp_user}" "${smtp_pass}" "${smtp_from}" "${smtp_to}" |
		curl -q -s -K - --proto "${proto}" ${SMTP_TLS_FLAGS[@]+"${SMTP_TLS_FLAGS[@]}"} --noproxy '*' \
			--connect-timeout 10 --max-time 30 --upload-file "${folder}/message" \
			--write-out '%{response_code}' "${ALERT_SMTP_URL}"
}

aside() { # aside FILE WHY
	mkdir -p "${STATE}/refused"
	mv -f "$1" "${STATE}/refused/"
	printf '<3>ct-alert: %s; the mail is in %s\n' "$2" "${STATE}/refused" >&2
}

main() {
	local file answer rc http code sent=0 refused=0
	local -a mails
	load_config
	if [[ -z "${transport}" ]]; then
		# Each minute says this while a mail waits, so it is no notice.
		printf '<6>no topic is configured in %s: the mails wait\n' "${CONFIG}"
		return 0
	fi
	shopt -s nullglob
	mails=("${STATE}"/out/*.mail)
	shopt -u nullglob
	if [[ "${#mails[@]}" -eq 0 ]]; then return 0; fi
	trap cleanup EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	folder=$(mktemp -d)
	if [[ "${transport}" = sns ]]; then
		read_role
	else
		read_smtp_creds
	fi
	for file in "${mails[@]}"; do
		if ! readable "${file}"; then
			aside "${file}" "a mail has no usable subject or no text"
			refused=$((refused + 1))
			continue
		fi
		if [[ "${transport}" = sns ]]; then
			rc=0
			answer=$(publish_sns) || rc=$?
			if [[ "${rc}" -ne 0 ]]; then
				say "curl could not reach SNS (exit ${rc}): the mails wait for the next minute"
				break
			fi
			http=${answer##*$'\n'}
			code=
			if [[ "${answer}" =~ \<Code\>([A-Za-z0-9.]+)\</Code\> ]]; then code=${BASH_REMATCH[1]}; fi
			# AWS says 400 to throttling and to old credentials too. Only an InvalidParameter is the mail's own fault.
			case "${http} ${code}" in
			"200 "*)
				rm -f "${file}"
				: >"${STATE}/last-sent"
				sent=$((sent + 1))
				;;
			"429 "* | 5??" "*)
				say "SNS answered HTTP ${http} ${code}: the mails wait for the next minute"
				break
				;;
			"400 InvalidParameter"*)
				aside "${file}" "SNS refused a mail: HTTP ${http} ${code}"
				refused=$((refused + 1))
				;;
			*)
				printf '<3>ct-alert: SNS refused this server: HTTP %s %s; the mails wait\n' "${http}" "${code}" >&2
				refused=$((refused + 1))
				break
				;;
			esac
		else
			rc=0
			code=$(publish_smtp) || rc=$?
			if [[ "${rc}" -eq 0 ]]; then
				rm -f "${file}"
				: >"${STATE}/last-sent"
				sent=$((sent + 1))
				continue
			fi
			if [[ "${rc}" -eq 67 || "${code}" = 530 || "${code}" = 534 || "${code}" = 535 ]]; then
				printf '<3>ct-alert: SMTP refused this server (exit %s, code %s); the mails wait\n' "${rc}" "${code:-none}" >&2
				refused=$((refused + 1))
				break
			fi
			case "${code}" in
			55?)
				aside "${file}" "SMTP refused a mail: code ${code}"
				refused=$((refused + 1))
				;;
			5??)
				printf '<3>ct-alert: SMTP refused this server (exit %s, code %s); the mails wait\n' "${rc}" "${code}" >&2
				refused=$((refused + 1))
				break
				;;
			*)
				say "curl could not deliver over SMTP (exit ${rc}, code ${code:-none}): the mails wait for the next minute"
				break
				;;
			esac
		fi
	done
	if [[ "${sent}" -gt 0 ]]; then say "mails sent: ${sent}"; fi
	[[ "${refused}" -eq 0 ]]
}

# Run when executed; scripts/test/test_alert.sh sources this file.
if [[ "${BASH_SOURCE[0]}" = "$0" ]]; then main "$@"; fi
