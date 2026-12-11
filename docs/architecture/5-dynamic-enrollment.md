# Enrollment: from invite to card online

A producer joins Community Tokens from two places: the web page, and a terminal on the computer that runs the language model. The page gives out a one-time command, the computer runs it and prints a six-character code, and the producer types that code into the page to tie the two together. The computer then receives its own box token, connects out to the gateway, and its card turns online on the dashboard, 5.2 to 5.4 seconds after the command started in the live walks of 11 December 2026.

This document is the C4 dynamic view of that flow. The containers it moves between are drawn in [2-containers.md](2-containers.md); the gateway's enrollment handlers and hub are in [3-components-gateway.md](3-components-gateway.md), and the agent's `enroll` and `run` commands in [3-components-agent.md](3-components-agent.md). Once the card is online, a consumer's call follows [5-dynamic-chat-call.md](5-dynamic-chat-call.md). The set starts at [README.md](README.md).

## Who takes part

| In the diagrams | What it is | Code |
|---|---|---|
| Browser | The landing page at `https://communitytokens.org`; its script holds the enrollment in memory | `web/index.html:123-215`, `web/app.js:48-350` |
| Gateway | Caddy on the AWS host, in front of `ct-gateway serve` on `127.0.0.1:8080` with its SQLite database at `/var/lib/ct/ct.db`. Community Tokens, an initiative under the Economy of Wisdom Foundation, runs it | `deploy/Caddyfile:38-42`, `deploy/ct-gateway.service:15`, `internal/gateway/api.go:88-104` |
| Terminal | `install.sh`, then the `ct-agent enroll` and `ct-agent run` it starts | `deploy/install.sh:23-119`, `internal/agent/agent.go:502-615`, `internal/agent/agent.go:733-824` |
| Ollama | The producer's engine at `http://127.0.0.1:11434`. The agent probes Ollama first, then LM Studio at `http://127.0.0.1:1234` | `internal/engine/engine.go:19-28` |
| Operator | Makes the invite before step 1, over SSH | `deploy/admin.sh:30-39`, `internal/gateway/admin.go:38-49` |

## Dynamic view: a new box

Each numbered arrow is one HTTP request, one answer or one WebSocket frame. The gateway lane stands for Caddy, `ct-gateway` and SQLite together; [2-containers.md](2-containers.md) draws them apart.

```mermaid
sequenceDiagram
    autonumber
    participant browser as Browser, landing page
    participant gateway as Gateway on AWS, Caddy and ct-gateway with SQLite
    participant terminal as Terminal, install.sh then ct-agent
    participant ollama as Ollama on 127.0.0.1 port 11434
    Note over browser,gateway: Before step 1 the operator runs ct-gateway admin invite over SSH and gives the producer the invite
    browser->>gateway: POST /api/enroll/start with invite, box name, display name, location
    Note over gateway: invite unused, name allowed, enrollment stored as waiting for 10 minutes
    gateway-->>browser: 200 with enrollment code, browser secret, install command
    loop every 2 s
        browser->>gateway: GET /api/enroll/status, headers X-Enroll-Code and X-Browser-Secret
        gateway-->>browser: state waiting
    end
    Note over browser,terminal: The producer pastes the command into a terminal on the computer that runs Ollama
    terminal->>gateway: GET /install.sh
    gateway-->>terminal: install.sh as plain text
    terminal->>gateway: GET /dl/SHA256SUMS and /dl/ct-agent-OS-ARCH
    gateway-->>terminal: checksums and the agent binary
    Note over terminal: install.sh checks the SHA-256, installs ct-agent, runs ct-agent enroll CODE
    terminal->>ollama: GET /api/version, /api/tags, /api/ps and POST /api/show per model
    ollama-->>terminal: engine version and models
    Note over terminal: prints the computer and models, asks Share which model? [1]
    terminal->>ollama: POST /api/show for the shared model
    ollama-->>terminal: capabilities and num_ctx
    opt the shared model lists the thinking capability
        terminal->>ollama: POST /api/chat with an empty body
        ollama-->>terminal: 400 model is required, so Ollama serves native chat
    end
    terminal->>gateway: POST /api/enroll/redeem with code and card
    Note over gateway: state redeemed, card and two hashes stored
    gateway-->>terminal: 200 with redeem secret and confirmation code
    Note over terminal: prints Confirmation code XXX-XXX
    loop every 2 s, up to 10 minutes
        terminal->>gateway: GET /api/enroll/token, headers X-Enroll-Code and X-Redeem-Secret
        gateway-->>terminal: 202 state redeemed
    end
    browser->>gateway: GET /api/enroll/status
    gateway-->>browser: state redeemed and the machine that redeemed the code
    Note over browser,terminal: The producer checks the machine and types the code from the terminal into the page
    browser->>gateway: POST /api/enroll/confirm with code and confirmation code, header X-Browser-Secret
    Note over gateway: one transaction: invite used, owner key and box row created, state confirmed
    gateway-->>browser: 200 with box, owner key, address
    terminal->>gateway: GET /api/enroll/token, the next poll
    gateway-->>terminal: 200 with box and box token, once
    Note over terminal: enroll saves config.json with mode 0600, then install.sh starts ct-agent run
    terminal->>ollama: detect at the saved address, then POST /api/show per shared model
    ollama-->>terminal: the shared models are there, with capabilities and num_ctx
    opt a shared model lists the thinking capability
        terminal->>ollama: POST /api/chat with an empty body, once
        ollama-->>terminal: 400 model is required, so Ollama serves native chat
    end
    terminal->>gateway: WebSocket upgrade on /agent/connect, Authorization Bearer box token
    gateway-->>terminal: 101, the connection is open
    terminal->>gateway: hello frame with the card
    gateway-->>terminal: welcome frame with the box name
    browser->>gateway: GET /api/boxes, the dashboard every 2 s
    gateway-->>browser: the card with status online
```

### Steps

| # | What happens | Secret on the move | Code |
|---|---|---|---|
| before 1 | The operator runs `deploy/admin.sh invite "NOTE"`, which runs `sudo -u ct /opt/ct/ct-gateway admin invite NOTE` over SSH. The command stores the invite's hash with the note and prints the invite once | Invite, made | `deploy/admin.sh:30-39`, `internal/gateway/admin.go:38-49` |
| 1 | The page checks the invite is filled in and the box name is 3 to 32 lowercase letters, digits and hyphens, then sends `POST /api/enroll/start` with `{invite, box, display_name}`, plus `location` when one is typed. The gateway looks the invite up by hash (403 `invalid invite`, 403 `invite already used`), checks the name (reserved: `www api admin mail dl agent status`) and the location, and stores the enrollment as `waiting` with `expires_at` 10 minutes ahead | Invite, sent | `web/app.js:80-99`, `web/app.js:116-129`, `internal/gateway/enroll.go:45`, `internal/gateway/enroll.go:86-97`, `internal/gateway/enroll.go:210-275`, `internal/gateway/api.go:32`, `internal/store/store.go:490-496` |
| 2 | 200 `{code, browser_secret, expires_at, command, box, taken, proved}`. The command is `curl -fsSL https://communitytokens.org/install.sh \| sh -s -- <code>`. The page keeps the code and browser secret in script memory, shows the command with "The code in it works once, for 10 minutes." and starts polling | Enrollment code and browser secret, made | `internal/gateway/enroll.go:267-278`, `web/app.js:135-150`, `web/index.html:151-157` |
| 3, 4 | Every 2 s the page asks `GET /api/enroll/status` with the code and browser secret in headers. A poll with `?code=` in the address gets 400 before any lookup. The answer is `waiting` with the time the code works until | Enrollment code, browser secret | `web/app.js:11`, `web/app.js:165-189`, `internal/gateway/enroll.go:375-416` |
| 5, 6 | The terminal fetches `install.sh` from `/opt/ct/dl`, served as plain text | | `internal/gateway/api.go:102`, `internal/gateway/api.go:743-745`, `internal/gateway/api.go:777-781`, `deploy/ct-gateway.service:15` |
| 7, 8 | `install.sh` refuses a code with characters outside `A-Z a-z 0-9 _ -`, picks `ct-agent-<darwin\|linux>-<arm64\|amd64>`, sets `umask 077`, and downloads `SHA256SUMS` and the binary with `curl --proto =https --tlsv1.2`. It checks the SHA-256, installs `~/.communitytokens/bin/ct-agent` and runs `ct-agent enroll <code> --server <server> </dev/null` | Enrollment code, as a command argument | `deploy/install.sh:27-31`, `deploy/install.sh:55-113`, `deploy/install.sh:117`, `internal/gateway/api.go:103`, `internal/gateway/api.go:741-749` |
| 9, 10 | The agent probes Ollama with 2 s per call (`/api/version`, `/api/tags`, `/api/ps`, `/api/show`), or LM Studio's `/v1/models`. The engine address must be a loopback IP and list at least one model. The agent reads the hardware and the computer's name, prints them with the models, and asks `Share which model? [1]` on the terminal; with no terminal it shares model 1 | | `internal/engine/engine.go:19-28`, `internal/engine/engine.go:89`, `internal/engine/engine.go:105`, `internal/engine/engine.go:165`, `internal/engine/engine.go:210`, `internal/engine/engine.go:273`, `internal/agent/agent.go:518-557`, `cmd/ct-agent/main.go:148-167`, `internal/hw/hw.go:86-91` |
| 11, 12 | Through its loopback-only client, within 5 s, the agent asks Ollama's `/api/show` whether the shared model thinks (its capabilities list `thinking`) and for its `num_ctx` | | `internal/agent/agent.go:196-197`, `internal/agent/agent.go:273-285`, `internal/agent/agent.go:337-366`, `internal/agent/agent.go:558-563` |
| 13, 14 | These two arrows happen only when the engine is Ollama and the shared model thinks. The agent sends `POST /api/chat {}` within 5 s to check that Ollama serves native chat; Ollama 0.40.21 answers 400 `model is required` and loads nothing. With no answer it asks once more after 1 s. When native chat is served, the card reports the context every call asks for, labelled `served`. For a model without thinking the agent sends no `/api/chat` and the card keeps the context detection found | | `internal/agent/ollama_native.go:304-315`, `internal/agent/agent.go:566-576`, `internal/agent/agent.go:829-846`, `internal/agent/ollama_native.go:349-371` |
| 15 | `POST /api/enroll/redeem` with `{code, card}`. The card holds the hostname, hardware, engine, the shared model and the agent version. `box_token` goes along when `config.json` already holds a token for the same server (see re-enrollment below). The gateway takes up to 1 MB, finds the enrollment by code hash, requires `waiting` (410 expired, 409 already used) and a card with a hostname and a model, then moves it to `redeemed`, storing the card and the hashes of the two new secrets | Enrollment code; box token when present | `internal/agent/agent.go:578-589`, `internal/gateway/api.go:35`, `internal/gateway/enroll.go:304-361`, `internal/store/store.go:535-539` |
| 16 | 200 `{redeem_secret, box, confirm_code}`. The agent keeps the redeem secret in memory and prints `Confirmation code: XXX-XXX`, `Type it on the page and press Confirm.` | Redeem secret and confirmation code, made | `internal/gateway/enroll.go:352-363`, `internal/agent/agent.go:449-455`, `internal/agent/agent.go:590-599` |
| 17, 18 | Every 2 s for up to 10 minutes the agent asks `GET /api/enroll/token`. While the state is `redeemed` the answer is 202; a wrong redeem secret gets 403 | Enrollment code, redeem secret | `internal/agent/agent.go:55`, `internal/agent/agent.go:601-655`, `internal/gateway/enroll.go:503-521` |
| 19, 20 | The page's next status poll returns `redeemed` and the machine: computer name, chip, memory, GPU cores, system, engine and model shared. The page shows them over the confirmation field, with "Confirm only if this is your computer." The hostname reaches only this page: the public card has no hostname field | Enrollment code, browser secret | `internal/gateway/enroll.go:386-416`, `web/app.js:190-197`, `web/app.js:255-269`, `web/index.html:178-188`, `internal/gateway/api.go:404-424` |
| 21 | `POST /api/enroll/confirm` with `{code, confirm_code}` and `X-Browser-Secret`. The gateway checks the browser secret (403), the state (409 while waiting, 410 expired), then the typed code with case, hyphens and spaces ignored, O read as 0, I and L as 1. A wrong code counts a try and the fifth expires the enrollment. A match runs one transaction: the invite is marked used, the owner key and the box row are inserted, the state becomes `confirmed` and `expires_at` moves 10 minutes ahead for the token pickup. Then `hub.drop` closes any agent still connected for the name | Enrollment code, browser secret, confirmation code | `web/app.js:271-291`, `internal/gateway/enroll.go:68-84`, `internal/gateway/enroll.go:418-494`, `internal/store/store.go:544-553`, `internal/store/store.go:580-653` |
| 22 | 200 `{box, owner_key, address}`. The page stops polling, forgets the code and browser secret, and shows `https://<box>.communitytokens.org`, its `/v1` address, the owner key masked with Show and Copy, and a link to the card on the dashboard | Owner key, made | `internal/gateway/enroll.go:495-500`, `web/app.js:296-298`, `web/app.js:310-333`, `web/common.js:165-193`, `web/index.html:197-215` |
| 23, 24 | The agent's next poll finds `confirmed` with no token collected and the window open. The gateway makes the box token and, in one transaction, stores its hash on the enrollment and on the box row, provided the box still stands on this enrollment's Confirm (else 410). 200 `{box, token}`, once | Box token, made | `internal/gateway/enroll.go:517-545`, `internal/store/store.go:660-685` |
| after 24 | The agent saves `{server, box, token, models, engine_base_url}` to `~/.communitytokens/config.json`: folder 0700, a temporary file at 0600, fsync, rename. It prints `Enrolled <box>.` and the API address. `install.sh` then runs `exec ct-agent run`, which takes an exclusive lock on `config.json.lock` | | `internal/agent/agent.go:108-139`, `internal/agent/agent.go:605-613`, `deploy/install.sh:119`, `internal/agent/agent.go:738-766`, `internal/agent/lock_unix.go:14-34` |
| 25, 26 | `run` detects the engine once at the saved address, keeps the shared models it finds and asks `/api/show` whether each one thinks and for its `num_ctx` | | `internal/agent/agent.go:767-789` |
| 27, 28 | These two arrows happen only when the engine is Ollama and at least one shared model thinks: one native chat check, as at steps 13 and 14, for all of them. A thinking model the check finds served reports the context every call asks for; when the check fails, that model keeps thinking on. `run` then builds the card for the whole run | | `internal/agent/agent.go:797-821`, `internal/agent/ollama_native.go:304-315` |
| 29, 30 | The agent dials `wss://communitytokens.org/agent/connect` within 15 s with `Authorization: Bearer <box token>` and `User-Agent: ct-agent/<version>`. Caddy's apex block passes the upgrade to `Hub.ServeAgent`, which looks the token up by hash (401 `box token required` or `unknown box token`), refuses a disabled box (403) and accepts the WebSocket | Box token | `internal/agent/agent.go:958-968`, `deploy/Caddyfile:38-42`, `internal/gateway/api.go:104`, `internal/gateway/hub.go:287-327` |
| 31, 32 | The agent sends `hello` with its card; the gateway waits up to 10 s for it, stores the card in memory and in `boxes.card_json`, answers `welcome` with the box name, inserts a `connections` row with a `box_online` event, and marks the box online. The agent prints `connected: <box> is online at https://<box>.communitytokens.org/v1, sharing <models>` | | `internal/agent/agent.go:984-999`, `internal/gateway/hub.go:341-375`, `internal/store/store.go:214-218`, `internal/store/store.go:229-253` |
| 33, 34 | The dashboard reads `GET /api/boxes` every 2 s. A box is online while the hub holds a connection for it, and online cards come first | | `web/dashboard.js:32`, `web/dashboard.js:227`, `web/dashboard.js:1462`, `internal/gateway/hub.go:148-154`, `internal/gateway/api.go:481-522` |

## The secrets

Seven secrets appear during enrollment. The gateway stores each one as a SHA-256 hash (`internal/gateway/hub.go:123-127`). It finds the invite, the enrollment code and the owner key by an SQL lookup on that hash (`internal/gateway/enroll.go:226`, `internal/gateway/enroll.go:284`, `internal/gateway/enroll.go:128`), and the box token the same way at `/agent/connect` (`internal/gateway/hub.go:297`, `internal/store/store.go:208`). It compares the browser secret, the redeem secret, the confirmation code and the box token at redeem with their stored hash in constant time (`internal/gateway/api.go:295-301`, used at `internal/gateway/enroll.go:341`, `:396`, `:431`, `:454` and `:513`). Every secret comes from `crypto/rand`. Six are written in lowercase base32 (`internal/gateway/api.go:267-293`); the confirmation code has its own generator, six uppercase Crockford base32 characters (`internal/gateway/enroll.go:47-66`).

| Secret | Looks like | Made at step | Where it is stored | How long it lives | Code |
|---|---|---|---|---|---|
| Invite | `cti_` and 52 characters | before 1 | Printed once to the operator, who passes it to the producer. The page keeps it in memory so the owner key form can start again with it. Gateway: hash in `invites.code` | Until Confirm marks it used. One invite can start several enrollments, and the first Confirm uses it. We haven't found an expiry time for an unused invite | `internal/gateway/admin.go:43-49`, `web/app.js:137`, `internal/store/store.go:20-21`, `internal/store/store.go:597` |
| Enrollment code | 52 characters, no prefix | 2 | Page memory and the command on screen; the terminal's command line; the `ct-agent enroll` process. Gateway: hash in `enrollments.code` | 10 minutes from start for redeem and Confirm. After Confirm it names the enrollment at the token pickup, inside the 10-minute token window; once the token is collected, a poll gets 410. The page forgets it at step 22 or on expiry | `internal/gateway/enroll.go:267-270`, `internal/gateway/enroll.go:517-531`, `web/app.js:140`, `web/app.js:312`, `web/app.js:337` |
| Browser secret | `cts_` and 52 characters | 2 | Page script memory only. Gateway: `enrollments.browser_secret_hash` | Until Confirm or expiry, when the page clears it | `internal/gateway/enroll.go:268-270`, `web/app.js:141`, `web/app.js:313`, `web/app.js:338` |
| Redeem secret | `cts_` and 52 characters | 16 | Memory of the `ct-agent enroll` process only. Gateway: `enrollments.redeem_secret_hash` | Until the token is collected, the enrollment expires or the agent's 10-minute wait ends; it goes when the enroll process exits | `internal/gateway/enroll.go:352`, `internal/store/store.go:535-539`, `internal/agent/agent.go:590-604` |
| Confirmation code | 6 characters from `0-9` and `A-Z` without I, L, O, U, printed as `XXX-XXX` | 16 | The producer's terminal screen, then the page's Confirm field. Gateway: `enrollments.confirm_hash`, wrong tries in `confirm_tries` | Until Confirm, the fifth wrong code, or the end of the 10 minutes from start; redeem leaves the deadline where it was | `internal/gateway/enroll.go:47-66`, `internal/gateway/enroll.go:454-466`, `internal/store/store.go:535-553` |
| Owner key | `ctk_` and 32 characters | 22 | The producer, who saves it; the page shows it once, masked. Gateway: a `keys` row with its hash and `owner_box` set to the box | We haven't found an expiry time for it. The operator's `disable-key` turns it off; `release-name` turns it into a consumer key; re-enrollment keeps it. It lets the producer's own calls go first and proves possession of the box | `internal/gateway/enroll.go:472-474`, `internal/store/store.go:603-618`, `internal/gateway/admin.go:19-21`, `internal/store/store.go:764`, `internal/gateway/proxy.go:216` |
| Box token | `ctt_` and 52 characters | 24 | `~/.communitytokens/config.json`, mode 0600; the agent never prints it. Gateway: `boxes.token_hash` and `enrollments.box_token_hash` | Handed out once. It works until the name is enrolled again (Confirm clears the hash) or released (the box row is deleted). A disabled box keeps its token and gets 403 | `internal/gateway/enroll.go:532-545`, `internal/agent/agent.go:72-80`, `internal/store/store.go:639-641`, `internal/store/store.go:758`, `internal/gateway/hub.go:307-310` |

Where each secret sits, and who hands it to whom. Solid arrows are network calls; dotted arrows are the two hand-offs the producer makes, pasting the command and typing the code.

```mermaid
flowchart LR
    subgraph opbox [Operator laptop]
        adminsh["deploy/admin.sh invite NOTE"]
    end
    subgraph tab [Browser tab, page script memory]
        pinvite["Invite"]
        pcode["Enrollment code"]
        psecret["Browser secret"]
        powner["Owner key, shown once, masked"]
        pconfirm["Confirm field"]
    end
    subgraph pc [Producer computer]
        subgraph enrollproc [ct-agent enroll, process memory]
            acode["Enrollment code"]
            aredeem["Redeem secret"]
            aconfirm["Confirmation code, printed on screen"]
        end
        cfgfile[("~/.communitytokens/config.json, mode 0600, box token")]
        runproc["ct-agent run"]
        ollama["Ollama on 127.0.0.1"]
    end
    subgraph aws [AWS host]
        caddy["Caddy, log filter deletes the secret headers"]
        gw["ct-gateway"]
        db[("SQLite ct.db, a SHA-256 hash of each secret")]
    end
    adminsh -->|over SSH, stores the invite hash| db
    adminsh -.->|the operator passes the invite on| pinvite
    gw -->|step 2| pcode
    gw -->|step 2| psecret
    pcode -.->|the producer pastes the command| acode
    gw -->|step 16| aredeem
    gw -->|step 16| aconfirm
    aconfirm -.->|the producer types the code| pconfirm
    gw -->|step 22| powner
    gw -->|step 24| cfgfile
    cfgfile --> runproc
    runproc -->|WebSocket, Bearer box token| caddy
    caddy --> gw
    gw --> db
    runproc -->|loopback HTTP, no credential| ollama
    classDef store fill:#efe8dc,stroke:#8a7f70,color:#1c1814
    classDef ext fill:#e3e8ef,stroke:#5b6b80,color:#1c1814
    class db,cfgfile store
    class ollama ext
```

| Arrow | Code |
|---|---|
| `deploy/admin.sh` stores the invite hash | `deploy/admin.sh:30-39`, `internal/gateway/admin.go:43-49` |
| The page receives the code and browser secret, then the owner key | `internal/gateway/enroll.go:276-278`, `internal/gateway/enroll.go:500`, `web/app.js:140-141`, `web/app.js:319-322` |
| The command carries the code into the terminal | `internal/gateway/enroll.go:276-277`, `deploy/install.sh:117` |
| The agent receives the redeem secret and confirmation code, then the box token | `internal/gateway/enroll.go:363`, `internal/gateway/enroll.go:545`, `internal/agent/agent.go:590-608` |
| The producer types the code into `#confirm-code` | `web/index.html:181-188`, `web/app.js:271-291` |
| `run` reads the token and dials through Caddy | `internal/agent/agent.go:738-751`, `internal/agent/agent.go:958-968`, `deploy/Caddyfile:38-42` |
| Calls to Ollama go to a loopback address with no credential | `internal/agent/agent.go:271-285`, `internal/engine/engine.go:58-72` |

Caddy's log filter deletes `Authorization`, `X-Browser-Secret`, `X-Redeem-Secret`, `X-Enroll-Code` and a `code` query parameter from anything it logs, and the Caddyfile keeps no access log (`deploy/Caddyfile:21-35`). The polls carry the code in the `X-Enroll-Code` header (`web/app.js:171-173`, `internal/agent/agent.go:622-623`).

## How the confirmation code ties the page to the computer

The enrollment code is on the screen for anyone nearby to read. On its own it cannot finish an enrollment: status and Confirm also need the browser secret, which only the page that started the enrollment holds (`internal/gateway/enroll.go:396-399`, `internal/gateway/enroll.go:431-434`).

Suppose someone else's agent redeems the code first. The enrollment moves to `redeemed`, and the producer's own agent then gets 409 `enrollment code already used` and prints no confirmation code (`internal/gateway/enroll.go:318-325`). The other agent holds a confirmation code but has no browser secret to Confirm with, so the enrollment runs out its 10 minutes and that agent receives no box token, which the gateway issues only after Confirm (`internal/gateway/enroll.go:503-531`). The handler's own comment sets out this design (`internal/gateway/enroll.go:19-43`). The page also shows the machine that redeemed the code before the producer confirms (step 20).

## Enrollment states

```mermaid
flowchart LR
    page(["Start on the page"]) --> waiting["waiting"]
    waiting -->|the agent redeems the code| redeemed["redeemed"]
    redeemed -->|Confirm with the right code| confirmed["confirmed"]
    confirmed -->|first token poll inside the window| collected["confirmed, box token collected"]
    waiting -->|10 minutes from start| expired["expired"]
    redeemed -->|10 minutes from start, or the fifth wrong code| expired
    waiting -->|release-name, when the name has a box row| expired
    redeemed -->|release-name, when the name has a box row| expired
    confirmed -->|release-name before the pickup| expired
```

| Transition | Code |
|---|---|
| start inserts `waiting` with 10 minutes | `internal/gateway/enroll.go:267-272`, `internal/store/store.go:490-496` |
| redeem moves `waiting` to `redeemed`, only while unexpired | `internal/store/store.go:535-539` |
| Confirm moves `redeemed` to `confirmed` and resets `expires_at` to the token window | `internal/store/store.go:650-653` |
| the token pickup sets `box_token_hash`; the state stays `confirmed` | `internal/store/store.go:660-685` |
| a request that reads a `waiting` or `redeemed` row at or past `expires_at` marks it `expired` | `internal/gateway/enroll.go:283-302`, `internal/store/store.go:556-560` |
| the fifth wrong confirmation code | `internal/gateway/enroll.go:52`, `internal/store/store.go:544-553` |
| the operator's `release-name` deletes the box row, then expires the name's open enrollments: `waiting`, `redeemed`, and `confirmed` with the token uncollected. A name with no box row, such as a first enrollment before Confirm, stops at `no box <name>` and its enrollment stays as it is. A `confirmed` enrollment's name always has a box row, since Confirm inserts or updates it | `internal/store/store.go:758-762`, `internal/store/store.go:773-774`, `internal/gateway/admin.go:113-114`, `internal/store/store.go:580-653` |

The schema allows only these four states (`internal/store/store.go:26`). Expiry happens when a request reads the row; we haven't found a background job that expires enrollments.

## Re-enrollment with proof of possession

A box name stays with its box. To enroll a taken name again, the producer proves they hold that box: with its owner key typed on the page, or with its box token, which the agent on the computer that serves the box sends by itself. The data the agent reports about the computer proves nothing, since most of it is public (`internal/gateway/enroll.go:40-43`). Re-enrollment also needs an unused invite, because start checks the invite before the name (`internal/gateway/enroll.go:225-237`) and Confirm marks it used (`internal/store/store.go:597`).

| Proof | Who presents it | Where the gateway checks it | Code |
|---|---|---|---|
| Owner key | The page, when the producer uses the "This name is taken" form. The form starts a fresh enrollment with `owner_key` in the start body | At start: it must be the box's enabled owner key, else 409. The enrollment records the owner key's id as its proof, and the page says "Owner key accepted." | `web/index.html:159-170`, `web/app.js:102-111`, `web/app.js:126-128`, `internal/gateway/enroll.go:123-136`, `internal/gateway/enroll.go:248-266` |
| Box token | The agent, from `config.json`, whenever that file holds a token for the same server | At redeem: it must match `boxes.token_hash`, else 409 | `internal/agent/agent.go:579-582`, `internal/gateway/enroll.go:331-346` |
| Either | | At Confirm: the recorded proof must equal the box's current owner key id, else 409 | `internal/store/store.go:622-628`, `internal/gateway/enroll.go:478-480` |

The diagram follows the box token path on the computer that serves the box, while its earlier `ct-agent run` is still open. T1 is the box token the computer holds before; T2 is the one re-enrollment issues.

```mermaid
sequenceDiagram
    autonumber
    participant browser as Browser, landing page
    participant gateway as Gateway on AWS
    participant newagent as ct-agent enroll, from the new command
    participant cfg as config.json on the producer computer
    participant oldrun as ct-agent run, already serving the box
    Note over gateway,oldrun: The box is online. The old run holds T1 and config.json.lock
    browser->>gateway: POST /api/enroll/start with an unused invite and the taken name
    gateway-->>browser: 200 with code, browser secret, command, taken true
    newagent->>cfg: read the saved configuration
    cfg-->>newagent: server, box and token T1
    newagent->>gateway: POST /api/enroll/redeem with code, card and box_token T1
    Note over gateway: T1 matches the box row, so the proof is recorded
    gateway-->>newagent: 200 with redeem secret and confirmation code
    browser->>gateway: POST /api/enroll/confirm with code and the typed confirmation code
    Note over gateway: one transaction: invite used, new card, token hash cleared, owner key kept
    gateway-xoldrun: hub.drop closes the old WebSocket
    gateway-->>browser: 200 with owner_key_kept true and the address
    oldrun->>gateway: dial /agent/connect with T1
    gateway-->>oldrun: 401 unknown box token
    newagent->>gateway: GET /api/enroll/token
    gateway-->>newagent: 200 with box token T2
    newagent->>cfg: save T2 through a temporary file and a rename
    Note over newagent: install.sh starts ct-agent run, which stops because the old run holds config.json.lock
    oldrun->>cfg: read the configuration again
    cfg-->>oldrun: token T2 with the same server, box, engine and models
    oldrun->>gateway: dial /agent/connect with T2, then hello with the card
    gateway-->>oldrun: welcome, the box is online again
```

| # | What happens | Code |
|---|---|---|
| 1, 2 | Start with an unused invite and the taken name. Without an owner key the answer says `taken: true`, and the page shows "This name is taken. To re-enroll that box, run the command on the computer that serves it, or enter its owner key." | `internal/gateway/enroll.go:225-278`, `web/app.js:144-146`, `web/index.html:159-160` |
| 3, 4 | `ct-agent enroll` reads the saved configuration and finds T1 for the same server | `internal/agent/agent.go:579-582` |
| 5, 6 | Redeem with `box_token`. The gateway records the box's owner key id as proof and answers as for a new box | `internal/gateway/enroll.go:331-363`, `internal/store/store.go:535-539` |
| 7 | Confirm. The box keeps its created time, usage and owner key; it takes the new card and machine id; its token hash is cleared until the new agent collects one. A display name or location left empty keeps the box's own | `internal/store/store.go:571-579`, `internal/store/store.go:622-647` |
| 8 | `hub.drop` closes the old agent's connection at once. The gateway's heartbeat also closes, within 15 s, any connection whose token hash no longer matches the box row | `internal/gateway/enroll.go:491-493`, `internal/gateway/enroll.go:548-559`, `internal/gateway/hub.go:437-445` |
| 9 | 200 `{box, owner_key_kept: true, message, address}`; the page shows "This box keeps its owner key: the one you have still works." | `internal/gateway/enroll.go:495-498`, `web/app.js:323-327` |
| 10, 11 | After its reconnect delay (1 s when the connection had lasted 15 s or more), the old run dials with T1 and gets 401, since Confirm cleared the hash. It prints that the gateway refused the token and waits again before reading the file | `internal/agent/agent.go:875-890`, `internal/agent/agent.go:969-973`, `internal/gateway/hub.go:297-300` |
| 12 to 14 | The new enroll collects T2 on its next poll and saves it | `internal/gateway/enroll.go:517-545`, `internal/agent/agent.go:601-608`, `internal/agent/agent.go:108-139` |
| after 14 | `install.sh` runs `exec ct-agent run`. The old run holds the lock, so the new run stops with `another ct-agent run (process <pid>) is already serving <box> ...` | `deploy/install.sh:119`, `internal/agent/agent.go:752-762` |
| 15, 16 | The old run reads `config.json` again; while the file still holds T1 it reads it up to two more times, 3 s apart. It takes T2 when the server, box, engine address and models are unchanged, and prints that the file has a new box token | `internal/agent/agent.go:897-905`, `internal/agent/agent.go:909-940` |
| 17, 18 | The old run connects with T2, sends `hello`, and gets `welcome` | `internal/agent/agent.go:958-999`, `internal/gateway/hub.go:287-375` |

What happens to the agent that served the box before, case by case:

| Case | What the earlier `ct-agent run` does | Code |
|---|---|---|
| Same computer, no `run` open | The install command's own `ct-agent run` takes the lock and connects with T2 | `deploy/install.sh:119`, `internal/agent/agent.go:752-766` |
| Same computer, `run` open, same model | As in the diagram: dropped, refused once, then online again with T2 | `internal/agent/agent.go:888-940` |
| Same computer, `run` open, another model chosen | It reads T2 with other settings and ends: `... now holds another box or other settings; start ct-agent run again`. The install command's `run` has already stopped at the lock, so the producer starts `ct-agent run` | `internal/agent/agent.go:934-936`, `internal/agent/agent.go:752-762` |
| Another computer, owner key path | Dropped, refused, and its file still holds T1 after two more reads, so it ends: `the gateway no longer accepts this computer's box token for <box>: the box was enrolled again or its name released; enroll again from communitytokens.org` | `internal/agent/agent.go:918-933` |

## Refusals a producer can meet

| When | Answer | Code |
|---|---|---|
| Start with an invite the gateway does not know | 403 `invalid invite` | `internal/gateway/enroll.go:227-230` |
| Start with an invite another enrollment has confirmed | 403 `invite already used` | `internal/gateway/enroll.go:234-236` |
| Redeem after the 10 minutes | 410 `enrollment code expired` | `internal/gateway/enroll.go:320-322` |
| Redeem of a code another agent redeemed | 409 `enrollment code already used` | `internal/gateway/enroll.go:323-325` |
| Redeem of a taken name with no proof | 409 `box name is taken: enroll it again with its owner key, or from the agent that holds its box token; ...` | `internal/gateway/enroll.go:117-121`, `internal/gateway/enroll.go:343-345` |
| Confirm before the computer ran the command | 409 `waiting for the computer to run the command` | `internal/gateway/enroll.go:440-441` |
| Confirm with a wrong code | 403 `confirmation code does not match`; the fifth adds that the enrollment has expired | `internal/gateway/enroll.go:454-466` |
| A second token pickup | 410 `box token already collected` | `internal/gateway/enroll.go:525-527` |
| The agent waits 10 minutes without a Confirm | The agent stops with `no Confirm within 10 minutes: start again on communitytokens.org` | `internal/agent/agent.go:648-650` |

## Measured times

From the live tests on `https://communitytokens.org` on 11 December 2026, on a MacBook Pro with Ollama 0.40.21 (`docs/demo/test-log.md:3`).

| Step | Time | Code |
|---|---|---|
| `ct-agent enroll` started to confirmation code printed | 0.57 to 0.69 s | `docs/demo/test-log.md:11`, `docs/demo/test-log.md:64` |
| Confirm to box token collected | 1.20 to 1.24 s | `docs/demo/test-log.md:12`, `docs/demo/test-log.md:65` |
| `ct-agent run` started to card online | 1.05 to 1.13 s | `docs/demo/test-log.md:13`, `docs/demo/test-log.md:66` |
| `ct-agent enroll` started to card online | 3.72 to 3.95 s | `docs/demo/test-log.md:14`, `docs/demo/test-log.md:67` |
| Browser walk: command started to card online | 5.20 s and 5.43 s, 0.91 s and 0.93 s after Confirm | `docs/demo/test-log.md:36`, `docs/demo/test-log.md:72` |

## Source of truth

- `internal/gateway/enroll.go`: start, redeem, status, confirm and token handlers, the confirmation code, proof of possession
- `internal/gateway/api.go`: routes, secret formats and hashing helpers, the enrollment time limit, downloads, the public card
- `internal/gateway/hub.go`: `/agent/connect`, hello and welcome, the heartbeat's token check
- `internal/gateway/admin.go`: the invite and the admin commands
- `internal/gateway/proxy.go`: owner key priority
- `internal/store/store.go`: tables, enrollment transitions, Confirm and token transactions, release-name
- `internal/agent/agent.go`: `enroll`, the token poll, the configuration file, `run`, the reconnect loop and token reload
- `internal/agent/lock_unix.go`: the run lock
- `internal/agent/ollama_native.go`: the native chat check
- `internal/engine/engine.go`: engine detection
- `internal/hw/hw.go`: the computer's name
- `cmd/ct-agent/main.go`: where the model prompt reads its answer
- `deploy/install.sh`: download, checksum, enroll, run
- `deploy/admin.sh`: the operator's SSH command
- `deploy/Caddyfile`: TLS, the log filter, the proxy to the gateway
- `deploy/ct-gateway.service`: listeners, database and downloads folder
- `web/index.html`, `web/app.js`, `web/common.js`: the enrollment form, polls, Confirm, the owner key display
- `web/dashboard.js`: the card poll
- `docs/demo/test-log.md`: measured times
