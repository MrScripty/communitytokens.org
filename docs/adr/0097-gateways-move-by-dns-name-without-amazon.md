# 0097. Gateways move by DNS name without Amazon

## Status

Proposed. It builds on ADR 0061 (nightly off-server backups), ADR 0062 (regional gateways), ADR 0073 (SSH access), and ADR 0090 (steward mail alerts).

## Context

The Vancouver hub and the Frankfurt and Singapore gateways run on AWS EC2 `arm64` instances. Several operational paths tied the gateway to Amazon:

- `deploy/aws/infra.env`, `frankfurt.env`, `singapore.env`, and `deploy/aws/known_hosts` stored literal Elastic IP addresses, and `deploy/target.sh`, `deploy/deploy.sh`, and `deploy/admin.sh` connected over SSH to `ELASTIC_IP`.
- `scripts/build.sh` and `deploy/remote.sh` built and installed `ct-gateway` and Caddy for `linux/arm64` alone, whereas many Canadian hosting providers, colocations, and on-premises servers run `x86-64`.
- `deploy/ct-backup.sh` and `deploy/restore-check.sh` relied on EC2 instance metadata (IMDSv2) and AWS S3/STS endpoints alone.
- `deploy/ct-alert.sh` delivered steward notifications through AWS SNS with an EC2 instance role alone.
- Firewall rules existed only as an AWS security group in `deploy/aws/create-infra.sh`.
- `ct-agent` accepted raw IP addresses in `--server`, and `web/security.html` omitted where the gateway runs.

Sev set the rule on 28 December 2026: every gateway is reached by its DNS name, never by an IP address, and the gateway must be able to move from Amazon to any Canadian host, colocation, or on-premises server in an afternoon.

## Decision

1. **DNS names everywhere, zero gateway IPs in code or settings.**
   - `deploy/target.sh`, `deploy/deploy.sh`, and `deploy/admin.sh` connect to `SSH_USER@SSH_HOST` (validated as a DNS hostname, with `-o CheckHostIP=no` and optional `SSH_PORT`) and pin host keys under the gateway's DNS name.
   - Non-AWS hosts live in `deploy/targets/` (`hub.env` or `NAME.env`, plus optional `.backup.env`, `.alert.env`, and `known_hosts`) with zero AWS IDs required. Existing `deploy/aws/` files drop `ELASTIC_IP` in favour of `SSH_HOST`, and `deploy/aws/create-infra.sh` pins keys by DNS name.
   - `ct-agent` (`checkServer`) and `deploy/install.sh` require a DNS hostname for `https://` gateway URLs, loopback aside, refusing IPv4, IPv6, and numeric IP literals. `ct-agent` bumps from `0.1.34` to `0.1.35`.
   - `TestNoHardcodedGatewayIPs` scans `cmd/`, `internal/`, `web/`, `deploy/`, and `scripts/` on every test run and fails on any public IP address.
2. **Both `linux/arm64` and `linux/amd64` gateway builds.**
   - `scripts/build.sh` builds `ct-gateway-linux-arm64` and `ct-gateway-linux-amd64` reproducibly and lists both in `SHA256SUMS`.
   - `deploy/deploy.sh` uploads both, and `deploy/remote.sh` detects `uname -m` on the target host to install the matching gateway binary and matching pinned Caddy `v2.11.9` archive (verified by SHA-256 and SHA-512 for each architecture).
3. **Provider-independent backups, alerts, and firewall.**
   - `deploy/ct-backup.sh` accepts optional `BACKUP_ENDPOINT` (`https://` DNS hostname, path-style `/${BACKUP_BUCKET}/${key}`) and `BACKUP_CREDENTIALS_FILE` (mode `0600`/`0400`, passed to `curl -K -` on stdin) alongside the existing AWS instance-role path. `deploy/restore-check.sh` honours `BACKUP_ENDPOINT` without calling AWS STS.
   - `deploy/ct-alert.sh` accepts `ALERT_SMTP_URL` (`smtps://` or `smtp://` with `--ssl-reqd --tlsv1.2`) and `ALERT_CREDENTIALS_FILE` (mode `0600`/`0400`, holding `SMTP_USER`, `SMTP_PASS`, `SMTP_TO`, and `SMTP_FROM`, passed on stdin) beside AWS SNS, keeping credentials and the steward's address out of git, argv, and logs. `deploy/remote.sh` reports status for both transports.
   - `deploy/firewall.sh` configures `ufw` on Ubuntu hosts with the same rules as the AWS security group (TCP 80 and 443 open, SSH restricted to operator CIDRs, default deny incoming/routed, allow outgoing), adding SSH rules before enabling the firewall and supporting `--dry-run`.
4. **Move runbook and site transparency.**
   - `docs/operations.md` adds "Moving the gateway", covering TTL lowering, firewall, deploying, copying `ct.db` and `receipt-ed25519.key` together, switching DNS (including wildcard records and moving off Route 53), verifying box reconnects, updating `/security`, keeping the old server stopped for one week, rolling back, and on-premises hosting (ports 80/443, dynamic DNS, power/network cuts, off-site backups).
   - `web/security.html` states where the hub and regional gateways run today.

## Consequences

- `dist/` grows by one statically linked `ct-gateway-linux-amd64` binary, uploaded with every deploy so `SHA256SUMS` checks stay strict on both architectures.
- Moving any gateway off AWS requires zero code changes: add a target file in `deploy/targets/`, pin the host key by DNS name, run `deploy/firewall.sh`, and follow "Moving the gateway".
- Existing AWS deployments continue working unchanged after updating `known_hosts` to DNS names; AWS `create-infra.sh`, `create-backup.sh`, and `create-alerts.sh` stay supported.
- Rehearsing an actual move on a non-AWS `x86-64` host and recording downtime remains an operator rehearsal step in `#493`.

## Options turned down

- **Uploading only one gateway binary per deploy.** `remote.sh` runs `sha256sum --check --strict SHA256SUMS` against the full manifest; shipping both binaries keeps one verifiable release bundle for every host architecture.
- **Putting the steward's SMTP recipient address in `alert.env`.** That would commit a personal email address into a public repository; keeping `SMTP_TO` inside the server-only `0600` credentials file matches ADR 0090's privacy boundary.
- **Allowing SSH from `0.0.0.0/0` in `deploy/firewall.sh`.** Requiring explicit non-zero operator CIDRs preserves the existing SSH exposure rule from ADR 0073.

