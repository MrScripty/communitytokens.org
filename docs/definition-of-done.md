# Definition of done

A change is done when all eight hold. The pull request template repeats them as boxes: tick each one, or write `n/a: <reason>` after it.

1. Tests came first: each behaviour the change adds or fixes has a test that was written before the code, seen failing, and now passes. A bug fix carries a test that failed before the fix.
2. `./check.sh` passes on the final tree, and the pull request's Evidence holds its last line (`check.sh: 7 stages passed in N s (budget 60 s)`).
3. Docs and ADRs moved with the code: the design, plan or doc that describes the changed behaviour is edited in the same change, and a decision made or reversed has its record in `docs/adr/`.
4. Every new lint suppression gives its reason: a `//nolint` names its linter and a reason (`//nolint:errcheck // <reason>`), a `# shellcheck disable=` gives one on its line or the comment line above, and `.golangci.yml` is no looser.
5. Prompt and answer text stays out of storage and logs: the gateway and the agent write none of it to the database, a log or Caddy's logs, and ledger rows hold counts and timings.
6. Every figure on a card, the dashboard or the ledger was detected by the agent, declared by the producer (and marked declared), or counted by the gateway. A value the API lacks shows blank or a dash, and token counts the engine did not report stay empty.
7. Production deploys run from a commit whose `ci-status` is green: `deploy/deploy.sh` runs on a clean tree at a commit on `origin/main` with at least one `ci-status` check run, every one of them successful. Until the `deploy.sh` on `origin/main` holds the release gate, a commit on `origin/build/demo` deploys too.
8. The change carries out a plan task or a ledger ruling, named in the pull request's What changed. Work outside both goes into the plan or the ledger first.

## What enforces each item today

| Item | Enforced by | Left to the author |
|---|---|---|
| 1 | `./check.sh test` runs every test with `-race -shuffle=on` and fails below `scripts/coverage-floor` | writing the test first and seeing it fail |
| 2 | pre-push runs `./check.sh default`; CI runs the same stages; the Stop and SubagentStop hooks run it on a changed tree | pasting the line |
| 3 | | all of it |
| 4 | the hygiene stage fails a `//nolint` or `# shellcheck disable=` without a reason; the lint stage fails on any finding | the reason's quality; config edits show as gate changes |
| 5 | `TestActivity` (build/demo) checks that the public activity feed carries no prompt or answer text | the database and the logs: reading the diff for new writes |
| 6 | | checking each new figure's source |
| 7 | `deploy.sh` refuses a dirty tree; a commit on no branch the release gate accepts, read with `git ls-remote` after a pruning fetch: `origin/main` alone once the `deploy.sh` on `origin/main` holds the line `readonly RELEASE_GATE=origin-main`, and until then `origin/main` or `origin/build/demo`; and a commit with no `ci-status` check run or with one still running or not successful, read with a read-only `gh api` call (`scripts/test/test_deploy_gate.sh` tests each case) | waiting for CI before running `deploy.sh` |
| 8 | | all of it |
