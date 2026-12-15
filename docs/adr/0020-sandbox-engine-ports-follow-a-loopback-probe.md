# 0020. The sandbox closes the engine ports only where a probe shows loopback still works

## Status

Proposed

## Context

ADR 0006 runs the tests on macOS inside `sandbox-exec`, which refuses Ollama's
port 11434, LM Studio's port 1234 and every address off the machine. The
profile in `check.sh` closed the two engine ports with a port-specific rule:
`(deny network-outbound (remote ip "localhost:11434") (remote ip "localhost:1234"))`.

Issue 177: on macOS 27.2.1 (build 26B131) a port-specific rule closes every
loopback port. Each test that dials its own loopback server gets EPERM, the
test stage fails, and the pre-push hook refuses every push from that Mac.
Measured on that build with one process that listens on `127.0.0.1:0` and
connects to itself:

| Engine rule in the profile | Result |
|---|---|
| none | connects |
| `remote ip "localhost:11434"` | EPERM |
| `remote tcp "localhost:11434"` | EPERM |
| `remote ip "*:11434"` | EPERM |

The sandbox language offers no other way to name one port, so on that build
the engine ports cannot be closed while loopback stays open.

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
  takes. The `closed` path is exercised on a macOS that confines the rule to
  its port.

## Options turned down

- Drop the engine rule everywhere: loses the guard on every Mac where it
  works.
- Refuse the engine ports in the Go test helpers: production code dials the
  engines directly (`internal/engine`), so a helper cannot cover every path.
- Run the tests in a Linux container on macOS: needs a container runtime that
  the laptops do not all have.
