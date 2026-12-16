# 0020. The sandbox closes the engine ports only where a probe shows loopback still works

## Status

Proposed

## Context

ADR 0006 runs the tests on macOS inside `sandbox-exec`, which refuses Ollama's
port 11434, LM Studio's port 1234 and every address off the machine. The
profile in `check.sh` closed the two engine ports with a port-specific rule:
`(deny network-outbound (remote ip "localhost:11434") (remote ip "localhost:1234"))`.

Issue 177: on macOS 27.2.1 (build 26B131) that profile refuses every
loopback port. Each test that dials its own loopback server gets EPERM, the
test stage fails, and the pre-push hook refuses every push from that Mac.

Measured on that build with one Perl process under `sandbox-exec`. It listens
on `127.0.0.1:0` and connects to that port, then connects to
`127.0.0.1:11434` and to `1.1.1.1:443`. EPERM is the sandbox's refusal; open
means the connection opened or the peer refused it. Every profile starts
`(version 1)(allow default)`. "Engine deny" is
`(deny network-outbound (remote ip "localhost:11434") (remote ip "localhost:1234"))`,
"loopback only" is `(deny network-outbound (remote ip "*:*"))` followed by
`(allow network-outbound (remote ip "localhost:*"))`.

| Profile | Own loopback port | 11434 | Off the machine |
|---|---|---|---|
| engine deny alone | open | EPERM | open |
| loopback only, then engine deny (the `check.sh` profile) | EPERM | EPERM | EPERM |
| loopback only | open | open | EPERM |
| loopback only, then a deny of 11434 alone | EPERM | EPERM | EPERM |
| loopback only, then `(deny network-outbound (remote tcp "localhost:11434"))` | EPERM | EPERM | EPERM |
| loopback only, then `(deny network-outbound (remote ip "*:11434"))` | EPERM | EPERM | EPERM |
| `*:*` deny, engine deny, then the `localhost:*` allow | open | open | EPERM |
| `(deny network-outbound (require-not (remote ip "localhost:*")))`, then engine deny | open | open | EPERM |

The engine rule works alone. When it follows the `localhost:*` allow, it
closes all of loopback. Each profile tried gives up one of three things: open
loopback, closed engine ports, or refused addresses off the machine. Other
macOS versions are unmeasured; the probe below decides on each Mac.

## Decision

- `check.sh` keeps the loopback profile and the engine rule apart
  (`SANDBOX_PROFILE`, `SANDBOX_ENGINE_DENY`).
- Before a sandboxed stage, `require_sandbox` runs a probe under the full
  profile: `/usr/bin/perl` listens on a loopback port and connects to it.
- The probe connects: the tests run under the full profile, with
  `CT_SANDBOX_ENGINE_PORTS=closed`.
- The probe gets EPERM: the tests run without the engine rule, with
  `CT_SANDBOX_ENGINE_PORTS=open`, and the stage prints a warning that names
  issue 177 and both ports.
- Every address off the machine stays refused in both cases.

## Consequences

- The test stage passes on macOS 27.2.1, and pushes from that Mac pass the
  pre-push hook with hooks on.
- On such a Mac a test can reach a running Ollama or LM Studio. The tests that
  probe the default engine addresses already skip when an engine answers.
- Each sandboxed stage costs one Perl start, a few milliseconds.
- `scripts/test/test_check.sh` checks the ports against
  `CT_SANDBOX_ENGINE_PORTS`, so the selftest covers whichever path the Mac
  takes. The `closed` path is exercised on a macOS where the full profile
  keeps loopback open.

## Options turned down

- Drop the engine rule everywhere: loses the guard on every Mac where it
  works.
- Refuse the engine ports in the Go test helpers: production code dials the
  engines directly (`internal/engine`), so a helper cannot cover every path.
- Run the tests in a Linux container on macOS: needs a container runtime that
  the laptops do not all have.
