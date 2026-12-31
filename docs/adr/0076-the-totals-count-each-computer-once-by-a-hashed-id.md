# 0076. The network totals count each computer once, by a hashed id that stays private

## Status

Proposed

## Context

A producer can run two agents on one computer, each its own box: one that
shares a chat model and one that shares a transcription model, for example.
`/api/stats` added each box's card to the totals, so that computer's memory,
GPUs, video memory and GPU cores counted twice (#269). On 18 December 2026 the
live site counted one MacBook as two, 96 GB for its 48.

The gateway could not tell one computer from two. `boxes.machine_id` is a hash
of the chip, the memory and the system family, so two computers of one model
share it. Hostnames repeat as well.

On 28 December 2026 the maintainer accepted the plan on #269 with these
rulings:

- when one computer's boxes report different hardware, the totals take the
  largest value of each figure;
- the gateway stores a hashed id alone, the machine id stays on the computer,
  and the hash stays out of every API answer, the MCP tools and the activity
  journal;
- this record says what is stored, and that it goes when the box is released
  or leaves;
- the id stays apart from the device key (#17) and the owner key (#117).

## Decision

**The agent sends a keyed hash.** `ct-agent run` reads the operating system's
machine id: `/etc/machine-id` on Linux, `IOPlatformUUID` on macOS and
`MachineGuid` in the registry on Windows. It sends

    HMAC-SHA256(key: machine id, message: "communitytokens computer id " + gateway)

where `gateway` is the host of the address the agent dials, in lower case, with
its port unless that is 443.
This is the use the
[machine-id manual](https://www.freedesktop.org/software/systemd/man/latest/machine-id.html)
asks for. The agent takes the address from its own configuration and never
from the gateway, so one gateway cannot ask for the value another one holds.

- Any account on the computer can read the three ids. It needs no permission,
  no prompt and no program that stays running: on a Mac `ioreg` runs once at
  start and ends.
- The agent puts the machine id in no message, no output and no file, and the
  hash in its message to the gateway alone.
- An agent that finds no usable id sends none, says so in its output when it
  starts and serves as before.
- In a container the agent sends none. An image can hold a machine id from the
  day it was built, and every computer that runs the image would share it. The
  agent knows a container by the marks of Docker, Podman, Kubernetes and
  systemd, and by the variable `container` that several runtimes set.

**The id travels beside the card.** It is a field of the connection's first
`hello` frame. The gateway saves the card whole, during enrollment too, and
many views read it, so a field of the card would need each of them to leave it
out. Enrollment sends no id.

**What is stored.** One column, `boxes.computer_id`, holds the 64 hex digits of
the hash. A value in another form is stored as none, so a raw machine id that
some other agent sent by mistake is dropped.

- Each connection sets it anew, and an older agent, which sends none, clears
  it.
- Confirming a new enrollment for the box clears it, since the box may now
  stand on another computer.
- It goes with the box's row when the operator releases the box or its
  producer runs `ct-agent leave`.

**The totals group by it.** `/api/stats` takes the largest value of each
hardware figure among the boxes with one id, and then adds the computers up:
once over the boxes online, and once over every enrolled box. A box with no id
is a computer of its own. Counts of boxes, models, calls and tokens stay as
they were, and so do cards, badges and the leaderboard, which are about one
box each.

## Consequences

- The gateway cannot turn the hash back into the machine id, which is 128 bits
  long, too many to try in turn, and two gateways cannot match their values. The
  hash is still a lasting mark of one computer on one gateway.
- A nightly backup taken while the box was enrolled holds the hash until that
  copy expires, up to 407 days (ADR 0061), as it does the rest of the row.
- The totals themselves say something. A reader who adds up the public cards
  and gets more than the totals learns that some boxes share a computer, and on
  a small network can work out which.
- A box can send any id, as it can send any card. To name another computer it
  needs that computer's machine id, which no gateway holds, or its hash, which
  the gateway shows nowhere. Then it can hide its own hardware behind that computer's or raise that computer's figures as far as
  its own card would have raised the totals. It cannot lower them, and no answer
  tells it more than the totals do.
- Computers copied from one disk image share a machine id until each gets its
  own, and count as one until then. So do computers that run one container image
  with a machine id in it, under a runtime that leaves none of the marks above.
- These count more than once, as before: a computer that runs several boxes with
  an agent older than this record, or in containers; Windows and a Linux on it
  under WSL; and boxes that reach one gateway by two addresses.
- A box counts by itself in the totals of every enrolled box from its enrollment
  until its agent first connects.
- A computer whose system is installed again counts twice while a box from
  before stays enrolled. That affects the totals of every enrolled box alone.

## Options turned down

- **Group by `machine_id` or the hostname.** Two computers of one model, or with
  one default name, would count as one.
- **Leave out a computer's boxes unless their hardware agrees.** The cards of
  one computer can differ, by agent version or by the GPUs a process may see.
- **Take the newer card.** The totals would depend on which box connected last.
- **Send the raw machine id over TLS and hash it at the gateway.** The manual
  asks that it never leave the computer, and every gateway would see one value.
- **Let the gateway name itself in `welcome`.** A gateway could then name another
  and collect the ids that other one holds.
- **Use the device key or the owner key.** Both are planned for each box, so two
  boxes on one computer would hold two.
