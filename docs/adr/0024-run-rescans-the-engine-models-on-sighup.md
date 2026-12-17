# 0024. Run rescans the engine's models on an interval or on SIGHUP and sends them in a later hello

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
when the list changed. Most engines tell no one: vLLM, llama-server and
Ollama run on their own change what they serve with no notice to anyone, and
Windows has no SIGHUP for a supervisor to send.

The gateway already takes a `hello` after a connection's first: it replaces
the box's card at most once every `CardEvery` (10 s) and drops one sooner
(`internal/gateway/hub.go`, `read` and `setCard`). The proxy routes each new
call on the latest card, and a replaced card leaves calls in flight alone.

## Decision

- `ct-agent run --rescan-every DURATION` rescans on that interval. It is the
  general mechanism, for engines that do not notify and on every platform.
  It is off by default, so a run without it behaves as before. It takes any
  Go duration above 0 and refuses 0, a negative value or a non-duration with
  the reason. It has no floor or cap of its own: the 10 s card spacing below
  already bounds what the gateway gets.
- SIGHUP to `ct-agent run` starts one rescan at once. It is the instant
  trigger for a supervisor on Linux and macOS.
- Both triggers run the same rescan. A tick and a signal waiting together
  start one rescan.
- The interval is a `run` flag only, as `--keep-alive` and `--slots` are;
  `configure` does not save it in `config.json`. It describes how this run
  watches its engine, not the box.
- A rescan reads the engine's `/v1/models` once. The shared models are the
  configured models the engine lists now. A model the configuration does
  not name stays unshared, as at start.
- When the set changed, and only then, the agent sends the new card in a later `hello`. It
  waits until 10 s have passed since the last card, so the gateway takes it.
- The agent refuses a withdrawn model's calls itself with 400
  `model not shared: <name>`, the refusal it gives any unshared model.
- With no shared model left, the box stays online with no models and the
  log says so. The supervising program can load a model and signal again,
  and the box serves it at once with no reconnect.
- `run` starts even when the engine has none of the configured models
  loaded. It logs `<engine> at <address> has none of the shared models
  (<names>)` with the reason, goes online with no models, and the first
  rescan after a model loads shares it. A supervisor can start the agent
  before any model is loaded.
- When the engine does not answer, the shared set stays as it was and the
  log says why.
- `enroll` saves the box when the engine answers but serves no model yet,
  and prints a line that says so. Its card lists no models. The configured
  models are the names `--model` gives, which nothing can check yet, or
  none. The gateway takes a card with no models at redeem. `configure`
  does the same, and without `--model` keeps the configured models. `run`
  with no configured models goes online with none and says to name them
  with `configure --model`. An engine that does not answer at all still
  stops `enroll` and `configure`.
- `--model all` on `enroll` or `configure` is saved as a lasting choice:
  `"share_all": true` in `config.json`, a field absent before. `run` then
  shares every model the engine lists, at start and on each rescan, and
  withdraws those it stops listing. `models` still holds what the engine
  served when it was saved. Explicit names (`--model a,b`) save no such
  choice and clear one saved before. `configure` without `--model` keeps it.

## Consequences

- The protocol and the gateway stay as they are. A gateway that ignores a later `hello`
  keeps the old card, and the agent still refuses withdrawn models, so no
  call for them reaches the engine.
- A model that returns after start goes through the engine's OpenAI
  passthrough. Ollama's native chat with thinking off, which start-up sets
  up, applies only to models start-up read.
- The agent repeats the gateway's 10 s spacing as a constant. A change to
  `CardEvery` needs the same change in the agent.
- SIGHUP exists on Linux and macOS. On Windows `--rescan-every` is the
  only trigger.
- A box can enrol before its engine has a model loaded. A name `--model`
  gives then is unchecked: a typo stays unshared, and the log of every
  rescan shows what the engine lists.
- An agent that predates `share_all` ignores it and shares the saved
  `models`, as `--model all` behaved before, so an old agent reading a new
  `config.json` loses nothing it had.
- A polling run reads `/v1/models` on loopback once per interval, which a
  box pays only when its owner asks for it.

## Alternatives

- SIGHUP only. Most engines never signal, and Windows has no SIGHUP.
- Polling on by default. It adds loopback traffic every box pays for, even
  where a supervisor already signals.
- Save the interval with `configure`. Other run-time choices (`--keep-alive`,
  `--slots`) are run flags only.
- A new `models` frame. The later `hello` already carries the card, and the
  gateway already applies it.
- Expand `--model all` to names at save time only. A box saved while its
  engine served nothing would then share nothing, and a model loaded later
  would never be shared.
- Reconnect with the new list. It drops every call in flight.
- A line on standard input. SIGHUP needs no pipe kept open by the
  supervising program.
