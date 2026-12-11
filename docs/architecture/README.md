# Community Tokens architecture

People who run a language model on their own computer can share it with others through Community Tokens. A small program on that computer calls out to a server on the internet and keeps the line open; when someone sends a question, the server passes it down that line, the computer answers, and the answer comes back the same way. The documents in this folder show each part, from the whole system down to the code that runs it.

The set describes the code at commit `d2cd5e1` (branch `build/architecture`), the release serving communitytokens.org on 11 December 2026. Where a code comment and the code disagree, the set states what the code does.

## What Community Tokens is

Community Tokens, an initiative under the Economy of Wisdom Foundation, a not-for-profit society, lets a producer share the language model on their own computer: one command installs `ct-agent`, which connects the computer out to the gateway at communitytokens.org and opens no port. A consumer gets a key on the landing page and calls the producer's box at `https://<box>.communitytokens.org/v1` from code, from Try it on the dashboard or from the messenger, and the gateway checks the key and its limits, then passes each chat call down the connection the producer's computer opened. A public ledger records each relayed call as counts and timings (box, model, tokens in and out, time to first token, duration and status) with no prompt or answer text.

## The system on one page

This picture folds the first two C4 levels into one view. [1-system-context.md](1-system-context.md) and [2-containers.md](2-containers.md) draw each level in full.

```mermaid
flowchart LR
    producer["Producer<br/>shares a computer"]
    consumer["Consumer<br/>code, dashboard Try it, messenger"]
    operator["Operator<br/>Community Tokens"]

    subgraph laptop ["Producer's computer: macOS or Linux"]
        agent["ct-agent<br/>Go program, opens no port"]
        engine["Ollama or LM Studio<br/>127.0.0.1:11434 or 127.0.0.1:1234"]
    end

    subgraph aws ["AWS EC2 host, ca-central-1"]
        caddy["Caddy<br/>TLS on ports 80 and 443<br/>redirects www to the apex"]
        gateway["ct-gateway serve<br/>Go, 127.0.0.1:8080<br/>internal listener 127.0.0.1:8081"]
        db[("SQLite<br/>/var/lib/ct/ct.db")]
    end

    producer -->|"enrolls in the browser"| caddy
    producer -->|"runs the install command"| agent
    agent -->|"HTTP to a loopback address only"| engine
    agent -->|"enroll and status: HTTPS API calls<br/>/api/enroll/redeem, /api/enroll/token, /api/boxes/box-name"| caddy
    agent -->|"run: dials out, WebSocket over TLS<br/>/agent/connect with the box token"| caddy
    consumer -->|"HTTPS: box-name.communitytokens.org/v1<br/>with a consumer key"| caddy
    caddy -->|"HTTP to 127.0.0.1:8080"| gateway
    caddy -->|"HTTP to 127.0.0.1:8081<br/>/internal/tls-ask before a box certificate"| gateway
    gateway -->|"reads and writes"| db
    operator -->|"SSH: ct-gateway admin"| db

    classDef person fill:#dbe9f7,stroke:#2f6fb0,color:#111111
    classDef ext fill:#e6e6e6,stroke:#6b6b6b,color:#111111
    classDef store fill:#fff1c7,stroke:#a07800,color:#111111
    class producer,consumer,operator person
    class engine ext
    class db store
```

| Part | What it does | Code |
|---|---|---|
| `ct-agent` | Runs on the producer's computer (macOS or Linux, arm64 or amd64). Enrolls the computer, then dials out to the gateway and relays each call to the engine. | `cmd/ct-agent/main.go:36-42`, `internal/agent/agent.go:956-1000`, `deploy/install.sh:55-72` |
| Ollama or LM Studio | The producer's engine, software outside this repository, reached at `http://127.0.0.1:11434` or `http://127.0.0.1:1234`. | `internal/engine/engine.go:19-21` |
| Caddy | Holds the TLS certificates and binds ports 80 and 443, which the security group opens to the internet. It answers `www.communitytokens.org` itself with a permanent redirect to `https://communitytokens.org` and passes the apex and every box host to the gateway on `127.0.0.1:8080`. Before it gets a certificate for a box host, it asks the gateway's internal listener at `127.0.0.1:8081/internal/tls-ask`, which answers 200 only for the apex, www and enrolled box names. | `deploy/Caddyfile:12-14`, `:38-57`, `deploy/caddy.service:27-29`, `deploy/aws/create-infra.sh:39-40`, `internal/gateway/api.go:223-246` |
| `ct-gateway serve` | One Go process with two listeners. `127.0.0.1:8080` serves the landing page, dashboard and messenger, the enrollment and key APIs, every box address, the agent connections and the ledger; `127.0.0.1:8081` answers only Caddy's certificate check. | `cmd/ct-gateway/main.go:81-82`, `:101-120`, `:137-154`, `internal/gateway/api.go:85-135`, `deploy/ct-gateway.service:15` |
| SQLite database | One database, `/var/lib/ct/ct.db`, in WAL mode, so SQLite keeps `ct.db-wal` and `ct.db-shm` beside it. It holds invites, enrollments, boxes, keys, connections, the ledger (`usage`), settings and the activity journal (`events`). | `cmd/ct-gateway/main.go:24`, `internal/store/store.go:19-52`, `:79`, `:986-997` |
| `ct-gateway admin` | The operator's commands (`invite`, `pause-keys`, `key-rate`, `disable-key`, `disable-box`, `release-name`), run on the host over SSH against the same database. | `deploy/admin.sh:30-39`, `internal/gateway/admin.go:14-125` |

## How the agent reaches the network

The agent opens every connection it uses. We haven't found a listening socket anywhere in the agent's code (`cmd/ct-agent`, `internal/agent`, `internal/engine`, `internal/hw`, `internal/proto`), so the producer's router forwards no port. Each command reaches the gateway in its own way:

| Command | What it sends to the gateway | Code |
|---|---|---|
| `ct-agent enroll CODE` | `POST /api/enroll/redeem` with the enrollment code, the machine's card and, when the computer already holds a box token for the same server, that token. Then `GET /api/enroll/token` every 2 s, with the code and the redeem secret in the `X-Enroll-Code` and `X-Redeem-Secret` headers, until the producer presses Confirm or 10 minutes pass; the answer to the last poll carries the box token. | `internal/agent/agent.go:55`, `:187-188`, `:578-583`, `:617-655`, `internal/gateway/api.go:89`, `:92` |
| `ct-agent status` | `GET /api/boxes/<box>`, to show whether the box is online. | `internal/agent/agent.go:694`, `internal/gateway/api.go:95` |
| `ct-agent run` | One WebSocket to `wss://<server host>/agent/connect`, which it keeps open and dials again when it drops. | `internal/agent/agent.go:742`, `:861-907`, `:956-1000`, `internal/gateway/api.go:104` |

The server is `https://communitytokens.org` unless `enroll --server` names another, and the configuration file keeps it for `run` and `status`. On communitytokens.org each request goes through Caddy's apex block. Each carries `User-Agent: ct-agent/<version>`, and the HTTPS calls use a client with a 30 s timeout that follows no redirect. (`internal/agent/agent.go:47`, `:61`, `:176`, `:288-315`, `:966-967`, `cmd/ct-agent/main.go:80`, `deploy/Caddyfile:38-42`)

While `run` holds the connection, the gateway sends each consumer's chat call down it, the agent asks the engine on the same computer, and the answer travels back up the same connection. The gateway answers `GET /v1/models` itself from the box's latest card; that call sends nothing to the agent and takes no slot. (`internal/gateway/proxy.go:195-197`, `:223-240`, `:277`) The sequence below follows `ct-agent run` and one chat call.

```mermaid
sequenceDiagram
    autonumber
    participant engine as Ollama on 127.0.0.1
    participant agent as ct-agent
    participant caddy as Caddy
    participant gateway as ct-gateway
    participant consumer as Consumer

    agent->>caddy: WebSocket dial to wss://communitytokens.org/agent/connect, box token in Authorization
    caddy->>gateway: passes the upgrade to 127.0.0.1:8080
    agent->>gateway: hello frame with the card
    gateway->>agent: welcome frame
    Note over agent,gateway: the connection stays open, and each side sends a ping frame every 15 s
    consumer->>caddy: POST /v1/chat/completions, consumer key in Authorization
    caddy->>gateway: passes the call to 127.0.0.1:8080
    gateway->>gateway: checks the key and its limits, shapes the body, takes a slot
    gateway->>agent: req frame down the open connection
    agent->>engine: POST to the engine on a loopback address
    engine-->>agent: the answer, streamed
    agent-->>gateway: head frame, body frames, end frame
    gateway-->>consumer: each chunk written and flushed at once, through Caddy
    gateway->>gateway: one ledger row with counts and timings
```

| Step | What happens | Code |
|---|---|---|
| 1 | `ct-agent run` dials `wss://<server host>/agent/connect` within 15 s, sending `Authorization: Bearer <box token>` and `User-Agent: ct-agent/<version>`. | `internal/agent/agent.go:58`, `:960-968` |
| 2 | Caddy's apex block proxies the upgrade to the gateway, whose route `/agent/connect` goes to the hub. The hub looks the token up by its hash and refuses a disabled box. | `deploy/Caddyfile:38-42`, `internal/gateway/api.go:104`, `internal/gateway/hub.go:287-327` |
| 3 | The agent's first frame is `hello` with its card; the gateway waits up to 10 s for it and saves the card. | `internal/agent/agent.go:984-985`, `internal/gateway/hub.go:45`, `:341-348` |
| 4 | The gateway answers `welcome`, and the box shows online. | `internal/gateway/hub.go:349-365`, `internal/agent/agent.go:988-999` |
| 5 | A consumer calls the box address with a key, from code, the dashboard's Try it or the messenger. | `web/app.js:432-455`, `web/dashboard.js:1269-1275`, `web/chat/messenger.js:908-914` |
| 6 | Caddy's box-host block, with a certificate issued on demand, proxies the call to the gateway. | `deploy/Caddyfile:49-57` |
| 7 | The box proxy checks the key, the rate limit, the box and the body, then the hub gives the call one of the box's 2 slots. | `internal/gateway/proxy.go:139-216`, `internal/gateway/hub.go:456-525` |
| 8 | The hub sends a `req` frame carrying the method, the path, one `Content-Type` header and the shaped body; the consumer's key and other headers stay at the gateway. | `internal/gateway/proxy.go:213-214`, `internal/gateway/hub.go:551-567` |
| 9 | The agent serves each `req` in its own goroutine, accepts only `POST /v1/chat/completions` and `GET /v1/models`, and calls the engine through a client that connects only to loopback addresses, with no proxy and no redirects. | `internal/agent/agent.go:1075-1091`, `:1120-1130`, `:271-285` |
| 10 | The engine streams its answer. For an Ollama model with thinking turned off, the agent calls Ollama's `/api/chat` and turns the answer back into the OpenAI shape. | `internal/agent/agent.go:1247-1265`, `internal/agent/ollama_native.go:389-409` |
| 11 | The agent sends the engine's status and `Content-Type` in a `head` frame, each read of up to 32 KiB in a `body` frame, then `end`. | `internal/agent/agent.go:1266-1296`, `internal/gateway/hub.go:633-650` |
| 12 | The gateway writes and flushes each chunk as it arrives, and Caddy passes each flush on. | `internal/gateway/proxy.go:309-340`, `deploy/Caddyfile:54-56` |
| 13 | The gateway writes one `usage` row: box, key id, model, token counts from the engine's usage report, time to first token, duration and status. | `internal/gateway/proxy.go:217`, `:244-257`, `internal/store/store.go:371-387` |

Keeping the line open:

- Each frame is one JSON object in one WebSocket text message; its field `t` names the type. (`internal/proto/frame.go:14-26`, `:105-114`)
- Each side sends a `ping` frame every 15 s, and any frame counts as a sign of life. After 45 s of silence the gateway closes the connection and the box shows offline; the agent closes it after 45 s without a frame from the gateway. (`internal/gateway/hub.go:95-96`, `:419-451`; `internal/agent/agent.go:153-154`, `:190-195`, `:1028-1048`, `:1064`)
- When the connection drops, the agent dials again after 1 s, doubling the wait up to 30 s. (`internal/agent/agent.go:56`, `:861-907`)

[3-components-agent.md](3-components-agent.md) shows the agent's parts, [5-dynamic-chat-call.md](5-dynamic-chat-call.md) follows one call in full, and [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md) lists each secret and limit on this path.

## How to read the set

The C4 model draws software as a set of maps at different zoom levels, the way an atlas has a country map, a city map and a street map. Each document here is one of those maps, or one of the C4 model's supporting views. The model is described at [c4model.com](https://c4model.com).

| View | Zoom | What it shows | Document |
|---|---|---|---|
| System context, level 1 | the whole system as one box | the people who use Community Tokens and the outside systems it relies on | [1-system-context.md](1-system-context.md) |
| Containers, level 2 | inside the system | the programs and data stores, and how they talk to each other | [2-containers.md](2-containers.md) |
| Components, level 3 | inside one program | the main parts of `ct-gateway` and of `ct-agent` | [3-components-gateway.md](3-components-gateway.md), [3-components-agent.md](3-components-agent.md) |
| Deployment | where each piece runs | the AWS host and its services, and the producer's computer | [4-deployment.md](4-deployment.md) |
| Dynamic | one flow over time | numbered steps for an enrollment and for one chat call | [5-dynamic-enrollment.md](5-dynamic-enrollment.md), [5-dynamic-chat-call.md](5-dynamic-chat-call.md) |

C4's fourth level, code, is the source files themselves: every document names the file and line behind each box and arrow. Two documents cover topics that cross the levels: security and limits, and delivery.

## The documents

| Document | What it answers |
|---|---|
| [README.md](README.md) | What is Community Tokens, how does the agent reach the network, and where is each topic covered? |
| [1-system-context.md](1-system-context.md) | Who uses Community Tokens, and which outside systems does it depend on? |
| [2-containers.md](2-containers.md) | Which programs and data stores make up the system, and how do they connect? |
| [3-components-gateway.md](3-components-gateway.md) | What are the parts inside `ct-gateway`, and what does each one do with a request? |
| [3-components-agent.md](3-components-agent.md) | What are the parts inside `ct-agent`, and how does it reach the gateway and the engine? |
| [4-deployment.md](4-deployment.md) | Where does each piece run, and how is it installed and kept running? |
| [5-dynamic-enrollment.md](5-dynamic-enrollment.md) | What happens, step by step, from an invite to a box card showing online? |
| [5-dynamic-chat-call.md](5-dynamic-chat-call.md) | What happens, step by step, when a consumer sends one chat message? |
| [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md) | Which secrets exist, where is each kept, what stays private, and which limits apply? |
| [7-delivery-and-gates.md](7-delivery-and-gates.md) | Which checks does a change pass on its way from a branch to production? |

For a first explanation, read this page, then [1-system-context.md](1-system-context.md) and [5-dynamic-chat-call.md](5-dynamic-chat-call.md).

## Glossary

| Term | Meaning | Code |
|---|---|---|
| producer | A person who enrolls a computer that runs a language model engine and shares one of its models. | `internal/gateway/enroll.go:19-43` |
| consumer | A person or program that holds a consumer key and calls a box. | `internal/gateway/proxy.go:139-221` |
| box | An enrolled computer's public name, which is also its address, `https://<box>.communitytokens.org`. A name is 3 to 32 lowercase letters, digits and hyphens; `www`, `api`, `admin`, `mail`, `dl`, `agent` and `status` are reserved. | `internal/store/store.go:28-32`, `internal/gateway/enroll.go:45`, `:86-97` |
| card | The public description of a box: the hardware and engine the agent detected, the shared models, the name and location the producer declared, and the gateway's counts. The agent sends its machine card (hostname, hardware, engine, models and agent version) when it redeems the enrollment code and in each `hello` frame; the hostname and the engine's address stay off the public card. | `internal/proto/frame.go:28-65`, `internal/agent/agent.go:578-579`, `:985`, `internal/gateway/api.go:35`, `:404-455` |
| agent | `ct-agent`, the Go program on the producer's computer, with the commands `enroll`, `run`, `status` and `version`, and `help` for its usage text. | `cmd/ct-agent/main.go:23-32`, `:59-70` |
| gateway | `ct-gateway serve`, the one Go process on the AWS host, behind Caddy, that serves the site, the APIs, every box address and the agent connections. | `cmd/ct-gateway/main.go:101-120` |
| hub | The part of the gateway that holds each box's agent connection, its slots and wait list, and the heartbeat. | `internal/gateway/hub.go:50-104` |
| slot | Room for one call in progress on a box. Each box has 2; up to 20 more calls wait up to 90 s, owner calls ahead of consumer calls. A call still waiting after 90 s gets 429 `box busy`, and so does a consumer call that finds the wait list full. An owner call that finds the list full takes the place of the consumer who arrived last, and that consumer gets 429; when all 20 waiting calls are owners', the owner call gets 429. | `internal/gateway/hub.go:95`, `:453-539`, `internal/gateway/proxy.go:103-104` |
| wait list | The calls waiting for one of a box's slots, owner calls first, then in order of arrival. Also called the queue: the cards and `/_/status` report its length as `queue`. | `internal/gateway/hub.go:50`, `:54-55`, `:80`, `:156-161`, `internal/gateway/api.go:414`, `internal/gateway/messenger.go:101` |
| owner key | A `ctk_` key shown once when a producer confirms a new box. Its calls to that box wait ahead of consumer calls, and it proves the producer holds the box when they enroll its name again. | `internal/gateway/enroll.go:473-474`, `:123-136`, `internal/gateway/proxy.go:216` |
| consumer key | A `ctk_` key from `POST /api/keys`, shown once after the consumer accepts the notice. The landing page calls it an API key. Each key gets 20 chat calls a minute and 200 a day. | `internal/gateway/api.go:362-402`, `internal/gateway/proxy.go:60`, `web/index.html:222-224` |
| box token | A `ctt_` secret the agent collects after Confirm and keeps in `~/.communitytokens/config.json` with mode 0600. The agent sends it each time it dials the gateway. | `internal/gateway/enroll.go:532-545`, `internal/agent/agent.go:72-80`, `:966-967` |
| invite | A `cti_` code the operator makes with `ct-gateway admin invite NOTE`. A producer needs one to start an enrollment, and Confirm marks it used. | `internal/gateway/admin.go:38-49`, `internal/gateway/enroll.go:225-237`, `internal/store/store.go:597` |
| enrollment code | A 52-character code, 32 random bytes in base32, that the landing page gets from `POST /api/enroll/start` and puts in the install command. It lasts 10 minutes. | `internal/gateway/enroll.go:267-278`, `internal/gateway/api.go:32`, `:285-286` |
| confirmation code | Six characters the agent prints as `XXX-XXX` after it redeems the enrollment code. The producer types them on the page to confirm that computer; the fifth wrong code expires the enrollment. | `internal/gateway/enroll.go:47-66`, `internal/agent/agent.go:597-599` |
| ledger | The `usage` table: one row for each chat call the box proxy hands to the hub, whatever the outcome, and one for each chat sent to an offline box. Calls the hub turns away before anything reaches the agent get a row too: 429 `box busy`, or 499 when the consumer left while waiting. A row holds the box, the key, the model, token counts from the engine's usage report, time to first token, duration and status. `GET /api/ledger` publishes it with the key's 6-character label in place of the key id. | `internal/store/store.go:39-43`, `internal/gateway/proxy.go:99-115`, `:188-194`, `:216-217`, `:244-257`, `:277-283`, `internal/gateway/api.go:699-739` |
| frame | One message on the agent connection: a JSON object in one WebSocket text message, whose field `t` is `hello`, `welcome`, `req`, `head`, `body`, `end`, `error`, `cancel`, `ping` or `pong`. | `internal/proto/frame.go:14-26`, `:105-114` |

## Source-of-truth files

The set rests on these files. A path ending in `/` means every file in that folder.

| Area | Files | Main document |
|---|---|---|
| Agent | `cmd/ct-agent/main.go`, `internal/agent/agent.go`, `internal/agent/ollama_native.go`, `internal/agent/lock_unix.go`, `internal/engine/engine.go`, `internal/hw/`, `internal/proto/frame.go` | [3-components-agent.md](3-components-agent.md) |
| Gateway | `cmd/ct-gateway/main.go`, `internal/gateway/api.go`, `internal/gateway/hub.go`, `internal/gateway/proxy.go`, `internal/gateway/enroll.go`, `internal/gateway/messenger.go`, `internal/gateway/admin.go` | [3-components-gateway.md](3-components-gateway.md) |
| Store | `internal/store/store.go` | [2-containers.md](2-containers.md) |
| Web pages | `web/web.go`, `web/messenger.go`, `web/index.html`, `web/app.js`, `web/common.js`, `web/dashboard.html`, `web/dashboard.js`, `web/chat/messenger.html`, `web/chat/messenger.js` | [2-containers.md](2-containers.md) |
| Deployment | `deploy/Caddyfile`, `deploy/ct-gateway.service`, `deploy/caddy.service`, `deploy/install.sh`, `deploy/deploy.sh`, `deploy/remote.sh`, `deploy/admin.sh`, `deploy/aws/create-infra.sh`, `scripts/build.sh` | [4-deployment.md](4-deployment.md) |
| Gates | `check.sh`, `test.sh`, `.githooks/`, `.claude/settings.json`, `.claude/hooks/`, `tools/cmd/guard/`, `.github/workflows/ci.yml`, `.github/workflows/nightly.yml`, `.gitleaks.toml`, `scripts/tools.lock` | [7-delivery-and-gates.md](7-delivery-and-gates.md) |
| Decisions | `docs/adr/` | every document |
| Measurements on production | `docs/demo/test-log.md` | [5-dynamic-enrollment.md](5-dynamic-enrollment.md), [5-dynamic-chat-call.md](5-dynamic-chat-call.md) |

## Previewing the diagrams

- GitHub renders `mermaid` code blocks in Markdown files, so each document shows its diagrams on the repository's file page.
- To preview on a computer, use a viewer built on Mermaid 10 or later, such as the Mermaid Live Editor at [mermaid.live](https://mermaid.live) or the Mermaid CLI (`mmdc`, from the npm package `@mermaid-js/mermaid-cli`).
- The diagrams use two Mermaid types only, `flowchart` and `sequenceDiagram`. Subgraph frames mark the C4 boundaries, and labelled arrows name each connection.
- Colour key on this page: blue for people, grey for software outside this repository, yellow for the data store.

## Source of truth

- `CLAUDE.md:5-7`
- `web/index.html:83-112`, `:222-224`
- `cmd/ct-agent/main.go:23-42`, `:59-70`, `:80`
- `cmd/ct-gateway/main.go:24`, `:81-82`, `:101-120`, `:137-154`
- `internal/agent/agent.go:47`, `:55-61`, `:72-80`, `:152-154`, `:176`, `:187-195`, `:271-315`, `:578-583`, `:597-599`, `:617-655`, `:694`, `:742`, `:861-907`, `:956-1000`, `:1028-1048`, `:1064`, `:1075-1091`, `:1120-1130`, `:1247-1296`
- `internal/agent/ollama_native.go:389-409`
- `internal/engine/engine.go:19-21`
- `internal/proto/frame.go:14-65`, `:105-114`
- `internal/gateway/api.go:32`, `:35`, `:85-135`, `:223-246`, `:285-286`, `:362-402`, `:404-455`, `:699-739`
- `internal/gateway/hub.go:45`, `:50-104`, `:156-161`, `:287-365`, `:419-451`, `:453-567`, `:633-650`
- `internal/gateway/proxy.go:60`, `:99-115`, `:139-257`, `:277-283`, `:309-340`
- `internal/gateway/enroll.go:19-66`, `:86-97`, `:123-136`, `:225-237`, `:267-278`, `:473-474`, `:532-545`
- `internal/gateway/messenger.go:101`
- `internal/gateway/admin.go:14-125`
- `internal/store/store.go:19-52`, `:79`, `:371-387`, `:597`, `:986-997`
- `web/app.js:432-455`, `web/dashboard.js:1269-1275`, `web/chat/messenger.js:908-914`
- `deploy/Caddyfile:12-14`, `:38-57`, `deploy/caddy.service:27-29`, `deploy/ct-gateway.service:15`, `deploy/install.sh:55-72`, `deploy/admin.sh:30-39`, `deploy/aws/create-infra.sh:39-40`
