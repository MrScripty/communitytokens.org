#!/bin/bash
# shellcheck disable=SC2310,SC2312 # check compares what a command printed, so a failed read shows as the wrong text
# Tests deploy/ct-alert.sh, which sends the steward's mails to SNS, with curl against a loopback stand-in for
# the metadata address and SNS (fake_sns.py), which checks the request's signature for itself. A stub on PATH
# records curl's arguments and environment.
#
# Each case checks the exit status, what was sent, what became of the file, what the run said, and that the
# credentials and the words of the mail are in no argument, no environment and no output.
#
# Usage: scripts/test/test_alert.sh
# bash 3.2 (macOS) or later; python3 and curl.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-alert-test.XXXXXX")
server_pid=
smtp_pid=
cleanup() {
	if [[ -n "${server_pid}" ]]; then kill "${server_pid}" 2>/dev/null || true; fi
	if [[ -n "${smtp_pid}" ]]; then kill "${smtp_pid}" 2>/dev/null || true; fi
	rm -rf "${work}"
}
trap cleanup EXIT

sns=${work}/sns
bin=${work}/bin
state=${work}/state
config=${work}/alert.env
topic=arn:aws:sns:ca-central-1:111122223333:communitytokens-steward
mkdir -p "${sns}" "${bin}"
real_curl=$(command -v curl)

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	if [[ -f "${work}/out" ]]; then sed 's/^/      /' "${work}/out"; fi
	failed=$((failed + 1))
}
check() { # check NAME WANT GOT
	if [[ "$3" = "$2" ]]; then pass "$1"; else fail "$1: got '$3', want '$2'"; fi
}
says() { # says NAME TEXT
	if grep -Fq -- "$2" "${work}/out"; then pass "$1"; else fail "$1: the output lacks '$2'"; fi
}

printf 'ok\n' >"${sns}/mode"
python3 -I "${root}/scripts/test/fake_sns.py" "${sns}" "${topic}" 2>"${work}/server.err" &
server_pid=$!
disown
for _ in $(seq 100); do
	if [[ -f "${sns}/port" ]]; then break; fi
	sleep 0.1
done
port=$(cat "${sns}/port")

cat >"${bin}/curl" <<SH
#!/bin/bash
{ printf '%s\n' "\$@"; env; } >>"${work}/curl.args"
exec "${real_curl}" "\$@"
SH
chmod 755 "${bin}/curl"

# run.sh sources ct-alert.sh, points it at the stand-in and runs it.
cat >"${work}/run.sh" <<'SH'
#!/bin/bash
source "$1"
CONFIG=$2
STATE=$4
METADATA=http://127.0.0.1:$3
SNS_PROTO='=http'
port=$3
sns_endpoint() { printf 'http://127.0.0.1:%s/\n' "${port}"; }
main
SH

configure() { # configure TOPIC
	printf '# a comment\nALERT_TOPIC=%s\n' "$1" >"${config}"
}
reset() { # reset MODE: an empty folder and no mail sent
	printf '%s\n' "$1" >"${sns}/mode"
	rm -rf "${sns}/mails" "${sns}/posts" "${state}" "${work}/curl.args"
	mkdir -p "${state}/out" "${state}/refused"
	: >"${work}/curl.args"
}
letter() { # letter NAME SUBJECT TEXT
	printf '%s\n\n%s' "$2" "$3" >"${state}/out/$1.mail"
}
run() { # its status goes to rc and its output to ${work}/out
	rc=0
	env PATH="${bin}:${PATH}" bash "${work}/run.sh" "${root}/deploy/ct-alert.sh" "${config}" "${port}" "${state}" >"${work}/out" 2>&1 || rc=$?
}
folder() { (cd "${state}" && find . -type f | sort | tr '\n' ' '); }
clean() { # clean NAME: the credentials and the maker's words leaked nowhere
	local leaks=0 secret
	while read -r secret; do
		if grep -RFq -- "${secret}" "${work}/out" "${work}/curl.args" "${state}"; then leaks=$((leaks + 1)); fi
	done <"${sns}/creds"
	check "$1: the credentials are in no argument, environment, output or file" 0 "${leaks}"
	if grep -Fq -- 'Moon Garden' "${work}/out" "${work}/curl.args"; then fail "$1: the words of a mail leaked"; else pass "$1: the words of a mail are in no argument, environment or output"; fi
}

configure "${topic}"
text=$'A new game waits for you on the Showcase.\n\nLook at it & decide:\nhttps://steward.example.org/e/rev_1?a=b+c%20d\n\n> Title: Moon Garden "\xd0\x9b\xd1\x83\xd0\xbd\xd0\xb0" = 100%\n'

reset ok
letter new-1 'Community Tokens Showcase: a new game waits' "${text}"
printf 'half a mail' >"${state}/out/new-2.new"
run
check "a mail is sent" 0 "${rc}"
check "SNS gets the subject and the text byte for byte" $'Community Tokens Showcase: a new game waits\n\n'"${text}." "$(cat "${sns}/mails/000" 2>/dev/null; printf .)"
check "the file is gone, one that is half written stays, and the time is noted" "./last-sent ./out/new-2.new " "$(folder)"
says "the run says how many it sent" "mails sent: 1"
clean "a mail"

reset ok
for n in 1 2 3; do letter "new-${n}" "Community Tokens Showcase: ${n}" "${text}"; done
run
check "three mails go in one run" "0 3 ./last-sent " "${rc} $(wc -l <"${sns}/posts" | tr -d ' ') $(folder)"
check "with one read of the role" 1 "$(grep -c 'security-credentials/test-role$' "${work}/curl.args")"

for mode in busy slow lost; do
	reset "${mode}"
	letter new-1 'Community Tokens Showcase: 1' "${text}"
	letter new-2 'Community Tokens Showcase: 2' "${text}"
	run
	check "${mode}: the mails stay for the next minute, and the run is no failure" "0 ./out/new-1.mail ./out/new-2.mail " "${rc} $(folder)"
	check "${mode}: one try a minute is enough" 1 "$(wc -l <"${sns}/posts" | tr -d ' ')"
	clean "${mode}"
done
says "a lost connection is named" "curl"
printf 'ok\n' >"${sns}/mode"
run
check "the next minute sends them" "0 ./last-sent " "${rc} $(folder)"

reset refuse
letter new-1 'Community Tokens Showcase: 1' "${text}"
run
check "a mail that AWS refuses for what it is moves aside and fails the run" "1 ./refused/new-1.mail " "${rc} $(folder)"
says "the failure gives AWS's code" "HTTP 400 InvalidParameter"
clean "a refused mail"

# Rights that are missing, a topic that is gone, or an old signature say nothing about the mail: it would be
# lost although the next minutes could send it.
for mode in denied gone throttled expired; do
	reset "${mode}"
	letter new-1 'Community Tokens Showcase: 1' "${text}"
	run
	check "${mode}: the mail stays, and the run fails so that the status shows it" "1 ./out/new-1.mail " "${rc} $(folder)"
	clean "${mode}"
done

reset norole
letter new-1 'Community Tokens Showcase: 1' "${text}"
run
check "a server without a role fails the run and keeps the mail" "1 ./out/new-1.mail " "${rc} $(folder)"
says "the failure names the role" "no instance role"

reset ok
letter long "$(printf 'x%.0s' {1..100})" "${text}"
letter ok-1 'Community Tokens Showcase: 1' "${text}"
run
check "a subject that SNS does not take moves aside, and the others go" "1 ./last-sent ./refused/long.mail " "${rc} $(folder)"

reset ok
letter empty 'Community Tokens Showcase: 1' ''
run
check "a mail without a text moves aside" "1 ./refused/empty.mail " "${rc} $(folder)"

reset ok
configure ''
letter new-1 'Community Tokens Showcase: 1' "${text}"
run
check "without a topic the mail waits, and the run is no failure" "0 ./out/new-1.mail " "${rc} $(folder)"
says "without a topic the run says so" "no topic is configured"
check "without a topic it calls nothing" "" "$(cat "${work}/curl.args")"

for bad in 'arn:aws:sns:ca-central-1:111122223333:x/../y' 'https://evil.example/' "arn:aws:sns:evil.example#:111122223333:x"; do
	configure "${bad}"
	run
	check "the topic ${bad} fails the run and calls nothing" "1 " "${rc} $(cat "${work}/curl.args")"
done

# SMTP transport without Amazon (ADR 0097), against a loopback stand-in (fake_smtp.py).
smtp=${work}/smtp
mkdir -p "${smtp}"
printf 'ok\n' >"${smtp}/mode"
python3 -I "${root}/scripts/test/fake_smtp.py" "${smtp}" 2>"${work}/smtp.err" &
smtp_pid=$!
disown
for _ in $(seq 100); do
	if [[ -f "${smtp}/port" ]]; then break; fi
	sleep 0.1
done
smtp_port=$(cat "${smtp}/port")

cat >"${work}/run-smtp.sh" <<'SH'
#!/bin/bash
source "$1"
CONFIG=$2
STATE=$3
SMTP_PROTO='=smtp'
SMTP_TLS_FLAGS=()
main
SH
smtp_reset() {
	printf '%s\n' "$1" >"${smtp}/mode"
	rm -rf "${smtp}/mails" "${smtp}/posts" "${state}" "${work}/curl.args"
	mkdir -p "${state}/out" "${state}/refused"
	: >"${work}/curl.args"
}
smtp_run() {
	rc=0
	env PATH="${bin}:${PATH}" bash "${work}/run-smtp.sh" "${root}/deploy/ct-alert.sh" "${config}" "${state}" >"${work}/out" 2>&1 || rc=$?
}
smtp_clean() {
	local leaks=0 secret
	while read -r secret; do
		if grep -RFq -- "${secret}" "${work}/out" "${work}/curl.args" "${state}"; then leaks=$((leaks + 1)); fi
	done <"${smtp}/creds"
	check "$1: SMTP credentials and steward email leak nowhere" 0 "${leaks}"
	if grep -Fq -- 'Moon Garden' "${work}/out" "${work}/curl.args"; then
		fail "$1: the words of a mail leaked"
	else
		pass "$1: the words of a mail are in no argument, environment or output"
	fi
}

cat >"${config}" <<ENV
ALERT_SMTP_URL=smtp://127.0.0.1:${smtp_port}
ALERT_CREDENTIALS_FILE=${smtp}/smtp.credentials
ENV

smtp_reset ok
letter new-1 'Community Tokens Showcase: a new game waits' "${text}"
smtp_run
check "SMTP sends a mail without Amazon" 0 "${rc}"
check "SMTP removes the sent file and notes last-sent" "./last-sent " "$(folder)"
if grep -Fq "Subject: Community Tokens Showcase: a new game waits" "${smtp}/mails/000" &&
	grep -Fq 'Moon Garden' "${smtp}/mails/000"; then
	pass "SMTP delivers subject and UTF-8 body"
else
	fail "SMTP delivers subject and UTF-8 body"
fi
smtp_clean "SMTP ok"

for mode in busy lost; do
	smtp_reset "${mode}"
	letter new-1 'Community Tokens Showcase: 1' "${text}"
	smtp_run
	check "SMTP ${mode}: mail stays for next minute, no unit failure" "0 ./out/new-1.mail " "${rc} $(folder)"
	smtp_clean "SMTP ${mode}"
done

smtp_reset auth
letter new-1 'Community Tokens Showcase: 1' "${text}"
smtp_run
check "SMTP auth failure keeps the mail and fails the run" "1 ./out/new-1.mail " "${rc} $(folder)"
smtp_clean "SMTP auth"

smtp_reset refuse
letter new-1 'Community Tokens Showcase: 1' "${text}"
smtp_run
check "SMTP 550 moves the mail to refused and fails the run" "1 ./refused/new-1.mail " "${rc} $(folder)"
smtp_clean "SMTP refuse"

# Loose permissions on SMTP credentials file are refused before calling curl.
smtp_reset ok
letter new-1 'Community Tokens Showcase: 1' "${text}"
cp "${smtp}/smtp.credentials" "${work}/loose-smtp.credentials"
chmod 0644 "${work}/loose-smtp.credentials"
cat >"${config}" <<ENV
ALERT_SMTP_URL=smtp://127.0.0.1:${smtp_port}
ALERT_CREDENTIALS_FILE=${work}/loose-smtp.credentials
ENV
smtp_run
check "a world-readable SMTP credentials file is refused" "1 " "${rc} $(cat "${work}/curl.args")"

# Both ALERT_TOPIC and ALERT_SMTP_URL set at once is refused.
cat >"${config}" <<ENV
ALERT_TOPIC=${topic}
ALERT_SMTP_URL=smtps://mail.example.org:465
ALERT_CREDENTIALS_FILE=${smtp}/smtp.credentials
ENV
smtp_run
check "configuring both SNS and SMTP is refused" "1 " "${rc} $(cat "${work}/curl.args")"

# Production mode refuses IP addresses in ALERT_SMTP_URL.
for bad_smtp in "smtps://192.0.2.10:465" "http://mail.example.org:587" "smtps://mail.example.org/path"; do
	cat >"${config}" <<ENV
ALERT_SMTP_URL=${bad_smtp}
ALERT_CREDENTIALS_FILE=${smtp}/smtp.credentials
ENV
	rc=0
	(
		# shellcheck source=deploy/ct-alert.sh
		source "${root}/deploy/ct-alert.sh"
		CONFIG=${config}
		load_config
	) >"${work}/out" 2>&1 || rc=$?
	check "bad ALERT_SMTP_URL ${bad_smtp} is refused" 1 "${rc}"
done

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
