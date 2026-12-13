# 0010. Batch calls wait up to the total limit; the first-byte limit bounds streams only

## Status

Proposed

## Context

The demo design (`docs/design/2026-12-10-demo-design.md`, Limits) set a
time to first byte of 120 seconds and a total of 10 minutes for every call.
The hub counted the first byte as the first body frame after the request was
relayed (`Hub.FirstByte`).

On 13 December 2026 the first outside provider's box, an Apple M4 Max serving
a 27B model through Ollama, answered batch calls (no `"stream": true`) in 45
to 120 seconds. In a batch answer the engine sends nothing until the answer
is done, and the agent relays it as one head and one body frame, so the first
body frame is the whole answer. One call ended at exactly 120,000 ms with 504
while the box was still generating; the calls under 120 s got 200. The
operator's ruling: "Because it's batch not streaming, but we should be
supported: first token null."

## Decision

- `Hub.Do` takes whether the call asked for a streamed answer. The proxy reads
  it from the shaped body's `stream` key, the one spelling `ShapeRequest`
  lets through.
- A streamed call keeps the 120 s first-byte limit: no head with a first body
  in 120 s is 504 "box timed out", and the agent is told to cancel.
- A batch call waits for its answer up to `Hub.Total`, 10 minutes from the
  relay, the bound every call's slot already had. Past it the call gets 504
  "box timed out" and the agent is told to cancel.
- The first-byte timer runs on the hub's clock (`Hub.After`), so tests drive
  it as they drive the queue wait and the heartbeat.
- The ledger keeps no first-token time for a batch call, since a batch call
  has no first token; it records the duration as before.

## Consequences

- A batch call to a large model on a laptop gets its answer up to 10 minutes
  after the relay.
- A batch call to an engine that hangs holds one of the box's slots for up to
  10 minutes, where it held it for 2. The heartbeat still ends the call with
  503 "box went offline" when the box itself goes silent for 45 s.
- A consumer's own client timeout can end a long batch call first; the
  ledger records 499 then.

## Options turned down

- The agent sends its head frame as soon as the engine accepts the request.
  Ollama sends a batch answer's status with the answer, so the agent would
  have to promise 200 before it knows the engine's status, and an engine error
  would reach the consumer as a 200 with an error body. The hub would also
  still wait for the first body frame.
- A longer first-byte limit for every call. A stream that sends nothing for
  minutes is a stuck stream, and the limit exists to free its slot.
