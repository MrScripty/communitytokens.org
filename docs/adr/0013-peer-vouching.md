# 0013. Add zero-PII community peer vouching and vouched-only boxes

## Status

Proposed

## Context

Community compute requires mutual trust without building a surveillance identity database. Consumers want to know that a shared box belongs to an established community member, and producers who share specialized rigs want optional control to serve only trusted community callers rather than arbitrary anonymous keys. Collecting government IDs, legal names, or email addresses would violate the project's privacy principles and create an unnecessary liability.

## Decision

- **Zero-PII peer vouching table (`vouches`):**
  - SQLite stores only `(subject_type, subject_id, voucher, vouched_at, revoked_at)` where `subject_type` is `box` or `key`, `subject_id` is an enrolled box name or opaque key id (`key_...`), and `voucher` is an active enrolled box name or `steward`.
  - Legal names, emails, addresses, and identity documents stay out of storage and out of every API response.
- **Who can vouch:**
  - Any active, enabled box owner authenticating with `Authorization: Bearer <owner-key>` may vouch for another enabled box (`POST /api/vouches`) or for a consumer key (by key id or unique public ledger label), and may revoke their own vouch (`POST /api/vouches/revoke`).
  - Self-vouching is refused.
  - Gateway operators may also record or revoke vouches via `ct-gateway admin vouch` and `ct-gateway admin revoke-vouch`.
  - Disabling a voucher box or releasing its name automatically excludes its vouches from active counts.
- **Producer `--vouched-only` access control:**
  - Producers may opt into restricting callers via `ct-agent run --vouched-only` (or `enroll`/`configure --vouched-only`, persisted in `config.json` and sent on `Card.VouchedOnly`).
  - The gateway enforces `VouchedOnly` in `Proxy.ServeHTTP` before queueing or relaying: calls succeed for the box's own owner key, for any other active enrolled box owner key, or for any consumer key with at least one active peer vouch. Unvouched callers receive HTTP 403 (`this box requires a community-vouched key`).
  - Existing boxes default to open (`vouched_only: false`), preserving full backward compatibility.
- **Public visibility:**
  - `/api/boxes` and `/api/boxes/{name}` expose `vouches` (count of active peer vouches) and `vouched_only`; `/_/status` exposes `vouched_only`; and `GET /api/vouches` returns the public voucher list (box names and `steward` only).
  - Dashboard box cards display community trust status only when a box has active vouches or enables `vouched_only`.

## Consequences

- Communities gain practical peer-to-peer trust ("community KYC without ID collection") while keeping zero personal data in SQLite or logs.
- Producers gain optional caller gating (`--vouched-only`) directly controlled from their own `ct-agent` configuration.
- Peer vouching establishes the foundation for cross-gateway trust and peer introductions (#18, #58, #59).

## Options turned down

- **Government ID or email-based KYC.** Storing personal documents or email addresses introduces privacy risk and regulatory liability while conflicting with Community Tokens' minimal-data model.
- **Operator-only allowlists.** Requiring a central steward to approve every caller creates a bottleneck and fails to reflect peer-to-peer community trust.
