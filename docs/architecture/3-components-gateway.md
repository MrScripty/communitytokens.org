# Gateway components

The gateway is the one program on the Community Tokens server that serves the website, hands out keys, and keeps a line open to every producer's computer that shares its language model. Inside it, a handful of parts each do one job: one serves the pages, one signs up new computers, one gives out keys, one holds the open lines, and one passes each question down a line and writes a row in the public ledger. What they need to keep sits in one database file on the same server.

This page is level 3 of the C4 set. [2-containers.md](2-containers.md) shows `ct-gateway` as one box beside Caddy, `ct-agent` and the browser pages; this page opens that box. The agent's own parts are in [3-components-agent.md](3-components-agent.md), and the server it runs on is in [4-deployment.md](4-deployment.md). Community Tokens is an initiative under the Economy of Wisdom Foundation, a not-for-profit society.

## Where the gateway sits

`ct-gateway serve` is one Go process with two listeners, both on the loopback address. Caddy terminates TLS and forwards requests to them. In production the systemd unit lets the process bind those two ports and reach loopback only.

| Listener | Address | Who calls it | Handler | Code |
|---|---|---|---|---|
| Public | `127.0.0.1:8080` | Caddy, for `communitytokens.org` and every `<box>.communitytokens.org` | `Gateway.ServeHTTP` | `cmd/ct-gateway/main.go:81`, `cmd/ct-gateway/main.go:151`, `internal/gateway/api.go:112-129` |
| Internal | `127.0.0.1:8081` | Caddy's on-demand TLS ask | `Gateway.Internal` | `cmd/ct-gateway/main.go:82`, `cmd/ct-gateway/main.go:151`, `internal/gateway/api.go:133-137` |

- `newSite` wires the parts at start: the hub, the proxy, the gateway, the site handler `web.Handler()` and the messenger files `web.Chat()` (`cmd/ct-gateway/main.go:103-120`).
- Caddy proxies the apex and box hosts to port 8080 with `flush_interval -1`, so a streamed answer reaches the caller as it is written (`deploy/Caddyfile:38-42`, `deploy/Caddyfile:49-57`). Caddy answers `www.communitytokens.org` with a 301 to the apex before the gateway sees it (`deploy/Caddyfile:44-47`).
- The HTTP servers set a 10-second header timeout and a 120-second idle timeout, and leave the write timeout at zero because a relayed answer streams for up to 10 minutes; the relay sets its own 30-second deadline for each write to the consumer (`internal/gateway/proxy.go:354-380`) (`cmd/ct-gateway/main.go:184-187`).
- The unit runs `/opt/ct/ct-gateway serve --db /var/lib/ct/ct.db --listen 127.0.0.1:8080 --internal-listen 127.0.0.1:8081 --dl /opt/ct/dl`, allows only `localhost` and binds only TCP 8080 and 8081 (`deploy/ct-gateway.service:15`, `deploy/ct-gateway.service:57-63`).

## Components

Arrows point from the part that starts a call to the part it calls. Tinted boxes sit outside the gateway: the tan ones are other systems and people, the blue ones hold data.

```mermaid
flowchart LR
  browser["Visitor's browser<br/>landing page, dashboard, messenger"]
  app["Consumer's app or script<br/>OpenAI-compatible client with an API key"]
  agent["ct-agent<br/>on a producer's computer"]
  execnode["ct-exec<br/>on an Execution Node"]
  opshell["Operator's shell<br/>deploy/admin.sh over SSH"]
  caddy["Caddy<br/>TLS and certificates"]

  subgraph gw["ct-gateway serve: one Go process"]
    router["Host router<br/>Gateway.ServeHTTP"]
    tlsask["TLS ask<br/>internal listener"]
    site["Site handler<br/>web.Handler"]
    msgr["Messenger handler<br/>messenger, boxPage, web.Chat"]
    readapi["Read API<br/>cards, ledger, stats, activity, site"]
    cardcache["Card cache<br/>2 seconds"]
    statscache["Stats cache<br/>2 seconds"]
    enroll["Enrollment<br/>start, redeem, status, confirm, token"]
    keyissue["Key issue<br/>POST /api/keys"]
    dlfiles["Downloads<br/>install.sh and agent binaries"]
    proxy["Proxy<br/>key, rate limit, shaping, relay, ledger row"]
    hub["Hub<br/>agent WebSockets, slots, queue, heartbeat"]
    nodehub["Node hub<br/>node WebSockets, signed calls, heartbeat"]
    subgraph stpkg["Store: internal/store"]
      storepkg["Store<br/>SQL for every table"]
      journal["Events journal<br/>written with each row it records"]
    end
  end

  dldir[("Download folder<br/>/opt/ct/dl")]

  subgraph adm["ct-gateway admin: a second process, same binary"]
    admincmd["Admin commands<br/>invite, pause-keys, key-rate, max-tokens,<br/>disable-key, disable-box, release-name"]
  end

  dbfile[("SQLite file<br/>/var/lib/ct/ct.db")]

  browser -->|"HTTPS"| caddy
  app -->|"HTTPS with an API key"| caddy
  agent -->|"WSS with its box token, frames both ways"| caddy
  execnode -->|"WSS with its node token, frames both ways"| caddy
  caddy -->|"127.0.0.1:8080"| router
  caddy -->|"127.0.0.1:8081, before a box certificate"| tlsask
  router -->|"apex pages and files"| site
  router -->|"apex /messenger; box host GET / and /_/"| msgr
  router -->|"apex GET /api/ reads"| readapi
  router -->|"apex /api/enroll/"| enroll
  router -->|"apex POST /api/keys"| keyissue
  router -->|"apex /install.sh and /dl/"| dlfiles
  router -->|"apex /agent/connect"| hub
  router -->|"apex /exec/connect and GET /api/gateway-key"| nodehub
  router -->|"box host /v1/"| proxy
  readapi --> cardcache
  readapi --> statscache
  readapi -->|"online, queue, in flight"| hub
  msgr -->|"status and models"| hub
  proxy -->|"slot, relay, cancel"| hub
  enroll -->|"drop the old line at confirm"| hub
  cardcache -->|"online flag and last seen"| hub
  statscache -->|"is each box online"| hub
  cardcache -->|"totals and connections"| storepkg
  statscache -->|"boxes, ledger, events"| storepkg
  readapi -->|"boxes, ledger rows, activity"| storepkg
  msgr -->|"box row"| storepkg
  enroll -->|"invites, enrollments, boxes, owner key"| storepkg
  keyissue -->|"keys and settings"| storepkg
  proxy -->|"key, box row, usage row"| storepkg
  hub -->|"token lookup, card, connection rows"| storepkg
  nodehub -->|"node token lookup, node row"| storepkg
  tlsask -->|"is the box enrolled"| storepkg
  storepkg -->|"same transaction"| journal
  storepkg -->|"WAL, one connection"| dbfile
  dlfiles -->|"reads"| dldir
  opshell ----->|"SSH, then sudo -u ct"| admincmd
  admincmd -->|"its own connection to the same file"| dbfile

  classDef ext fill:#f3e8d6,stroke:#8a6d3b,color:#222222
  classDef data fill:#e3eef8,stroke:#3b6a8a,color:#222222
  class browser,app,agent,execnode,opshell,caddy ext
  class dbfile,dldir data
```

| Component | What it does | Code |
|---|---|---|
| Host router | Sends each request by its host. The apex goes to the apex route table with the site's security headers; a box host's GET or HEAD of `/` or `/_/...` goes to the messenger handler; every other box-host request goes to the proxy. | `internal/gateway/api.go:112-129`, `internal/gateway/api.go:141-151` |
| Site handler | Serves the landing page at `/`, the dashboard at `/dashboard`, and their embedded scripts, styles, fonts and images, each with an ETag. Any other path gets 404. | `internal/gateway/api.go:153-159`, `web/web.go:42-86` |
| Messenger handler | On the apex, serves the messenger page at `/messenger` and its files under `/_/`. On a box host, checks that the box has a row, then serves the same page at `/`, the box's status, with the answer cap, at `/_/status` and the Donate setting and the answer cap at `/_/site`. | `internal/gateway/messenger.go:37-75`, `internal/gateway/messenger.go:79-112`, `internal/gateway/messenger.go:116-123`, `web/messenger.go:33` |
| Read API | Public JSON for the pages: the cards, one box's card, the ledger, the dashboard counts, the activity journal, and the Donate link with the answer cap. The ledger and its totals leave out the rows of a disabled box. | `internal/gateway/api.go:537`, `internal/gateway/api.go:580`, `internal/gateway/api.go:725`, `internal/gateway/api.go:907`, `internal/gateway/api.go:1075`, `internal/gateway/api.go:844` |
| Card cache | Holds each box's ledger totals and connection history for 2 seconds, so a room of phones polling one box reads those tables once per window. Each read also records the hub's online flag and last-seen time for the box. | `internal/gateway/api.go:42`, `internal/gateway/api.go:611-699`, `internal/gateway/api.go:645`, `internal/gateway/api.go:693` |
| Stats cache | Holds the whole `/api/stats` answer for 2 seconds. Callers wait on one lock, so each window computes once however many dashboards ask. Each computation asks the hub whether each box is online. | `internal/gateway/api.go:41`, `internal/gateway/api.go:76-83`, `internal/gateway/api.go:921-940`, `internal/gateway/api.go:958` |
| Enrollment | Five steps that sign up a producer's computer: start (browser), redeem (agent), status (browser), confirm (browser, with the code the agent prints), token (agent). Confirm closes any line still open with the box's old token. | `internal/gateway/enroll.go:210-546`, `internal/gateway/enroll.go:491-493`, `internal/gateway/enroll.go:549-559` |
| Key issue | Issues a consumer API key once the notice is accepted, at most `key_rate` keys an hour from one address (5 unless the admin sets another), and refuses while keys are paused. The key is shown once; the gateway keeps its hash. | `internal/gateway/api.go:349-404` |
| Downloads | Serves `install.sh` (a copy of `deploy/install.sh` made by the build) and the agent binaries from the `--dl` folder, opened with `os.OpenRoot` so a path cannot leave it. | `internal/gateway/api.go:767-809`, `scripts/build.sh:61` |
| Proxy | The box API at `<box>.communitytokens.org/v1`: `GET /v1/models` from the card, and relayed `POST /v1/chat/completions`, `/v1/images/generations`, `/v1/audio/speech` and `/v1/audio/transcriptions` (up to 10 MiB multipart audio). Checks the key, counts the rate limit (20 a minute and 200 a day per key), checks the box and shared model, shapes chat requests to the answer cap, limits image `n` to 4, enforces per-endpoint non-executable response content types with `nosniff`, streams answers back with a 30-second write deadline, and writes one ledger row. | `internal/gateway/proxy.go` |
| Hub | Accepts each agent's WebSocket after checking its box token, keeps the latest machine card (a `hello` after the first on a connection replaces it at most once every 10 seconds, and its memory and GPU figures are held to what a computer can have), runs 2 slots and a 20-place queue per box with owners first, sends a `ping` every 15 seconds and closes a line silent for 45 seconds. | `internal/gateway/hub.go:93-106`, `internal/gateway/hub.go:302-403`, `internal/gateway/hub.go:434-466`, `internal/gateway/hub.go:471-554`, `internal/gateway/hub.go:562-610` |
| Node hub | Accepts each Execution Node's WebSocket after checking its node token, keeps the plugins its latest `hello` lists whose name, module hash and manifest hash a manifest could carry, pings every 15 seconds and closes a line silent for 45 seconds or whose node the database shows disabled, deleted or given another token. Forwards each tool call with the plugin's approved hash and a signed receipt, and waits for its result until the plugin's timeout plus 2 seconds. | `internal/gateway/nodehub.go:48`, `internal/gateway/nodehub.go:290`, `internal/gateway/nodehub.go:436`, `internal/gateway/nodehub.go:481` |
| Permission chain | Every call to a plugin tool on a keyed `/mcp` server passes it. The chain reads each fact at call time, in step order, and stops at the first that fails: tools not paused and the key not in its NSFC cool-down (3 refusals in an hour pause it for 24 hours), the plugin approved and enabled, the key an owner key or vouched (`keyTrustOf`), the key's rate limit (`Proxy.allow`), arguments of at most 16 384 bytes that match the manifest's schema, every `ToolCheck`, and a node that hosts the plugin at its approved module hash and manifest hash, is enabled, holds a vouch that counts and, for a plugin with hosts, is bound to it. `toolChain` lists the steps as one ordered table, and `decideToolCall` walks it and runs no step after the first that fails. Steps 2 to 7 answer one fixed refusal text; steps 4 to 7 add one to the key's count at that step. A call with no node gets one `no_node` row. A passed call goes to the nodes in turn, tries each remaining node once when one is busy or offline, and writes one `tool_calls` row. | `internal/gateway/toolchain.go` |
| Store | Every SQL statement, on one SQLite connection in WAL mode with a 5-second busy wait. Migrations run at each open, in one transaction; a fresh database gets every column from the schema. | `internal/store/store.go:66-102` |
| Events journal | The `events` table: `box_online`, `box_offline`, `call` and `key_issued`, each written in the same transaction as the row it records. `/api/activity` pages through it; `key_issued` is counted and kept off that page. | `internal/store/store.go:1005-1241`, `internal/gateway/api.go:1023-1113` |
| Admin | `ct-gateway admin`, a second process started from the server's shell. It changes the same database file, which the serving process reads on each request, so a change applies without a restart. | `cmd/ct-gateway/main.go:189-205`, `internal/gateway/admin.go:14-145`, `deploy/admin.sh:31` |
| TLS ask | On the internal listener only. Answers Caddy 200 for the apex, www and every enrolled box name, and 404 for anything else, before Caddy gets a certificate for a box host. | `internal/gateway/api.go:133-137`, `internal/gateway/api.go:224-247`, `deploy/Caddyfile:12-14` |

How a chat call moves through the proxy and the hub, step by step, is in [5-dynamic-chat-call.md](5-dynamic-chat-call.md). The five enrollment steps are drawn in [5-dynamic-enrollment.md](5-dynamic-enrollment.md).

## How a request finds its handler

The host decides first. The path and method decide second.

```mermaid
flowchart TD
  pub["Request on 127.0.0.1:8080<br/>from Caddy"] --> isapex{"Apex or www host?<br/>Or an IP or localhost<br/>without X-CT-Box?"}
  isapex -->|"yes"| apexhdr["Apex headers<br/>CSP, nosniff, no-referrer;<br/>no-store on /api/"]
  apexhdr --> mux["Apex route table<br/>NewGateway"]
  isapex -->|"no: a box host"| ismsg{"GET or HEAD<br/>of / or /_/?"}
  ismsg -->|"yes"| boxpage["Messenger handler<br/>page, /_/status, /_/site"]
  ismsg -->|"no"| prx["Proxy<br/>OPTIONS, /v1/models,<br/>/v1/chat/completions"]
  intl["Request on 127.0.0.1:8081<br/>from Caddy"] --> ask["Internal route table<br/>GET /internal/tls-ask only"]

  classDef ext fill:#f3e8d6,stroke:#8a6d3b,color:#222222
  class pub,intl ext
```

- The IP and `localhost` case serves local runs and tests; there the `X-CT-Box` header names the box (`internal/gateway/api.go:150`, `internal/gateway/proxy.go:103-118`).
- A box name must be 3 to 32 lowercase letters, digits and hyphens, starting and ending with a letter or digit; any other name gets 404 "unknown box". A host that is neither the apex nor under it reaches the proxy and gets the same 404 (`internal/gateway/proxy.go:39-41`, `internal/gateway/proxy.go:189-193`).

## Routes

Every route the gateway serves. Hosts: **apex** is `communitytokens.org`; **box** is `<box>.communitytokens.org`; **internal** is `127.0.0.1:8081`. A `GET` route also answers `HEAD`, except `/v1/models` on a box host, where `HEAD` gets 404 "not found": the messenger check takes `HEAD` only for `/` and `/_/`, and the proxy takes `/v1/models` only as `GET` (`internal/gateway/messenger.go:28-33`, `internal/gateway/proxy.go:194-198`). Apex routes are registered in `internal/gateway/api.go:89-108`. Examples write a key as `ctk_your_key`.

| Method | Path | Host | Auth | Handler (file:line) | What it does |
|---|---|---|---|---|---|
| POST | `/api/enroll/start` | apex | producer invite in the body; owner key in the body when re-enrolling a taken name | `enrollStart`, `internal/gateway/enroll.go:210` | Starts an enrollment for a box name. Returns the one-time install command, a browser secret and the expiry, 10 minutes ahead. |
| POST | `/api/enroll/redeem` | apex | enrollment code in the body; the box token when re-enrolling a taken name | `enrollRedeem`, `internal/gateway/enroll.go:304` | The agent hands in the code with its machine card. Returns a redeem secret and the confirmation code the agent prints. |
| GET | `/api/enroll/status` | apex | `X-Enroll-Code` and `X-Browser-Secret` headers | `enrollStatus`, `internal/gateway/enroll.go:386` | The page polls. Shows the computer that redeemed the code. A `?code=` query gets 400. |
| POST | `/api/enroll/confirm` | apex | `X-Browser-Secret` header; the code and the typed confirmation code in the body | `enrollConfirm`, `internal/gateway/enroll.go:418` | Creates or re-points the box, issues the owner key once, and drops any agent line on the old token. The fifth wrong code expires the enrollment. |
| GET | `/api/enroll/token` | apex | `X-Enroll-Code` and `X-Redeem-Secret` headers | `enrollToken`, `internal/gateway/enroll.go:503` | The agent polls. 202 until the producer confirms, then the box token, once. |
| POST | `/api/keys` | apex | none; the body must say `"accept": true` | `issueKey`, `internal/gateway/api.go:364` | Issues a consumer API key, shown once, within the hourly per-address limit. |
| GET | `/api/boxes` | apex | none | `listCards`, `internal/gateway/api.go:537` | Cards of enabled boxes, online first. `include_test=1` adds `test-` boxes. Each entry of `models` carries the model's own `engine` (`{"name"}`; public views leave engine versions out) and `capabilities` when the agent detected them, and leaves both out otherwise (ADR 0025). |
| GET | `/api/boxes/{name}` | apex | none | `getCard`, `internal/gateway/api.go:580` | One box's card; 404 for an unknown or disabled box. |
| GET | `/api/ledger` | apex | none | `ledger`, `internal/gateway/api.go:725` | Newest ledger rows (50 by default, 500 at most) and totals per box, leaving out the rows of disabled boxes. |
| GET | `/api/stats` | apex | none | `serveStats`, `internal/gateway/api.go:907` | Dashboard counts and the 60-minute throughput, through the stats cache. |
| GET | `/api/activity` | apex | none | `activity`, `internal/gateway/api.go:1075` | A page of the events journal, `?after=<id>&limit=<1 to 200>`. |
| GET | `/api/site` | apex | none | `siteInfo`, `internal/gateway/api.go:844` | The Donate link, the answer cap, the gateway's name and the per-key rate limits the landing page shows, `{"donate_url": ..., "max_tokens": N, "gateway_name": ..., "rate_per_minute": N, "rate_per_day": N}`. |
| POST | `/mcp` | apex | none | `newMCPHandler`, `internal/gateway/mcp.go` | The MCP Go SDK's stateless handler: JSON-RPC 2.0 over POST, answering `initialize`, `ping`, `tools/list` and `tools/call` for the seven read-only directory tools (`internal/gateway/mcp_tools.go`). A request with a valid key also lists the approved, enabled plugin tools, while tools are not paused, and its list result carries `cacheScope` `private`. Each call to a plugin tool passes the permission chain (`internal/gateway/toolchain.go`). A request with `Accept: application/json` alone, or none, gets a JSON answer. `GET` and `DELETE` get 405 with `Allow: POST`. Every answer carries `Cache-Control: no-store`. |
| GET | `/messenger` | apex | none | `messenger`, `internal/gateway/messenger.go:116` | The messenger page, with `X-Frame-Options: DENY`. |
| GET | `/_/` and below | apex | none | `messenger`, `internal/gateway/messenger.go:116` | The messenger's script, styles, images and fonts. |
| GET | `/install.sh` | apex | none | `installScript`, `internal/gateway/api.go:769` | The install script (`deploy/install.sh` in the repository) from the download folder. |
| GET | `/dl/{file}` | apex | none | `download`, `internal/gateway/api.go:773` | One agent binary or checksum file from the download folder. |
| any | `/agent/connect` | apex | box token as `Authorization: Bearer` | `Hub.ServeAgent`, `internal/gateway/hub.go:302` | Upgrades to the agent's WebSocket. 401 without a known token, 403 for a disabled box, 503 while the gateway shuts down. |
| GET | `/api/gateway-key` | apex | none | `gatewayKey`, `internal/gateway/nodehub.go:577` | The key receipts are signed with: `{"alg":"ed25519","key_id":...,"public_key":...}`, the public key in base64 (ADR 0023). 404 when the gateway runs no node hub. |
| any | `/exec/connect` | apex | node token as `Authorization: Bearer` | `NodeHub.ServeNode`, `internal/gateway/nodehub.go:290` | Upgrades to an Execution Node's WebSocket. 401 without a known token, 403 for a disabled node, 503 while the gateway shuts down, 404 when the gateway runs no node hub. |
| any | `/api/` (any other) | apex | none | inline, `internal/gateway/api.go:106` | JSON 404 "not found". |
| any | `/internal/` and below | apex | none | `http.NotFound`, `internal/gateway/api.go:107` | 404 on the public listener, whatever the site serves. |
| any | `/` (everything else) | apex | none | `site`, `internal/gateway/api.go:153`, then `web.Handler`, `web/web.go:42` | The landing page, the dashboard and their files; 404 for an unknown path, 405 for a method other than GET or HEAD. |
| OPTIONS | any | box | none | `Proxy.ServeHTTP`, `internal/gateway/proxy.go:185-188` | CORS preflight: 204 with the CORS headers, before any box check. |
| GET | `/` | box | none | `boxPage`, `internal/gateway/messenger.go:37` | The messenger page for this box; 404 "unknown box" for a name with no row. |
| GET | `/_/status` | box | none | `boxPage`, `internal/gateway/messenger.go:59`, view at `internal/gateway/messenger.go:79` | Status, slots, in flight, queue, the answer cap as `max_tokens` and models (each with its own `engine` and `capabilities` when the card has them, ADR 0025), with `Cache-Control: no-store`. |
| GET | `/_/site` | box | none | `boxPage`, `internal/gateway/messenger.go:69`, then `siteInfo`, `internal/gateway/api.go:844` | The Donate link and the answer cap; the page cannot ask the apex cross-origin. |
| GET | `/_/<file>` | box | none | `boxPage`, `internal/gateway/messenger.go:72`, then `web.Chat`, `web/messenger.go:33` | The messenger's files. |
| GET | `/v1/models` | box | API key as `Authorization: Bearer ctk_your_key` | `Proxy.ServeHTTP`, `internal/gateway/proxy.go:177`, then `writeModels`, `internal/gateway/proxy.go:269` | The model list from the box's latest card. Takes no slot, writes no ledger row and does not count toward the rate limit; 503 while the box is offline. |
| POST | `/v1/chat/completions` | box | API key as `Authorization: Bearer ctk_your_key` | `Proxy.ServeHTTP`, `internal/gateway/proxy.go:177`, then `relay`, `internal/gateway/proxy.go:319` | Shapes the request, relays it to the producer's computer through the hub, streams the answer back and writes one ledger row. |
| any | any other | box | none | `Proxy.ServeHTTP`, `internal/gateway/proxy.go:194-198` | JSON 404 "not found". |
| GET | `/internal/tls-ask?domain=<name>` | internal | none; the listener is loopback only | `tlsAsk`, `internal/gateway/api.go:226` | 200 for the apex, www and every enrolled box name; 500 on a database error; 404 otherwise. |
| any other | any other | internal | none | Go `ServeMux`, `internal/gateway/api.go:134-136` | 405 for another method on `/internal/tls-ask`; 404 for any other path. |

Apex answers carry `X-Content-Type-Options: nosniff`, the site's Content-Security-Policy and `Referrer-Policy: no-referrer`, plus `Cache-Control: no-store` on `/api/` because those answers carry secrets shown once (`internal/gateway/api.go:121-127`, `internal/gateway/api.go:219-222`). Every apex POST takes only `Content-Type: application/json` (`internal/gateway/api.go:315-331`). Box API answers carry CORS headers for `https://communitytokens.org` only (`internal/gateway/proxy.go:180-184`, `internal/gateway/api.go:195`). The headers and limits in full are in [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md).

## Database tables

One SQLite file, `/var/lib/ct/ct.db`, created and migrated by `store.Open` (`cmd/ct-gateway/main.go:24`, `internal/store/store.go:66-102`). Times are Unix seconds, except `events.ts`, which is Unix milliseconds. Every key, token, invite and enrollment secret is stored as a SHA-256 hash (`internal/gateway/hub.go:126-129`). Columns marked private stay off every public page.

| Table | One row per | Main columns | Written by | Read by | Code |
|---|---|---|---|---|---|
| `invites` | producer invite | `code` (hash of the invite), `note` (who it is for, private), `used_at` | admin `invite`; enrollment confirm sets `used_at` | enrollment start | `internal/store/store.go:20-21`, `internal/gateway/admin.go:45`, `internal/store/store.go:603`, `internal/gateway/enroll.go:226` |
| `enrollments` | enrollment code | `code` (hash), `box`, `display_name`, `state` (waiting, redeemed, confirmed, expired), `expires_at`, hashes of the browser secret, redeem secret, confirmation code and box token, `machine_json` (private), `invite`, `proof`, `confirm_tries`, `location` | enrollment start, redeem, confirm and token; expiry on first access after the deadline; admin `release-name` | enrollment | `internal/store/store.go:22-27`, `internal/store/store.go:56-62`, `internal/gateway/enroll.go:272`, `internal/gateway/enroll.go:295`, `internal/gateway/enroll.go:353`, `internal/gateway/enroll.go:455`, `internal/gateway/enroll.go:475`, `internal/gateway/enroll.go:533`, `internal/store/store.go:799` |
| `boxes` | enrolled box | `name` (the subdomain), `display_name`, `description`, `owner_key_id`, `token_hash`, `machine_id` (private), `card_json` (latest machine card; hostname and engine address private), `created_at`, `disabled`, `enrollment`, `location` | enrollment confirm and token; hub on each `hello`; admin `disable-box` and `release-name` | hub connect and heartbeat, proxy, cards, stats, messenger handler, TLS ask, enrollment; activity, joined to each event for its location and to drop disabled boxes | `internal/store/store.go:28-32`, `internal/store/store.go:620`, `internal/store/store.go:645`, `internal/store/store.go:684`, `internal/gateway/hub.go:219`, `internal/store/store.go:766`, `internal/store/store.go:784`, `internal/gateway/hub.go:312`, `internal/gateway/hub.go:456`, `internal/gateway/proxy.go:211`, `internal/store/store.go:1194-1197` |
| `connections` | stretch of time an agent stayed connected | `box`, `connected_at`, `disconnected_at` (empty while connected) | hub on connect and disconnect; hub start closes rows a previous run left open; admin `release-name` deletes | card cache (time online, last seen) | `internal/store/store.go:33-34`, `internal/gateway/hub.go:102`, `internal/gateway/hub.go:369`, `internal/gateway/hub.go:399`, `internal/store/store.go:793`, `internal/gateway/api.go:650`, `internal/gateway/api.go:677` |
| `keys` | consumer or owner key | `id`, `label` (6 characters, public), `hash`, `owner_box` (empty for a consumer key), `created_at`, `ip` (private; blanked once the key is an hour old), `disabled`, `note` (private) | key issue; enrollment confirm (owner key); admin `disable-key`; `release-name` clears `owner_box` | proxy on every call; enrollment start, to prove a taken name; key issue, to count an address's consumer keys in the past hour; ledger, joined to each row for its label | `internal/store/store.go:35-38`, `internal/gateway/api.go:394`, `internal/store/store.go:614`, `internal/store/store.go:638`, `internal/store/store.go:757`, `internal/store/store.go:790`, `internal/gateway/proxy.go:309`, `internal/gateway/enroll.go:128`, `internal/store/store.go:723-724`, `internal/store/store.go:927` |
| `usage` | ledger row | `id`, `ts` (arrival), `box`, `key_id`, `model`, `prompt_tokens` and `completion_tokens` (from the engine's report, empty without one or when a count is outside 0 to 10,000,000), `ttft_ms`, `duration_ms`, `status`, `test` | proxy | ledger, stats, card cache; activity, joined to each `call` event | `internal/store/store.go:39-43`, `internal/store/store.go:1196`, `internal/gateway/proxy.go:288-301`, `internal/gateway/api.go:647`, `internal/gateway/api.go:673`, `internal/gateway/api.go:732`, `internal/gateway/api.go:737`, `internal/gateway/api.go:982`, `internal/gateway/api.go:992` |
| `settings` | named setting | `name`, `value`: `keys_paused`, `key_rate` and `max_tokens` | admin `pause-keys`, `key-rate` and `max-tokens` | key issue; the proxy and the site and box-status answers, for the answer cap | `internal/store/store.go:48`, `internal/gateway/admin.go:60`, `internal/gateway/admin.go:75`, `internal/gateway/api.go:351`, `internal/gateway/api.go:377` |
| `events` | thing that happened | `id` (rises in commit order), `ts` (milliseconds), `kind` (`box_online`, `box_offline`, `call`, `key_issued`), `box`, `ref` (the usage id for a call) | the store, inside the transaction that writes a connection, usage or consumer key row; `release-name` deletes the box's online and offline events | activity; stats (keys today, throughput) | `internal/store/store.go:1026-1032`, `internal/store/store.go:253-257`, `internal/store/store.go:283-287`, `internal/store/store.go:388-391`, `internal/store/store.go:731-733`, `internal/store/store.go:796`, `internal/gateway/api.go:979`, `internal/gateway/api.go:1006`, `internal/gateway/api.go:1097` |

- The ledger holds counts and timings; prompt and answer text stay out of every table (`internal/gateway/proxy.go:286-287`).
- Columns added after the first schema (`invite`, `proof`, `confirm_hash`, `confirm_tries` and `location` on `enrollments`, `note` on `keys`, `enrollment` and `location` on `boxes`) are added at open when missing (`internal/store/store.go:55-64`).
- The schema declares no foreign keys, and we haven't found a production write to `boxes.description`: enrollment confirm leaves it empty (`internal/store/store.go:19-52`, `internal/store/store.go:620`, `internal/store/store.go:645`).
- Admin `release-name` deletes the box's `connections` rows and its `box_online` and `box_offline` events, and keeps its `usage` rows in the ledger. We haven't found code that prunes `usage`, or code apart from `release-name` that prunes `connections` or `events` (`internal/store/store.go:774-804`, `internal/gateway/admin.go:22`).

## What the gateway holds in memory

These live inside the process and start empty after a restart.

| State | Holds | After a restart | Code |
|---|---|---|---|
| Card cache | each box's ledger totals, connection history, online flag and last-seen time | read again from the database on the next request | `internal/gateway/api.go:611-699` |
| Stats cache | the marshalled `/api/stats` answer | computed again on the next request | `internal/gateway/api.go:76-83`, `internal/gateway/api.go:921-940` |
| Rate counters | admitted chat request times per key id, within 24 hours | every key's count starts at zero | `internal/gateway/proxy.go:60-61`, `internal/gateway/proxy.go:156-175` |
| Answer cap | the `max_tokens` setting as the proxy last read it, and when | read again from the database on the next request | `internal/gateway/proxy.go:63-92` |
| Hub box state | per box: the open line, the latest card and when it was set, the running count and the queue | filled as each agent connects and sends its card; connection rows left open are closed at start | `internal/gateway/hub.go:71`, `internal/gateway/hub.go:77-83`, `internal/gateway/hub.go:101-104` |

Keys, box rows, settings and enrollments are read from the database on every request, so an admin change applies at once; the answer cap is the exception, which the proxy reads at most once in 2 seconds, so a change to it applies within 2 seconds (`internal/gateway/proxy.go:211`, `internal/gateway/proxy.go:309`, `internal/gateway/api.go:351`, `internal/gateway/api.go:377`).

## Source of truth

- `cmd/ct-gateway/main.go`
- `internal/gateway/api.go`
- `internal/gateway/enroll.go`
- `internal/gateway/messenger.go`
- `internal/gateway/proxy.go`
- `internal/gateway/hub.go`
- `internal/gateway/admin.go`
- `internal/store/store.go`
- `web/web.go`
- `web/messenger.go`
- `deploy/Caddyfile`
- `deploy/ct-gateway.service`
- `deploy/admin.sh`
- `deploy/install.sh`
- `scripts/build.sh`

The rest of the set starts at [README.md](README.md), with the system context in [1-system-context.md](1-system-context.md) and how a change reaches production in [7-delivery-and-gates.md](7-delivery-and-gates.md).
