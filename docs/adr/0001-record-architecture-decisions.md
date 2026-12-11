# 0001. Decisions are recorded as numbered ADRs in docs/adr

## Status

Proposed

## Context

Decisions on communitytokens.org live in three places so far: the designs in
`docs/design/`, the plans in `docs/superpowers/plans/`, and the rulings in
each plan run's ledger, `.superpowers/sdd/<date>-<plan>/progress.md`. Git
ignores the ledgers, so a ruling lives in the worktree that made it and goes
when that worktree goes. A later session that meets a choice in the code, such
as the agent dialling out or a lint baseline that only shrinks, cannot find
why it was made or what it gave up, and may undo it.

The gates design (`docs/design/2026-12-10-gates-design.json`, the gate "ADRs,
feature design notes and the assumptions register, shape-checked") asks for
numbered records with a fixed shape. Its critique, item 15(d), moves the
automated check on numbering and headings to after the demo.

## Decision

- One Markdown file per decision, `docs/adr/NNNN-<slug>.md`, numbered from
  0001 in order with no gaps.
- The title reads `# NNNN. <the decision as a sentence>`.
- Sections, in this order: Status, Context, Decision, Consequences, and
  Options turned down when any were weighed. Context names its sources: the
  design section, the ledger ruling (quoted, because ledgers are untracked),
  or the review. Decision names tool versions where a version matters.
  Consequences state the cost and what is given up.
- Status reads `Proposed`, `Accepted by Sev, YYYY-MM-DD`, or
  `Superseded by NNNN`. Sev is the one developer and the repo has no reviewer
  rules, so a record carries no reviewer line.
- A decision changes through a new record that supersedes the old one. The
  old file keeps its text, and its Status names the new number. A correction
  of fact or wording edits the record in place.
- The pull request that makes or reverses a decision adds or supersedes its
  record (definition of done, item 3). Lowering the coverage floor in
  `scripts/coverage-floor` needs a record, as that file says.
- A decision worth a record is a choice that is costly to reverse, or that a
  later change could undo without knowing its reason: the architecture, the
  relay protocol, data and secret formats, where things run, and the gates
  and their thresholds.

0007 (the command guard) was written first, during gates Task G3, and keeps
its number. Task G5 wrote 0001 to 0006.

## Consequences

- A reason outlives its ledger and its worktree.
- Each decision costs a short file in the pull request that makes it.
- Numbering, headings and status values are checked by hand until the
  automated check lands after the demo (critique item 15(d)).
