# 0015. Open-source licensing (AGPL-3.0 for code, CC BY-NC-ND 4.0 for artwork) and public repository gates

## Status

Accepted

## Context

The repository started private under `CC BY-NC-ND 4.0` while the initial demo and gateway infrastructure were built. Volunteers installing `ct-agent` on their own machines and community members collaborating on features need to inspect the source code, open issues and submit pull requests. `CC BY-NC-ND 4.0` is an artwork licence rather than an open-source software licence: its NoDerivatives clause prevents legal forks and pull requests, and GitHub's licence detector reports it as `NOASSERTION`.

At the same time, the community artwork designed by April and the Economy of Wisdom Foundation (the bunny, bear, critter and wizard lizard mascots, 88x31 pixel badges, modality stickers and donation graphics) represents original visual identity that should remain protected against unauthorized commercial reuse or alteration.

Making `economyofwisdom/communitytokens.org` public also unlocks GitHub Rulesets on the Free plan, which previously answered HTTP 403 on private repositories (ADR 0006).

## Decision

- **Dual licensing:**
  - **Source code (`LICENSE`):** GNU Affero General Public License v3.0 (`AGPL-3.0`), verbatim official text so GitHub recognizes the repository's SPDX licence. Anyone may study, run, modify and contribute to the software, and hosted network forks of `ct-gateway` share their source modifications back to the community.
  - **Original artwork (`LICENSE-ARTWORK`):** Creative Commons Attribution-NonCommercial-NoDerivatives 4.0 International (`CC BY-NC-ND 4.0`) applies specifically to original mascots, badges, stickers, banners and logos under `web/img/`, `web/chat/img/` and `tools/art/`.
  - **Site footers:** Every page under `web/` displays both licences (`Code under AGPL-3.0` and `Artwork under CC BY-NC-ND 4.0`).
- **Community health files:** Maintain `README.md` (with donation link to `https://communitytokens.org/donate`), `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `.github/FUNDING.yml`, `.github/pull_request_template.md` and structured `.github/ISSUE_TEMPLATE/` forms.
- **Public repository branch protection (`main` ruleset):**
  - Block branch deletion and force pushes.
  - Require pull requests before merging into `main`, with at least **1 approving review**, stale review dismissal on new pushes and resolved review threads.
  - Require the `ci-status` GitHub Actions check (`integration_id: 15368`) to pass on an up-to-date branch.
  - Grant **Repository Admin** (`actor_id: 5`, `actor_type: "RepositoryRole"`, `bypass_mode: "always"`) bypass privileges so the repository administrator can merge maintainer work without waiting on a second reviewer while all community pull requests pass review and CI.
  - Protect `refs/tags/v*` with a separate `release tags` ruleset blocking deletion, update and force pushes.

## Consequences

- Providers and developers can audit `ct-agent`, `ct-gateway` and `BrowserNode.exe` directly on GitHub and contribute under a standard OSI-approved copyleft licence.
- April's mascots, pixel badges and Economy of Wisdom Foundation branding remain protected under `CC BY-NC-ND 4.0`.
- Branch protection and `ci-status` enforcement are active on `main` without upgrading away from GitHub's Free plan, and the administrator keeps fast merge velocity.
- Trade-offs accepted: `AGPL-3.0` requires hosted commercial derivatives to publish modifications, which matches the Public AI mission while potentially deterring proprietary forks; historical AWS resource identifiers and the public DNS IP remain in earlier commits and carry zero authentication secrets (`gitleaks` scans full history on every check).

## Options turned down

- **Keeping `CC BY-NC-ND 4.0` for code:** Incompatible with OSI open-source software and prevents community forks and pull requests.
- **Putting artwork under `AGPL-3.0` or `MIT`:** Would allow commercial resale or altered derivatives of April's mascots and Foundation branding.
- **Using a permissive code licence (`MIT` or `Apache-2.0`):** Would allow closed-source commercial hosting of modified `ct-gateway` infrastructure without contributing improvements back to Public AI.
- **Requiring 1 approval with zero admin bypass:** Would block the sole administrator from landing routine maintenance and urgent production fixes.
