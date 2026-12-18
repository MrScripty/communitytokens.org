# 0035. The ledger keeps per-hop timings for the operator alone, and ttft_ms keeps its meaning

## Status

Proposed

## Context

The latency design note (`docs/design/2026-12-18-chat-latency-design.md`,
on `docs/chat-latency-budget`) sets the target: a person's chat shows the
first answer word within 3 seconds, at p90. Issue #281 found that the ledger
cannot show it, or where a slow call spends its time:

- `ttft_ms` is the first delta with content or reasoning, counted from the
  call's arrival, queue included. Reasoning at 250 ms and the first answer
  word at 2,250 ms record 250.
- A call answered in one body records no first-token time, so 499 of the
  newest 500 live rows had none.
- On `sev`, calls spent a mean 0.53 s outside the engine, an estimated
  0.41 s of it before Ollama started, and a row cannot say which hop.

The issue left four questions open: whether `ttft_ms_including_queue` keeps
its meaning, which tokens per second reads; whether the agent's timings show
on public pages; whether the agent should mark the first answer word on
sealed calls (#245); and whether the 3-second rule tracks the gateway's mark
or the browser's.

Ruling 3 in the chat-latency ledger
(`.superpowers/sdd/2026-12-18-chat-latency/progress.md`), Sev,
18 December 2026, recorded on #281: "Operator only, gateway clock". "The
ledger stores per-hop timings as counts and an admin command reads them;
public pages keep today's fields. The 3-second target follows the gateway's
first-content mark, with the page's own figure as a weekly cross-check."

## Decision

- The `usage` table gains nine nullable integer columns, added through the
  store's `addedColumns` and made by the schema on a fresh database. Each is
  a count of milliseconds, empty when unknown:
  - On the gateway's clock, from the call's arrival: `queue_ms` (a slot was
    granted: the queue wait, with the gateway's checks before it),
    `sent_ms` (the `req` frame went to the agent), `first_byte_ms` (the
    first `body` frame came back), `first_reasoning_ms` (the first
    `reasoning_content` or `reasoning` delta), `first_content_ms` (the first
    `content` delta: the first answer word; a `tool_calls` delta is neither)
    and `last_byte_ms` (the last `body` frame came back).
  - `streamed`: 1 when the answer came as server-sent events, 0 for one body.
  - On the agent's clock, from its `req` frame's arrival:
    `agent_engine_sent_ms` (the request went to the engine) and
    `agent_engine_first_byte_ms` (the first byte of the engine's answer
    body). Each is a duration the agent measured, so the two computers'
    clocks need not agree.
- A 2xx answer in one body has no deltas: its first byte stands in for the
  first reasoning and the first content, and `streamed` reads 0.
- The agent reports its marks on the `end` frame it sends already, in an
  optional `timing` field (`proto.Timing`: `engine_sent_ms`,
  `engine_first_byte_ms`). The engine client's transport takes them, so a
  request the agent answers itself, such as a refusal, ends with none. An
  agent from before this field sends none, and both columns stay empty, which
  the admin command prints as a dash. The gateway keeps an agent mark only
  from 0 to the call's duration on its own clock and leaves any other value
  empty.
- `ttft_ms`, served as `ttft_ms_including_queue`, keeps its meaning: the
  first delta of any kind with content or reasoning, from arrival, queue
  included, on streamed answers alone. `tokens_per_second` on the activity
  feed reads it as before. The first answer word is `first_content_ms`, a
  column of its own.
- `ct-gateway admin timings [HOURS]` reads the marks: per box and model, over
  the 2xx calls of the last HOURS hours (24 by default) with test rows left
  out, each mark's count, p50 and p90 by nearest rank, and the share of
  calls with a first content mark whose first content came within 3 s.
- Public views keep today's fields. `/api/ledger`, `/api/activity`,
  `/api/boxes`, the MCP ledger tool and the dashboard carry none of the
  marks; the store's ledger reads (`usageCols`) leave them out, and
  `Store.HopTimings` reads them for the admin command alone.
- The 3-second target follows `first_content_ms`, with the page's own
  figure as the weekly cross-check.
- The marks are counts and times. Prompt and answer text stay out of the
  row, the `end` frame and the agent's timer (definition of done, item 5).

## Consequences

- The operator can place a slow call's time: the gateway's checks and queue
  up to `sent_ms`; the trip to the agent and back, `first_byte_ms` less
  `sent_ms` less the agent's `agent_engine_first_byte_ms`; and the engine's
  own wait, model load and prompt included, the agent's first byte less its
  engine request.
- The public ledger's figures do not change. Tokens per second stays empty
  for a call answered in one body, and the first answer word stays off the
  site; the page's own figure is the public cross-check.
- Each `usage` row grows by nine integers. Rows written before this change
  hold none of them, and the admin command counts each mark over the rows
  that have it.
- The relay protocol gains an optional field. A gateway from before it
  ignores the field, and an agent from before it sends none.
- A modified agent can report false times within the call's duration. The
  marks are labelled as the agent's and reach only the operator.
- A sealed call (#245) would hide deltas from the gateway, which would leave
  its first reasoning and first content empty. The agent could mark them
  then; that waits for sealed calls.
- Milliseconds round down: agent work under 1 ms reads 0, a measured 0.

## Options turned down

- `ttft_ms` moves to the first content delta. That changes the public
  first-token figure and tokens per second, and breaks comparison with every
  row before the change.
- The marks on `/api/ledger` and `/api/activity`, and a rolling p50 first
  answer word on `/api/boxes`, as #281 proposed. Ruling 3 keeps them for the
  operator.
- Absolute timestamps from the agent. They need the two clocks to agree,
  which nothing measures; durations from the frame's arrival do not.
- A new frame type for the agent's timing. An optional field on the `end`
  frame costs a gateway from before it nothing and an agent nothing when it
  has no marks.
- The agent's marks on its `head` frame. On an engine that sends its head
  before the first token, the head comes before the engine has read the
  prompt, so the first body byte is the mark that counts, and it comes after
  the head.
- Ollama's own load time in the `end` frame, which #281 also proposed. The
  native path could pass on `load_duration`; it is left for a change of its
  own, since the passthrough gets no such figure.
