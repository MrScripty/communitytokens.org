# 0004. Caddy issues each box's certificate on demand, approved by the gateway

## Status

Proposed

## Context

Every enrolled computer gets its own name, `<box>.communitytokens.org` (demo
design, item 3), and Route 53 A records point the apex and
`*.communitytokens.org` at the gateway's Elastic IP. Names appear at
enrollment, so their certificates cannot be listed in advance. The demo
design ("Parts") proposes "Caddy in front for HTTPS: a certificate for
communitytokens.org, and one per enrolled box name on demand, approved by the
gateway, so no DNS credentials sit on the server."

The demo plan's ledger ruled on Task 7 (2026-12-10): "Caddy is the newest
release at least 14 days old, downloaded from its GitHub release for
linux/arm64 and verified by sha256 against the release checksums before
install; no ACME email (no personal data to the CA); Caddy runs as its own
user; on_demand ask -> http://127.0.0.1:8081/internal/tls-ask; www redirects
to the apex; flush_interval -1 on the reverse proxies." A later Task 7 ruling
made every Caddy logger delete the secrets a request carries.

## Decision

- Caddy 2.11.9 for linux/arm64, installed by `deploy/remote.sh` once its
  SHA-256 and SHA-512 match the release's checksums. It runs as the `caddy`
  user, and only that user and root can open its admin socket.
- Certificates come from Let's Encrypt over ACME, with no account email.
- `deploy/Caddyfile` gives the apex its own site and redirects `www` to the
  apex. Every other host gets its certificate on its first visit through
  `on_demand_tls` with `ask http://127.0.0.1:8081/internal/tls-ask`, which the
  gateway's internal listener answers with 200 only for the apex, `www` and
  enrolled boxes.
- Caddy proxies to the gateway on 127.0.0.1:8080 with `flush_interval -1`, so
  streamed answers pass through as they arrive.
- Caddy serves HTTP/1.1 and HTTP/2; UDP 443 is closed at the firewall.
- Every Caddy logger writes through a filter that deletes the
  `Authorization`, `X-Browser-Secret`, `X-Redeem-Secret` and `X-Enroll-Code`
  headers and the `code` query parameter. Caddy keeps no access log.

## Consequences

- The server holds no DNS credentials, and a box needs no DNS change to go
  live.
- The first visit to a new box name waits while Caddy obtains its
  certificate, and each new name counts against Let's Encrypt's issuance
  limits for the domain.
- Task 7's review deferred three items: the ask endpoint is unthrottled,
  certificates stay after `release-name`, and the site sends no HSTS header.
- The nightly smoke checks that the apex certificate stays valid for more
  than 14 days.
- Caddy's version and checksums are pinned in `deploy/remote.sh`, outside
  Dependabot's reach, so an upgrade is a hand edit under the 14-day rule.

## Options turned down

- One wildcard certificate for `*.communitytokens.org` through a DNS
  challenge: it puts DNS credentials on the server (demo design, "Parts").
