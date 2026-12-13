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
while the box was still generating; the calls under 120 s got 200. A second
box, an Apple M4 with 16 GB serving a 9B model, got 504 at 120,001 ms on its
first batch call. The operator's ruling: "Because it's batch not streaming,
but we should be supported: first token null."

Pull request #74 (879d244) answered the same evidence first: the proxy passed
`Hub.Total` as a batch call's first-byte wait through a new `Hub.DoWithin`,
and the stream first-byte limit rose to 5 minutes, "so long-context prompts
can finish their prompt processing". This record covers that change and the
one built on it.

## Decision

- `Hub.Do` takes whether the call asked for a streamed answer, and replaces
  `Hub.DoWithin`. The proxy reads it from the shaped body's `stream` key, the
  one spelling `ShapeRequest` lets through.
- A streamed call keeps the 5-minute first-byte limit from #74: no head with a
  first body in 5 minutes is 504 "box timed out", and the agent is told to
  cancel. A stream's first token waits for the whole prompt to be processed,
  which for a long prompt on a laptop takes minutes, and a stream that sends
  nothing for 5 minutes still frees its slot. The 120 s in the first brief
  predates #74.
- A batch call waits for its answer up to `Hub.Total`, 10 minutes from the
  relay, the bound every call's slot already had. Past it the call gets 504
  "box timed out" and the agent is told to cancel.
- Both limits are timers on the hub's clock (`Hub.AfterFunc`), stopped when
  the call ends, so tests drive them as they drive the queue wait and the
  heartbeat.
- A batch call with no answer at the first-byte limit gets a line in the
  gateway's log: `box <name>: batch call <id> has had no answer for 5m0s; the
  10m0s limit ends it`.
- The ledger keeps no first-token time for a batch call, since a batch call
  has no first token; it records the duration as before.

## Consequences

- A batch call to a large model on a laptop gets its answer up to 10 minutes
  after the relay.
- A batch call to an engine that hangs holds one of the box's 2 slots for up
  to 10 minutes, where it held it for 2. Two such calls fill the box: for up
  to 10 minutes every other call waits 90 s in the queue (20 at most) and gets
  429 "box busy". The heartbeat catches none of it, because the agent stays
  connected and answers pings while the engine stalls, as Ollama can while it
  loads a model. What shows it to the operator: the dashboard's "2 of 2 slots
  in use", the log line above at 5 minutes, and ledger rows with 504 at
  600,000 ms.
- A consumer's own client timeout can end a long batch call first; the
  ledger records 499 then.

## Options turned down

- `Hub.DoWithin` with `Total` as a batch call's first-byte wait (#74). It
  runs a second timer set to the same 10 minutes as the Total timer, and the
  two race for the same 504.
- The agent sends its head frame as soon as the engine accepts the request.
  Ollama sends a batch answer's status with the answer, so the agent would
  have to promise 200 before it knows the engine's status, and an engine error
  would reach the consumer as a 200 with an error body. The hub would also
  still wait for the first body frame.
- A batch limit shorter than Total. Any figure below it cuts answers a slow
  box can give, which the ruling covers.
- An agent-side report of engine progress, which would let the hub free a
  slot an engine has stopped working on. Ollama sends nothing during a batch
  answer, so the agent would have to ask the engine for a stream and join it
  into one answer. It is the fix for the hung-engine case if that case shows
  up in the log.
- A bounded `num_ctx` sent by the agent. When the model's Modelfile sets no
  `num_ctx`, the native path sends none (`TestNativeStreamed`,
  `TestNativeOnlyForOllama`) and the `/v1` passthrough sends the body as the
  caller wrote it, so Ollama sizes the context for the computer's memory or
  the producer's `OLLAMA_CONTEXT_LENGTH` (64f0b7e, where Sev's laptop got
  32768). The 16 GB box's card labels its 262144 "model maximum", which a card
  shows for a model that is not loaded and whose Modelfile sets no `num_ctx`:
  its calls ask for no context. The evidence gives no label for the M4 Max
  box's 262144; "served" there would mean Ollama had loaded that context, or
  the Modelfile asks for it and the native path passes it on. A fixed figure
  would override Ollama's sizing on small computers, the reason 64f0b7e
  removed one, and Ollama loads a model again when a call asks for a different
  `num_ctx`. What context Ollama 0.40.22 loaded on the two boxes is unknown
  here: `ollama ps` on each shows it.
