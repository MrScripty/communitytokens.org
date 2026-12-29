#!/usr/bin/env bash
# shellcheck disable=SC2310 # functions used in conditions return their status explicitly
# Opt-in AWS WAF and Application Load Balancer front for one Community Tokens gateway (ADR 0098).
#
# AWS Shield Standard is active at $0 on EC2 Elastic IPs and Route 53. AWS WAF cannot attach
# directly to an EC2 instance, so this script puts an internet-facing regional ALB and an AWS WAFv2
# Regional WebACL in front of Caddy in the gateway's own region, keeping the gateway portable to
# non-AWS hosts when unused (#493).
#
# Usage: AWS_PROFILE=communitytokens deploy/aws/create-waf.sh [--target NAME] [--dry-run]
#            [--rate-limit N] [--cutover | --lock-origin | --direct | --status]
#
#   --target NAME    the gateway in deploy/aws/NAME.env (ADR 0062). Without it, the hub
#   --dry-run        print each AWS change and make none; still reads AWS
#   --rate-limit N   WAF requests per IP in 5 minutes before blocking, >= 100 (default 2000)
#   --cutover        point Route 53 DOMAIN and *.DOMAIN ALIAS records at the ALB (requires ISSUED cert)
#   --lock-origin    remove 0.0.0.0/0 and ::/0 on ports 80 and 443 from the EC2 security group so
#                    callers cannot bypass AWS WAF (never touches SSH port 22)
#   --direct         rollback: restore Route 53 A records to the Elastic IP and public 80/443 on EC2 SG
#   --status         print ACM cert, WAF WebACL, ALB, target health and origin lock state
#
# Privacy: every WAF rule and the WebACL itself set SampledRequestsEnabled=false so AWS WAF never
# stores sampled Authorization headers, cookies or request bodies. SizeRestrictions_BODY in
# AWSManagedRulesCommonRuleSet is overridden to Count so 10 MiB audio transcription and showcase
# uploads pass through.
#
# Safe to run again: each step looks up its resource before creating it. The hub's DNS is protected
# by change_dns, which refuses any record outside this gateway's own domain.
# bash 3.2 (macOS) or later; AWS CLI v2.
set -euo pipefail
export AWS_PAGER='' LC_ALL=C

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
dry_run=0
rate_limit=2000
mode=provision

die() {
	printf 'create-waf.sh: %s\n' "$*" >&2
	exit 1
}
say() { printf '  %s\n' "$*"; }
# shellcheck source=deploy/target.sh
source "${HERE}/../target.sh"

aws() { command aws --region "${REGION}" "$@"; }

made=
change() { # change WHAT PLACEHOLDER COMMAND...: run aws or print it in a dry run
	local what=$1 placeholder=$2 line='' a quoted
	shift 2
	if [[ "${dry_run}" = 0 ]]; then
		made=$(aws "$@") || die "could not ${what}"
		say "done: ${what}"
		return 0
	fi
	for a in "$@"; do
		printf -v quoted '%q' "${a}"
		line="${line} ${quoted}"
	done
	say "would ${what}:"
	printf '      aws --region %s%s\n' "${REGION}" "${line}"
	made=${placeholder}
}

# change_dns BATCH WHAT: the single path this script uses to modify Route 53. It inspects every
# record name in BATCH and refuses anything outside DOMAIN, *.DOMAIN or an ACM validation CNAME
# strictly under DOMAIN. For a regional target, the hub's records are always refused.
change_dns() {
	local batch=$1 what=$2 names n count keys bare
	names=$(grep -o '"Name":"[^"]*"' <<<"${batch}" | sed 's/^"Name":"//; s/"$//') || die "the DNS change names nothing"
	count=$(grep -c . <<<"${names}")
	keys=$(grep -o '"Name"' <<<"${batch}" | grep -c .)
	[[ "${count}" = "${keys}" ]] || die "the DNS change has a name this script cannot read; nothing changed"
	while IFS= read -r n; do
		bare=${n%.}
		if [[ -n "${target_name}" && ("${bare}" = "${HUB_DOMAIN}" || "${bare}" = "*.${HUB_DOMAIN}") ]]; then
			die "refusing to change the DNS of ${n}: it is the hub's"
		fi
		case ${bare} in
		"${DOMAIN}" | "*.${DOMAIN}") ;;
		_*."${DOMAIN}")
			# ACM validation CNAMEs start with an underscore label directly under DOMAIN.
			grep -q '"Type":"CNAME"' <<<"${batch}" || die "refusing non-CNAME record for ${n}"
			;;
		*)
			die "refusing to change the DNS of ${n}: this gateway's names are ${DOMAIN} and *.${DOMAIN}"
			;;
		esac
	done <<<"${names}"
	change "${what}" "" \
		route53 change-resource-record-sets --hosted-zone-id "${ZONE}" --change-batch "${batch}" --query ChangeInfo.Id --output text
}

alias_batch() { # alias_batch DNS_NAME ALB_ZONE NAME...: UPSERT ALIAS A records pointing at ALB
	local dns=$1 alb_zone=$2 n list=''
	shift 2
	for n in "$@"; do
		list="${list:+${list},}{\"Action\":\"UPSERT\",\"ResourceRecordSet\":{\"Name\":\"${n}\",\"Type\":\"A\",\"AliasTarget\":{\"HostedZoneId\":\"${alb_zone}\",\"DNSName\":\"${dns}\",\"EvaluateTargetHealth\":true}}}"
	done
	printf '{"Comment":"Community Tokens AWS WAF ALB cutover","Changes":[%s]}\n' "${list}"
}

direct_batch() { # direct_batch EIP NAME...: UPSERT direct A records pointing back at ELASTIC_IP
	local eip=$1 n list=''
	shift
	for n in "$@"; do
		list="${list:+${list},}{\"Action\":\"UPSERT\",\"ResourceRecordSet\":{\"Name\":\"${n}\",\"Type\":\"A\",\"TTL\":300,\"ResourceRecords\":[{\"Value\":\"${eip}\"}]}}"
	done
	printf '{"Comment":"Community Tokens direct gateway rollback","Changes":[%s]}\n' "${list}"
}

waf_rules_json() { # waf_rules_json RATE_LIMIT: Regional WebACL rules with zero sampled request capture
	local limit=$1
	cat <<JSON
[
  {
    "Name": "ct-rate-limit",
    "Priority": 10,
    "Statement": {
      "RateBasedStatement": {
        "Limit": ${limit},
        "AggregateKeyType": "IP"
      }
    },
    "Action": {"Block": {}},
    "VisibilityConfig": {
      "SampledRequestsEnabled": false,
      "CloudWatchMetricsEnabled": true,
      "MetricName": "ct-rate-limit"
    }
  },
  {
    "Name": "AWS-AWSManagedRulesAmazonIpReputationList",
    "Priority": 20,
    "Statement": {
      "ManagedRuleGroupStatement": {
        "VendorName": "AWS",
        "Name": "AWSManagedRulesAmazonIpReputationList"
      }
    },
    "OverrideAction": {"None": {}},
    "VisibilityConfig": {
      "SampledRequestsEnabled": false,
      "CloudWatchMetricsEnabled": true,
      "MetricName": "ct-ip-reputation"
    }
  },
  {
    "Name": "AWS-AWSManagedRulesKnownBadInputsRuleSet",
    "Priority": 30,
    "Statement": {
      "ManagedRuleGroupStatement": {
        "VendorName": "AWS",
        "Name": "AWSManagedRulesKnownBadInputsRuleSet"
      }
    },
    "OverrideAction": {"None": {}},
    "VisibilityConfig": {
      "SampledRequestsEnabled": false,
      "CloudWatchMetricsEnabled": true,
      "MetricName": "ct-known-bad-inputs"
    }
  },
  {
    "Name": "AWS-AWSManagedRulesCommonRuleSet",
    "Priority": 40,
    "Statement": {
      "ManagedRuleGroupStatement": {
        "VendorName": "AWS",
        "Name": "AWSManagedRulesCommonRuleSet",
        "RuleActionOverrides": [
          {
            "Name": "SizeRestrictions_BODY",
            "ActionToUse": {"Count": {}}
          }
        ]
      }
    },
    "OverrideAction": {"None": {}},
    "VisibilityConfig": {
      "SampledRequestsEnabled": false,
      "CloudWatchMetricsEnabled": true,
      "MetricName": "ct-common-rules"
    }
  }
]
JSON
}

load_extra() { # read SECURITY_GROUP_ID and ALLOCATION_ID from target_file without executing it
	local key value
	SECURITY_GROUP_ID=
	ALLOCATION_ID=
	while IFS='=' read -r key value || [[ -n "${key}" ]]; do
		case ${key} in
		SECURITY_GROUP_ID | ALLOCATION_ID) printf -v "${key}" '%s' "${value}" ;;
		*) ;;
		esac
	done <"${target_file}"
}

set_mode() {
	[[ "${mode}" = provision ]] || die "use at most one of --cutover, --lock-origin, --direct or --status"
	mode=$1
}

ensure_alb_ingress_on_ec2() { # allow ALB SG to reach Caddy on TCP 8088 and ACME port 80
	local ec2_rules port
	ec2_rules=$(aws ec2 describe-security-groups --group-ids "${SECURITY_GROUP_ID}" --query 'SecurityGroups[0].IpPermissions' --output json)
	for port in 8088 80; do
		if grep -Fq "port=${port},src=${ALB_SG}" <<<"${ec2_rules}" ||
			(grep -Fq "\"FromPort\": ${port}" <<<"${ec2_rules}" && grep -Fq "\"GroupId\": \"${ALB_SG}\"" <<<"${ec2_rules}"); then
			continue
		fi
		change "allow ALB ${ALB_SG} to reach EC2 ${SECURITY_GROUP_ID} on TCP ${port}" "" \
			ec2 authorize-security-group-ingress --group-id "${SECURITY_GROUP_ID}" --protocol tcp --port "${port}" --source-group "${ALB_SG}"
	done
}

main() {
	local name='' zone zone_name vpc_info vpc_id vpc_cidr subnets_raw
	local waf_name alb_sg_name tg_name tg_acme_name
	local cert_arn cert_status val_json cnames val_name val_value
	local waf_info waf_arn rules_json alb_info alb_arn alb_dns alb_zone assoc_arn
	local tg_arn tg_acme_arn targets https_arn http_arn rules_count
	local alb_sg_rules ec2_rules health_state locked batch eip
	local -a subnets=()

	while [[ $# -gt 0 ]]; do
		case $1 in
		--dry-run) dry_run=1 ;;
		--target)
			[[ $# -ge 2 && -n "$2" ]] || die "--target needs a name, as in deploy/aws/NAME.env"
			name=$2
			shift
			;;
		--rate-limit)
			[[ $# -ge 2 && -n "$2" ]] || die "--rate-limit needs a whole number of 100 or more"
			rate_limit=$2
			shift
			;;
		--cutover) set_mode cutover ;;
		--lock-origin) set_mode lock-origin ;;
		--direct) set_mode direct ;;
		--status) set_mode status ;;
		-h | --help)
			sed -n '3,/^# bash 3.2/s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"
			exit 0
			;;
		*) die "unknown argument $1 (see --help)" ;;
		esac
		shift
	done

	[[ "${rate_limit}" =~ ^[0-9]+$ && "${rate_limit}" -ge 100 ]] ||
		die "--rate-limit must be a whole number of at least 100 (AWS WAFv2 minimum)"

	load_target "${name}" "${HERE}"
	need_server
	load_extra
	[[ "${REGION}" =~ ^[a-z]+(-[a-z]+)+-[0-9]+$ ]] || die "${target_file} has no usable REGION"
	[[ "${INSTANCE_ID}" =~ ^i-[0-9a-z]+$ ]] || die "${target_file} has no usable INSTANCE_ID"
	[[ "${SECURITY_GROUP_ID}" =~ ^sg-[0-9a-z-]+$ ]] || die "${target_file} has no usable SECURITY_GROUP_ID"
	[[ "${ALLOCATION_ID}" =~ ^eipalloc-[0-9a-z-]+$ ]] || die "${target_file} has no usable ALLOCATION_ID"

	waf_name=ct-waf${target_name:+-${target_name}}
	alb_sg_name=ct-waf-alb${target_name:+-${target_name}}
	tg_name=ct-waf${target_name:+-${target_name}}
	tg_acme_name=ct-waf-acme${target_name:+-${target_name}}
	[[ "${#tg_acme_name}" -le 32 ]] || die "target group name ${tg_acme_name} exceeds AWS 32-character limit"

	printf '== %s (%s) in %s for %s and *.%s\n' "${waf_name}" "${mode}" "${REGION}" "${DOMAIN}" "${DOMAIN}"

	zone=$(aws route53 list-hosted-zones-by-name --dns-name "${HUB_DOMAIN}" --query 'HostedZones[0].[Id,Name]' --output text)
	read -r ZONE zone_name <<<"${zone}"
	ZONE=${ZONE##*/}
	[[ "${zone_name}" = "${HUB_DOMAIN}." ]] || die "Route 53 has no zone for ${HUB_DOMAIN}: it answered with ${zone_name:-nothing}"

	vpc_info=$(aws ec2 describe-vpcs --filters Name=isDefault,Values=true --query 'Vpcs[0].[VpcId,CidrBlock]' --output text)
	read -r vpc_id vpc_cidr <<<"${vpc_info}"
	[[ "${vpc_id}" = vpc-* && -n "${vpc_cidr}" ]] || die "${REGION} has no default VPC"

	case ${mode} in
	status)
		cert_arn=$(aws acm list-certificates --query "CertificateSummaryList[?DomainName==\`${DOMAIN}\`].CertificateArn | [0]" --output text)
		if [[ "${cert_arn}" != None && -n "${cert_arn}" ]]; then
			cert_status=$(aws acm describe-certificate --certificate-arn "${cert_arn}" --query 'Certificate.Status' --output text)
		else
			cert_status=missing
		fi
		waf_info=$(aws wafv2 list-web-acls --scope REGIONAL --query "WebACLs[?Name==\`${waf_name}\`].[Id,ARN] | [0]" --output text)
		read -r _ waf_arn <<<"${waf_info}"
		alb_info=$(aws elbv2 describe-load-balancers --names "${waf_name}" --query 'LoadBalancers[0].[LoadBalancerArn,DNSName,CanonicalHostedZoneId]' --output text 2>/dev/null || echo "None None None")
		read -r alb_arn alb_dns _ <<<"${alb_info}"
		tg_arn=$(aws elbv2 describe-target-groups --names "${tg_name}" --query 'TargetGroups[0].TargetGroupArn' --output text 2>/dev/null || echo None)
		health_state=none
		if [[ "${tg_arn}" != None && -n "${tg_arn}" ]]; then
			health_state=$(aws elbv2 describe-target-health --target-group-arn "${tg_arn}" --query 'TargetHealthDescriptions[0].TargetHealth.State' --output text 2>/dev/null || echo unknown)
		fi
		ec2_rules=$(aws ec2 describe-security-groups --group-ids "${SECURITY_GROUP_ID}" --query 'SecurityGroups[0].IpPermissions' --output json)
		locked=yes
		if grep -Fq '0.0.0.0/0' <<<"${ec2_rules}" && (grep -Fq 'FromPort=80' <<<"${ec2_rules}" || grep -Fq '"FromPort": 80' <<<"${ec2_rules}" || grep -Fq 'FromPort=443' <<<"${ec2_rules}" || grep -Fq '"FromPort": 443' <<<"${ec2_rules}"); then
			locked=no
		fi
		say "ACM certificate: ${cert_status} (${cert_arn:-none})"
		say "WAF WebACL:      ${waf_name} (${waf_arn:-none})"
		say "ALB:             ${alb_dns:-none} (${alb_arn:-none})"
		say "target health:   ${health_state}"
		say "origin locked:   ${locked}"
		say "VPC CIDR:        ${vpc_cidr}"
		return 0
		;;

	cutover)
		cert_arn=$(aws acm list-certificates --query "CertificateSummaryList[?DomainName==\`${DOMAIN}\`].CertificateArn | [0]" --output text)
		[[ "${cert_arn}" != None && -n "${cert_arn}" ]] || die "no ACM certificate found for ${DOMAIN}: run create-waf.sh first"
		cert_status=$(aws acm describe-certificate --certificate-arn "${cert_arn}" --query 'Certificate.Status' --output text)
		[[ "${cert_status}" = ISSUED ]] || die "ACM certificate ${cert_arn} is ${cert_status}, not ISSUED: wait for DNS validation before --cutover"
		alb_info=$(aws elbv2 describe-load-balancers --names "${waf_name}" --query 'LoadBalancers[0].[LoadBalancerArn,DNSName,CanonicalHostedZoneId]' --output text 2>/dev/null) ||
			die "no ALB named ${waf_name}: run create-waf.sh first"
		read -r alb_arn alb_dns alb_zone <<<"${alb_info}"
		batch=$(alias_batch "${alb_dns}" "${alb_zone}" "${DOMAIN}" "*.${DOMAIN}")
		change_dns "${batch}" "point ${DOMAIN} and *.${DOMAIN} ALIAS records at ALB ${alb_dns}"
		return 0
		;;

	lock-origin)
		# Only removes public 80 and 443 ingress on EC2 SG; SSH port 22 is never modified (ADR 0073).
		change "revoke public HTTP (80) and HTTPS (443) ingress on EC2 security group ${SECURITY_GROUP_ID}" "" \
			ec2 revoke-security-group-ingress --group-id "${SECURITY_GROUP_ID}" --ip-permissions \
			"IpProtocol=tcp,FromPort=80,ToPort=80,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]" \
			"IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]"
		say "SSH port 22 was left untouched"
		return 0
		;;

	direct)
		eip=$(aws ec2 describe-addresses --allocation-ids "${ALLOCATION_ID}" --query 'Addresses[0].PublicIp' --output text)
		[[ "${eip}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "could not read Elastic IP of ${ALLOCATION_ID}"
		change "restore public HTTP (80) and HTTPS (443) ingress on EC2 security group ${SECURITY_GROUP_ID}" "" \
			ec2 authorize-security-group-ingress --group-id "${SECURITY_GROUP_ID}" --ip-permissions \
			"IpProtocol=tcp,FromPort=80,ToPort=80,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]" \
			"IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]"
		batch=$(direct_batch "${eip}" "${DOMAIN}" "*.${DOMAIN}")
		change_dns "${batch}" "restore ${DOMAIN} and *.${DOMAIN} A records to ${eip}"
		return 0
		;;
	*) ;;
	esac

	# 1. ACM certificate covering apex and wildcard box domains.
	cert_arn=$(aws acm list-certificates --query "CertificateSummaryList[?DomainName==\`${DOMAIN}\`].CertificateArn | [0]" --output text)
	if [[ "${cert_arn}" = None || -z "${cert_arn}" ]]; then
		change "request ACM certificate for ${DOMAIN} and *.${DOMAIN}" "CERT_ARN" \
			acm request-certificate --domain-name "${DOMAIN}" --subject-alternative-names "*.${DOMAIN}" \
			--validation-method DNS --tags "Key=Project,Value=communitytokens" "Key=Name,Value=${waf_name}" \
			--query CertificateArn --output text
		cert_arn=${made}
	fi
	say "ACM certificate: ${cert_arn}"

	if [[ "${dry_run}" = 0 && "${cert_arn}" != CERT_ARN ]]; then
		cert_status=$(aws acm describe-certificate --certificate-arn "${cert_arn}" --query 'Certificate.Status' --output text)
		if [[ "${cert_status}" != ISSUED ]]; then
			val_json=$(aws acm describe-certificate --certificate-arn "${cert_arn}" \
				--query 'Certificate.DomainValidationOptions[0].ResourceRecord' --output json)
			val_name=$(grep -o '"Name"[[:space:]]*:[[:space:]]*"[^"]*"' <<<"${val_json}" | head -n 1 | sed 's/.*"\([^"]*\)"$/\1/')
			val_value=$(grep -o '"Value"[[:space:]]*:[[:space:]]*"[^"]*"' <<<"${val_json}" | head -n 1 | sed 's/.*"\([^"]*\)"$/\1/')
			if [[ -n "${val_name}" && -n "${val_value}" ]]; then
				cnames="{\"Comment\":\"ACM validation for ${DOMAIN}\",\"Changes\":[{\"Action\":\"UPSERT\",\"ResourceRecordSet\":{\"Name\":\"${val_name}\",\"Type\":\"CNAME\",\"TTL\":300,\"ResourceRecords\":[{\"Value\":\"${val_value}\"}]}}]}"
				change_dns "${cnames}" "upsert ACM DNS validation CNAME ${val_name}"
			fi
		fi
	fi

	# 2. AWS WAFv2 Regional WebACL with zero sampled request capture.
	waf_info=$(aws wafv2 list-web-acls --scope REGIONAL --query "WebACLs[?Name==\`${waf_name}\`].[Id,ARN] | [0]" --output text)
	read -r _ waf_arn <<<"${waf_info}"
	if [[ "${waf_arn}" = None || -z "${waf_arn}" ]]; then
		rules_json=$(waf_rules_json "${rate_limit}")
		change "create AWS WAFv2 Regional WebACL ${waf_name} (rate limit ${rate_limit}/5m, SampledRequestsEnabled=false)" "WAF_ID WAF_ARN" \
			wafv2 create-web-acl --scope REGIONAL --name "${waf_name}" \
			--description "Community Tokens gateway WAF (ADR 0098)" \
			--default-action '{"Allow":{}}' \
			--visibility-config "{\"SampledRequestsEnabled\":false,\"CloudWatchMetricsEnabled\":true,\"MetricName\":\"${waf_name}\"}" \
			--rules "${rules_json}" \
			--tags "Key=Project,Value=communitytokens" \
			--query 'Summary.[Id,ARN]' --output text
		read -r _ waf_arn <<<"${made}"
	fi
	say "WAF WebACL: ${waf_arn}"

	# 3. ALB security group (ports 80 and 443 open to internet).
	ALB_SG=$(aws ec2 describe-security-groups --filters Name=group-name,Values="${alb_sg_name}" Name=vpc-id,Values="${vpc_id}" \
		--query 'SecurityGroups[0].GroupId' --output text)
	if [[ "${ALB_SG}" = None || -z "${ALB_SG}" ]]; then
		change "create ALB security group ${alb_sg_name}" "ALB_SG_ID" \
			ec2 create-security-group --group-name "${alb_sg_name}" \
			--description "Community Tokens AWS WAF ALB" --vpc-id "${vpc_id}" \
			--tag-specifications "ResourceType=security-group,Tags=[{Key=Project,Value=communitytokens},{Key=Name,Value=${alb_sg_name}}]" \
			--query GroupId --output text
		ALB_SG=${made}
		alb_sg_rules="[]"
	else
		alb_sg_rules=$(aws ec2 describe-security-groups --group-ids "${ALB_SG}" --query 'SecurityGroups[0].IpPermissions' --output json)
	fi
	if [[ "${alb_sg_rules}" = "[]" || "${alb_sg_rules}" = "null" ]]; then
		change "open ports 80 and 443 on ALB security group ${ALB_SG}" "" \
			ec2 authorize-security-group-ingress --group-id "${ALB_SG}" --ip-permissions \
			"IpProtocol=tcp,FromPort=80,ToPort=80,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]" \
			"IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]"
	fi
	say "ALB security group: ${ALB_SG}"

	# 4. Internet-facing Application Load Balancer across default VPC subnets.
	subnets_raw=$(aws ec2 describe-subnets --filters Name=vpc-id,Values="${vpc_id}" --query 'Subnets[*].SubnetId' --output text)
	read -r -a subnets <<<"${subnets_raw}"
	[[ "${#subnets[@]}" -ge 2 ]] || die "ALB requires at least two subnets in ${vpc_id}, found ${#subnets[@]}"

	if alb_info=$(aws elbv2 describe-load-balancers --names "${waf_name}" \
		--query 'LoadBalancers[0].[LoadBalancerArn,DNSName,CanonicalHostedZoneId]' --output text 2>/dev/null); then
		read -r alb_arn alb_dns alb_zone <<<"${alb_info}"
	else
		change "create ALB ${waf_name}" "ALB_ARN ALB_DNS ALB_ZONE" \
			elbv2 create-load-balancer --name "${waf_name}" --scheme internet-facing --type application \
			--security-groups "${ALB_SG}" --subnets "${subnets[@]}" \
			--tags "Key=Project,Value=communitytokens" "Key=Name,Value=${waf_name}" \
			--query 'LoadBalancers[0].[LoadBalancerArn,DNSName,CanonicalHostedZoneId]' --output text
		read -r alb_arn alb_dns alb_zone <<<"${made}"
		change "set ALB idle timeout 600s, invalid-header drop and XFF append" "" \
			elbv2 modify-load-balancer-attributes --load-balancer-arn "${alb_arn}" --attributes \
			"Key=idle_timeout.timeout_seconds,Value=600" \
			"Key=routing.http.drop_invalid_header_fields.enabled,Value=true" \
			"Key=routing.http.xff_header_processing.mode,Value=append"
	fi
	say "ALB: ${alb_dns} (${alb_arn})"

	# 5. Associate WAFv2 WebACL with the ALB.
	assoc_arn=None
	if [[ "${alb_arn}" != ALB_ARN ]]; then
		assoc_arn=$(aws wafv2 get-web-acl-for-resource --resource-arn "${alb_arn}" --query 'WebACL.ARN' --output text 2>/dev/null || echo None)
	fi
	if [[ "${assoc_arn}" != "${waf_arn}" ]]; then
		change "associate WAF WebACL ${waf_name} with ALB" "" \
			wafv2 associate-web-acl --web-acl-arn "${waf_arn}" --resource-arn "${alb_arn}"
	fi

	# 6. Target groups: HTTP 8088 (Caddy edge-proxy listener) and HTTP 80 (ACME challenges).
	if ! tg_arn=$(aws elbv2 describe-target-groups --names "${tg_name}" --query 'TargetGroups[0].TargetGroupArn' --output text 2>/dev/null); then
		change "create target group ${tg_name} (HTTP 8088, health /api/site)" "TG_ARN" \
			elbv2 create-target-group --name "${tg_name}" --protocol HTTP --port 8088 --vpc-id "${vpc_id}" \
			--target-type instance --health-check-protocol HTTP --health-check-path /api/site \
			--healthy-threshold-count 2 --unhealthy-threshold-count 3 --health-check-interval-seconds 15 \
			--query 'TargetGroups[0].TargetGroupArn' --output text
		tg_arn=${made}
	fi
	if ! tg_acme_arn=$(aws elbv2 describe-target-groups --names "${tg_acme_name}" --query 'TargetGroups[0].TargetGroupArn' --output text 2>/dev/null); then
		change "create ACME target group ${tg_acme_name} (HTTP 80)" "TG_ACME_ARN" \
			elbv2 create-target-group --name "${tg_acme_name}" --protocol HTTP --port 80 --vpc-id "${vpc_id}" \
			--target-type instance --health-check-protocol HTTP --health-check-path / \
			--matcher HttpCode=200-399 --query 'TargetGroups[0].TargetGroupArn' --output text
		tg_acme_arn=${made}
	fi

	for tg in "${tg_arn}" "${tg_acme_arn}"; do
		targets=
		if [[ "${tg}" != TG_ARN && "${tg}" != TG_ACME_ARN ]]; then
			targets=$(aws elbv2 describe-target-health --target-group-arn "${tg}" --query 'TargetHealthDescriptions[*].Target.Id' --output text 2>/dev/null || true)
		fi
		if ! grep -Fq "${INSTANCE_ID}" <<<"${targets}"; then
			change "register ${INSTANCE_ID} in target group ${tg}" "" \
				elbv2 register-targets --target-group-arn "${tg}" --targets "Id=${INSTANCE_ID}"
		fi
	done

	# 7. Listeners: HTTPS:443 -> port 8088 target group; HTTP:80 -> ACME rule + 301 to HTTPS.
	https_arn=None
	http_arn=None
	if [[ "${alb_arn}" != ALB_ARN ]]; then
		# shellcheck disable=SC2016 # JMESPath backticks in AWS CLI --query, not shell expansion
		https_arn=$(aws elbv2 describe-listeners --load-balancer-arn "${alb_arn}" --query 'Listeners[?Port==`443`].ListenerArn | [0]' --output text)
		# shellcheck disable=SC2016 # JMESPath backticks in AWS CLI --query, not shell expansion
		http_arn=$(aws elbv2 describe-listeners --load-balancer-arn "${alb_arn}" --query 'Listeners[?Port==`80`].ListenerArn | [0]' --output text)
	fi
	if [[ "${https_arn}" = None || -z "${https_arn}" ]]; then
		change "create HTTPS:443 listener on ALB" "HTTPS_ARN" \
			elbv2 create-listener --load-balancer-arn "${alb_arn}" --protocol HTTPS --port 443 \
			--ssl-policy ELBSecurityPolicy-TLS13-1-2-Res-2021-06 \
			--certificates "CertificateArn=${cert_arn}" \
			--default-actions "Type=forward,TargetGroupArn=${tg_arn}" \
			--query 'Listeners[0].ListenerArn' --output text
		https_arn=${made}
	fi
	if [[ "${http_arn}" = None || -z "${http_arn}" ]]; then
		change "create HTTP:80 redirect listener on ALB" "HTTP_ARN" \
			elbv2 create-listener --load-balancer-arn "${alb_arn}" --protocol HTTP --port 80 \
			--default-actions 'Type=redirect,RedirectConfig={Protocol=HTTPS,Port=443,StatusCode=HTTP_301}' \
			--query 'Listeners[0].ListenerArn' --output text
		http_arn=${made}
	fi
	rules_count=0
	if [[ "${http_arn}" != HTTP_ARN ]]; then
		rules_count=$(aws elbv2 describe-rules --listener-arn "${http_arn}" --query 'length(Rules[?!IsDefault])' --output text)
	fi
	if [[ "${rules_count}" = 0 ]]; then
		change "forward /.well-known/acme-challenge/* on HTTP:80 to Caddy" "" \
			elbv2 create-rule --listener-arn "${http_arn}" --priority 1 \
			--conditions 'Field=path-pattern,Values=/.well-known/acme-challenge/*' \
			--actions "Type=forward,TargetGroupArn=${tg_acme_arn}" \
			--query 'Rules[0].RuleArn' --output text
	fi

	# 8. Allow ALB SG to reach EC2 SG on 8088 and 80 (leaves public 80/443 and SSH 22 intact).
	ensure_alb_ingress_on_ec2

	if [[ "${dry_run}" = 1 ]]; then
		printf '== Dry run: no AWS resource was changed. VPC CIDR for trusted proxies: %s\n' "${vpc_cidr}"
		return 0
	fi
	printf '== Next (docs/operations.md, "DDoS protection and AWS WAF")\n'
	say "1. On the host, install /etc/caddy/trusted-proxies.conf with: trusted_proxies static ${vpc_cidr}"
	say "2. On the host, install /etc/caddy/edge-proxy.conf (http://:8088 -> 127.0.0.1:8080) and reload Caddy"
	say "3. On the host, set CT_TRUSTED_PROXIES=${vpc_cidr} in /etc/ct/gateway.env and restart ct-gateway"
	say "4. Verify target health and ISSUED cert: deploy/aws/create-waf.sh${target_name:+ --target ${target_name}} --status"
	say "5. Switch DNS to the ALB: deploy/aws/create-waf.sh${target_name:+ --target ${target_name}} --cutover"
	say "6. Lock origin 80/443 to ALB: deploy/aws/create-waf.sh${target_name:+ --target ${target_name}} --lock-origin"
}

if [[ "${BASH_SOURCE[0]}" = "$0" ]]; then main "$@"; fi

