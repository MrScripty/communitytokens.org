#!/usr/bin/env bash
# Creates the Community Tokens demo infrastructure in AWS ca-central-1, as approved by Sev on 2026-12-10:
# one EC2 t4g.small (Ubuntu 24.04 arm64, 20 GB gp3), an Elastic IP, a security group with 80 and 443 open
# and 22 open only to the operator's current address, Sev's existing SSH public key imported as the key
# pair, and Route 53 A records for communitytokens.org and *.communitytokens.org.
#
# Safe to rerun: each step looks for its resource by name or tag first. Writes the resource ids, none of
# them secret, to deploy/aws/infra.env.
#
# Usage: AWS_PROFILE=communitytokens deploy/aws/create-infra.sh [path-to-ssh-public-key]
set -euo pipefail

REGION=ca-central-1
NAME=ct-gateway
DOMAIN=communitytokens.org
PUBKEY=${1:-${HOME}/.ssh/id_rsa.pub}
HERE=$(cd "$(dirname "${0}")" && pwd)
OUT=${HERE}/infra.env
aws() { command aws --region "${REGION}" "$@"; }

MYIP=$(curl -fsS https://checkip.amazonaws.com | tr -d '[:space:]')
echo "operator address: ${MYIP}"

# Key pair from the existing public key; no private key is created or written.
if ! command aws --region "${REGION}" ec2 describe-key-pairs --key-names "${NAME}" >/dev/null 2>&1; then
  aws ec2 import-key-pair --key-name "${NAME}" --public-key-material "fileb://${PUBKEY}" \
    --tag-specifications "ResourceType=key-pair,Tags=[{Key=Project,Value=communitytokens}]" >/dev/null
fi
echo "key pair: ${NAME}"

VPC=$(aws ec2 describe-vpcs --filters Name=isDefault,Values=true --query 'Vpcs[0].VpcId' --output text)
SG=$(aws ec2 describe-security-groups --filters Name=group-name,Values="${NAME}" Name=vpc-id,Values="${VPC}" \
  --query 'SecurityGroups[0].GroupId' --output text)
if [[ "${SG}" = "None" ]]; then
  SG=$(aws ec2 create-security-group --group-name "${NAME}" --description "Community Tokens gateway" --vpc-id "${VPC}" \
    --tag-specifications "ResourceType=security-group,Tags=[{Key=Project,Value=communitytokens}]" \
    --query GroupId --output text)
  aws ec2 authorize-security-group-ingress --group-id "${SG}" --ip-permissions \
    "IpProtocol=tcp,FromPort=80,ToPort=80,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]" \
    "IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=0.0.0.0/0}],Ipv6Ranges=[{CidrIpv6=::/0}]" \
    "IpProtocol=tcp,FromPort=22,ToPort=22,IpRanges=[{CidrIp=${MYIP}/32,Description=operator}]" >/dev/null
fi
echo "security group: ${SG}"

INSTANCE=$(aws ec2 describe-instances --filters Name=tag:Name,Values="${NAME}" \
  Name=instance-state-name,Values=pending,running,stopping,stopped --query 'Reservations[0].Instances[0].InstanceId' --output text)
if [[ "${INSTANCE}" = "None" ]]; then
  AMI=$(aws ssm get-parameter --name /aws/service/canonical/ubuntu/server/24.04/stable/current/arm64/hvm/ebs-gp3/ami-id \
    --query Parameter.Value --output text)
  INSTANCE=$(aws ec2 run-instances --image-id "${AMI}" --instance-type t4g.small --key-name "${NAME}" \
    --security-group-ids "${SG}" \
    --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=20,VolumeType=gp3,DeleteOnTermination=true}' \
    --metadata-options HttpTokens=required,HttpEndpoint=enabled \
    --tag-specifications "ResourceType=instance,Tags=[{Key=Name,Value=${NAME}},{Key=Project,Value=communitytokens}]" \
      "ResourceType=volume,Tags=[{Key=Name,Value=${NAME}},{Key=Project,Value=communitytokens}]" \
    --query 'Instances[0].InstanceId' --output text)
fi
echo "instance: ${INSTANCE}"
aws ec2 wait instance-running --instance-ids "${INSTANCE}"

ALLOC=$(aws ec2 describe-addresses --filters Name=tag:Name,Values="${NAME}" --query 'Addresses[0].AllocationId' --output text)
if [[ "${ALLOC}" = "None" ]]; then
  ALLOC=$(aws ec2 allocate-address --domain vpc \
    --tag-specifications "ResourceType=elastic-ip,Tags=[{Key=Name,Value=${NAME}},{Key=Project,Value=communitytokens}]" \
    --query AllocationId --output text)
fi
aws ec2 associate-address --allocation-id "${ALLOC}" --instance-id "${INSTANCE}" --allow-reassociation >/dev/null
EIP=$(aws ec2 describe-addresses --allocation-ids "${ALLOC}" --query 'Addresses[0].PublicIp' --output text)
echo "elastic ip: ${EIP}"

ZONE=$(aws route53 list-hosted-zones-by-name --dns-name "${DOMAIN}" --query 'HostedZones[0].Id' --output text | sed 's#/hostedzone/##')
CHANGE=$(cat <<JSON
{"Comment":"Community Tokens gateway","Changes":[
 {"Action":"UPSERT","ResourceRecordSet":{"Name":"${DOMAIN}","Type":"A","TTL":300,"ResourceRecords":[{"Value":"${EIP}"}]}},
 {"Action":"UPSERT","ResourceRecordSet":{"Name":"*.${DOMAIN}","Type":"A","TTL":300,"ResourceRecords":[{"Value":"${EIP}"}]}}]}
JSON
)
aws route53 change-resource-record-sets --hosted-zone-id "${ZONE}" --change-batch "${CHANGE}" --query 'ChangeInfo.Status' --output text
echo "dns: ${DOMAIN} and *.${DOMAIN} -> ${EIP} (zone ${ZONE})"

cat > "${OUT}" <<ENV
REGION=${REGION}
INSTANCE_ID=${INSTANCE}
SECURITY_GROUP_ID=${SG}
ALLOCATION_ID=${ALLOC}
ELASTIC_IP=${EIP}
HOSTED_ZONE_ID=${ZONE}
SSH_USER=ubuntu
ENV
echo "wrote ${OUT}"
