# Contributing to communitytokens.org

Welcome, and thank you for helping. Community Tokens is an initiative under the
Economy of Wisdom Foundation, and ideas, fixes, docs and tests from the
community all have a home here.

## Getting started

Clone the repo, or add a worktree beside your checkout so each piece of work
has its own folder:

```sh
git fetch origin
git worktree add ../ct-<topic> -b <type>/<slug> origin/main
cd ../ct-<topic>
./check.sh setup
```

`./check.sh setup` turns on the git hooks and installs the pinned tools into
`.tools/`. It needs `go` on your PATH.

## Making a change

- Name your branch `<type>/<slug>`, for example `docs/contributing-welcome`.
- Write commit subjects as `<type>: <summary>`, with the type one of feat, fix,
  test, docs, build, ci, deploy, refactor or chore.
- The git hooks check the subject format and scan for secrets. Keep them on:
  commit and push without `--no-verify`, and when a hook fails, its message
  says what to fix. The pre-push hook runs `./check.sh` on your working tree
  as it stands, so commit or stash edits first.
- Run `./check.sh` before you open a pull request, and `./check.sh browser`
  when you change anything under `web/`.

## Pull requests

Open a pull request into `main` and fill in the template. CI runs the gates on
every push, and the pull request merges once `ci-status` is green.

## Questions and ideas

Open an issue, or ask in your pull request. Early questions and half-formed
ideas are welcome.

## Where things are

- `docs/architecture/` describes how the system fits together.
- `docs/adr/` holds decision records. A decision goes in an ADR, in the pull
  request that makes it, and a decision that reverses an earlier one
  supersedes its record.
- `CLAUDE.md` holds the prose rules for docs, commit messages and site text.
- `docs/operations.md` covers the release gate, the change freeze, flaky-test
  quarantine, gate files and what to do when CI cannot run.

## Licence

Contributions fall under the repo's CC BY-NC-ND 4.0 licence (`LICENSE`).
