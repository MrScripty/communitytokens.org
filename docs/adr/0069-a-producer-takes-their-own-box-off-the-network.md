# 0069. A producer takes their own box off the network with both of its secrets

## Status

Proposed

## Context

A producer could stop `ct-agent` and delete its files, and the box stayed on
the site as an offline card. The operator's `ct-gateway admin release-name`
was the one way to take a box off, so a producer who wanted out had to ask
(#259).

Removing a box cannot be undone, and it frees the box's name for the next
enrollment. A box has two secrets. The owner key was shown once in a browser,
and the producer keeps it wherever they chose. The box token sits in the
agent's configuration file on the box's own computer.

On 13 December 2026 Sev ruled for #117 that self-service owner key rotation
must prove that it runs on the box's own computer.

## Decision

- `POST /api/boxes/{name}/leave` on the site's host takes the owner key as
  `Authorization: Bearer` and the box token as `box_token` in a JSON body. It
  needs both, so one leaked secret alone removes nothing.
- The route does what `release-name` does, in one transaction that first
  checks that the box still has that owner key and that token. A re-enrollment
  that lands between the proof and the delete keeps its box.
    - The box goes, with its token, its badges, its connection history and the
      vouches for and by it. Its name is free.
    - The ledger rows stay public under the box's name.
    - The showcase pages stay published and move to the old owner key (ADR
      0068), which goes on working as an ordinary key. It changes those pages
      once a box or the steward vouches for it, as every consumer key does.
- The hub drops the box's agent at once. A call in flight ends as it does for
  any box that goes offline, and its ledger row stays.
- An unknown box and every wrong secret get the same 403. Failed tries count in
  the limiter that failed uninvited enrollments use: 20 a minute from one
  address, then 429.
- A box the operator disabled gets 403 "box is disabled", once both secrets
  are proved. Leaving would free its name and show its hidden ledger rows. A
  box that is switched off (ADR 0036) may leave.
- A repeated request, after the box left or was released, gets 200 with
  `already_left`. The gateway knows the old token from the enrollment that
  issued it. So a producer whose first answer was lost can finish.
- `ct-agent leave` says what goes and what stays public. It reads the owner key
  on the terminal with the echo off, and takes no flag that carries it. The
  producer then types the box's name to confirm.
- It stops a running agent before it asks the gateway. The agent's calls drain
  for up to 5 s and it exits 0, which launchd and systemd leave alone. When a
  call runs longer, the command stops there and asks to be run again. An agent
  dropped by the gateway would exit 1, and the service would start it again and
  again.
- Until the gateway says that this box has left, the local files and the
  service stay as they are, and the message says what to do next. After that the
  service unit goes, and the command offers to delete the local files the way
  `ct-agent uninstall` does.
- Both commands keep the files and the service of another box on the same
  computer, such as one on a second gateway with its own `--config`. When that
  box's configuration is in `~/.communitytokens` or a folder below it, or its
  service runs from there, the folder stays and the leaving box's configuration
  alone goes. The same holds for the token and secrets of a `ct-exec` node,
  which `~/.communitytokens/exec` holds by default.
  A folder that `ct-agent` cannot read, or a `.json` file there that other
  accounts on the computer can read, may hold an enrollment and counts as one.

## Consequences

- A producer who lost either secret still asks the operator for
  `release-name`. `ct-agent uninstall` deletes the box token, so it names
  `ct-agent leave` before it asks.
- A box enrolled with `--no-save-token` leaves with `--token-stdin` or
  `--token-fd`, since its supervisor holds the token (ADR 0021).
- The box leaves the one gateway its configuration names. A box on another
  gateway is a box of its own.
- Coming back takes a new invite, so leaving is no way around `box-off`.
- The old owner key works for calls until the operator disables it.
- A browser tab that shares a model with the owner key takes no call after the
  leave, unless that key has a vouch of its own.
- The box's name stays in the public certificate logs, as after `release-name`
  (ADR 0004).
- A wrong owner key leaves the agent stopped. The message gives the command
  that starts it again.
- A gateway that runs an older release answers 404, and `ct-agent leave` then
  sends the producer to the operator.
- If the name has been enrolled by someone else before a lost answer is asked
  for again, the old secrets get the plain 403. The message names
  `ct-agent uninstall` for the files.
- `ct-agent` prints the command that ends a loaded service, as `uninstall`
  does, and runs none. The command names the service, since the unit file has
  gone by then. A service that was already failing goes on trying until the
  producer runs that command or logs out.

## Options turned down

- **The owner key alone.** It may sit in a browser's download, a note or a
  chat. Whoever reads it could remove the box and take its name.
- **The box token alone.** Whoever reads one file on the computer could remove
  the box for good. Today that file lets them serve it.
- **Reserving a name that left.** Released names are free today, and a
  reservation would need a rule for when it ends.
- **Disabling the old owner key.** Its showcase pages would lose the author who
  can update them, which ADR 0068 rules out.
- **Hiding the ledger rows.** They are the public count of the calls a box
  answered, and the network's totals rest on them.
