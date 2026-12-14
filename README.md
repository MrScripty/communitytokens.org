# Community Tokens

**Public AI. By the People. For the People.**

Community Tokens is an initiative under the [Economy of Wisdom Foundation](https://economyofwisdom.org/compute-community-centre/).
Live network: https://communitytokens.org

Community members share local AI models from their own computers (and optionally from vouched browser tabs) through a lightweight community gateway. AI users request an API key and talk to those models in Public AI Messenger, over standard OpenAI-compatible HTTP endpoints, or through the built-in MCP server. The gateway relays requests without storing prompt or answer text, and records counts and timings for the public dashboard, badges and leaderboard.

## How it works

```mermaid
flowchart LR
    user["AI user<br/>Messenger, OpenAI SDK or MCP"]
    gateway["Community Gateway<br/>communitytokens.org"]
    agent["ct-agent<br/>dedicated box (outbound WSS)"]
    tab["BrowserNode.exe<br/>vouched WebGPU/WASM tab"]
    model["Local engine<br/>Ollama, LM Studio, vLLM, Strata,<br/>llama-server, ComfyUI, Whisper, Kokoro"]

    user -->|"API key + OpenAI request"| gateway
    agent -->|"dials out over WSS"| gateway
    gateway -.->|"relayed request"| agent
    agent -->|"loopback only (127.0.0.1)"| model
    tab -->|"vouched WSS (opt-in)"| gateway
```

- **Outbound only:** `ct-agent` opens zero inbound ports on a provider's computer. It dials out over TLS WebSocket to the gateway and forwards only to engines bound on loopback (`127.0.0.1` or `::1`).
- **Privacy by design:** Prompt and answer text stays out of the database, gateway logs and Caddy logs. The SQLite ledger records token counts, measured media units and timings only.
- **Accountable trust:** Compute providers enroll with an invite code and can vouch for keys and boxes they trust (Community KYC). Vouched browser tabs (`BrowserNode.exe`) require a peer-vouched key or box owner key and stay clearly labelled as `wasm-tab`.

## Use the network

### 1. Share a dedicated computer (Compute provider)

1. Run a local OpenAI-compatible engine such as Ollama, LM Studio, vLLM, Strata, llama-server, Whisper, Kokoro or a video server on loopback.
2. Visit https://communitytokens.org/#share-your-computer, enter your invite code and box name, and run the one-line `install.sh` command shown on the page.
3. Pass `--engine <port>` (or `--engine http://127.0.0.1:<port>`) to pick a specific local server, or run `ct-agent configure` later to change the saved engine, model, slots or media endpoints without re-enrolling.

### 2. Share a browser tab (`BrowserNode.exe`)

Visit https://communitytokens.org/browser-node in a WebGPU browser (Chrome, Edge or Safari) to test local WebGPU/WebAssembly models privately with zero setup, or connect with a peer-vouched key to offer an opt-in browser tab worker at `https://communitytokens.org/api/browser-nodes/<tab-id>/v1`.

### 3. Call models as an AI user

Request a key at https://communitytokens.org/#get-an-api-key, then use any of:

- **Public AI Messenger:** https://communitytokens.org/messenger (1-on-1 chat, voice transcription, Co-Create group rooms, opt-in browser tabs)
- **OpenAI-compatible API:** `https://<box>.communitytokens.org/v1` with `Authorization: Bearer ctk_your_key`
  - `GET /v1/models`
  - `POST /v1/chat/completions` (streaming and non-streaming)
  - `POST /v1/images/generations`
  - `POST /v1/audio/speech` and `POST /v1/audio/transcriptions`
  - `POST /v1/videos` (sync clip or async job + `/v1/videos/{id}` + `/v1/videos/{id}/content`)
- **MCP server:** `POST https://communitytokens.org/mcp` for model/box discovery and Community Showcase publishing.

## Develop locally

Prerequisites: Go (version in `go.mod`) and `git`. Optional: Google Chrome for `./check.sh browser`.

```sh
git clone https://github.com/economyofwisdom/communitytokens.org.git
cd communitytokens.org
./check.sh setup
./check.sh
```

- `./check.sh setup` enables the repository git hooks and installs pinned lint/security tools into `.tools/`.
- `./check.sh` runs the seven default gates (format, hygiene, lint, types, tests with race detector, secrets scan and vulnerability check).
- `./check.sh browser` runs the end-to-end tests in headless Chrome against an in-process gateway.
- `./test.sh` runs the extended suite (selftest, integration, browser, engine, fuzz and soak).

To run a local gateway on your machine:

```sh
go run ./cmd/ct-gateway serve --listen 127.0.0.1:8080 --domain communitytokens.localhost --origin http://communitytokens.localhost:8080 --db ./dev.db
```

## Repository layout

| Folder | What it holds |
|---|---|
| `cmd/ct-gateway` | Gateway binary: web server, OpenAI proxy, MCP server, WebSocket hub and admin CLI |
| `cmd/ct-agent` | Provider agent binary: enrollment, outbound WSS tunnel and loopback engine forwarding |
| `internal/agent` | Agent connection lifecycle, heartbeat, local engine forwarding and configuration |
| `internal/engine` | Auto-detection for Ollama, LM Studio, vLLM, Strata, llama-server and media servers |
| `internal/gateway` | Enrolment, hub, proxy, media metering, browser nodes, rooms, showcase, badges, leaderboard |
| `internal/proto` | Wire frames shared by the gateway and agent |
| `internal/store` | SQLite ledger, box registry, vouches, awards, showcases and browser-tab counts |
| `internal/badges` | Retro 88x31 badge and modality-sticker definitions and award rules |
| `internal/hw` | Hardware detection for box cards |
| `web/` | Static site: landing page, dashboard, messenger, BrowserNode.exe, HeroProfile.exe, showcase, badges, leaderboard, donate |
| `examples/` | Community agent examples (multi-node portfolio builder, Modelfiles) |
| `deploy/` | Production deploy script, `install.sh`, Caddyfile and systemd units |
| `docs/` | `architecture/`, `adr/` (architecture decision records), `operations.md`, `repo-settings.md` |
| `test/` | Integration, end-to-end and headless Chrome browser tests |
| `tools/` | Separate Go module holding the command guard and badge art composer |
| `scripts/` | Build, gate-tool, coverage-floor and repository-settings scripts |

## Contributing and community

Contributions from the community are welcome: bug fixes, tests, docs, examples and feature ideas all belong here.

- Read [CONTRIBUTING.md](CONTRIBUTING.md) for branch naming, commit format, local gates and the pull request review process.
- Read [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for community standards.
- Report security issues privately by following [SECURITY.md](SECURITY.md).
- Pull requests into `main` must pass the `ci-status` gate and receive one maintainer review (repository administrators may merge directly to keep maintenance and releases moving).

## Support Public AI

Community Tokens is operated by the **Economy of Wisdom Foundation**, a not-for-profit society. You can support the community gateway and public infrastructure by sharing compute, contributing code, or making a voluntary donation:

- **Donate:** https://communitytokens.org/donate
- Note: The Economy of Wisdom Foundation is a not-for-profit society and does not issue tax receipts.

## Licences

This repository uses two licences so the software stays free and open while community artwork keeps its original protection:

- **Source code (`LICENSE`):** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE). Copyright 2026 Economy of Wisdom Foundation.
- **Artwork, mascots, badges and branding (`LICENSE-ARTWORK`):** [CC BY-NC-ND 4.0](LICENSE-ARTWORK). Applies to original visual assets under `web/img/`, `web/chat/img/` and `tools/art/`, including April's mascots, pixel badges and stickers.
- **Third-party components:** Third-party Go modules, web fonts (`web/fonts/OFL-*.txt`) and the vendored `@mlc-ai/web-llm` bundle (`web/vendor/LICENSE-web-llm.txt`, Apache-2.0) retain their own licences.
