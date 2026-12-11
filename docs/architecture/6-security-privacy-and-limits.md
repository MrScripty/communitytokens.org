# Security, privacy and limits

Community Tokens, an initiative under the Economy of Wisdom Foundation, a not-for-profit society, carries each question from a key holder to a language model on a producer's own computer and carries the answer back. The central server checks keys, enforces limits and writes down counts, such as how many tokens (pieces of words) a call used; the text of questions and answers stays out of its database. The producer's computer does see that text, because the model that answers runs there, and the page where a consumer gets a key says so before it issues one.

The sections below give the detail: the trust boundaries, every secret, what is kept and what is left out, every limit, what a producer can see, and the hazards the code shows. Each fact names its file and line at commit `d2cd5e1`. For the parts and how they connect, read [2-containers.md](2-containers.md); for one call end to end, [5-dynamic-chat-call.md](5-dynamic-chat-call.md); for how a computer joins, [5-dynamic-enrollment.md](5-dynamic-enrollment.md); for the server and its network, [4-deployment.md](4-deployment.md). The set starts at [README.md](README.md).

Words used on this page:

- **Producer**: a person who shares a computer's language model through `ct-agent`.
- **Consumer**: a person or program that calls a box with a key.
- **Box**: one enrolled computer, reached at `<box>.communitytokens.org`.
- **Gateway**: the `ct-gateway` server on AWS, behind Caddy.
- **Operator**: the person who runs the gateway host and its admin commands.

## Trust boundaries

A trust boundary is the edge of what one party controls. The diagram shows four kinds: the open internet, the gateway host on AWS, each producer's computer, and the loopback address inside a computer (127.0.0.1), which only programs on that same computer can reach. Each arrow that crosses a frame names what it carries. Blue marks people, grey marks systems outside Community Tokens, and yellow marks stored data.

```mermaid
flowchart LR
  subgraph internet [The internet]
    consumer["Consumer<br/>program, dashboard or messenger<br/>holds a ctk_ key"]
    pbrowser["Producer's browser<br/>invite, browser secret, owner key"]
    operator["Operator computer<br/>SSH key, AWS and GitHub logins"]
    letsencrypt["Let's Encrypt"]
  end
  subgraph host [Gateway host: one EC2 t4g.small in ca-central-1]
    caddy["Caddy 2.11.9, user caddy<br/>TLS on ports 80 and 443<br/>log filter, no access log"]
    admincli["ct-gateway admin<br/>run as user ct"]
    subgraph hostloop [Host loopback 127.0.0.1]
      publistener["ct-gateway public listener<br/>127.0.0.1:8080, user ct"]
      asklistener["ct-gateway internal listener<br/>127.0.0.1:8081, TLS ask"]
    end
    db[("SQLite /var/lib/ct/ct.db<br/>hashes, cards, counts")]
    backups[("Backups<br/>/var/lib/ct/backups")]
    caddydata[("Caddy data /var/lib/caddy<br/>TLS private keys")]
  end
  subgraph producer [Each producer computer]
    agent["ct-agent run<br/>dials out, opens no listening socket"]
    agentcfg[("~/.communitytokens/config.json<br/>mode 0600, holds the box token")]
    subgraph prodloop [Producer loopback]
      engine["Ollama 127.0.0.1:11434<br/>or LM Studio 127.0.0.1:1234"]
    end
  end
  consumer -->|HTTPS 443, Bearer ctk_ key, request body| caddy
  pbrowser -->|HTTPS 443, invite, X-Browser-Secret, confirmation code| caddy
  agent -->|WSS 443 outbound, Bearer ctt_ box token, calls come back down| caddy
  operator -->|SSH 22 as ubuntu, pinned host key, sudo -u ct| admincli
  caddy -->|ACME, outbound| letsencrypt
  caddy -->|keeps certificates in| caddydata
  caddy -->|plain HTTP, every apex and box request| publistener
  caddy -->|GET /internal/tls-ask before a box certificate| asklistener
  publistener -->|SHA-256 hashes, cards, counts| db
  asklistener -->|box row lookup| db
  admincli -->|invites, disable, release| db
  db -.->|copied before each deploy and rollback| backups
  agent -->|reads at start| agentcfg
  agent -->|plain HTTP, loopback dialer, no proxy, no redirects| engine
  classDef person fill:#e3eefc,stroke:#3b6db3,color:#1a1a1a
  classDef external fill:#eeeeee,stroke:#777777,color:#1a1a1a
  classDef store fill:#fdf1d6,stroke:#b8860b,color:#1a1a1a
  class consumer,pbrowser,operator person
  class letsencrypt,engine external
  class db,backups,caddydata,agentcfg store
```

What guards each crossing:

| Crossing | What guards it | Where in the code |
|---|---|---|
| Internet to gateway host | The security group opens TCP 80 and 443 to every address and TCP 22 to the operator's address. Caddy ends TLS with Let's Encrypt certificates, registered with no account email, and speaks HTTP/1.1 and HTTP/2. A box host gets a certificate only when the internal listener answers 200: the apex, www, or a name with a box row. | `deploy/aws/create-infra.sh:39-41`; `deploy/Caddyfile:7-19`; `internal/gateway/api.go:225-246` |
| Caddy to ct-gateway, over host loopback | The gateway listens on 127.0.0.1. Its systemd unit allows traffic to and from localhost alone and lets it bind TCP 8080 and 8081 alone. Caddy's certificate question goes to a separate listener, since Caddy's proxied requests also arrive from 127.0.0.1. | `deploy/ct-gateway.service:15`, `:58-63`; `internal/gateway/api.go:130-136` |
| Browser to gateway | Apex pages send a Content-Security-Policy that allows the site and the box hosts, grant no cross-origin reads, and accept state-changing POSTs as `application/json` alone (415 otherwise), which forces a preflight the apex never grants. The box API allows the apex origin alone. | `internal/gateway/api.go:120-126`, `:218-221`, `:309-330`; `internal/gateway/proxy.go:142-146` |
| Producer computer to internet | ct-agent opens no listening socket. It dials one WebSocket out to `wss://communitytokens.org/agent/connect` with the box token, and calls arrive back down that connection. | `internal/agent/agent.go:956-968`, `:1075-1091` |
| ct-agent to the engine, over producer loopback | The engine address must be a loopback IP, and the agent's HTTP client dials loopback IPs alone, with no proxy and no redirects. The agent takes two routes from the gateway, the model list and chat completions, and sends them to the engine's `/v1/models` and `/v1/chat/completions`. On Ollama, a chat for a model whose card turns thinking off goes to Ollama's own `/api/chat` with thinking off. | `internal/agent/agent.go:257-285`, `:1120-1130`, `:1247-1254`; `internal/agent/ollama_native.go:305-316`, `:403` |
| Operator to gateway host | SSH as `ubuntu` with a key passed by path, batch mode, the host key pinned in `deploy/aws/known_hosts`, and no agent forwarding. Admin commands run as user `ct`. | `deploy/deploy.sh:97-108`; `deploy/admin.sh:30-39` |
| Inside the gateway host | ct-gateway runs as user `ct`, with a read-only release and `/var/lib/ct` as its one writable path. Caddy runs as user `caddy`, with `CAP_NET_BIND_SERVICE` as its one capability. | `deploy/ct-gateway.service:13-25`; `deploy/caddy.service:12-13`, `:27-29` |

## Secrets

Every secret is random bytes from `crypto/rand`. Most are written in lowercase base32 behind a prefix that secret scanners recognize (`internal/gateway/api.go:266-293`); the confirmation code uses six Crockford base32 characters (`internal/gateway/enroll.go:47-66`). The gateway stores each one as a hex SHA-256 hash and checks a presented secret by hashing it (`internal/gateway/hub.go:123-127`, `internal/gateway/api.go:295-301`). Examples write a key as `ctk_your_key`.

### Secrets of the service

| Secret | Prefix and form | Who holds it | Where it is stored | How it is checked | Lifetime | Where in the code |
|---|---|---|---|---|---|---|
| Producer invite | `cti_` and 52 characters (32 random bytes) | The operator, who prints it once with `ct-gateway admin invite NOTE`; the producer pastes it on the page | `invites.code` holds its SHA-256, beside a note saying who it is for | Its hash is looked up at start; refused once `used_at` is set | Until a Confirm uses it. One invite can start several enrollments, and the first Confirm wins. We haven't found an expiry time for invites. | `internal/gateway/admin.go:38-49`; `internal/gateway/enroll.go:224-237`; `internal/store/store.go:20-21` |
| Enrollment code | 52 characters, no prefix | The producer's browser page, and the install command in the producer's terminal; ct-agent takes it as an argument | `enrollments.code` holds its SHA-256 | Its hash is looked up; it travels in a JSON body or the `X-Enroll-Code` header, and a `?code=` in a URL gets 400 | 10 minutes from start to Confirm, and redeem does not extend it. Confirm moves its expiry to 10 minutes after Confirm, and until then the code, with the redeem secret, collects the box token, so a code can be in use for up to about 20 minutes after start. Once the box token is collected, the token poll answers 410. | `internal/gateway/api.go:32`; `internal/gateway/enroll.go:268-272`, `:283-302`, `:375-384`, `:476`, `:503-531`; `internal/store/store.go:650-653`, `:667` |
| Browser secret | `cts_` and 52 characters | The page that started the enrollment, in script memory | `enrollments.browser_secret_hash` | Constant-time comparison of hashes (`secretOK`) on status and confirm | Lives with its enrollment | `internal/gateway/api.go:294-301`; `internal/gateway/enroll.go:268`, `:396-399`, `:431-434` |
| Redeem secret | `cts_` and 52 characters | ct-agent, in memory during `enroll` | `enrollments.redeem_secret_hash` | `secretOK` on each token poll, sent as `X-Redeem-Secret` | Until the box token is collected or the enrollment expires | `internal/gateway/enroll.go:352-353`, `:513-516`; `internal/agent/agent.go:589-593`, `:620-623` |
| Confirmation code | 6 Crockford base32 characters (30 random bits), printed `XXX-XXX` | ct-agent prints it in the producer's terminal; the producer types it on the page | `enrollments.confirm_hash` | `secretOK` at Confirm; the fifth wrong code expires the enrollment | Inside the enrollment's 10 minutes | `internal/gateway/enroll.go:47-66`, `:446-465` |
| Box token | `ctt_` and 52 characters | ct-agent, in `~/.communitytokens/config.json` with mode 0600 | `boxes.token_hash` and `enrollments.box_token_hash` | Its hash is looked up on `/agent/connect`; a disabled box gets 403; the heartbeat re-reads the box row every 15 s and closes a connection whose token hash changed | Handed out once, within 10 minutes of Confirm; holds until the box is enrolled again or its name released | `internal/gateway/enroll.go:503-546`; `internal/gateway/hub.go:295-310`, `:436-445`; `internal/agent/agent.go:72-80`, `:108-138` |
| Owner key | `ctk_` and 32 characters (20 random bytes) | The producer; Confirm shows it once, masked behind Show | `keys.hash`, with `owner_box` set to the box | Its hash is looked up on every box API call, and a disabled key gets 401; on its own box it puts calls ahead of consumers in the queue | Kept across re-enrollment; `disable-key` turns it off; after `release-name` it works as an ordinary key | `internal/gateway/enroll.go:472-500`; `internal/gateway/proxy.go:161-168`, `:216`, `:259-270`; `internal/store/store.go:748-764` |
| Consumer key | `ctk_` and 32 characters (20 random bytes) | The consumer; `POST /api/keys` shows it once | `keys.hash`, with `owner_box` empty | The same lookup as the owner key | Until `disable-key` | `internal/gateway/api.go:362-402`; `internal/gateway/proxy.go:259-270`; `internal/gateway/admin.go:80-94` |

### Identifiers

These name things and open nothing.

| Identifier | Form | Who sees it | Where in the code |
|---|---|---|---|
| Key label | the 6 characters after `ctk_` | public, in the ledger's Key column | `internal/gateway/api.go:291`, `:725` |
| Key id | `key_` and 16 characters | the operator, and the key holder in the key response; the gateway log names the owner key id at Confirm | `internal/gateway/api.go:293`, `:401`; `internal/gateway/enroll.go:494` |
| Usage id | 32 hex characters | public, in the ledger | `internal/gateway/proxy.go:452-456` |
| Machine id | SHA-256 of chip, memory and operating system family | stored, shown nowhere | `internal/gateway/enroll.go:99-115` |

### Operator and host secrets

| Secret | Who holds it | Where it is kept | How it is used | Lifetime | Where in the code |
|---|---|---|---|---|---|
| SSH private key | The operator | `~/.ssh/id_rsa` or `$CT_SSH_KEY` on the operator's computer | Passed by path to ssh and scp with `IdentitiesOnly=yes` and `BatchMode=yes`, no agent forwarding | The operator's existing key; `create-infra.sh` imports its public half once | `deploy/deploy.sh:97-108`; `deploy/admin.sh:36-39`; `deploy/aws/create-infra.sh:16`, `:24-28` |
| AWS credentials | The operator | AWS CLI profile `communitytokens` | `create-infra.sh` creates the instance, address, security group and DNS records | Outside this code | `deploy/aws/create-infra.sh:10` |
| GitHub login | The operator | `gh`'s own store | Two read-only GETs in the release gate | Outside this code | `deploy/deploy.sh:184`, `:205` |
| GitHub workflow token | GitHub Actions | `github.token` | The nightly `repo-settings` and `smoke-issue` jobs | Outside this code | `.github/workflows/nightly.yml:186`, `:204` |
| TLS private keys and the ACME account key | Caddy | `/var/lib/caddy`, user caddy, mode 0700 | Caddy's own store | The nightly smoke job fails when the apex certificate has 14 days or fewer left | `deploy/caddy.service:22-23`; `deploy/remote.sh:267`; `check.sh:87`, `:793-800` |
| The database and its backups | The gateway host | `/var/lib/ct/ct.db` and `/var/lib/ct/backups/*.db`; folders owned by `ct` with mode 0700, backups 0600 | Hold the hashes above, client addresses and cards | Backups: the newest 20 after each healthy deploy | `deploy/remote.sh:49-53`, `:266`, `:318-320`, `:407-412` |

## What is stored

### About consumers

| Kept | Holds | Who can see it | Where in the code |
|---|---|---|---|
| `keys.hash` | SHA-256 of the key | the gateway, to check calls | `internal/store/store.go:35-38`; `internal/gateway/api.go:391` |
| `keys.id`, `keys.label` | the key id and the 6-character label | the label is public in the ledger; the id goes to the operator and the key holder | `internal/gateway/api.go:291-293` |
| `keys.ip` | the client address when the key was issued: the last `X-Forwarded-For` entry, the one Caddy appended | the operator; it feeds the per-address key limit | `internal/gateway/api.go:248-265`, `:391`; `internal/store/store.go:699` |
| `keys.note` | the consumer's own label for the key, up to 64 characters | the operator; left off every public page | `internal/store/store.go:60`; `internal/gateway/api.go:340-346`, `:391` |
| `keys.created_at`, `keys.disabled` | when the key was issued, and whether the operator turned it off | the operator | `internal/store/store.go:35-38` |
| One `usage` row per recorded call | arrival time, box, key id, model, prompt and completion token counts from the engine's report, time to first token, duration, status | public in the ledger, with the key label in place of the key id; the activity journal's call events show the box, its location, the model, token counts, tokens per second and status, with no key label or key id | `internal/gateway/proxy.go:242-257`; `internal/gateway/api.go:682-695`, `:725`, `:1004-1019`; `internal/store/store.go:1154-1158` |
| A `key_issued` event | the time alone, with neither key id nor label | public as the day's count | `internal/store/store.go:706`; `internal/gateway/api.go:939-942`, `:988-991` |

### About producers

| Kept | Holds | Who can see it | Where in the code |
|---|---|---|---|
| `invites.note` | who the invite is for | the operator | `internal/gateway/admin.go:38-49` |
| `boxes.name`, `display_name`, `location` | what the producer declared | public on the card | `internal/store/store.go:28-32`, `:61-63` |
| `boxes.card_json`, `enrollments.machine_json` | the card the agent sends: hostname, hardware, engine name, version and address, models, agent version | the public card shows hardware, engine name and version, models and agent version; the hostname, engine address and ThinkOff setting stay off it; during enrollment the page holding the browser secret sees the hostname | `internal/proto/frame.go:29-65`; `internal/gateway/api.go:404-424`; `internal/gateway/enroll.go:386-416` |
| `boxes.machine_id` | SHA-256 of chip, memory and operating system family | shown nowhere | `internal/gateway/enroll.go:99-115` |
| The owner key row | the owner key's hash, id and the producer's client address at Confirm | the operator | `internal/gateway/enroll.go:472-476` |
| `boxes.token_hash` | SHA-256 of the current box token | the gateway, to check the agent | `internal/store/store.go:28-32`; `internal/gateway/hub.go:295-306` |
| `connections` | each connect and disconnect time | public as hours online and last seen; the activity journal serves online and offline events for 24 hours | `internal/store/store.go:33-34`; `internal/gateway/api.go:984-986` |
| On the producer's own computer | `~/.communitytokens/config.json` (server, box, box token, models, engine address), `config.json.lock` with the run's process id, and the agent binary with `SHA256SUMS` in `~/.communitytokens/bin` | the producer | `internal/agent/agent.go:72-80`; `internal/agent/lock_unix.go:18-33`; `deploy/install.sh:108-113` |

### What stays out of storage

| Left out | What the code does | Where in the code |
|---|---|---|
| Prompt and answer text | The ledger row holds counts and timings. While a response runs, the gateway's meter holds a non-streamed answer of up to 1 MiB, or a partial stream line, in memory to read the usage report; the ledger keeps the two token counts and the first-token time from it. | `internal/gateway/proxy.go:242-257`, `:349-390`, `:437-450` |
| The consumer's key, key id, address and headers, on the way to the producer | The `req` frame carries the shaped body and a fixed `Content-Type` header. | `internal/gateway/proxy.go:213-214`; `internal/gateway/hub.go:562` |
| Secrets in clear | Every secret is stored as hex SHA-256. | `internal/gateway/hub.go:123-127` |
| Access logs | Caddy keeps none, and its log filter deletes `Authorization`, `X-Browser-Secret`, `X-Redeem-Secret`, `X-Enroll-Code` and the `code` query parameter from the lines it writes. The gateway's own log lines carry box names, the owner key id at Confirm, and errors. | `deploy/Caddyfile:21-35`; `internal/gateway/enroll.go:494`; `internal/gateway/hub.go:366`, `:387` |
| Browser storage | The pages keep keys in script memory; their tests fail on `localStorage`, `sessionStorage`, `indexedDB` or `document.cookie`. | `web/web_test.go:123-131`; `web/messenger_test.go:147-155` |
| Text in the agent's output | ct-agent prints the status, token counts and seconds for each request. | `internal/agent/agent.go:1297`; `internal/agent/ollama_native.go:415-423` |

## Limits

### Calls to a box (gateway proxy)

| Limit | Value | Enforced by | Where in the code |
|---|---|---|---|
| Chat calls per key, rolling minute | 20; 429 "rate limit" past it | gateway memory, per key id | `internal/gateway/proxy.go:60`, `:118-137`, `:169-172` |
| Chat calls per key, rolling 24 hours | 200 | gateway memory, per key id | `internal/gateway/proxy.go:60`, `:118-137` |
| Model list calls | uncounted; answered from the card without a slot | gateway proxy | `internal/gateway/proxy.go:169`, `:195-198` |
| Routes on a box host | `POST /v1/chat/completions` and `GET /v1/models` go to the proxy. `GET` or `HEAD` of `/` and of paths under `/_/` serve the messenger: the page and its files, `/_/status` (the box's name, display name, status, slots, calls running, queue and models) and `/_/site` (the donate link). `OPTIONS` gets 204 for the browser's preflight. Other methods and paths get 404. | the gateway's box page for the messenger paths, the proxy for the rest | `internal/gateway/api.go:112-116`, `:816-819`; `internal/gateway/messenger.go:15-18`, `:28-33`, `:58-67`, `:95-103`; `internal/gateway/proxy.go:147-150`, `:156-160`; `cmd/ct-gateway/main.go:118` |
| Request body | 1 MiB; 413 above it | gateway proxy | `internal/gateway/proxy.go:28`, `:199-212` |
| `max_tokens` | kept when a whole number from 1 to 1024, otherwise set to 1024, and added when absent | request shaping | `internal/gateway/proxy.go:29`, `:504`, `:552-563` |
| `max_completion_tokens`, `num_predict`, `n` | the same 1024 cap; `num_predict` removed unless 1 to 1024; `n` forced to 1 | request shaping | `internal/gateway/proxy.go:505-521` |
| Model | must be on the box's current card | request shaping | `internal/gateway/proxy.go:490-503` |

### Per box (gateway hub)

| Limit | Value | Where in the code |
|---|---|---|
| Calls running at once | 2 | `internal/gateway/hub.go:95` |
| Calls waiting | 20; when the list is full, an owner-key call takes the place of the consumer who arrived last | `internal/gateway/hub.go:95`, `:468-493` |
| Longest wait for a slot | 90 s, then 429 "box busy" | `internal/gateway/hub.go:95`, `:497-524` |
| Wait for the first answer bytes | 120 s, then 504 | `internal/gateway/hub.go:96`, `:547-595` |
| Longest call, counted from the relay | 10 minutes. The 120 s first-byte wait has ended long before, so the response head (the engine's status, usually 200) has gone out: a JSON answer is cut off and a stream ends with a `data:` error event. The ledger records 504. | `internal/gateway/hub.go:96`, `:560`; `internal/gateway/proxy.go:216-220`, `:309`, `:319-330` |
| Answer bytes held for a slow consumer | 8 MiB. The response head has gone out by then: a JSON answer is cut off and a stream ends with a `data:` error event, "consumer too slow". The ledger records 502. | `internal/gateway/hub.go:47`, `:641-642`; `internal/gateway/proxy.go:216-220`, `:309`, `:319-330` |
| Largest message read from an agent | 4 MiB | `internal/gateway/hub.go:46`, `:325` |
| Time for an agent's first `hello` | 10 s | `internal/gateway/hub.go:45`, `:341-347` |
| Heartbeat | a ping every 15 s; the connection closes after 45 s of silence | `internal/gateway/hub.go:95-96`, `:419-451` |
| Each frame written to an agent | 10 s | `internal/gateway/hub.go:97` |

### Keys and enrollment (gateway apex)

| Limit | Value | Where in the code |
|---|---|---|
| New consumer keys per client address | 5 an hour by default; admin `key-rate N` changes it, and admin `pause-keys on` stops issuance with 503 | `internal/gateway/api.go:33`, `:348-402`; `internal/store/store.go:691-710`; `internal/gateway/admin.go:50-79` |
| Enrollment code | 10 minutes from start to Confirm; Confirm moves its expiry to the end of the token window, so a code can be in use for up to about 20 minutes | `internal/gateway/api.go:32`; `internal/gateway/enroll.go:268-272`, `:294`, `:476`; `internal/store/store.go:650-653`, `:667` |
| Token window after Confirm | 10 minutes | `internal/gateway/enroll.go:472-476` |
| Wrong confirmation codes | the fifth expires the enrollment | `internal/gateway/enroll.go:52`, `:446-465` |
| Body of start, confirm and key requests | 64 KiB | `internal/gateway/api.go:34` |
| Body of a redeem | 1 MiB, since it carries the card | `internal/gateway/api.go:35` |
| Box name | 3 to 32 lowercase letters, digits and hyphens, starting and ending with a letter or digit; `www`, `api`, `admin`, `mail`, `dl`, `agent` and `status` are reserved | `internal/gateway/enroll.go:45`, `:86-97`; `internal/gateway/proxy.go:35-37` |
| Location | up to 40 characters of letters, spaces, hyphens, apostrophes and periods | `internal/gateway/enroll.go:151-205` |
| Display name and key note | 64 characters kept | `internal/gateway/api.go:36`, `:340-346` |

### Public reads

| Limit | Value | Where in the code |
|---|---|---|
| Ledger rows per request | 50 by default, 500 at most | `internal/gateway/api.go:37-38`, `:699-739` |
| Activity events per request | 50 by default, 1 to 200 | `internal/gateway/api.go:39-40`, `:1036-1074` |
| Box online and offline events in the activity journal | served for 24 hours | `internal/gateway/api.go:984-986` |
| Key events | served as the day's count alone | `internal/gateway/api.go:988-991` |
| `/api/stats` | computed at most once every 2 s | `internal/gateway/api.go:41` |
| Card totals | read at most once every 2 s | `internal/gateway/api.go:42` |

### The gateway's web server and host

| Limit | Value | Where in the code |
|---|---|---|
| Request header read | 10 s | `cmd/ct-gateway/main.go:186` |
| Idle connection | 120 s | `cmd/ct-gateway/main.go:186` |
| Write timeout | unset, so a relayed answer can stream for the full 10-minute call limit | `cmd/ct-gateway/main.go:184-186` |
| Shutdown | agent connections close first, so calls still relaying end with "box went offline" and the ledger records 503; the listeners then wait up to 15 s for handlers to return and write their ledger rows; systemd stops the unit after 20 s | `cmd/ct-gateway/main.go:25`, `:166-176`; `internal/gateway/hub.go:106-121`; `internal/gateway/proxy.go:105-106`; `deploy/ct-gateway.service:18-19` |
| Open ports | TCP 80 and 443 to every address; TCP 22 to the operator's address | `deploy/aws/create-infra.sh:39-41` |
| HTTP versions at Caddy | HTTP/1.1 and HTTP/2 | `deploy/Caddyfile:16-19` |
| Box certificates | issued for names the internal listener approves | `deploy/Caddyfile:10-14`; `internal/gateway/api.go:225-246` |
| Gateway network | loopback alone; binds TCP 8080 and 8081 | `deploy/ct-gateway.service:58-63` |

### ct-agent on the producer's computer

| Limit | Value | Where in the code |
|---|---|---|
| Engine address | `http://` to a loopback IP; host names refused, `localhost` included | `internal/agent/agent.go:257-269` |
| Engine connections | loopback IPs alone, no proxy, no redirects, 5 s to connect | `internal/agent/agent.go:273-285` |
| Routes forwarded to the engine | the gateway's `GET /v1/models` and `POST /v1/chat/completions`, sent to the same paths on the engine; on Ollama, a chat for a model whose card turns thinking off goes to `POST /api/chat` with thinking off. A chat for a model that is not shared gets 400 "model not shared"; another method or path gets 404 | `internal/agent/agent.go:1120-1130`, `:1150`, `:1242-1254`; `internal/agent/ollama_native.go:305-316`, `:403` |
| Gateway address | `https://`, or `http://` to a loopback host | `internal/agent/agent.go:232-255` |
| Largest message read from the gateway | 4 MiB | `internal/agent/agent.go:57` |
| Connect; hello and welcome; each frame write | 15 s; 10 s; 10 s | `internal/agent/agent.go:58-60` |
| Gateway silence | the connection closes after 45 s, checked every 15 s | `internal/agent/agent.go:190-195`, `:1028-1048` |
| Reconnect delay | 1 s, doubling to 30 s | `internal/agent/agent.go:56`, `:883-887` |
| Each gateway API call | 30 s; the answer read up to 1 MiB; redirects refused | `internal/agent/agent.go:61-62`, `:175-177` |
| Wait for Confirm during enrollment | 10 minutes, polling every 2 s | `internal/agent/agent.go:55`, `:187-189` |
| Engine JSON read | 4 MiB for the model list and for a non-streamed answer on Ollama's native chat; a larger one fails with 502. On the `/v1` chat path a non-streamed answer passes through whole, and the agent reads token counts for its log line from the first 4 MiB alone | `internal/agent/agent.go:63`, `:1161`, `:1316-1323`, `:1359-1366`; `internal/agent/ollama_native.go:461-470` |
| One stream line from the engine | 1 MiB. On Ollama's native chat a longer line ends the call with "engine stopped mid-answer"; on the `/v1` chat path the line passes through and the agent's token meter drops it | `internal/agent/agent.go:64`, `:1334-1336`; `internal/agent/ollama_native.go:504`, `:542-548`, `:557-570` |
| `num_predict` on Ollama's native chat | 1024 when the request has no usable maximum | `internal/agent/ollama_native.go:37`, `:85-94` |
| Runs per configuration file | one, held by a lock file on macOS and Linux | `internal/agent/agent.go:752-762`; `internal/agent/lock_unix.go:18-33` |

## What a producer can and cannot see

A producer runs the agent and the model, so the text of every call to their box passes through their computer. The notice a consumer accepts before getting a key says: "Your prompts are processed on the producer's own computer, which can read them." (`web/index.html:230`). The messenger shows the same warning (`web/chat/messenger.html:93`), and `POST /api/keys` refuses a request without `"accept": true` (`internal/gateway/api.go:362-374`).

### Can see

| What | How | Where in the code |
|---|---|---|
| Every message in each call to their box: the system message, earlier turns, the new message, the model and its settings | The gateway sends the shaped request body to the agent in a `req` frame, and the agent passes it to the engine on the same computer | `internal/gateway/proxy.go:199-214`; `internal/gateway/hub.go:562`; `internal/agent/agent.go:1120-1130` |
| Every answer their engine writes | The engine runs on their computer, and the agent streams its output back | `internal/agent/agent.go:1264-1295` |
| A log line per call | ct-agent prints the status, token counts and seconds | `internal/agent/agent.go:1297` |
| The key label behind a call | The public ledger lists each call's arrival time, box, model and key label | `internal/gateway/api.go:682-695`, `:725` |
| How many calls the gateway relayed between two of theirs | The `id` in each `req` frame comes from one counter for every box, which starts again when the gateway restarts | `internal/gateway/hub.go:554` |
| The computer that redeemed their enrollment code | The page holding the browser secret shows its hostname, hardware, engine and models | `internal/gateway/enroll.go:386-416`; `web/app.js:255-269` |

### Cannot see

| What | Why | Where in the code |
|---|---|---|
| The consumer's key, key id, address and request headers | The `req` frame carries the body and a fixed `Content-Type` header | `internal/gateway/proxy.go:213-214` |
| Calls to other boxes | The hub relays each call on the connection of the box it names | `internal/gateway/hub.go:547-563` |
| The database: hashes, client addresses, key notes, other producers' hostnames | It sits on the gateway host in a folder owned by `ct` with mode 0700, and cards leave the hostname and engine address out | `deploy/remote.sh:266`; `internal/gateway/api.go:404` |

## Operational hazards

Each row states what the code does today, with its location.

| # | Fact | Where in the code |
|---|---|---|
| 1 | The gateway runs on one EC2 `t4g.small` with one SQLite file, which the process opens through a single connection. | `deploy/aws/create-infra.sh:50`; `internal/store/store.go:73-78` |
| 2 | Database backups sit in `/var/lib/ct/backups` on the instance's root volume, which is created with `DeleteOnTermination=true`. | `deploy/remote.sh:49-51`; `deploy/aws/create-infra.sh:52` |
| 3 | Backups are taken before each deploy and each rollback. We haven't found a scheduled backup or a restore step in `deploy/`. | `deploy/remote.sh:312-323`, `:446`, `:471` |
| 4 | Per-key rate counters live in gateway memory, so a gateway restart clears them. | `internal/gateway/proxy.go:53-54`, `:118-137` |
| 5 | A chat call counts toward its key's limits before the box checks, so a call later refused for an unknown, disabled or offline box, or for a bad body, still counts. | `internal/gateway/proxy.go:169-212` |
| 6 | Refused calls leave no ledger row: an invalid key, the rate limit, a disabled box, an unreadable body and shaping errors. A call to an offline box writes a 503 row. | `internal/gateway/proxy.go:151-212`, `:188-194` |
| 7 | The ledger records a call's final outcome, which can differ from the status line the consumer already received: a 200 head followed by a lost box records 503. | `internal/gateway/proxy.go:314-331` |
| 8 | Token counts and card figures come from the producer's computer: the gateway reads the usage report in the answer and stores the card the agent sends. | `internal/gateway/proxy.go:437-450`; `internal/gateway/enroll.go:40-43`; `internal/gateway/hub.go:198-209` |
| 9 | The answer text comes from the producer's computer too. The gateway checks its status and `Content-Type`, then passes the body through. | `internal/gateway/proxy.go:286-313` |
| 10 | `release-name` deletes the box's `connections` rows and its `box_online` and `box_offline` events, and keeps its `usage` rows and call events. We haven't found other code that prunes `usage`, `events` or `connections`, and expired enrollments stay as rows. The hub keeps an in-memory entry for every box that has connected since it started. | `internal/store/store.go:748-778`; `internal/gateway/admin.go:21`; `internal/gateway/enroll.go:283-302`; `internal/gateway/hub.go:139-146` |
| 11 | We haven't found a `Strict-Transport-Security` header in the gateway or the Caddyfile, and the live site's headers on 11 December 2026 carried none. | `internal/gateway/api.go:120-126`; `deploy/Caddyfile:38-57` |
| 12 | The security group's SSH rule names the operator's address from the first run of `create-infra.sh`, and a rerun leaves it as it was. `deploy.sh` stops and reports when SSH fails. | `deploy/aws/create-infra.sh:34-42`; `deploy/deploy.sh:134-142` |
| 13 | Any process on the gateway host can reach the public listener: the unit allows `localhost`, and the deploy health check calls `127.0.0.1:8080` as root. | `deploy/ct-gateway.service:59-60`; `deploy/remote.sh:353` |
| 14 | When the installed Caddy already reports v2.11.9, setup skips the download and leaves that binary's checksum unchecked. | `deploy/remote.sh:229-233` |
| 15 | `install.sh` downloads `SHA256SUMS` and the agent binary from the same server. | `deploy/install.sh:85-88` |
| 16 | The box token sits in clear in the producer's `config.json`, mode 0600. Whoever can read that file can serve the box until it is enrolled again or its name released. | `internal/agent/agent.go:72-80`, `:108-138`; `internal/gateway/hub.go:295-310`, `:436-445` |
| 17 | The landing page writes a new consumer key as page text and into the curl and Python examples, and its Dashboard and Messenger links carry the key in a `#k=` fragment while they are followed. | `web/app.js:370-373`, `:394`, `:430-455` |
| 18 | After `release-name`, the box's former owner key keeps working as an ordinary key without queue priority. | `internal/store/store.go:748-764` |
| 19 | Confirmation codes carry 30 random bits and are stored as plain SHA-256; the other secrets carry 160 bits or more. | `internal/gateway/enroll.go:47-66`, `:352-353`; `internal/gateway/api.go:266-292` |
| 20 | Two computers holding the same box token replace each other's connection in turn; the run lock covers one configuration file on one computer. | `internal/gateway/hub.go:358-365`; `internal/agent/agent.go:752-762` |

## Source of truth

- `internal/gateway/api.go`
- `internal/gateway/enroll.go`
- `internal/gateway/hub.go`
- `internal/gateway/proxy.go`
- `internal/gateway/admin.go`
- `internal/store/store.go`
- `internal/proto/frame.go`
- `internal/agent/agent.go`
- `internal/agent/ollama_native.go`
- `internal/agent/lock_unix.go`
- `cmd/ct-gateway/main.go`
- `deploy/Caddyfile`
- `deploy/ct-gateway.service`
- `deploy/caddy.service`
- `deploy/remote.sh`
- `deploy/deploy.sh`
- `deploy/admin.sh`
- `deploy/install.sh`
- `deploy/aws/create-infra.sh`
- `deploy/aws/known_hosts`
- `check.sh`
- `.github/workflows/nightly.yml`
- `web/index.html`
- `web/app.js`
- `web/chat/messenger.html`
- `web/web_test.go`
- `web/messenger_test.go`

Related documents: [1-system-context.md](1-system-context.md), [3-components-gateway.md](3-components-gateway.md), [3-components-agent.md](3-components-agent.md), [7-delivery-and-gates.md](7-delivery-and-gates.md).
