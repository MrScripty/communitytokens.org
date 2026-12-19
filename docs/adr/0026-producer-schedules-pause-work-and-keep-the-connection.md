# 0026. A producer's schedule pauses work and keeps the connection

## Status

Proposed

## Context

Producers want to share a computer during off-hours only. Today a box serves
while `ct-agent run` runs, so hours mean starting and stopping the agent.
The design `docs/design/2026-12-17-agent-schedule-design.md` adds a weekly
schedule to ct-agent.

The schedule belongs in the agent and its connection, instead of in a cron
job or another OS scheduler that starts and stops ct-agent. One schedule
string then works the same on macOS, Linux and Windows. And because the
agent and the gateway both hold the schedule and exchange it, a later change
can let a producer set their hours from a web page: the gateway sends the new
schedule down the same connection. Hours kept by an OS scheduler sit in a
file only the computer can read.

Three facts in the code shape the choice. Online hours, the leaderboard and
the `box_online` and `box_offline` events all come from the `connections`
rows (`store.ConnectionStats`). A later hello is dropped within `CardEvery`
of the last card (`Hub.setCard`). The gateway ignores frame types it does
not know (`Hub.read`).

## Decision

- ct-agent takes `--online SCHEDULE` in a subset of the OpenStreetMap
  `opening_hours` syntax, such as `Mo-Fr 18:00-08:00; Sa,Su 00:00-24:00`,
  on the computer's local clock. `config.json` keeps it, and a running agent
  reads it again every 30 seconds. `enroll`, `configure` and `run` each
  write the flag to the file, so the latest write wins.
- Outside the schedule the agent keeps its websocket and takes no work. It
  reports its state in the hello and in a new `avail` frame (`serving` or
  `paused`, and the time of the next change). The agent is the authority for
  its state; the gateway mirrors it.
- At the end of a window, calls in flight get 2 minutes, then the agent
  cancels them.
- The gateway routes no new work to a paused box and answers 503 with
  `Retry-After`. The gate sits in `Hub.acquire`, which every call passes
  through; the checks before it keep reading `Online` (connected). Reads of a video job the box already took (its status and
  `/content`) pass, since an async job outlives the grace. A pause closes
  the box's connection row and a resume opens a new one, so online hours
  count serving time only. The box keeps the time its connection last ended
  in its own column, so an offline card's `last_seen` stays right after a
  paused disconnect.
- The card carries the schedule (declared) and the read API carries the
  status `paused` and the next change, for the pages to use later.
- The parser lives in `internal/schedule`, apart from the agent, so ct-exec
  (ADR 0017) can use it.

## Consequences

- A connection row now means a serving period. A box that pauses each night
  has one row per window.
- A paused box holds an open websocket on the gateway, as an online box does.
- With an older gateway a paused box answers 503 itself, and its online
  hours include paused time until the gateway updates.
- A schedule change takes up to 30 seconds to apply.
- The gateway holds every box's schedule, so setting it from the site later
  needs one new frame from gateway to agent, and this decision stands as
  written.
- The schedule is limited to weekly windows. Holidays and dated exceptions
  need a new record.

## Options turned down

- **The agent disconnects outside the schedule.** The gateway cannot tell a
  scheduled break from a crash or say when the box returns, and a schedule
  change reaches it only at the next connect.
- **The gateway evaluates the schedule.** It would need each producer's time
  zone and daylight saving rules, and a schedule edited on the computer
  would have to travel there anyway.
- **An OS scheduler starts and stops ct-agent** (cron, launchd, systemd
  timers, Task Scheduler). Each OS needs its own setup, calls in flight end
  at once, the gateway sees only crashes, and the hours stay in a file that
  a web page can never read or set.
- **Cron syntax.** Cron names moments; a schedule names windows, and a cron
  pair per window is harder to read and to check. A moment is also easy to
  miss: an agent that starts, wakes or reconnects after 18:00 never sees an
  18:00 start fire. A window is checked against the clock each time, so the
  agent serves at once inside it, and the nights the clock skips or repeats
  an hour cannot skip or repeat a change.
- **The state in later hellos only.** `Hub.setCard` drops a hello within
  10 seconds of the last card, so a pause could be lost.
