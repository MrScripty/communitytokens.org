# 0023. ct-agent writes versioned JSON lines for programs that run it, and drains on SIGTERM

## Status

Proposed

## Context

Model managers that run engines on a producer's computer want to start `ct-agent` as a child
process, show its state and stop it with their own engines. Pumas Library is the first: a local
model manager whose OpenAI-compatible gateway listens on loopback and supervises its runtimes. A
supervisor today has to scrape `ct-agent`'s human lines, which change with any rewording, and
`enroll` opens `/dev/tty` to ask "Share which model?".

Three behaviours stood in the way, read from the code at upstream main c1a0d6c:

- `run` prints its timestamped lines on standard output, mixed with nothing a program can parse.
- Exit codes are 0, 1 and 2 only, so a supervisor cannot tell a missing configuration from an
  engine that stopped or a refused box token without reading the text.
- SIGTERM and Ctrl-C both cancel run's context, and `serve` derives each call's context from it:
  a stop aborts every call in flight at once, so a supervisor restarting the agent cuts off the
  callers it was serving.

The confirmation code needs no input from the agent: the gateway returns it at redeem, the agent
shows it, and the producer types it on the page (`docs/architecture/5-dynamic-enrollment.md`).
A supervisor needs to read it to show it.

## Decision

- `--json` on `enroll`, `configure`, `status` and `version`, and `--events json` on `run`, make
  standard output carry JSON lines alone. The human lines go to standard error unchanged.
- Every line opens with `v` (schema version 1), `type` and `time`. The shapes live in one package,
  `internal/agent/event`, whose test pins every field name. Under version 1 a release may add
  fields, types and error codes; a rename or a removal takes version 2.
- A command that fails writes an `error` line last, with a stable `error` code, a `message` and
  the `exit_code`. Under the JSON flags the exit code follows the code: 2 usage, 3 configuration,
  4 engine and models, 5 gateway, 6 another run, 1 otherwise. Without them the exit codes stay 0,
  1 and 2, since `install.sh` and existing scripts read those.
- `enroll --json` writes a `confirm` line with the confirmation code before it waits for
  Confirm, then `enrolled` or `error`. With `--json`, enroll and configure open no terminal, read
  nothing from standard input and need `--model`.
- `run --events json` writes `starting`, `engine_detected`, `engine_lost`, `connected`,
  `models_changed` (the shared model names and their count, when the shared models change while
  run serves), `disconnected` (with the reason and the retry delay), `call`, `shutting_down` and
  `stopped`. A
  `call` line holds the endpoint, model, status, outcome, the engine's token counts when it
  reported them, and the duration; prompt and answer text appear in no line (definition of done,
  item 5). `engine_lost` and a `recovered` `engine_detected` follow the calls: run starts no probe
  of its own.
- SIGTERM drains `run`: new calls get 503 `box is shutting down`, the calls in flight finish for
  up to `--drain-timeout` (30 s by default), any still running are aborted, and the WebSocket
  closes with `ct-agent stopped`. Ctrl-C keeps stopping at once, as a producer at a terminal
  expects, and a second signal of either kind stops at once. SIGTERM to the other commands stops
  them as Ctrl-C does.

## Consequences

- A supervisor parses one documented schema and branches on codes, and a rewording of the human
  lines breaks nothing.
- The field names become an interface the project keeps. Each new field costs an edit to the
  pinning test and to `docs/architecture/3-components-agent.md`.
- The relay protocol has no frame that says a box is draining, so the gateway keeps routing calls
  to a draining box until the WebSocket closes, and those calls get 503 for up to the drain
  timeout. A `draining` frame the gateway honours would route them elsewhere; it changes the
  protocol and the gateway, and is left for a later record.
- `engine_lost` shows only once a call fails: an engine that stops while the box is idle shows
  lost at the next call.
- This record is numbered 0023 because two other proposals from the same contributor take 0021
  and 0022, after upstream's 0020; each pull request stands alone on main, so the numbers have
  a gap until all three land.

## Options turned down

- **One JSON object for enroll as well.** The confirmation code has to reach the producer
  minutes before the result, so enroll writes it as its own line and the result after it.
- **Finer exit codes in the human mode too.** `install.sh` ends with `exec ct-agent run`, and
  scripts written against 0, 1 and 2 would read a new code as a new failure.
- **Draining on Ctrl-C too.** A producer pressing Ctrl-C at a terminal wants the box offline now;
  a supervisor sends SIGTERM, as systemd and most process managers do.
- **An engine probe loop for `engine_lost`.** It would put load on the engine every few seconds
  for an event the next call reports anyway.
