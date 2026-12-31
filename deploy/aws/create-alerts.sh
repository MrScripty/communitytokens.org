#!/bin/bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Makes what the steward's mails need at AWS (ADR 0090): one SNS topic in the hub's region, one subscription
# by email, and the right to post to that topic, and to it alone, for the role that the hub's server has
# already (deploy/aws/create-backup.sh made it). Run it once, from the operator's computer.
#
# Usage: AWS_PROFILE=communitytokens deploy/aws/create-alerts.sh [--dry-run | --confirm | --check]
#            [--config FILE] [--infra FILE]
#
#   --dry-run      print each change and make none; it still reads AWS
#   --confirm      ask for the link in the mail from AWS, and confirm the subscription with it
#   --check        say how the topic, the role and the subscription stand, and change nothing
#   --config FILE  the hub's alert.env (deploy/aws/alert.env unless given)
#   --infra FILE   the hub's infra.env, for REGION and INSTANCE_ID (deploy/aws/infra.env)
#
# It asks for the steward's address at a prompt, hands it to the AWS CLI on standard input, and says "the
# address you typed" wherever it means it. The address goes into no file, no argument and no output. It
# lives at AWS alone, and the server cannot read it.
#
# AWS then sends that address a mail with a link that confirms the subscription. Copy its address and hand it to
# --confirm. Pressed in the mail, the link confirms too, and then each mail holds a link with which whoever has
# that mail, or a program that opens links, ends the subscription. Confirmed here, with the account's signature
# and AuthenticateOnUnsubscribe, only the account can end it.
#
# Safe to run again: it makes what is missing, and asks for no address while the topic has a subscription. To
# use another address, end the old subscription in the AWS console first. Before its first change it reads
# everything it depends on, and stops when the server has no role or a role that holds a policy of someone
# else's. Last, it writes ALERT_TOPIC into the config: commit that and deploy.
# bash 3.2 (macOS) or later; AWS CLI v2.
set -euo pipefail
export AWS_PAGER='' LC_ALL=C

readonly TOPIC_NAME=communitytokens-steward
readonly POLICY_NAME=send-alerts BACKUP_POLICY=put-backups

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
config=${here}/alert.env
infra=${here}/infra.env
dry_run=0
check=0
confirm=0

die() {
	printf 'create-alerts.sh: %s\n' "$*" >&2
	exit 1
}
say() { printf '  %s\n' "$*"; }

while [[ $# -gt 0 ]]; do
	case $1 in
	--dry-run) dry_run=1 ;;
	--check) check=1 ;;
	--confirm) confirm=1 ;;
	--config | --infra)
		[[ $# -ge 2 && -n "$2" ]] || die "$1 needs a value"
		printf -v "${1#--}" '%s' "$2"
		shift
		;;
	-h | --help)
		sed -n '3,/^# bash 3.2/s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"
		exit 0
		;;
	*) die "unknown argument $1 (see --help)" ;;
	esac
	shift
done
[[ "$((dry_run + check + confirm))" -le 1 ]] || die "--dry-run, --confirm and --check are runs of their own"

ALERT_TOPIC=
REGION=
INSTANCE_ID=
load() { # load FILE: the KEY=VALUE lines this script uses, read without running them
	local key value
	[[ -f "$1" ]] || die "there is no $1"
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		case ${key} in
		ALERT_TOPIC | REGION | INSTANCE_ID) printf -v "${key}" '%s' "${value}" ;;
		*) ;;
		esac
	done <"$1"
}
load "${config}"
load "${infra}"
[[ "${REGION}" =~ ^[a-z]+(-[a-z]+)+-[0-9]+$ ]] || die "${infra} has no usable REGION"
[[ "${INSTANCE_ID}" =~ ^i-[0-9a-f]+$ ]] || die "${infra} has no usable INSTANCE_ID"

aws() { command aws --region "${REGION}" "$@"; }

found=
lookup() { # lookup MISSING COMMAND...: read AWS into found; 1 when the error says MISSING, and stop on any other
	local missing=$1 errors
	shift
	errors=$(mktemp "${TMPDIR:-/tmp}/ct-create-alerts.XXXXXX")
	if found=$(aws "$@" 2>"${errors}"); then
		rm -f "${errors}"
		return 0
	fi
	if grep -Fq "(${missing})" "${errors}"; then
		rm -f "${errors}"
		return 1
	fi
	cat "${errors}" >&2
	rm -f "${errors}"
	die "could not read AWS (aws $1 $2)"
}

change() { # change WHAT COMMAND...: make one change, or in a dry run print it
	local what=$1 line='' a quoted
	shift
	if [[ "${dry_run}" = 0 ]]; then
		aws "$@" >/dev/null || die "could not ${what}"
		say "done: ${what}"
		return 0
	fi
	for a in "$@"; do
		printf -v quoted '%q' "${a}"
		line="${line} ${quoted}"
	done
	say "would ${what}:"
	printf '      aws --region %s%s\n' "${REGION}" "${line}"
}

# Everything the run depends on is read here, before the first change.
printf '== Reading AWS\n'
lookup none sts get-caller-identity --query Account --output text || die "could not read the account"
account=${found}
[[ "${account}" =~ ^[0-9]{12}$ ]] || die "could not read the account"
topic=arn:aws:sns:${REGION}:${account}:${TOPIC_NAME}
if [[ -n "${ALERT_TOPIC}" && "${ALERT_TOPIC}" != "${topic}" ]]; then
	die "${config} names another topic, ${ALERT_TOPIC}; nothing changed"
fi

lookup none ec2 describe-iam-instance-profile-associations \
	--filters "Name=instance-id,Values=${INSTANCE_ID}" "Name=state,Values=associating,associated" \
	--query 'IamInstanceProfileAssociations[0].IamInstanceProfile.Arn' --output text || die "could not read the server's instance profile"
[[ "${found}" != None && -n "${found}" ]] || die "${INSTANCE_ID} has no role: run deploy/aws/create-backup.sh first; nothing changed"
profile=${found##*/}
lookup NoSuchEntity iam get-instance-profile --instance-profile-name "${profile}" --query 'InstanceProfile.Roles[].RoleName' --output text ||
	die "there is no instance profile ${profile}; nothing changed"
role=${found}
[[ "${role}" =~ ^[A-Za-z0-9+=,.@_-]+$ && "${role}" != None ]] || die "the instance profile ${profile} holds no role of its own; nothing changed"
lookup none iam list-attached-role-policies --role-name "${role}" --query 'AttachedPolicies[].PolicyName' --output text ||
	die "could not read the role's policies"
[[ -z "${found}" || "${found}" = None ]] || die "the role ${role} has other policies attached (${found}); nothing changed"
lookup none iam list-role-policies --role-name "${role}" --query 'PolicyNames[]' --output text || die "could not read the role's policies"
may_send=0
for name in ${found}; do
	case ${name} in
	"${POLICY_NAME}") may_send=1 ;;
	"${BACKUP_POLICY}" | None) ;;
	*) die "the role ${role} holds another policy (${name}); nothing changed" ;;
	esac
done

have_topic=0
subscription=none
if lookup NotFound sns get-topic-attributes --topic-arn "${topic}" --query Attributes.TopicArn --output text; then
	have_topic=1
	# The ends of the subscriptions are addresses, so this reads the kinds and the states alone.
	lookup none sns list-subscriptions-by-topic --topic-arn "${topic}" --query 'Subscriptions[].[Protocol,SubscriptionArn]' --output text ||
		die "could not read the topic's subscriptions"
	ends=${found}
	while read -r kind arn; do
		if [[ "${kind}" != email ]]; then continue; fi
		if [[ "${arn}" = arn:* ]]; then
			lookup none sns get-subscription-attributes --subscription-arn "${arn}" --query Attributes.ConfirmationWasAuthenticated --output text ||
				die "could not read the topic's subscription"
			subscription=pressed
			if [[ "${found}" = true ]]; then subscription=confirmed; fi
			break
		elif [[ "${subscription}" = none ]]; then subscription=pending; fi
	done <<<"${ends}"
fi
say "account read; the server is ${INSTANCE_ID} in ${REGION}, with the role ${role}"

readonly how="Open the mail from AWS Notifications, copy the address of its Confirm subscription link, and do not press it. Then run this with --confirm and paste it. It works for two days"
subscription_words() {
	case ${subscription} in
	confirmed) say "the subscription is confirmed, and the link in a mail cannot end it" ;;
	pressed) say "the subscription was confirmed by a press in the mail, so whoever holds a mail can end it: end it in the AWS console, run this again, and confirm with --confirm" ;;
	pending) say "the subscription waits. ${how}" ;;
	*) say "the topic has no subscription by email" ;;
	esac
}
if [[ "${check}" = 1 ]]; then
	if [[ "${have_topic}" = 1 ]]; then say "the topic is there: ${topic}"; else say "there is no topic ${topic}"; fi
	if [[ "${may_send}" = 1 ]]; then say "the role may post to it"; else say "the role may not post to it"; fi
	subscription_words
	[[ "${have_topic}${may_send}${subscription}" = 11confirmed ]] || exit 1
	exit 0
fi

if [[ "${confirm}" = 1 ]]; then
	if [[ "${subscription}" != pending ]]; then
		subscription_words
		[[ "${subscription}" = confirmed ]] || exit 1
		exit 0
	fi
	printf 'The address of the link in the mail: ' >&2
	IFS= read -r link || die "no link was pasted; nothing changed"
	link=${link//%3A/:}
	[[ "${link}" = "https://sns.${REGION}.amazonaws.com/"*"TopicArn=${topic}&"* && "${link}" =~ [?\&]Token=([A-Za-z0-9]+)(\&|$) ]] ||
		die "that is not the link that confirms this topic's subscription; nothing changed"
	# One option alone comes from standard input: the CLI opens a --cli-input-json file twice, and a pipe is empty then.
	printf '%s' "${BASH_REMATCH[1]}" |
		aws sns confirm-subscription --topic-arn "${topic}" --token file:///dev/stdin --authenticate-on-unsubscribe true >/dev/null 2>&1 ||
		die "AWS did not take the link: it may be older than two days"
	say "done: the subscription is confirmed, and the link in a mail cannot end it"
	exit 0
fi

address=
if [[ "${subscription}" = none && "${dry_run}" = 0 ]]; then
	printf 'The address that gets the mails: ' >&2
	IFS= read -r address || die "no address was typed; nothing changed"
	[[ "${address}" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$ ]] || die "that is no address that mail can go to; nothing changed"
fi

printf '== The topic %s\n' "${TOPIC_NAME}"
if [[ "${have_topic}" = 0 ]]; then
	change "make the topic ${TOPIC_NAME}" sns create-topic --name "${TOPIC_NAME}" --tags Key=Project,Value=communitytokens
else
	say "it is there"
fi

printf '== The role %s\n' "${role}"
change "let the role post to this topic and do no more with SNS" iam put-role-policy --role-name "${role}" --policy-name "${POLICY_NAME}" \
	--policy-document "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Action\":\"sns:Publish\",\"Resource\":\"${topic}\"}]}"

printf '== The subscription\n'
if [[ "${subscription}" != none ]]; then
	subscription_words
elif [[ "${dry_run}" = 1 ]]; then
	say "would ask for the steward's address and subscribe it to ${topic} by email"
else
	printf '%s' "${address}" |
		aws sns subscribe --topic-arn "${topic}" --protocol email --notification-endpoint file:///dev/stdin >/dev/null 2>&1 ||
		die "could not subscribe the address you typed; run this again"
	say "done: AWS sent a mail to the address you typed. ${how}"
fi

printf '== The config %s\n' "${config}"
if [[ "${ALERT_TOPIC}" = "${topic}" ]]; then
	say "it names the topic already"
elif [[ "${dry_run}" = 1 ]]; then
	say "would write ALERT_TOPIC=${topic}"
else
	grep -q '^ALERT_TOPIC=$' "${config}" || die "${config} has no empty ALERT_TOPIC= line; write ALERT_TOPIC=${topic} there"
	text=$(sed "s/^ALERT_TOPIC=\$/ALERT_TOPIC=${topic}/" "${config}")
	printf '%s\n' "${text}" >"${config}"
	say "wrote ALERT_TOPIC=${topic}: commit it and deploy, then press \"Send me a test mail\" on the desk (docs/operations.md)"
fi
