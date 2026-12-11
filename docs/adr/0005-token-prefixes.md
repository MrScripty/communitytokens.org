# 0005. Every secret the gateway issues carries a ct prefix

## Status

Proposed

## Context

The gateway hands out five kinds of secret: consumer keys, owner keys, box
tokens, the browser and redeem secrets of an enrollment, and producer
invites. Keys travel in curl commands, notebooks and chat, so a leaked one
should be recognizable on sight and to a secret scanner.

The gates critique (`docs/design/2026-12-10-gates-design.json`, item 8(c))
asked for the prefixes "before the first production deploy. Otherwise every
box has to re-enroll later." The demo plan's ledger ruled on 2026-12-10:
"token prefixes ctk_ (keys, owner keys), ctt_ (box tokens), cts_ (enrollment
secrets), cti_ (invites), before the first deploy; sent to T4."

## Decision

| Prefix | Secret | After the prefix |
|---|---|---|
| `ctk_` | consumer keys and owner keys | 32 base32 characters (20 random bytes) |
| `ctt_` | box tokens | 52 base32 characters (32 random bytes) |
| `cts_` | enrollment browser and redeem secrets | 52 base32 characters (32 random bytes) |
| `cti_` | producer invites | 52 base32 characters (32 random bytes) |

- The bytes come from `crypto/rand`, written as unpadded base32 in lower case
  (`internal/gateway/api.go`).
- The gateway stores each secret as a SHA-256 hash and compares a presented
  one in constant time. The public ledger shows a key's label: the six
  characters after `ctk_`.
- Enrollment codes, which the producer copies inside one command, carry no
  prefix.
- `.gitleaks.toml` holds one rule per prefix, case-insensitive, matching 32 or
  more base32 characters after it. `./check.sh secrets` proves each rule
  fires on its fixture in `testdata/secrets/`, and gitleaks runs with these
  rules in the pre-commit hook, the commit-msg hook and CI's secrets job.
- Docs, pages and examples write a key as a placeholder such as
  `ctk_your_key`, which the rules do not match.

## Consequences

- A pasted secret names its kind, and gitleaks stops a staged or committed one
  on the laptop and in CI.
- The prefix is part of the format: changing it means reissuing every key and
  enrolling every box again.
- The box token is the proof of possession when an agent re-enrolls a taken
  name (ADR 0002).
- A key's six-character label is public, so the ledger can show which key made
  a call without showing the key.
