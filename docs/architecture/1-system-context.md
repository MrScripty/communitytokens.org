# System context

Community Tokens lets people share the language model on their own computer with others over the internet. A small program on the producer's computer calls out to a server Community Tokens runs in Canada and keeps that line open; a consumer's question travels down the line to the producer's computer, and the answer comes back the same way. Community Tokens is an initiative under the Economy of Wisdom Foundation, a not-for-profit society.

This page is level 1 of the C4 model: the whole system as one box, the people who use it, and the outside systems it relies on. [2-containers.md](2-containers.md) opens the box, and [README.md](README.md) lists the whole set.

## The picture

Dark blue boxes are people, the blue box inside the dashed boundary is Community Tokens, and grey boxes are software run by others. ct-agent runs on the producer's computer too; at this level it sits inside the Community Tokens box. The dotted arrow is a link that exists only when the operator sets it. The number on each arrow is its row in [Every relationship](#every-relationship).

```mermaid
flowchart LR
  subgraph people["People"]
    producer["Producer<br/>shares a language model<br/>on a computer they own"]
    consumer["Consumer<br/>uses shared models<br/>with an API key"]
    operator["Operator<br/>deploys releases and<br/>runs admin commands"]
  end

  subgraph ctb["Community Tokens, an initiative under the Economy of Wisdom Foundation"]
    ct["Community Tokens<br/>pages, gateway, Caddy, ct-agent<br/>communitytokens.org"]
  end

  subgraph producerpc["Producer's computer"]
    engine["Ollama or LM Studio<br/>language model engine"]
  end

  subgraph consumerpc["Consumer's computer"]
    client["OpenAI-compatible client<br/>curl, openai Python library"]
  end

  subgraph online["Online services run by others"]
    aws["AWS ca-central-1<br/>EC2 server, Elastic IP, Route 53"]
    le["Let's Encrypt<br/>certificate authority"]
    github["GitHub<br/>repository, CI, Caddy release"]
    apt["Ubuntu package mirror"]
    stripe["Stripe<br/>Donate link, unset today"]
  end

  producer -->|"(1) enrolls a computer, HTTPS"| ct
  producer -->|"(2) runs the install command, HTTPS"| ct
  ct -->|"(3) ct-agent calls the engine, loopback HTTP"| engine
  consumer -->|"(4) key, dashboard, messenger, HTTPS"| ct
  consumer -->|"(5) uses"| client
  client -->|"(6) /v1 calls with a key, HTTPS"| ct
  operator -->|"(7) deploy and admin, SSH"| ct
  operator -->|"(8) create-infra.sh, aws CLI"| aws
  operator -->|"(9) push, release gate reads"| github
  ct -->|"(10) runs on EC2, DNS in Route 53"| aws
  ct -->|"(11) certificates, ACME"| le
  ct -->|"(12) Caddy download, HTTPS"| github
  github -->|"(13) nightly smoke checks, HTTPS"| ct
  ct -->|"(14) sqlite3 when missing, apt"| apt
  ct -.->|"(15) link shown only when set"| stripe

  classDef person fill:#08427b,stroke:#052e56,color:#ffffff
  classDef system fill:#1168bd,stroke:#0b4884,color:#ffffff
  classDef ext fill:#8c8c8c,stroke:#6b6b6b,color:#ffffff
  class producer,consumer,operator person
  class ct system
  class engine,client,aws,le,github,apt,stripe ext
  style people fill:#ffffff,stroke:#08427b
  style ctb fill:#eef4fb,stroke:#1168bd,stroke-dasharray:5 5
  style producerpc fill:#f4f4f4,stroke:#8c8c8c
  style consumerpc fill:#f4f4f4,stroke:#8c8c8c
  style online fill:#f4f4f4,stroke:#8c8c8c
```

## What sits inside the box

Community Tokens is four pieces of software. Three are built from its repository; the fourth, Caddy, is a pinned release that the repository configures (`deploy/remote.sh:35-40`):

- the pages: the landing page, the dashboard and the messenger, embedded in the gateway program (`web/web.go:42`, `web/messenger.go:33`, `cmd/ct-gateway/main.go:117-118`);
- the gateway, one Go program with a SQLite database, on one AWS server (`cmd/ct-gateway/main.go:24`, `:103-120`);
- Caddy, which holds the certificates, passes requests for `communitytokens.org` and every box host to the gateway on the same server, and answers `www.communitytokens.org` itself with a permanent redirect to `communitytokens.org` (`deploy/Caddyfile:38-42`, `:45-47`, `:50-57`);
- ct-agent, which each producer installs on their own computer (`deploy/install.sh:2-10`).

The box therefore spans two kinds of place: the server on AWS and every producer's computer. [4-deployment.md](4-deployment.md) shows where each piece runs.

## How a producer's computer is reached

A laptop at home can answer calls from the internet because ct-agent calls out once and holds that connection open; requests come back down the same connection.

1. ct-agent opens no listening port: its code has no `net.Listen`, `ListenAndServe` or `http.Serve` outside tests (search of `cmd/ct-agent`, `internal/agent`, `internal/engine`, `internal/hw` and `internal/proto`).
2. `ct-agent run` dials one WebSocket to `wss://communitytokens.org/agent/connect`. The dial carries the box token in an `Authorization: Bearer` header and `User-Agent: ct-agent/<version>` (`internal/agent/agent.go:47`, `:960-967`).
3. Caddy on the server ends TLS and passes the connection to the gateway on `127.0.0.1:8080`, with `flush_interval -1` so streamed bytes pass as they arrive (`deploy/Caddyfile:38-42`). The gateway accepts it at `/agent/connect` once the token's hash matches a box (`internal/gateway/api.go:104`, `internal/gateway/hub.go:287-300`).
4. The agent sends a `hello` frame with its card (the computer's name, its hardware, the engine's name, version and address, the shared models, and the agent version) and waits for `welcome` (`internal/proto/frame.go:29-50`; `internal/agent/agent.go:821`, `:985-996`).
5. The gateway answers a consumer's `GET /v1/models` itself, from the box's latest card, and sends the agent nothing (`internal/gateway/proxy.go:195-197`, `:223-240`). For each `POST /v1/chat/completions` it sends a `req` frame down the connection (`internal/gateway/proxy.go:213-216`; `internal/gateway/hub.go:562`). The agent accepts only the model list and chat completions and refuses any other request (`internal/agent/agent.go:1075-1091`, `:1120-1130`). It passes a chat to the engine on a loopback address as `POST /v1/chat/completions`, or, for an Ollama model it serves with thinking off, as Ollama's native `POST /api/chat`, and streams the answer back as `head`, `body` and `end` frames (`internal/agent/agent.go:797`, `:804-817`, `:1247-1249`, `:1254`, `:1266-1295`; `internal/agent/ollama_native.go:308-316`, `:403`).
6. Two HTTP clients reach the engine. Relayed chats, the read of each shared model's details for ThinkOff (`/api/show`) and the native chat check go through the agent's engine client, which connects only to loopback addresses, uses no proxy and follows no redirect (`internal/agent/agent.go:273-285`, `:345`, `:558-566`, `:773-805`; `internal/agent/ollama_native.go:356`). Detection at enroll and at the start of `run` (`/api/version`, `/api/tags`, `/api/ps` and `/api/show` on Ollama, `/v1/models` on LM Studio) goes through Go's default HTTP client, which has no loopback-only dialer and follows redirects (`internal/engine/engine.go:58-80`; `internal/agent/agent.go:524-526`, `:768`). The address it starts from is on 127.0.0.1: a fixed default, or one the agent checks first (`internal/engine/engine.go:20-21`; `internal/agent/agent.go:257-268`, `:521`, `:746`).

[3-components-agent.md](3-components-agent.md) covers the agent's parts, and [5-dynamic-chat-call.md](5-dynamic-chat-call.md) follows one call from end to end.

## People and outside systems

| Element | Kind | What it is | Source |
|---|---|---|---|
| Producer | Person | Someone who shares a language model engine on a computer they own. They start on the landing page with an invite, run the install command it gives, and leave `ct-agent run` serving. | `web/index.html:114-220`; `deploy/install.sh:2-10`; `internal/gateway/enroll.go:210-279` |
| Consumer | Person | Someone who uses a shared model. They take an API key from the landing page, then call a box from their own code, from the dashboard's Try it, or in the messenger. | `web/index.html:222-273`; `internal/gateway/api.go:362-402`; `web/dashboard.js:1269-1275`; `web/chat/messenger.js:908-914` |
| Operator | Person | Whoever holds the server's SSH key and the AWS profile; Sev today. Creates the AWS resources, deploys releases and runs the admin commands. | `deploy/aws/create-infra.sh:10`; `deploy/deploy.sh:6-9`; `deploy/admin.sh:1-12`; `internal/gateway/admin.go:14` |
| Community Tokens | The system | The pages, the gateway with its database, Caddy, and ct-agent. | `cmd/ct-gateway/main.go:103-120`; `deploy/Caddyfile:38-57`; `cmd/ct-agent/main.go:23-33` |
| Ollama or LM Studio | Outside system, on the producer's computer | The language model engine. ct-agent looks for Ollama at `http://127.0.0.1:11434`, then LM Studio at `http://127.0.0.1:1234`. | `internal/engine/engine.go:20-28` |
| OpenAI-compatible client | Outside system, on the consumer's computer | Any program that speaks the OpenAI chat completions API. The landing page shows two, filled in with the new key: a `curl` command and the `openai` Python library. | `web/app.js:432-455`; `internal/gateway/proxy.go:156-160` |
| AWS | Outside system | Region `ca-central-1` (Canada): one EC2 `t4g.small` server (Ubuntu 24.04, arm64, 20 GB disk), an Elastic IP, a security group, and Route 53 records for `communitytokens.org` and `*.communitytokens.org`. | `deploy/aws/create-infra.sh:2-5`, `:13`, `:38-56`, `:61-79` |
| Let's Encrypt | Outside system | The certificate authority Caddy uses, with no account email. | `deploy/Caddyfile:7-8` |
| GitHub | Outside system | Holds the private repository `economyofwisdom/communitytokens.org`, runs CI on every push and the nightly checks, and hosts the Caddy release the server installs. | `deploy/deploy.sh:49`; `.github/workflows/ci.yml:23-26`; `.github/workflows/nightly.yml:17-21`; `deploy/remote.sh:235` |
| Ubuntu package mirror | Outside system | The package source the server's Ubuntu image comes set up with; we haven't found apt settings in the repository. | `deploy/remote.sh:258-262` |
| Stripe | Outside system, optional | Hosts a payment link for a Donate button. The gateway accepts only a `buy.stripe.com` or `donate.stripe.com` link, and production starts the gateway without one. | `cmd/ct-gateway/main.go:87-88`; `internal/gateway/api.go:797-814`; `deploy/ct-gateway.service:15` |

## Every relationship

| # | From | To | Protocol and port | What crosses it | Source |
|---|---|---|---|---|---|
| 1 | Producer | Community Tokens | HTTPS, TCP 443, in a browser | Up: the invite, a box name, an optional display name and location, an optional owner key, then the confirmation code ct-agent prints. Down: the install command with the enrollment code, a browser secret, the facts of the computer that redeemed the code, and the owner key, shown once. | `web/app.js:121-129`, `:171`, `:288`; `internal/gateway/api.go:88`, `:90-91`; `internal/gateway/enroll.go:210-279`, `:386-501` |
| 2 | Producer | Community Tokens | HTTPS, TCP 443, `curl` in a terminal | `GET /install.sh`, `/dl/SHA256SUMS` and `/dl/ct-agent-<os>-<arch>`. The script checks the SHA-256, installs to `~/.communitytokens/bin`, then runs `ct-agent enroll` with the code and `ct-agent run`. | `deploy/install.sh:85-88`, `:96-106`, `:117-119`; `internal/gateway/api.go:102-103` |
| 3 | Community Tokens (ct-agent) | Ollama or LM Studio | HTTP on a loopback address: `127.0.0.1:11434` or `127.0.0.1:1234` | At enroll and at the start of `run`: the engine's version, model list and model details, read through Go's default HTTP client; on Ollama, each shared model's details again and, when one turns thinking off, a native chat check, through the agent's loopback-only engine client. Per call: the chat request with its prompt, as `POST /v1/chat/completions`, or as Ollama's native `POST /api/chat` for a model the agent serves with thinking off; the answer streams back. A consumer's model list request stops at the gateway. | `internal/engine/engine.go:20-21`, `:58-80`, `:86-118`; `internal/agent/agent.go:273-285`, `:524-526`, `:558-566`, `:768-805`, `:1247-1254`; `internal/agent/ollama_native.go:356`, `:403`; `internal/gateway/proxy.go:195-197` |
| 4 | Consumer | Community Tokens | HTTPS, TCP 443, in a browser | `POST /api/keys` with `"accept": true` and a private label; the key comes back once. The dashboard reads `/api/stats`, `/api/boxes`, `/api/activity` and `/api/ledger`. The messenger and the dashboard's Try it send chat calls with the key to `<box>.communitytokens.org/v1/chat/completions`. | `web/app.js:386`; `internal/gateway/api.go:93-98`; `web/dashboard.js:1269-1275`; `web/chat/messenger.js:908-914` |
| 5 | Consumer | OpenAI-compatible client | Outside the system | The key and a box's API address, which the landing page writes into its `curl` and Python examples. | `web/app.js:412-455` |
| 6 | OpenAI-compatible client | Community Tokens | HTTPS, TCP 443, to `<box>.communitytokens.org` | `GET /v1/models` and `POST /v1/chat/completions` with `Authorization: Bearer ctk_your_key`. The answer comes back as JSON or as a server-sent event stream. Each key gets 20 chat calls in any minute and 200 in any 24 hours. | `internal/gateway/proxy.go:59-60`, `:117-137`, `:139-221`, `:294-308` |
| 7 | Operator | Community Tokens | SSH, TCP 22, as `ubuntu`, host key pinned in `deploy/aws/known_hosts`; HTTPS GETs | `deploy.sh` uploads a release and starts a deploy job. `admin.sh` runs `ct-gateway admin` with one of `invite`, `pause-keys`, `key-rate`, `disable-key`, `disable-box` or `release-name`; an invite prints once on the operator's terminal. After a deploy, `deploy.sh` reads `/api/boxes`, `/install.sh` and `/dl/SHA256SUMS` over HTTPS. | `deploy/aws/create-infra.sh:88`; `deploy/deploy.sh:97-108`, `:267-276`, `:306-311`; `deploy/admin.sh:30-39`; `internal/gateway/admin.go:14-21` |
| 8 | Operator | AWS | HTTPS through the `aws` CLI, profile `communitytokens` | `create-infra.sh` imports the SSH public key and creates the security group, the server, the Elastic IP and the two DNS records. A GET of `checkip.amazonaws.com` reads the operator's address for the SSH rule. | `deploy/aws/create-infra.sh:10-21`, `:24-79`; `deploy/deploy.sh:138` |
| 9 | Operator | GitHub | git to the `origin` remote; HTTPS through `gh api` | Pushes; `git fetch` and `git ls-remote` to prove the commit is pushed; two kinds of read-only GET, every page of the commit's `ci-status` check runs and of its workflow runs, which make up the release gate. | `CLAUDE.md:45`; `deploy/deploy.sh:162-163`, `:176-177`, `:184`, `:205` |
| 10 | Community Tokens | AWS | Hosting; DNS | The server runs on the EC2 instance, behind a security group with TCP 80 and 443 open to all and TCP 22 open to the operator's address. Route 53 answers `communitytokens.org` and `*.communitytokens.org` with the Elastic IP (TTL 300), so every box name reaches the same server. | `deploy/aws/create-infra.sh:38-56`, `:73-75` |
| 11 | Community Tokens (Caddy) | Let's Encrypt | ACME over HTTPS | Certificate requests for `communitytokens.org` and `www.communitytokens.org`, and for each box host on its first visit once the gateway's ask endpoint answers 200 for that name. | `deploy/Caddyfile:7-14`, `:38-57`; `internal/gateway/api.go:225-246` |
| 12 | Community Tokens (deploy job on the server) | GitHub | HTTPS | Caddy 2.11.9 for linux/arm64, checked against a pinned SHA-256 and SHA-512, fetched only when the installed Caddy is another version. | `deploy/remote.sh:35-40`, `:229-246` |
| 13 | GitHub (Actions) | Community Tokens | HTTPS, TCP 443 | Every night at 10:17 UTC: `GET /`, `GET /api/boxes`, `GET /dashboard`, and a TLS handshake that checks the certificate has more than 14 days left. | `.github/workflows/nightly.yml:17-21`, `:139-168`; `check.sh:87`, `:772-810` |
| 14 | Community Tokens (deploy job on the server) | Ubuntu package mirror | apt | Only when `sqlite3` is missing: `apt-get update`, which downloads the package indexes, then `apt-get install sqlite3`, for database backups. | `deploy/remote.sh:258-262` |
| 15 | Community Tokens (pages) | Stripe | A link in the page | Shown only when the gateway starts with `--donate-url`. The visitor's browser follows the link, and the gateway sends Stripe nothing. Production passes no link: `GET https://communitytokens.org/api/site` answered `{"donate_url":""}` on 11 December 2026, so the pages show no Donate button. | `cmd/ct-gateway/main.go:87-88`; `internal/gateway/api.go:785-819`; `web/common.js:251-265`; `deploy/ct-gateway.service:15` |

## Boundaries worth knowing

- The gateway program exchanges packets with loopback addresses only: its systemd unit sets `IPAddressDeny=any` and `IPAddressAllow=localhost`, and binds ports 8080 and 8081 (`deploy/ct-gateway.service:57-63`). Caddy is the piece that faces the internet and talks to Let's Encrypt.
- Prompts and answers pass through the gateway without being stored: a ledger row holds counts and timings (`internal/gateway/proxy.go:242-243`). Caddy keeps no access log, and its logger deletes keys, enrollment secrets and the enrollment code from any request it writes (`deploy/Caddyfile:21-35`).
- We haven't found AWS or SSH access in the GitHub workflow files. Deploys and admin commands run from the operator's computer (`.github/workflows/ci.yml`, `.github/workflows/nightly.yml`, `deploy/deploy.sh`, `deploy/admin.sh`).
- The invite reaches the producer outside the system: `admin.sh invite` prints it once on the operator's terminal, and the producer types it on the landing page (`internal/gateway/admin.go:38-49`; `web/app.js:121-129`).

[6-security-privacy-and-limits.md](6-security-privacy-and-limits.md) covers secrets and limits in full, and [7-delivery-and-gates.md](7-delivery-and-gates.md) covers CI and deploys.

## Links that leave the site

The pages also carry plain links: the Creative Commons licence (`web/index.html:12`, `:302`), and the Compute Community Centre for the People proposal on the Foundation's site, `https://economyofwisdom.org/compute-community-centre/` (`web/index.html:287`). A visitor's browser opens them when clicked; the system sends those sites nothing.

## Source of truth

- `cmd/ct-gateway/main.go`
- `cmd/ct-agent/main.go`
- `internal/agent/agent.go`
- `internal/agent/ollama_native.go`
- `internal/engine/engine.go`
- `internal/gateway/api.go`
- `internal/gateway/admin.go`
- `internal/gateway/enroll.go`
- `internal/gateway/hub.go`
- `internal/gateway/proxy.go`
- `web/web.go`
- `web/messenger.go`
- `web/index.html`
- `web/app.js`
- `web/common.js`
- `web/dashboard.js`
- `web/chat/messenger.js`
- `deploy/Caddyfile`
- `deploy/ct-gateway.service`
- `deploy/install.sh`
- `deploy/deploy.sh`
- `deploy/admin.sh`
- `deploy/remote.sh`
- `deploy/aws/create-infra.sh`
- `deploy/aws/known_hosts`
- `.github/workflows/ci.yml`
- `.github/workflows/nightly.yml`
- `check.sh`
- `CLAUDE.md`
