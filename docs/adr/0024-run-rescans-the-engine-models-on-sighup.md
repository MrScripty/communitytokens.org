# 0024. Run rescans the engine's models on SIGHUP and sends them in a later hello

## Status

Proposed

## Context

`ct-agent run` reads the engine's models once, when it starts. It shares the
configured models the engine lists then. A model the engine stops serving
stays on the box's card, and the gateway keeps routing calls to it. A
configured model that starts serving later stays off the card until the run
restarts, and a restart drops every call in flight.

Some engines change their models while they run. A model manager loads and
unloads models as its user asks, and the program supervising the engine knows
when the list changed.

The gateway already takes a `hello` after a connection's first: it replaces
the box's card at most once every `CardEvery` (10 s) and drops one sooner
(`internal/gateway/hub.go`, `read` and `setCard`). The proxy routes each new
call on the latest card, and a replaced card leaves calls in flight alone.

## Decision

- SIGHUP to `ct-agent run` starts one rescan. The run never polls the engine
  by itself, so it adds no interval and no setting.
- A rescan reads the engine's `/v1/models` once. The shared models are the
  configured models the engine lists now. A model the configuration does
  not name stays unshared, as at start.
- When the set changed, the agent sends the new card in a later `hello`. It
  waits until 10 s have passed since the last card, so the gateway takes it.
- The agent refuses a withdrawn model's calls itself with 400
  `model not shared: <name>`, the refusal it gives any unshared model.
- With no shared model left, the box stays online with no models and the
  log says so. The supervising program can load a model and signal again,
  and the box serves it at once with no reconnect.
- `run` starts even when the engine has none of the configured models
  loaded. It logs `<engine> at <address> has none of the shared models
  (<names>)` with the reason, goes online with no models, and the first
  SIGHUP after a model loads shares it. A supervisor can start the agent
  before any model is loaded.
- When the engine does not answer, the shared set stays as it was and the
  log says why.

## Consequences

- The protocol and the gateway stay as they are. A gateway that ignores a later `hello`
  keeps the old card, and the agent still refuses withdrawn models, so no
  call for them reaches the engine.
- A model that returns after start goes through the engine's OpenAI
  passthrough. Ollama's native chat with thinking off, which start-up sets
  up, applies only to models start-up read.
- The agent repeats the gateway's 10 s spacing as a constant. A change to
  `CardEvery` needs the same change in the agent.
- SIGHUP exists on Linux and macOS. On Windows the rescan has no trigger.

## Alternatives

- Poll `/v1/models` on an interval. It adds a setting and loopback traffic
  every box pays for, and the supervising program already knows when the
  list changed.
- A new `models` frame. The later `hello` already carries the card, and the
  gateway already applies it.
- Reconnect with the new list. It drops every call in flight.
- A line on standard input. SIGHUP needs no pipe kept open by the
  supervising program.
