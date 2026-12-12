# Repository settings

Settings for `economyofwisdom/communitytokens.org`, a private repository in an organization on GitHub's Free plan (ADR 0006). `scripts/repo-settings.sh apply` sets what the plan allows, and `scripts/repo-settings.sh check` (also `./check.sh repo-settings`) reads each setting and names every drift. The tests in `scripts/test/test_repo_settings.sh` run `check` against a stubbed `gh`.

## Applied on 2026-12-11

| Setting | Before | Now |
|---|---|---|
| Merge commits | allowed | allowed (off at first; allowed again on 2026-12-11 by an owner's decision, so a pull request can land every commit) |
| Rebase merges | allowed | off |
| Squash merges | allowed | allowed |
| Squash commit title | `COMMIT_OR_PR_TITLE` | `PR_TITLE` |
| Squash commit message | `COMMIT_MESSAGES` | `PR_BODY` |
| Delete branch on merge | off | on |
| Auto-merge | off | off |
| Allowed actions | all | selected: GitHub-owned only, no verified creators, no patterns |
| SHA pinning required | off | on |
| Default workflow token | read | read |
| Actions approve pull requests | off | off |
| Dependabot alerts | off | on |
| Dependabot security updates | off | on |
| Immutable releases | off | on |

The API offered every one of these on the Free plan. None was refused. The three GitHub-owned actions in the workflows (`actions/checkout`, `actions/cache` and `actions/upload-artifact`) are pinned by SHA, which the policy now requires.

## Refused on the Free plan

Read on 2026-12-11. Each answered HTTP 403 with the message `Upgrade to GitHub Pro or make this repository public to enable this feature.`

| Request | Endpoint |
|---|---|
| List rulesets | `GET repos/economyofwisdom/communitytokens.org/rulesets` |
| Create a ruleset | `POST repos/economyofwisdom/communitytokens.org/rulesets` |
| Branch protection | `GET repos/economyofwisdom/communitytokens.org/branches/main/protection` |

Environments accept creation on this plan, but the `release` environment's tag policy and its place in `release.yml` belong to the release workflow, so it is not created here.

Until the plan changes, nothing blocks a direct push to `main` or a failing `ci-status`. Pull requests merge only with a green `ci-status`, and the command guard denies agents `gh pr merge`.

## Commands for the Team plan

Run these once the organization's nonprofit Team plan arrives, then run `scripts/repo-settings.sh check`.

The main ruleset, without the status check at first. Requiring `ci-status` before `ci.yml` has passed once on `main` would block every merge.

```sh
gh api -X POST repos/economyofwisdom/communitytokens.org/rulesets --input - <<'JSON'
{"name":"main","target":"branch","enforcement":"active",
 "conditions":{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}},
 "bypass_actors":[],
 "rules":[
  {"type":"deletion"},
  {"type":"non_fast_forward"},
  {"type":"required_linear_history"},
  {"type":"pull_request","parameters":{"required_approving_review_count":0,
   "dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,
   "require_last_push_approval":false,"required_review_thread_resolution":false,
   "allowed_merge_methods":["squash","merge"]}}]}
JSON
```

After `ci-status` has passed on `main`, find the ruleset's id with `gh api repos/economyofwisdom/communitytokens.org/rulesets --jq '.[] | select(.name=="main") | .id'` and PUT the same body to `rulesets/<id>` with this rule added to `rules`. Integration 15368 is the GitHub Actions app, so a commit status posted with an admin token cannot satisfy it.

```json
{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,
 "do_not_enforce_on_create":false,
 "required_status_checks":[{"context":"ci-status","integration_id":15368}]}}
```

The release tag ruleset:

```sh
gh api -X POST repos/economyofwisdom/communitytokens.org/rulesets --input - <<'JSON'
{"name":"release tags","target":"tag","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/tags/v*"],"exclude":[]}},
 "bypass_actors":[],
 "rules":[{"type":"deletion"},{"type":"non_fast_forward"},{"type":"update"}]}
JSON
```

The `release` environment, limited to tags `v*`, holding no secrets:

```sh
gh api -X PUT repos/economyofwisdom/communitytokens.org/environments/release --input - <<'JSON'
{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}
JSON
gh api -X POST repos/economyofwisdom/communitytokens.org/environments/release/deployment-branch-policies \
  -f name='v*' -f type=tag
```

Also on the Team plan: add the ruleset rows to the `rows` list in `scripts/repo-settings.sh` and extend `check` to read `rulesets`, so the nightly job fails when a ruleset is edited or removed.

## Nightly drift check

The nightly job `repo-settings` runs `./check.sh repo-settings`, which runs `scripts/repo-settings.sh check` with the workflow's `GITHUB_TOKEN` (`contents: read`). That token has no administration permission, so GitHub answers HTTP 403 `Resource not accessible by integration` on the Actions, Dependabot and immutable-release endpoints, and may leave the merge fields out of the repository read. The merge rows come from the repository read, so a token that cannot read them has checked nothing: a 403 on them, or a null or missing field anywhere, is drift and fails the job. The script exits 3 when it found no drift, every merge row read, and only the Actions, Dependabot or immutable-release settings were unreadable. With `REPO_SETTINGS_ALLOW_UNREADABLE=1`, which the job sets, the stage then prints the limitation and passes. Any drift in a setting it could read, or any other API failure, fails the job. Everywhere else exit 3 fails.

The full read runs on a laptop with an owner's `gh` login: `./check.sh repo-settings`. Run it after each settings change and weekly. The nightly job needs no secret or token added to the repository.

The job could not be dispatched before this branch reaches `main`, because `workflow_dispatch` needs the workflow file on the default branch. Its first scheduled run after the merge is the first live test.

## Release gate

With no branch protection on this plan, `deploy/deploy.sh` is the gate between a commit and production (ADR 0006). It refuses a dirty tree, a commit without at least one `ci-status` check run or with any that did not succeed, and 16 December without `--demo-day-override`. It reads origin's branches with `git ls-remote` after a pruning fetch. Once the `deploy.sh` on `origin/main` holds the line `readonly RELEASE_GATE=origin-main`, it accepts only a commit on `origin/main`; until then it accepts a commit on `origin/main` or `origin/build/demo`, and never one on another branch. `scripts/test/test_deploy_gate.sh` tests each case.
