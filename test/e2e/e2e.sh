#!/bin/bash
# Live end to end against https://communitytokens.org, with nothing simulated: makes an invite over
# SSH, enrolls the hidden test box test-e2e from this computer with qwen2.5:0.5b (Confirm through
# the API with the browser secret), waits for it to come online, gets a consumer key, streams a
# completion with curl, calls it non-streamed through the OpenAI Python SDK, checks the card and
# the ledger rows (include_test), stops the agent, waits for offline and releases the name. It ends
# with "E2E PASS". On any failure it still stops the agent, releases the name and disables the keys
# it made, then exits non-zero.
#
# Usage: test/e2e/e2e.sh
#
# Needs: SSH to the gateway as deploy/admin.sh uses it; Ollama on 127.0.0.1:11434 with
# qwen2.5:0.5b; curl, jq, perl, shasum, and python3 with the openai package. The agent is the one
# the site serves, checked against the site's SHA256SUMS as install.sh does; CT_AGENT names another
# ct-agent binary to use instead, such as a local build.
#
# Each run counts two keys against this address's limit (5 an hour unless `deploy/admin.sh
# key-rate N` raises it): the consumer key, and the owner key once release-name has freed the name.
# A third run within the hour fails at "getting a consumer key" with 429.
#
# Secrets (invite, enrollment code, browser and redeem secrets, confirmation code, owner key,
# consumer key, box token) stay in shell variables or in a mode-0700 temporary folder deleted on
# exit; this script prints at most their first 8 characters, and of a key only the label the public
# ledger shows (characters 5 to 10). Headers and bodies that carry them
# reach curl on its standard input or from that folder, never in its arguments. The agent runs
# with its own --config in that folder and a temporary HOME, so ~/.communitytokens is untouched.
# Test boxes are hidden from the cards, the totals and the dashboard's console.
# bash 3.2 (macOS) or later.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "${here}/../.." && pwd)
site=https://communitytokens.org
domain=communitytokens.org
box=test-e2e
model=qwen2.5:0.5b
box_url="https://${box}.${domain}"

step="setup"
tmp=""
agent=""
enroll_pid=""
run_pid=""
started=0
released=0
key_id=""
owner_label=""

now_ms() { perl -MTime::HiRes=time -e 'printf("%d\n", time() * 1000)'; }

say() {
	local t
	t=$(date +%H:%M:%S)
	printf '%s %s\n' "${t}" "$*"
}

fail() {
	printf 'e2e: %s\n' "$*" >&2
	exit 1
}

# fail_body fails with MESSAGE and the first 600 bytes of FILE, the answer that failed.
fail_body() {
	printf 'e2e: %s\n' "$2" >&2
	head -c 600 "$1" >&2
	printf '\n' >&2
	exit 1
}

# secs prints MS milliseconds as seconds with two decimals.
secs() { printf '%d.%02d s' "$(($1 / 1000))" "$((($1 % 1000) / 10))"; }

# admin runs `ct-gateway admin ARG...` on the gateway over SSH.
admin() { "${repo}/deploy/admin.sh" "$@"; }

# show_log prints an agent's log with PREFIX before each line and its confirmation code hidden.
show_log() { sed -e 's/^\(Confirmation code: \).*/\1(hidden)/' -e "s/^/  $2: /" "$1"; }

# request METHOD URL OUT BODY [HEADER...] calls URL, writes the answer's body to OUT and prints
# its HTTP status. Headers and the body file (BODY, or "" for none) reach curl through its
# configuration on standard input, so no secret is in its arguments.
request() {
	local method=$1 url=$2 out=$3 body=$4
	shift 4
	local cfg="" h
	for h in "$@"; do
		cfg="${cfg}header = \"${h}\""$'\n'
	done
	if [[ -n "${body}" ]]; then
		cfg="${cfg}header = \"Content-Type: application/json\""$'\n'"data-binary = \"@${body}\""$'\n'
	fi
	printf '%s' "${cfg}" | curl --silent --show-error --max-time 120 --proto '=https' --tlsv1.2 \
		--config - --request "${method}" --output "${out}" --write-out '%{http_code}' "${url}"
}

# card_status prints the status /api/boxes/test-e2e reports ("online", "offline"), or the HTTP
# status when there is no card.
card_status() {
	local code
	code=$(request GET "${site}/api/boxes/${box}" "${tmp}/card.json" "")
	if [[ "${code}" != 200 ]]; then
		printf '%s\n' "${code}"
		return 0
	fi
	jq -r '.status' "${tmp}/card.json"
}

# stop_pid stops a background process with SIGINT, as Ctrl-C does, and kills it after 10 s.
stop_pid() {
	local pid=$1 n=0
	kill -INT "${pid}" 2>/dev/null || return 0
	while kill -0 "${pid}" 2>/dev/null && ((n < 100)); do
		sleep 0.1
		n=$((n + 1))
	done
	kill -KILL "${pid}" 2>/dev/null || true
}

cleanup() {
	local rc=$?
	set +e
	trap - EXIT INT TERM
	if [[ -n "${run_pid}" ]] && kill -0 "${run_pid}" 2>/dev/null; then
		say "cleanup: stopping ct-agent run"
		stop_pid "${run_pid}"
	fi
	if [[ -n "${enroll_pid}" ]] && kill -0 "${enroll_pid}" 2>/dev/null; then
		say "cleanup: stopping ct-agent enroll"
		stop_pid "${enroll_pid}"
	fi
	if [[ "${started}" == 1 && "${released}" != 1 ]]; then
		local code
		code=$(curl --silent --max-time 20 --output /dev/null --write-out '%{http_code}' "${site}/api/boxes/${box}")
		if [[ "${code}" == 200 ]]; then
			say "cleanup: releasing ${box}"
			admin release-name "${box}"
		fi
	fi
	if [[ -n "${key_id}" ]]; then
		say "cleanup: disabling the consumer key"
		admin disable-key "${key_id}"
	fi
	if [[ -n "${owner_label}" ]]; then
		say "cleanup: disabling the owner key"
		admin disable-key "${owner_label}"
	fi
	if [[ -n "${tmp}" ]]; then
		rm -rf "${tmp}"
	fi
	if ((rc != 0)); then
		printf 'E2E FAIL at: %s\n' "${step}" >&2
	fi
	exit "${rc}"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/ct-e2e.XXXXXX")
chmod 0700 "${tmp}"
mkdir "${tmp}/home"
config="${tmp}/config.json"
say "temporary folder (mode 0700, deleted on exit): ${tmp}"

step="checking what this test needs"
for cmd in curl jq perl shasum python3; do
	command -v "${cmd}" >/dev/null || fail "${cmd} is not installed"
done
python3 -c 'import openai' 2>/dev/null || fail "python3 lacks the openai package: pip install openai"
code=$(curl --silent --max-time 5 --output "${tmp}/tags.json" --write-out '%{http_code}' http://127.0.0.1:11434/api/tags) ||
	fail "Ollama does not answer on 127.0.0.1:11434"
[[ "${code}" == 200 ]] || fail "Ollama's /api/tags answered ${code}"
jq -e --arg m "${model}" 'any(.models[]; .name == $m)' "${tmp}/tags.json" >/dev/null ||
	fail "Ollama lacks ${model}: ollama pull ${model}"
say "Ollama has ${model}"

step="getting ct-agent"
if [[ -n "${CT_AGENT:-}" ]]; then
	agent=${CT_AGENT}
	[[ -x "${agent}" ]] || fail "CT_AGENT=${agent} is not an executable file"
else
	system=$(uname -s)
	machine=$(uname -m)
	case ${system} in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "ct-agent runs on macOS and Linux" ;;
	esac
	case ${machine} in
	arm64 | aarch64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "ct-agent runs on arm64 and x86_64" ;;
	esac
	file="ct-agent-${os}-${arch}"
	curl --fail --silent --show-error --proto '=https' --tlsv1.2 --output "${tmp}/SHA256SUMS" "${site}/dl/SHA256SUMS"
	curl --fail --silent --show-error --proto '=https' --tlsv1.2 --output "${tmp}/${file}" "${site}/dl/${file}"
	want=$(awk -v f="${file}" '$2 == f { print $1 }' "${tmp}/SHA256SUMS")
	got=$(shasum -a 256 <"${tmp}/${file}")
	got=${got%% *}
	[[ -n "${want}" && "${got}" == "${want}" ]] || fail "${file} does not match the site's SHA256SUMS"
	chmod 0755 "${tmp}/${file}"
	agent="${tmp}/${file}"
	say "downloaded ${file} from ${site}/dl, checked against SHA256SUMS"
fi
version=$("${agent}" version)
say "agent: ${version}"

step="checking that ${box} is free"
status=$(card_status)
if [[ "${status}" != 404 ]]; then
	say "${box} is left from an earlier run (${status}); releasing it"
	admin release-name "${box}"
fi

step="making an invite over SSH"
invite=$(admin invite "e2e.sh ${box}")
[[ "${invite}" =~ ^cti_[a-z2-7]+$ ]] || fail "the invite has an unexpected form"
say "invite ${invite:0:8}..."

step="starting enrollment (the browser's call)"
printf '{"invite":"%s","box":"%s","display_name":"End to end test"}' "${invite}" "${box}" >"${tmp}/body.json"
code=$(request POST "${site}/api/enroll/start" "${tmp}/start.json" "${tmp}/body.json")
[[ "${code}" == 200 ]] || fail_body "${tmp}/start.json" "start answered ${code}"
started=1
enroll_code=$(jq -r '.code' "${tmp}/start.json")
browser_secret=$(jq -r '.browser_secret' "${tmp}/start.json")
command=$(jq -r '.command' "${tmp}/start.json")
[[ "${enroll_code}" =~ ^[a-z2-7]+$ ]] || fail "the enrollment code has an unexpected form"
[[ "${browser_secret}" =~ ^cts_[a-z2-7]+$ ]] || fail "the browser secret has an unexpected form"
[[ "${command}" == "curl -fsSL ${site}/install.sh | sh -s -- ${enroll_code}" ]] || fail "the install command has an unexpected form"
say "enrollment code ${enroll_code:0:8}..., browser secret ${browser_secret:0:8}..."
say "command: curl -fsSL ${site}/install.sh | sh -s -- ${enroll_code:0:8}..."

step="ct-agent enroll (redeem)"
t_enroll=$(now_ms)
HOME="${tmp}/home" "${agent}" enroll "${enroll_code}" --server "${site}" --model "${model}" --config "${config}" \
	</dev/null >"${tmp}/enroll.log" 2>&1 &
enroll_pid=$!
confirm=""
n=0
while [[ -z "${confirm}" ]]; do
	confirm=$(sed -n 's/^Confirmation code: \([0-9A-Z]\{3\}-[0-9A-Z]\{3\}\)$/\1/p' "${tmp}/enroll.log")
	if [[ -n "${confirm}" ]]; then
		break
	fi
	if ! kill -0 "${enroll_pid}" 2>/dev/null; then
		show_log "${tmp}/enroll.log" enroll >&2
		fail "ct-agent enroll ended before printing a confirmation code"
	fi
	((n < 600)) || fail "no confirmation code within 60 s"
	sleep 0.1
	n=$((n + 1))
done
t_redeemed=$(now_ms)
show_log "${tmp}/enroll.log" enroll
took=$(secs $((t_redeemed - t_enroll)))
say "ct-agent redeemed the code and printed a confirmation code ${took} after it started"

step="status poll with the browser secret"
code=$(request GET "${site}/api/enroll/status" "${tmp}/status.json" "" \
	"X-Enroll-Code: ${enroll_code}" "X-Browser-Secret: ${browser_secret}")
[[ "${code}" == 200 ]] || fail_body "${tmp}/status.json" "status answered ${code}"
jq -e --arg m "${model}" '.state == "redeemed" and .machine.models[0].name == $m and (.machine.hostname | length > 0)' \
	"${tmp}/status.json" >/dev/null || fail_body "${tmp}/status.json" "status lacks the redeemed machine"
info=$(jq -c '{state, box, hostname: .machine.hostname, chip: .machine.hardware.chip, models: [.machine.models[].name]}' "${tmp}/status.json")
say "status: ${info}"
code=$(request GET "${site}/api/enroll/status" "${tmp}/status.json" "" "X-Enroll-Code: ${enroll_code}")
[[ "${code}" == 403 ]] || fail "status without the browser secret answered ${code}; expected 403"
say "status without the browser secret: 403"

step="Confirm with the browser secret and the confirmation code"
printf '{"code":"%s","confirm_code":"%s"}' "${enroll_code}" "${confirm}" >"${tmp}/body.json"
code=$(request POST "${site}/api/enroll/confirm" "${tmp}/confirm.json" "${tmp}/body.json" "X-Browser-Secret: ${browser_secret}")
[[ "${code}" == 200 ]] || fail_body "${tmp}/confirm.json" "confirm answered ${code}"
t_confirmed=$(now_ms)
owner_key=$(jq -r '.owner_key // empty' "${tmp}/confirm.json")
[[ "${owner_key}" =~ ^ctk_[a-z2-7]+$ ]] || fail "Confirm's answer lacks an owner key"
owner_label=${owner_key:4:6}
address=$(jq -r '.address' "${tmp}/confirm.json")
[[ "${address}" == "${box_url}" ]] || fail "Confirm's address is ${address}; expected ${box_url}"
say "confirmed: owner key issued (ledger label ${owner_label}), address ${address}"

step="ct-agent enroll collects the box token"
if ! wait "${enroll_pid}"; then
	show_log "${tmp}/enroll.log" enroll >&2
	enroll_pid=""
	fail "ct-agent enroll failed after Confirm"
fi
enroll_pid=""
t_token=$(now_ms)
sed -n '/^Enrolled /,$s/^/  enroll: /p' "${tmp}/enroll.log"
mode=$(stat -f '%Lp' "${config}" 2>/dev/null || stat -c '%a' "${config}")
[[ "${mode}" == 600 ]] || fail "${config} has mode ${mode}; expected 600"
jq -e --arg b "${box}" --arg m "${model}" '.box == $b and .models == [$m] and (.token | startswith("ctt_"))' "${config}" >/dev/null ||
	fail "the saved configuration lacks the box, model or token"
took=$(secs $((t_token - t_confirmed)))
say "token collected ${took} after Confirm; config mode 600"

step="ct-agent run, waiting for online"
t_run=$(now_ms)
HOME="${tmp}/home" "${agent}" run --config "${config}" </dev/null >"${tmp}/run.log" 2>&1 &
run_pid=$!
n=0
while true; do
	status=$(card_status)
	if [[ "${status}" == online ]]; then
		break
	fi
	if ! kill -0 "${run_pid}" 2>/dev/null; then
		show_log "${tmp}/run.log" run >&2
		fail "ct-agent run ended"
	fi
	((n < 120)) || fail "${box} not online within 60 s (card status ${status})"
	sleep 0.5
	n=$((n + 1))
done
t_online=$(now_ms)
show_log "${tmp}/run.log" run
took=$(secs $((t_online - t_run)))
took_all=$(secs $((t_online - t_enroll)))
say "online ${took} after ct-agent run started; ${took_all} after ct-agent enroll started"

step="the card"
jq -e --arg m "${model}" '.status == "online" and .test == true and .models[0].name == $m' "${tmp}/card.json" >/dev/null ||
	fail_body "${tmp}/card.json" "the card is not as expected"
info=$(jq -c '{name, display_name, status, test, api_base, chip: .hardware.chip, memory_gb: .hardware.memory_gb, engine: .engine,
	models: [.models[] | {name, parameters, quantization, context_length, context_label}]}' "${tmp}/card.json")
say "card: ${info}"
code=$(request GET "${site}/api/boxes" "${tmp}/boxes.json" "")
[[ "${code}" == 200 ]] || fail "/api/boxes answered ${code}"
jq -e --arg b "${box}" 'all(.[]; .name != $b)' "${tmp}/boxes.json" >/dev/null || fail "/api/boxes lists ${box} without include_test"
code=$(request GET "${site}/api/boxes?include_test=1" "${tmp}/boxes.json" "")
[[ "${code}" == 200 ]] || fail "/api/boxes?include_test=1 answered ${code}"
jq -e --arg b "${box}" 'any(.[]; .name == $b)' "${tmp}/boxes.json" >/dev/null || fail "/api/boxes?include_test=1 lacks ${box}"
say "/api/boxes hides ${box}; /api/boxes?include_test=1 lists it"

step="getting a consumer key"
printf '{"accept":true,"label":"e2e.sh"}' >"${tmp}/body.json"
code=$(request POST "${site}/api/keys" "${tmp}/key.json" "${tmp}/body.json")
[[ "${code}" == 200 ]] || fail_body "${tmp}/key.json" "/api/keys answered ${code}"
key=$(jq -r '.key' "${tmp}/key.json")
key_id=$(jq -r '.key_id' "${tmp}/key.json")
label=$(jq -r '.label' "${tmp}/key.json")
[[ "${key}" =~ ^ctk_[a-z2-7]+$ && "${label}" == "${key:4:6}" ]] || fail "the key has an unexpected form"
say "key issued (ledger label ${label}, id ${key_id})"

step="GET /v1/models on ${box_url}"
t0=$(now_ms)
code=$(request GET "${box_url}/v1/models" "${tmp}/models.json" "" "Authorization: Bearer ${key}")
t1=$(now_ms)
[[ "${code}" == 200 ]] || fail_body "${tmp}/models.json" "/v1/models answered ${code}"
jq -e --arg m "${model}" '[.data[].id] == [$m]' "${tmp}/models.json" >/dev/null || fail_body "${tmp}/models.json" "/v1/models lists other models"
info=$(jq -c '[.data[].id]' "${tmp}/models.json")
took=$(secs $((t1 - t0)))
say "/v1/models: ${info} in ${took} (the first call to a new box name waits for its certificate)"
code=$(request GET "${box_url}/v1/models" "${tmp}/models.json" "")
[[ "${code}" == 401 ]] || fail "/v1/models without a key answered ${code}; expected 401"
say "/v1/models without a key: 401"

step="streamed completion with curl"
printf '{"model":"%s","messages":[{"role":"user","content":"Name three colours of a rainbow, comma separated."}],"stream":true,"max_tokens":64}' \
	"${model}" >"${tmp}/chat.json"
: >"${tmp}/stream.txt"
content_re='"content":"[^"]'
t_stream=$(now_ms)
printf 'header = "Authorization: Bearer %s"\nheader = "Content-Type: application/json"\n' "${key}" |
	curl --silent --show-error --no-buffer --fail-with-body --max-time 120 --proto '=https' --tlsv1.2 --config - \
		--data-binary "@${tmp}/chat.json" "${box_url}/v1/chat/completions" |
	while IFS= read -r line; do
		if [[ ! -s "${tmp}/first" && "${line}" =~ ${content_re} ]]; then
			now_ms >"${tmp}/first"
		fi
		printf '%s\n' "${line}" >>"${tmp}/stream.txt"
	done
t1=$(now_ms)
[[ -s "${tmp}/first" ]] || fail_body "${tmp}/stream.txt" "the stream carried no content"
t_first=$(<"${tmp}/first")
last=$(grep '^data: ' "${tmp}/stream.txt" | tail -n 1)
[[ "${last}" == "data: [DONE]" ]] || fail "the stream does not end with data: [DONE]"
sed -n 's/^data: //p' "${tmp}/stream.txt" | grep -v '^\[DONE\]$' >"${tmp}/chunks.jsonl"
answer=$(jq -j '.choices[0].delta.content? // empty' "${tmp}/chunks.jsonl")
usage=$(jq -c 'select(.usage != null) | .usage' "${tmp}/chunks.jsonl")
chunks=$(grep -c . "${tmp}/chunks.jsonl")
[[ -n "${answer}" ]] || fail "the streamed answer is empty"
[[ -n "${usage}" ]] || fail "the stream carried no usage report"
took_first=$(secs $((t_first - t_stream)))
took=$(secs $((t1 - t_stream)))
say "streamed answer: ${answer}"
say "stream: ${chunks} chunks, usage ${usage}, first token ${took_first}, whole answer ${took}"

step="non-streamed completion with the OpenAI Python SDK"
sdk=$(CT_KEY="${key}" python3 "${here}/openai_check.py" "${box_url}/v1" "${model}")
say "OpenAI SDK: ${sdk}"

step="ledger rows (include_test)"
n=0
while true; do
	code=$(request GET "${site}/api/ledger?include_test=1&limit=50" "${tmp}/ledger.json" "")
	[[ "${code}" == 200 ]] || fail "/api/ledger answered ${code}"
	rows=$(jq --arg b "${box}" --arg k "${label}" '[.rows[] | select(.box == $b and .key == $k and .status == 200)] | length' "${tmp}/ledger.json")
	if ((rows >= 2)); then
		break
	fi
	((n < 20)) || fail "the ledger shows ${rows} rows for key ${label} on ${box}; expected 2"
	sleep 0.5
	n=$((n + 1))
done
# The rows' token counts are the ones the two clients read in the engine's usage reports. Only the
# streamed call has a first token, so only its row has a time to first token.
stream_counts=$(printf '%s' "${usage}" | jq -r '"\(.prompt_tokens)/\(.completion_tokens)"')
sdk_counts=$(printf '%s' "${sdk}" | jq -r '"\(.prompt_tokens)/\(.completion_tokens)"')
jq -e --arg b "${box}" --arg k "${label}" --arg m "${model}" --arg s "${stream_counts}" --arg o "${sdk_counts}" '
	[.rows[] | select(.box == $b and .key == $k)] |
	length == 2 and all(.[]; .model == $m and .status == 200 and .test == true and .duration_ms > 0)
	and ([.[] | "\(.prompt_tokens)/\(.completion_tokens)"] | sort) == ([$s, $o] | sort)
	and ([.[] | select(.ttft_ms_including_queue != null) | "\(.prompt_tokens)/\(.completion_tokens)"]) == [$s]' \
	"${tmp}/ledger.json" >/dev/null || fail_body "${tmp}/ledger.json" "the ledger rows are not as expected"
jq -r --arg b "${box}" --arg k "${label}" '.rows[] | select(.box == $b and .key == $k) |
	"  ledger: \(.ts) \(.box) \(.model) key \(.key) prompt \(.prompt_tokens) completion \(.completion_tokens) ttft \(.ttft_ms_including_queue) ms duration \(.duration_ms) ms status \(.status) test \(.test)"' \
	"${tmp}/ledger.json"
extra=$(jq -r '[.rows[] | keys[]] | unique - ["id","ts","box","model","key","prompt_tokens","completion_tokens",
	"ttft_ms_including_queue","duration_ms","status","test"] | join(",")' "${tmp}/ledger.json")
[[ -z "${extra}" ]] || fail "ledger rows carry more fields than counts: ${extra}"
gateway_ttft=$(jq -r --arg b "${box}" --arg k "${label}" \
	'[.rows[] | select(.box == $b and .key == $k and .ttft_ms_including_queue != null)][0].ttft_ms_including_queue' "${tmp}/ledger.json")
code=$(request GET "${site}/api/ledger?limit=50" "${tmp}/ledger.json" "")
[[ "${code}" == 200 ]] || fail "/api/ledger answered ${code}"
jq -e --arg b "${box}" 'all(.rows[]; .box != $b) and all(.totals.boxes[]; .box != $b)' "${tmp}/ledger.json" >/dev/null ||
	fail "the ledger shows ${box} without include_test"
say "ledger: 2 rows for key ${label}, counts only; hidden without include_test"

step="stopping the agent, waiting for offline"
t_stop=$(now_ms)
kill -INT "${run_pid}"
if ! wait "${run_pid}"; then
	run_pid=""
	fail "ct-agent run exited non-zero on Ctrl-C"
fi
run_pid=""
t_exited=$(now_ms)
n=0
while true; do
	status=$(card_status)
	if [[ "${status}" == offline ]]; then
		break
	fi
	((n < 240)) || fail "${box} not offline within 60 s of stopping the agent (card status ${status})"
	sleep 0.25
	n=$((n + 1))
done
t_offline=$(now_ms)
tail -n 2 "${tmp}/run.log" | sed 's/^/  run: /'
grep -q "stopped: ${box} is offline" "${tmp}/run.log" || fail "ct-agent run did not print its stop line"
took=$(secs $((t_exited - t_stop)))
took_offline=$(secs $((t_offline - t_stop)))
say "agent exited ${took} after Ctrl-C; card offline ${took_offline} after Ctrl-C (the card is cached up to 2 s)"

step="releasing ${box}"
admin release-name "${box}"
released=1
status=$(card_status)
[[ "${status}" == 404 ]] || fail "/api/boxes/${box} answered ${status} after release-name; expected 404"
say "/api/boxes/${box}: 404 after release-name"

step="disabling the keys"
admin disable-key "${key_id}"
key_id=""
admin disable-key "${owner_label}"
owner_label=""

a=$(secs $((t_redeemed - t_enroll)))
b=$(secs $((t_token - t_confirmed)))
c=$(secs $((t_online - t_run)))
d=$(secs $((t_online - t_enroll)))
e=$(secs $((t_first - t_stream)))
g=$(secs "${gateway_ttft}")
f=$(secs $((t_offline - t_stop)))
printf '\nTimings\n'
printf '  enroll started to confirmation code printed  %s\n' "${a}"
printf '  Confirm to box token collected               %s\n' "${b}"
printf '  ct-agent run started to card online          %s\n' "${c}"
printf '  enroll started to card online                %s\n' "${d}"
printf '  first streamed token (client side)           %s\n' "${e}"
printf '  first streamed token (gateway, ledger)       %s\n' "${g}"
printf '  Ctrl-C to card offline                       %s\n' "${f}"
step="done"
printf '\nE2E PASS\n'
