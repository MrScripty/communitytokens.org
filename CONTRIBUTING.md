# Contributing to communitytokens.org

Sev develops this repo alone, with Claude Code agents. The repo has no reviewer
rules, by his choice: the gates in `check.sh`, the hooks and CI carry the
checks (ADR 0006). Agents also follow `CLAUDE.md`.

## Set up a worktree

Several sessions share the repo, so each piece of work gets its own worktree
beside the main checkout, which stays on main:

```sh
git fetch origin
git worktree add ../ct-<topic> -b <type>/<slug> origin/main
cd ../ct-<topic>
./check.sh setup
```

`./check.sh setup` points `core.hooksPath` at `.githooks` and installs the
pinned tools into `.tools/`. It needs `go` on the PATH; `check.sh` switches to
the toolchain `go.mod` pins (go1.27.5).

## Branches

Name a branch `<type>/<slug>`:

- `<type>` is one of the commit types below: feat, fix, test, docs, build,
  ci, deploy, refactor, chore.
- `<slug>` is a few lower-case words joined by hyphens.

Examples from this repo: `build/gates`, `build/demo`, `build/dashboard`.

The shape is a convention. The pre-push hook refuses `refs/heads/main`, and
the command guard lets an agent push `HEAD` or a named branch other than main,
master, a ref path or a tag-like name such as `v1.2`; a `<type>/<slug>` name
passes both. Push a new branch with `git push -u origin HEAD`.

## Commits

The commit-msg hook runs `./check.sh commit-msg`, which reads the message as
git will keep it (comment lines and everything below the scissors line
removed) and checks:

- The subject, the first non-empty line, reads `<type>: <summary>` or
  `<type>(<scope>): <summary>`.
- `<type>` is one of feat, fix, test, docs, build, ci, deploy, refactor,
  chore.
- `<scope>` is lower-case letters, digits and hyphens.
- One space follows the colon, and the summary starts with a character other
  than a space.
- The subject is at most 72 characters.
- Git's own subjects pass as written: `Merge ...` and `Revert "..."`.
  `fixup!` and `squash!` subjects fail today.
- The message holds no `Co-Authored-By:` line, no "Generated with" line and
  no claude.ai/code link.
- gitleaks finds no secret in the message.

Write the summary in lower case, as what the system now does:
`build: pin go 1.27.5 and every gate tool`,
`ci: diff gates against the merge-base, keep shellcheck on`. Dependabot's
titles, `build(deps): ...` and `ci(deps): ...`, follow the same format.

The pre-commit hook runs `./check.sh precommit`: gitleaks on the staged
changes and gofmt on the staged Go files.

## Hooks stay on

Commit and push without `--no-verify`. When a hook fails, read the error, fix
the cause and run it again; after two failed attempts at the same problem,
stop and ask Sev. CI runs the default stages on every push, whatever happened
on the laptop.

pre-push refuses main, and when the push sends commits it runs
`./check.sh default` on the working tree as it stands, so commit or stash
your edits before you push.

## Pull requests and merges

- Open a pull request into main with the template in
  `.github/pull_request_template.md`. Its title follows the commit subject
  format, because a squash merge takes the title as its subject; the
  commit-msg hook checks local commits only, so the title is yours to check.
  A merge commit keeps each commit's own subject, so the commit-msg hook
  covers those.
- CI (`.github/workflows/ci.yml`) runs on every push to every branch, and the
  pull request shows the checks of its head commit. `ci-status` is the one
  summary check: it passes only when every gate job succeeded, counting a
  skipped `selftest` as success only when no gate file changed.
- Sev merges, with a squash merge or a merge commit, once `ci-status` is green on the head
  commit. Agents open and update pull requests; the command guard denies them
  `gh pr merge`.
- The repository settings that allow squash merges and merge commits (rebase
  merges stay off) and delete the branch on merge are applied by `scripts/repo-settings.sh` and recorded in
  `docs/repo-settings.md`. Branch protection and required checks wait for the
  nonprofit Team plan (ADR 0006).

## Gate changes

The gate files are `check.sh`, `test.sh`, `.gitleaks.toml`, `.golangci.yml`,
`go.mod`, `internal/agent/agent.go` (its Version line, which
`scripts/build.sh` and `deploy/deploy.sh` read) and everything under
`scripts/`, `.githooks/`, `.claude/`, `tools/`, `.github/`, `deploy/` and
`testdata/secrets/`. They are every file a selftest (`scripts/test/*.sh`)
tests or reads, and `GATE_FILES_RE` in `check.sh` lists them;
`scripts/test/test_check.sh` fails when a selftest reads a file the pattern
leaves out. A change to any of them makes CI run `selftest`, and the pull
request's Gate changes section says what changed and why.

- `scripts/coverage-floor` rises as coverage grows; lowering it needs an ADR.

## Decisions

Decisions go in `docs/adr/`, in the shape ADR 0001 sets, in the pull request
that makes them. A decision that reverses an earlier one supersedes its
record.

## Flaky tests

`./check.sh test` runs `go test -race -shuffle=on -count=1`, and the nightly
soak runs the gateway's tests 20 times. A failing run prints its order as
`-test.shuffle <seed>`, and `go test -race -count=1 -shuffle=<seed> <package>`
replays that order for the whole package.

A test that fails some of the time gets its cause fixed the same day. When
that cannot happen the same day, quarantine it:

1. Open an issue with the test's name, the seed, the command that replays it
   and the failure output.
2. Skip the test with a message naming both:
   `t.Skip("flaky: #<issue>, seed <seed>")`.
3. Fix the cause from the issue, and remove the skip in the same change.

Retry loops in tests, and reruns until a run passes, are out.

## The change freeze and demo day

The demo is on Wednesday 16 December 2026 at the Vancouver AI Meetup.

- From Tuesday 15 December 2026 at 18:00 Pacific, main and build/demo take
  only fixes for findings from the rehearsal, each with a green
  `ci-status`; on main each arrives through a pull request. Other changes
  belong to the post-demo plan.
- On 16 December, Vancouver time, `deploy/deploy.sh` refuses deploys and
  rollbacks unless Sev passes `--demo-day-override` in his own terminal.
  `--status` and `--follow` work on any day. The command guard denies the
  flag to agents.
- `deploy/deploy.sh` requires at least one `ci-status` check run on the
  deployed commit, every one successful. A failed or cancelled attempt refuses
  that commit for good, a re-run's pass included, and the way out is a new
  commit; off main a `workflow_dispatch` cancels the push run still going on
  the same branch (group `ci-<ref>-latest`, `cancel-in-progress`), which
  counts as one.
- `deploy/deploy.sh` also requires the commit on `origin/main`, read with
  `git ls-remote` after a pruning fetch. Until the `deploy.sh` on
  `origin/main` holds the release gate's line,
  `readonly RELEASE_GATE=origin-main`, a commit on `origin/build/demo`
  deploys too. The rule tightens on its own when the pull request that
  carries the line merges to main; a commit on any other branch never
  deploys (definition of done, item 7; `scripts/test/test_deploy_gate.sh`).

## When CI cannot run

The organization's Actions allowance on the Free plan is 2,000 Linux
minutes a month (ADR 0006), counted from the first of the month. When they
are used up and the Actions spending limit is $0, GitHub stops running
jobs, so no new commit gets a green `ci-status`, and `deploy/deploy.sh`
refuses every deploy. `--demo-day-override` lifts only the demo-day
refusal, and no flag gets past the release gate.

The way back:

1. Read the month's use, in the organization's Billing and licensing
   settings or with the read-only call
   `gh api organizations/economyofwisdom/settings/billing/usage/summary`.
2. Sev raises the organization's Actions spending limit above $0, or the
   allowance resets on the first of the month.
3. Push a new commit. A failed attempt refuses its commit for good, so a
   re-run of the old one cannot pass the gate. When the code needs no
   change, an empty commit serves:
   `git commit --allow-empty -m "ci: run the gates again"`. On main it
   arrives through a pull request.
4. Wait for `ci-status` to pass on the new commit, then deploy.

A CI run bills 14 to 15 minutes: nine jobs, each rounded up to the whole
minute (read on 11 December 2026, when December's use stood at 353
minutes). Read the remaining minutes before the freeze on Tuesday 15
December 2026.

## Writing

Docs, commit messages, pull requests and every word on the site follow the
house prose rules in `CLAUDE.md`.
