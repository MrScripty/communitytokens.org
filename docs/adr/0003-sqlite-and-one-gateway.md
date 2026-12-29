# 0003. One gateway binary on one host keeps its state in SQLite

## Status

Proposed. Amended by ADR 0090: the web gets one page, on a host of its own, with the steward's powers
over the Showcase and no other.

## Context

The demo design (`docs/design/2026-12-10-demo-design.md`, "Parts") proposes
the gateway as "Go, one binary, SQLite" on one EC2 instance, serving the
landing page and API, the agent connection endpoint, the relay, keys, the
ledger and the cards. The demo plan's architecture repeats it: "One Go
module. A gateway (one binary, SQLite) runs on EC2 behind Caddy". The build
had one week and one operator, and the site stays up after the demo as a
public service (design item 11).

The demo plan's ledger ruled on 2026-12-10 that Tasks 3 and 4 may add store
methods and additive migrations, and that the admin CLI, a second process on
the database, takes its pragmas through the connection string.

## Decision

- `ct-gateway` is one Go binary. It serves the landing page and its APIs,
  every box host, the agent endpoint, the relay, keys, the ledger and the
  cards. Admin actions run on the server over SSH as `ct-gateway admin ...`;
  the web carries no admin token.
- It runs on one EC2 t4g.small (Ubuntu 24.04, arm64) in ca-central-1, behind
  Caddy (ADR 0004). It listens on 127.0.0.1:8080, and its internal routes
  listen on 127.0.0.1:8081, which Caddy asks for certificate approval and
  never proxies to.
- State lives in one SQLite file, `/var/lib/ct/ct.db`, through
  `modernc.org/sqlite`, a Go driver that needs no cgo, so every binary builds
  with `CGO_ENABLED=0`. Gates Task G1 pinned v1.63.0, and Task G7 brought
  build/demo to it when it merged the branches.
- The store opens the file in WAL mode with a 5-second busy timeout and
  foreign keys on. One connection per process serializes that process's
  writes, and the admin CLI is a second process on the same file.
- Migrations only add: tables and indexes are created when missing, and new
  columns arrive with defaults (`addedColumns` in `internal/store/store.go`).
  A rollback switches binaries and leaves the database as it is, so the
  previous binary must run beside the newer schema (critique item 11).
- Ledger rows hold counts and timings. Token counts come from the engine's own
  usage report and stay NULL when the engine reports none.
- Before it replaces the binaries, a deploy copies the database with SQLite's
  online backup into `/var/lib/ct/backups` and checks the copy.

## Consequences

- One process and one file: there is no database server to run, and a deploy
  is a binary switch and a restart.
- The host is a single point of failure. While it restarts or stops, every
  box shows offline and calls fail; agents reconnect by themselves when it
  returns.
- Growth means a larger instance; writes stay serialized within a process.
- Backups sit on the same volume as the database until the nightly copy to S3
  with a restore test, which comes after the demo (design, "After the demo").
- A migration that renames or drops a column breaks rollback and needs its own
  record.
