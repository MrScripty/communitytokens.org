#!/bin/bash
# shellcheck disable=SC2310,SC2312 # check compares what a command printed, so a failed read shows as the wrong text
# Tests deploy/aws/create-alerts.sh against a stub aws that keeps its account in a JSON file, so no case
# reaches AWS. The stub knows the calls the script may make and fails on any other, and it writes each call
# that changes something, and the arguments of every call, to logs. The cases: a dry run changes nothing and
# asks nothing, a run makes the topic, the policy and the subscription, a second run asks no more, and
# --check tells the states apart. The script stops before its first change when the server has no role, the
# role holds other policies, the config names another topic, the address is none, or AWS cannot be read. The
# address is in no argument, no output and no file.
#
# Usage: scripts/test/test_create_alerts.sh
# bash 3.2 (macOS) or later; python3.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-create-alerts-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT
mkdir -p "${work}/bin"
config=${work}/alert.env
infra=${work}/infra.env
topic=arn:aws:sns:ca-central-1:111122223333:communitytokens-steward
address=steward+showcase@example.org

cat >"${work}/bin/aws" <<'PY'
#!/usr/bin/env python3
"""Stub aws: one account in STUB_DIR/account.json; changes are logged to STUB_DIR/changes."""
import json, os, pathlib, sys

home = pathlib.Path(os.environ["STUB_DIR"])
fault = os.environ.get("STUB_FAULT", "")
args = sys.argv[1:]
with (home / "args").open("a") as f:
    f.write(" ".join(args) + "\n")
assert args[:2] == ["--region", "ca-central-1"], args
call, rest = " ".join(args[2:4]), args[4:]
opts, i = {}, 0
while i < len(rest):
    assert rest[i].startswith("--"), rest
    values = []
    while i + 1 < len(rest) and not rest[i + 1].startswith("--"):
        values.append(rest[i + 1])
        i += 1
    opts[rest[i - len(values)][2:]] = " ".join(values)
    i += 1
path = home / "account.json"
acct = json.loads(path.read_text())


def stop(message):
    print(f"\nAn error occurred {message}", file=sys.stderr)
    sys.exit(254)


def changed():
    with (home / "changes").open("a") as f:
        f.write(call + "\n")
    path.write_text(json.dumps(acct))


def typed(name):
    """The value of an option that the script hands over on standard input."""
    assert opts[name] == "file:///dev/stdin", opts
    return sys.stdin.read()


if opts.get("cli-input-json") == "file:///dev/stdin":  # AWS CLI v2 opens that file twice, and finds a pipe empty then
    print("Error parsing parameter 'cli-input-json': Invalid JSON received.", file=sys.stderr)
    sys.exit(252)
if fault == "offline":
    print("Could not connect to the endpoint URL", file=sys.stderr)
    sys.exit(255)
if fault == call:
    stop("(ServiceUnavailable) when calling " + call)
if call == "sts get-caller-identity":
    print("111122223333")
elif call == "ec2 describe-iam-instance-profile-associations":
    assert "Values=i-0123" in opts["filters"]
    print("arn:aws:iam::111122223333:instance-profile/" + acct["profile"] if acct["profile"] else "None")
elif call == "iam get-instance-profile":
    print(acct["profiles"][opts["instance-profile-name"]])
elif call == "iam list-attached-role-policies":
    print("\t".join(acct["attached"]))
elif call == "iam list-role-policies":
    assert opts["role-name"] == "the-role"
    print("\t".join(acct["inline"]) or "None")
elif call == "iam put-role-policy":
    assert opts["role-name"] == "the-role"
    acct["inline"][opts["policy-name"]] = opts["policy-document"]
    changed()
elif call == "sns get-topic-attributes":
    if opts["topic-arn"] not in acct["topics"]:
        stop("(NotFound) when calling the GetTopicAttributes operation: Topic does not exist")
    print(opts["topic-arn"])
elif call == "sns create-topic":
    acct["topics"]["arn:aws:sns:ca-central-1:111122223333:" + opts["name"]] = []
    changed()
elif call == "sns list-subscriptions-by-topic":
    assert "Endpoint" not in opts["query"], "the script reads the address back"
    for s in acct["topics"][opts["topic-arn"]]:
        print(s["Protocol"] + "\t" + s["Arn"])
elif call == "sns get-subscription-attributes":
    s = next(s for t in acct["topics"].values() for s in t if s["Arn"] == opts["subscription-arn"])
    print(s["Signed"])
elif call == "sns confirm-subscription":
    if typed("token") != "confirmme":
        stop("(InvalidParameter) when calling the ConfirmSubscription operation: Invalid token")
    assert opts["authenticate-on-unsubscribe"] == "true", opts
    s = acct["topics"][opts["topic-arn"]][0]
    s["Arn"], s["Signed"] = opts["topic-arn"] + ":0123", "true"
    changed()
    print(json.dumps({"SubscriptionArn": s["Arn"]}))
elif call == "sns subscribe":
    acct["topics"][opts["topic-arn"]].append({"Protocol": opts["protocol"], "Arn": "PendingConfirmation", "Endpoint": typed("notification-endpoint")})
    changed()
    print(json.dumps({"SubscriptionArn": "pending confirmation"}))
else:
    print(f"stub aws: unexpected call: {args}", file=sys.stderr)
    sys.exit(2)
PY
chmod 755 "${work}/bin/aws"

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	sed 's/^/      /' "${work}/out"
	failed=$((failed + 1))
}
check() { # check NAME WANT GOT
	if [[ "$3" = "$2" ]]; then pass "$1"; else fail "$1: got '$3', want '$2'"; fi
}
says() { # says NAME TEXT
	if grep -Fq -- "$2" "${work}/out"; then pass "$1"; else fail "$1: the output lacks '$2'"; fi
}
fresh() { # fresh: the hub's account as create-backup.sh left it, and a config without a topic
	rm -f "${work}/args"
	: >"${work}/changes"
	: >"${work}/args"
	printf '{"profile":"the-profile","profiles":{"the-profile":"the-role"},"attached":[],"inline":{"put-backups":"{}"},"topics":{}}' >"${work}/account.json"
	printf '# keep this line\nALERT_TOPIC=\n' >"${config}"
	printf 'REGION=ca-central-1\nINSTANCE_ID=i-0123\nELASTIC_IP=192.0.2.1\n' >"${infra}"
}
run() { # run FAULT TYPED [ARG...]
	local fault=$1 typed=$2
	shift 2
	rc=0
	printf '%s' "${typed}" | env PATH="${work}/bin:${PATH}" STUB_DIR="${work}" STUB_FAULT="${fault}" \
		"${root}/deploy/aws/create-alerts.sh" --config "${config}" --infra "${infra}" "$@" >"${work}/out" 2>&1 || rc=$?
}
changes() { tr '\n' ';' <"${work}/changes"; }
account() { # account EXPRESSION: a Python expression over the stub's account a
	python3 -I -c 'import json, sys; a = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "${work}/account.json" "$1" 2>&1
}
edit() { # edit STATEMENT: change the stub's account a
	python3 -I -c 'import json, sys; a = json.load(open(sys.argv[1])); exec(sys.argv[2]); json.dump(a, open(sys.argv[1], "w"))' "${work}/account.json" "$1"
}
hidden() { # hidden NAME: the address stands nowhere but at AWS
	if grep -RFq -e "example.org" -e "confirmme" "${work}/out" "${work}/args" "${config}" "${work}/changes"; then fail "$1: the address leaked"; else
		pass "$1: the address is in no argument, output or file"
	fi
}

fresh
before=$(cat "${config}")
run '' '' --dry-run
check "a dry run succeeds, asks nothing and changes nothing" "0  ${before}" "${rc} $(changes) $(cat "${config}")"
for text in "create-topic" "put-role-policy" "sns:Publish" "would ask for the steward's address" "ALERT_TOPIC=${topic}"; do
	says "a dry run prints ${text}" "${text}"
done
run '' '' --check
check "--check fails while all of it is missing, and changes nothing" "1 " "${rc} $(changes)"
says "it says what is missing" "there is no topic"

run '' "${address}"$'\n'
check "a run succeeds" 0 "${rc}"
check "it makes each part once" "sns create-topic;iam put-role-policy;sns subscribe;" "$(changes)"
check "the subscription is the address by email" "[('email', '${address}')]" "$(account '[(s["Protocol"], s["Endpoint"]) for s in a["topics"]["'"${topic}"'"]]')"
check "the role may post to this topic and do no more" "[('Allow', 'sns:Publish', '${topic}')]" \
	"$(account '[(s["Effect"], s["Action"], s["Resource"]) for s in json.loads(a["inline"]["send-alerts"])["Statement"]]')"
check "the policy for backups stays" "['put-backups', 'send-alerts']" "$(account 'sorted(a["inline"])')"
check "the config names the topic and keeps its other line" $'# keep this line\nALERT_TOPIC='"${topic}" "$(cat "${config}")"
says "it says what to do with the mail from AWS" "copy the address of its Confirm subscription link, and do not press it"
hidden "a run"

: >"${work}/changes"
run '' ''
check "a second run asks for no address, and sets the policy alone" "0 iam put-role-policy;" "${rc} $(changes)"
says "it says that the subscription waits" "the subscription waits"
run '' '' --check
check "--check fails while nobody has confirmed" 1 "${rc}"

# Each mail from SNS has a link that ends the subscription for whoever presses it, a mail scanner too, unless
# the topic's owner confirmed it with a signature.
page=https://sns.ca-central-1.amazonaws.com/confirmation.html
token=confirmme
for typed in '' 'https://evil.example/?Token=abc' "${page}?TopicArn=arn:aws:sns:ca-central-1:999999999999:other&Token=${token}" "${page}?TopicArn=${topic}&Token=a\"b"; do
	run '' "${typed}"$'\n' --confirm
	check "a link that is another confirms nothing: '${typed}'" "1 PendingConfirmation" "${rc} $(account 'a["topics"]["'"${topic}"'"][0]["Arn"]')"
done
run '' "${page}?TopicArn=${topic}&Token=${token}&Endpoint=${address}"$'\n' --confirm --dry-run
check "--confirm and --dry-run together are refused" 1 "${rc}"
run '' "${page}?TopicArn=${topic}&Token=${token}&Endpoint=${address}"$'\n' --confirm
check "the link from the mail confirms it with a signature" "0 true" "${rc} $(account 'a["topics"]["'"${topic}"'"][0]["Signed"]')"
hidden "the confirmation"
run '' '' --confirm
check "a second --confirm asks for nothing" 0 "${rc}"
edit 'a["topics"]["'"${topic}"'"][0]["Signed"] = "false"'
run '' '' --check
check "--check fails when the link was pressed instead" 1 "${rc}"
says "it says what that means" "whoever holds a mail can end it"
edit 'a["topics"]["'"${topic}"'"][0]["Signed"] = "true"'
run '' '' --check
check "--check succeeds once it is confirmed" 0 "${rc}"
says "it says so" "the subscription is confirmed, and the link in a mail cannot end it"
hidden "the later runs"

for typed in '' 'nobody' 'a b@example.org' 'x@example.org","Protocol":"sms' "a@b"; do
	fresh
	run '' "${typed}"$'\n'
	check "the address '${typed}' stops the run before a change" "1 " "${rc} $(changes)"
done

fresh
edit 'a["profile"] = ""'
run '' "${address}"$'\n'
check "a server without a role stops the run before a change" "1 " "${rc} $(changes)"
says "it names the script that makes one" "create-backup.sh"
fresh
edit 'a["inline"]["other"] = "{}"'
run '' "${address}"$'\n'
check "a role with another policy stops the run before a change" "1 " "${rc} $(changes)"
says "it names the policy" "other"
fresh
edit 'a["attached"].append("AdministratorAccess")'
run '' "${address}"$'\n'
check "a role with an attached policy stops the run before a change" "1 " "${rc} $(changes)"
fresh
printf 'ALERT_TOPIC=arn:aws:sns:ca-central-1:999999999999:other\n' >"${config}"
run '' "${address}"$'\n'
check "a config with another topic stops the run before a change" "1 " "${rc} $(changes)"
fresh
run offline "${address}"$'\n'
check "an AWS that cannot be read stops the run before a change" "1 " "${rc} $(changes)"
fresh
run 'sns subscribe' "${address}"$'\n'
check "a run that fails at the subscription names no topic in the config" "1 ALERT_TOPIC=" "${rc} $(grep '^ALERT_TOPIC' "${config}")"
hidden "a failed subscription"
run '' "${address}"$'\n'
check "the next run finishes it" "0 ALERT_TOPIC=${topic}" "${rc} $(grep '^ALERT_TOPIC' "${config}")"
fresh
run '' '' --dry-run --check
check "--dry-run and --check together are refused" "1 " "${rc} $(changes)"

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
