# Contributing to communitytokens.org

Welcome, and thank you for helping build Public AI. Community Tokens is an initiative under the Economy of Wisdom Foundation, and bug reports, fixes, docs, tests, examples and feature ideas from the community all have a home here.

By participating in this project, you agree to abide by the [Code of Conduct](CODE_OF_CONDUCT.md).

## Getting started

Fork the repository on GitHub (or create a worktree if you have push access) and run the one-time setup:

```sh
git clone https://github.com/<your-handle>/communitytokens.org.git
cd communitytokens.org
git remote add upstream https://github.com/economyofwisdom/communitytokens.org.git
git checkout -b <type>/<slug>
./check.sh setup
```

`./check.sh setup` enables the repository git hooks and installs the pinned tools into `.tools/`. It needs `go` on your `PATH`.

For maintainers working in worktrees:

```sh
git fetch origin
git worktree add ../ct-<topic> -b <type>/<slug> origin/main
cd ../ct-<topic>
./check.sh setup
```

## Making a change

- **Branch names:** Use `<type>/<slug>`, for example `fix/leaderboard-contrast` or `feat/video-stats`.
- **Commit messages:** Use Conventional Commits in the form `<type>: <summary>` or `<type>(<scope>): <summary>` (72 characters or fewer), with `type` one of `feat`, `fix`, `test`, `docs`, `build`, `ci`, `deploy`, `refactor` or `chore`.
- **Keep git hooks enabled:** Commit and push without `--no-verify`. The hooks verify commit formatting, scan for secrets and run `./check.sh` before push.
- **Attribution lines:** Keep commits and pull request bodies free of automated attribution lines (such as `Co-Authored-By` trailers for tools or "Generated with" footers); the `commit-msg` hook rejects them.
- **Tests first:** Write a test that reproduces the bug or exercises the new behaviour before implementing the change. Tests run inside a loopback sandbox and must stay offline-safe.
- **Local checks before opening a PR:**
  - Run `./check.sh` and confirm all seven stages pass (`fmt`, `hygiene`, `lint`, `types`, `test`, `secrets`, `vulns`).
  - Run `./check.sh browser` whenever you change files under `web/` or `test/browser/`.
  - Check `CLAUDE.md` for house prose rules on docs and user-facing text (Canadian spelling, plain sentences, zero em dashes).
- **Privacy and honesty invariants:**
  - Keep prompt and answer text out of SQLite, logs and Caddy logs.
  - Display only measured, detected or explicitly declared figures on the dashboard and ledger.
- **Architecture decisions:** When introducing or changing an architectural decision, add a record under `docs/adr/` in the same pull request.

## Pull requests and review gates

1. Open a pull request targeting `main` and fill in `.github/pull_request_template.md`.
2. GitHub Actions runs all required checks and reports the `ci-status` summary check.
3. **Branch protection rules on `main`:**
   - Direct pushes to `main` are blocked for non-administrators.
   - Pull requests must pass `ci-status` and be up to date with `main`.
   - Community pull requests require at least **one approving review** from a maintainer and resolved review threads before merging.
   - Repository administrators have bypass privileges on `main` so maintainers can land routine fixes and releases without blocking on a second reviewer.
4. Keep pull requests focused on one logical change so review stays fast and clear.

## Questions, bugs and ideas

- Use the [Bug report](.github/ISSUE_TEMPLATE/bug_report.yml) form for reproducible problems.
- Use the [Feature request](.github/ISSUE_TEMPLATE/feature_request.yml) form for new ideas or proposals.
- For security vulnerabilities, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## Where things live

- `docs/architecture/` explains the system level by level.
- `docs/adr/` holds architecture decision records.
- `docs/operations.md` covers the release gate, flaky-test handling, gate files and CI outages.
- `docs/repo-settings.md` records GitHub repository settings and branch rulesets.
- `CLAUDE.md` holds repository conventions and house prose rules.

## Licences

- Source code contributions are licensed under **GNU AGPL-3.0** (`LICENSE`).
- Original artwork, mascots, badges and branding assets under `web/img/`, `web/chat/img/` and `tools/art/` are covered separately by **CC BY-NC-ND 4.0** (`LICENSE-ARTWORK`). Please coordinate with maintainers in an issue before submitting new artwork assets.
