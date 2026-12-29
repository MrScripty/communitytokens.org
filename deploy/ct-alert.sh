#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Sends the mails that tell the steward what waits for the Showcase (ADR 0090). The gateway writes each one as
# a file into /var/lib/ct-alert/out, and ct-alert.timer looks each minute through ct-alert.service, which
# starts this when the folder holds something. A deploy installs it as /usr/local/lib/ct/ct-alert.sh, with its
# setting in /etc/ct/alert.env (deploy/aws/alert.env in the repository).
#
# A file's first line is the subject, then comes an empty line, then the text. Each one is posted to one SNS
# topic, signed with the server's instance role, and SNS mails it to whoever confirmed the subscription. This
# server neither knows nor can read that address.
#
# A mail that went is deleted, and last-sent gets its time. When SNS is busy or the connection is lost, the
# mails stay for the next minute. They stay too when it refuses this server, as for a missing right or topic, and
# the unit fails. A mail that SNS refuses for what it is moves to /var/lib/ct-alert/refused and fails the unit.
#
# The role's credentials are read for each run and reach curl on standard input alone. The log gets the HTTP
# status and AWS's error code alone, and no word of a mail.
set -euo pipefail
export LC_ALL=C
umask 077

# Plain variables, and a function below, so scripts/test/test_alert.sh can replace them.
CONFIG=/etc/ct/alert.env
STATE=/var/lib/ct-alert
METADATA=http://169.254.169.254
SNS_PROTO='=https'

# The unit keeps notices and worse, so that its runs stay out of the journal and its words go in.
say() { printf '<5>%s\n' "$*"; }
die() {
	printf '<3>ct-alert: %s\n' "$*" >&2
	exit 1
}
sns_endpoint() { printf 'https://sns.%s.amazonaws.com/\n' "${region}"; }

ALERT_TOPIC=
region=
load_config() { # KEY=VALUE lines, read without running them
	local key value
	[[ -f "${CONFIG}" ]] || die "there is no ${CONFIG}"
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		if [[ "${key}" = ALERT_TOPIC ]]; then ALERT_TOPIC=${value}; fi
	done <"${CONFIG}"
	if [[ -z "${ALERT_TOPIC}" ]]; then return 0; fi
	[[ "${ALERT_TOPIC}" =~ ^arn:aws:sns:([a-z]+(-[a-z]+)+-[0-9]+):[0-9]{12}:[A-Za-z0-9_-]+$ ]] || die "${CONFIG} has no usable ALERT_TOPIC"
	region=${BASH_REMATCH[1]}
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

folder= # this run's copies of a subject and a text
cleanup() {
	local status=$?
	trap - EXIT
	if [[ -n "${folder}" ]]; then rm -rf "${folder}"; fi
	exit "${status}"
}

readable() { # readable FILE: take the mail apart into the folder; 1 when SNS would not take it
	local subject
	IFS= read -r subject <"$1" || return 1
	[[ "${subject}" =~ ^[\ -~]{1,99}$ ]] || return 1
	printf '%s' "${subject}" >"${folder}/subject"
	tail -n +3 "$1" >"${folder}/text"
	[[ -s "${folder}/text" ]]
}

publish() { # publish: one signed POST of the mail in the folder; prints SNS's answer, then its HTTP status
	local endpoint
	endpoint=$(sns_endpoint)
	printf 'user = "%s:%s"\nheader = "x-amz-security-token: %s"\n' "${role_key}" "${role_secret}" "${role_token}" |
		curl -q -sS -K - --proto "${SNS_PROTO}" --noproxy '*' --connect-timeout 10 --max-time 30 \
			--aws-sigv4 "aws:amz:${region}:sns" --data 'Action=Publish&Version=2010-03-31' \
			--data-urlencode "TopicArn=${ALERT_TOPIC}" --data-urlencode "Subject@${folder}/subject" \
			--data-urlencode "Message@${folder}/text" --write-out '\n%{http_code}' "${endpoint}"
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
	if [[ -z "${ALERT_TOPIC}" ]]; then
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
	read_role
	for file in "${mails[@]}"; do
		if ! readable "${file}"; then
			aside "${file}" "a mail has no usable subject or no text"
			refused=$((refused + 1))
			continue
		fi
		rc=0
		answer=$(publish) || rc=$?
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
	done
	if [[ "${sent}" -gt 0 ]]; then say "mails sent: ${sent}"; fi
	[[ "${refused}" -eq 0 ]]
}

# Run when executed; scripts/test/test_alert.sh sources this file.
if [[ "${BASH_SOURCE[0]}" = "$0" ]]; then main "$@"; fi
