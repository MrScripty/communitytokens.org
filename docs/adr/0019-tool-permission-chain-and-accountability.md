# 0019. Every tool call passes one permission chain, and the ledger counts it without content

## Status

Proposed

## Context

#103 and #173 ask the gateway to check key, caller vouch, node vouch, tool allowlist, rate limit and NSFC before a call reaches a node, and to store counts alone. Two facts shape how: keys are free and carry no identity (ADR 0013), so a refused key is replaced in seconds; and #173 itself says a classifier alone is insufficient.

## Decision

- **The chain, in order:** key, tools not paused, tool approved, caller vouched, rate limit, arguments of at most 16 384 bytes that match the manifest's schema, NSFC hook, a vouched node that hosts the tool. One shared vouch check replaces the four copies in the gateway today.
- **Step 6 bounds the cost of the steps after it.** Arguments over 16 384 bytes are refused at step 6, counted as `schema`, before the schema check decodes them, so every check of the NSFC hook reads at most that many bytes of one JSON value.
- **Deterministic rules are the gate.** The NSFC hook runs rule checks on the tool name and its arguments. A classifier can plug into the hook later. The first version ships without one. A check that cannot decide, such as a classifier that cannot be reached, fails closed: the call goes to no node, answers that the tool is unavailable and counts no refusal.
- **Vouched callers by default.** Accountability follows the vouch: a refusal counts against the key and against the boxes that vouched for it, and the steward can revoke either. Tool calls reuse the existing vouch, and one box gives at most 20 key vouches.
- **Refusal counts stay with the steward.** They are held by key id, shown by label through an admin command, and kept off the public ledger. Every refusal answers with one fixed message.
- **The ledger counts.** One row per tool call: node, tool, key, status, duration. Arguments and results stay out of the database and the logs.
- **Signed receipts.** The gateway signs each forwarded call: node, tool, key label, time and a digest of the arguments. A node operator who keeps receipts can show where a request came from.
- **Kill switches.** The steward pauses all tools, disables one tool or disables one node. The operator disables a plugin. Each applies on the next call.

## Consequences

- A new key calls a plugin tool once someone has vouched for it.
- Vouching gains weight: a voucher answers for the keys they vouch for, and a box that has given 20 key vouches revokes one before it gives another.
- The gateway holds a signing key, its first long-lived private key. The same key serves as the gateway identity that #167 plans.
- A node operator can read the arguments and results of the calls their node runs. The notice at key issuance has to say so before a tool ships.
- Counts-only storage leaves little to hand over on a legal request. Counsel reviews that before a tool with outbound access ships.

## Options turned down

- **A classifier as the gate.** It sees a tool name and arguments without the conversation, and #173 rates it insufficient alone.
- **Refusal counts on the public ledger.** A label is six characters and can collide, and a public count names a key as abusive.
- **Per-key cool-downs as the whole response.** Keys are free.
