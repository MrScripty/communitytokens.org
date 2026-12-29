<div align="center">

<img src="web/img/bunny.png" width="56" alt="Bunny">
<img src="web/img/bear.png" width="56" alt="Bear">
<img src="web/img/critter.png" width="56" alt="Critter">
<img src="web/img/wizard.png" width="56" alt="Wizard Lizard">
&nbsp;&nbsp;
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/economyofwisdom-logo-dark.png"><img src="web/img/economyofwisdom-logo.png" width="56" alt="Economy of Wisdom Foundation"></picture>

# Contributing to CommunityTokens.org

**Welcome aboard.** Ideas, bug fixes, tests, docs, retro UI polish and multi-node examples from the community all belong here.

<p>
  <img src="web/img/badges/community-builder@2x.png" width="88" height="31" alt="Community Builder">
  <img src="web/img/badges/eow-member@2x.png" width="88" height="31" alt="EoW Member">
  <img src="web/img/badges/public-ai-supporter@2x.png" width="88" height="31" alt="Public AI Supporter">
</p>

</div>

By participating, you agree to follow our [Code of Conduct](CODE_OF_CONDUCT.md).

---

## Pick your quest

<table>
  <tr>
    <td align="center" width="25%" valign="top">
      <img src="web/img/critter.png" width="52" alt="Bug Hunter"><br>
      <strong>Squash a bug</strong><br>
      File a <a href=".github/ISSUE_TEMPLATE/bug_report.yml">Bug report</a> or send a fix with a failing-first test.
    </td>
    <td align="center" width="25%" valign="top">
      <img src="web/img/wizard.png" width="52" alt="Feature Wizard"><br>
      <strong>Build a feature</strong><br>
      Pitch an idea in a <a href=".github/ISSUE_TEMPLATE/feature_request.yml">Feature request</a> or grab an open issue.
    </td>
    <td align="center" width="25%" valign="top">
      <img src="web/img/bear.png" width="52" alt="Docs and Examples"><br>
      <strong>Docs and examples</strong><br>
      Add agent scripts under <code>examples/</code>, improve guides or refine tests.
    </td>
    <td align="center" width="25%" valign="top">
      <img src="web/img/bunny.png" width="52" alt="Artwork and Badges"><br>
      <strong>Badges and art</strong><br>
      Coordinate new pixel badges or mascots in an issue first (see <a href="LICENSE-ARTWORK">LICENSE-ARTWORK</a>).
    </td>
  </tr>
</table>

---

## 3-step local setup

```sh
git clone https://github.com/<your-handle>/communitytokens.org.git
cd communitytokens.org
git checkout -b feat/your-idea
./check.sh setup   # turns on git hooks + installs pinned tools into .tools/
```

Maintainers working in git worktrees:

```sh
git fetch origin
git worktree add ../ct-<topic> -b <type>/<slug> origin/main
cd ../ct-<topic>
./check.sh setup
```

---

## Pull request rules at a glance

| Rule | What to do |
|---|---|
| **Branch name** | `<type>/<slug>` (for example `fix/leaderboard-links`, `feat/video-stats`) |
| **Commit subject** | Conventional Commit, <= 72 chars: `<type>: <summary>` or `<type>(<scope>): <summary>` (`feat`, `fix`, `test`, `docs`, `build`, `ci`, `deploy`, `refactor`, `chore`) |
| **Git hooks** | Keep them on: commit and push without `--no-verify`, and leave out automated tool attribution trailers (`commit-msg` rejects them) |
| **Local gates** | Run `./check.sh` (all 7 stages must pass). Run `./check.sh browser` whenever you edit `web/` or `test/browser/` |
| **A new page** | Give it a preview: an entry in `web/preview.go` and a scene in `tools/art/page_previews.py`, as [`tools/art/README.md`](tools/art/README.md) tells |
| **Tests first** | Write a test that reproduces the bug or verifies the feature. Tests run offline on loopback |
| **Privacy & honesty** | Keep prompt/answer text out of SQLite and logs. Show only measured, detected or declared figures on the dashboard and ledger |
| **Decisions & prose** | Add an ADR in `docs/adr/` when making or reversing an architectural decision; follow the Canadian prose rules in `CLAUDE.md` |
| **Words on a page** | Write them by [`docs/voice.md`](docs/voice.md): the voice, the word list and what warm words must never blur. `TestVoice` holds the list |
| **Review & merge gates** | PRs to `main` require a green `ci-status`, resolved review threads and **1 maintainer approval** (repository administrators hold bypass authority on `main` for maintainer work and releases) |

---

## Helpful links

- **Architecture & ADRs:** [`docs/architecture/`](docs/architecture/) and [`docs/adr/`](docs/adr/)
- **Voice of the site:** [`docs/voice.md`](docs/voice.md)
- **Operations & gates:** [`docs/operations.md`](docs/operations.md) and [`docs/repo-settings.md`](docs/repo-settings.md)
- **Security reports:** Follow [`SECURITY.md`](SECURITY.md) privately instead of opening a public issue
- **Support the Foundation:** [https://communitytokens.org/donate](https://communitytokens.org/donate)

## Licences

- Source code contributions fall under **GNU AGPL-3.0** ([`LICENSE`](LICENSE)).
- Original artwork, mascots, badges and branding assets under `web/img/`, `web/chat/img/` and `tools/art/` and the banner and relay picture in `docs/img/` are covered separately under **CC BY-NC-ND 4.0** ([`LICENSE-ARTWORK`](LICENSE-ARTWORK)).
- Partner logos under `web/img/partners/` belong to their owners and sit outside both licences ([ADR 0027](docs/adr/0027-partner-logos-sit-outside-the-artwork-licence.md)).
