#!/usr/bin/env bash
# test.sh: the slower laptop run. ./check.sh default, then the stages too slow
# or too local for it: selftest (the scripts/test/ checks of check.sh and
# tools.sh), integration, browser (headless Chrome), engine (the laptop's
# Ollama, outside the sandbox on purpose), fuzz (FUZZTIME, 20 s per target by
# default) and soak.
# Every entry is a check.sh stage; this file holds no test logic of its own.
# It runs every stage, then exits non-zero if any failed.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
export FUZZTIME="${FUZZTIME:-20s}"

stages=(default selftest integration browser engine fuzz soak)
failed=()
start=$(date +%s)
for s in "${stages[@]}"; do
  echo "test.sh: ./check.sh ${s}"
  ./check.sh "${s}" || failed+=("${s}")
done
end=$(date +%s)

if [[ "${#failed[@]}" -gt 0 ]]; then
  echo "test.sh: failed: ${failed[*]}"
  exit 1
fi
echo "test.sh: ${#stages[@]} stages passed in $((end - start)) s"
