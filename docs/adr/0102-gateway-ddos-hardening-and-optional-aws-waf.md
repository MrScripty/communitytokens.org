# 0102. Gateway DDoS hardening and optional AWS WAF

## Status

Proposed.

## Context

Each Community Tokens gateway runs Caddy in front of `ct-gateway` on one Linux host (an EC2 `t4g.small` on AWS, or any
Linux host under #493). Per-endpoint limits already guard `/v1`, `/mcp`, `/api/keys`, `/api/enroll`, `/api/invites`,
`/api/presence`, `/api/showcase/entries`, `/api/desk` and room writes. Four gaps remained at the edge, web server and
kernel layers:

1. `deploy/Caddyfile` set neither `servers` timeouts (`read_header`, `idle`) nor `max_header_size`, leaving the TLS
   front open to slow-header connections and oversized request headers.
2. `ct-gateway` left `MaxHeaderBytes` at Go's 1 MiB default, capped zero concurrent public TCP connections, and placed
   zero per-address flood ceiling on unauthenticated reads, binary downloads (`/dl/*`, `/install.sh`) or WebSocket
   handshakes (`/agent/connect`, `/agent/browser`, `/exec/connect`).
3. `clientIP` trusted loopback alone and took the final `X-Forwarded-For` entry. Placing an Application Load Balancer
   (ALB), AWS WAF or external reverse proxy in front of Caddy made every caller appear under the proxy's address.
4. `deploy/remote.sh` installed zero kernel `sysctl` tuning for SYN cookies, listen backlogs, socket orphans or ICMP
   redirect rejection.

On AWS, Shield Standard is already active at \$0 on Elastic IPs and Route 53. AWS WAF cannot attach directly to an EC2
instance: it requires an ALB or CloudFront in front of the host, adding monthly AWS cost and AWS-specific resources.
Per #493, a gateway must remain portable to non-AWS hosts, so AWS WAF stays strictly optional beside portable host and
gateway hardening.

## Decision

- **Caddy edge hardening (`deploy/Caddyfile`).** The global `servers` block sets `read_header 10s`, `idle 120s` and
  `max_header_size 64KiB`. `read_body` stays unset so 10 MiB uploads and long-lived WebSocket upgrades are untouched.
  Two optional glob imports (`/etc/caddy/trusted-proxies.conf*` inside `servers`, `/etc/caddy/edge-proxy.conf*` at the
  bottom) allow an operator to attach an external reverse proxy or AWS ALB without modifying `/etc/caddy/Caddyfile`,
  which deploys replace.
- **Gateway server limits and trusted proxies (`cmd/ct-gateway/main.go`, `internal/gateway/hardening.go`).** Both HTTP
  listeners tighten `MaxHeaderBytes` to 64 KiB while leaving `WriteTimeout` at zero for streamed answers. The public
  listener caps concurrent TCP connections through `--max-conns` (default 4096; `0` disables the cap). `--trusted-proxies`
  (and `CT_TRUSTED_PROXIES`, loaded optionally via `EnvironmentFile=-/etc/ct/gateway.env` in `deploy/ct-gateway.service`)
  names CIDR blocks or IP addresses that `clientIP` peels off `X-Forwarded-For` from right to left behind Caddy, while
  ignoring spoofed leftmost entries and untrusted peers.
- **Bounded-memory per-IP flood limits (`internal/gateway/hardening.go`).** `Gateway.ServeHTTP` enforces an O(1) LRU
  token-bucket limiter capped at 16,384 tracked addresses so a high-cardinality flood cannot exhaust memory on a 2 GiB
  host:
  - General public requests: 600/minute per address by default, adjusted live with `ct-gateway admin ip-rate`
    (10 to 60,000/minute, or `--clear`).
  - Binary downloads (`/dl/*`): 60/minute per address (allowing a shared workshop network to install `ct-agent`
    simultaneously while capping single-address bandwidth abuse).
  - WebSocket handshakes (`/agent/connect`, `/agent/browser`, `/exec/connect`): 60/minute per address (burst 20).
  The internal TLS-ask listener (`127.0.0.1:8081`) sits outside this limiter.
- **Portable kernel `sysctl` hardening (`deploy/ct-hardening.sysctl`).** Uploaded by `deploy/deploy.sh` and installed to
  `/etc/sysctl.d/99-ct-hardening.conf` by `deploy/remote.sh` (with rollback support). Enables SYN cookies, enlarges SYN
  and listen backlogs to 4096, trims `tcp_synack_retries` to 2 and `tcp_fin_timeout` to 15, enables RFC 1337 TIME_WAIT
  assassination protection, caps socket orphans at 8192, uses loose reverse-path filtering (`rp_filter = 2`) for
  multi-homed bare-metal safety, and drops ICMP redirects and source routes.
- **Opt-in AWS WAF and regional ALB (`deploy/aws/create-waf.sh`).** Provisions an idempotent regional AWS WAFv2 WebACL
  and internet-facing ALB in the gateway's own AWS region (preserving ADR 0062 regional isolation) with an ACM wildcard
  certificate (`<domain>` and `*.<domain>`):
  - WAF rules: per-IP rate-based rule (default 2,000 requests per 5 minutes), `AWSManagedRulesAmazonIpReputationList`,
    `AWSManagedRulesKnownBadInputsRuleSet`, and `AWSManagedRulesCommonRuleSet` with `SizeRestrictions_BODY` overridden to
    `Count` so 10 MiB transcription and showcase uploads pass through.
  - Zero-PII logging: every rule and the WebACL itself set `SampledRequestsEnabled=false` so AWS WAF never retains
    sampled `Authorization` headers, cookies or request bodies.
  - ALB sets `idle_timeout.timeout_seconds=600`, `routing.http.drop_invalid_header_fields.enabled=true` and
    `routing.http.xff_header_processing.mode=append`, forwards HTTPS:443 to Caddy's VPC-only `:8088` listener, and
    forwards `/.well-known/acme-challenge/*` on HTTP:80 to Caddy so local certificate renewal continues.
  - Explicit lifecycle flags: `--dry-run`, `--cutover` (refused until ACM cert is `ISSUED`), `--lock-origin` (revokes
    public 80/443 on the EC2 security group while leaving SSH port 22 untouched per ADR 0073), `--direct` (rollback to
    Elastic IP and direct Caddy) and `--status`. Route 53 writes pass through `change_dns`, guarding the hub's records
    against regional target runs.

## Consequences

- Every gateway (AWS or bare metal) gains edge timeouts, 64 KiB header caps, a 4,096-connection cap, bounded-memory
  per-IP flood limits and kernel SYN-flood hardening on the next deploy at \$0 extra cost.
- An operator who wants edge volumetric and managed-rule filtering on AWS can enable it per gateway with
  `deploy/aws/create-waf.sh` and roll back to direct Elastic IP routing with `--direct`.
- Enabling AWS WAF adds ongoing AWS charges (regional ALB, WAFv2 WebACL, rule groups and data processing) and places
  TLS termination for public visitors at ACM instead of Caddy's on-demand Let's Encrypt store.
- Operators behind a shared venue network can raise `admin ip-rate` live alongside `admin key-rate` before a meetup.

## Options turned down

- **CloudFront in front of EC2.** CloudFront's default origin response timeout (30 s, capped at 60 s without a quota
  increase) conflicts with 10-minute streamed chat answers and long-lived SSE connections, and routes regional gateways
  through global edge configuration instead of keeping each region self-contained (ADR 0062).
- **Mandatory AWS WAF for every gateway.** Violates #493's portability rule and imposes recurring AWS costs on
  volunteer-run community gateways.
- **Unbounded in-memory per-IP maps.** A distributed flood across hundreds of thousands of source addresses would
  exhaust the 2 GiB memory of a `t4g.small` instance before the limiter helped.

