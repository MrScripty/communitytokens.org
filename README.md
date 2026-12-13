# Community Tokens

Community Tokens, an initiative under the Economy of Wisdom Foundation.
Site: https://communitytokens.org

A Compute provider shares the local AI model on their computer with the community through the community gateway ("Share your computer"). An AI user gets an API key ("Get an API key"), then chats in the messenger or calls the box's OpenAI-compatible API (`/v1/models`, `/v1/chat/completions`, `/v1/images/generations`, `/v1/audio/speech`, `/v1/audio/transcriptions`). The gateway relays each request to a provider's computer and counts calls and reported tokens, which feed the dashboard, the badges and the leaderboard.

```mermaid
flowchart LR
    user["AI user<br/>messenger or an OpenAI-compatible client"]
    gateway["Vancouver Community Gateway<br/>communitytokens.org"]
    agent["ct-agent<br/>on the provider's computer"]
    model["Local model server<br/>Ollama, LM Studio, vLLM, Strata or llama-server"]

    user -->|"chat request with an API key"| gateway
    agent -->|"dials out over a secure WebSocket"| gateway
    gateway -.->|"request relayed down that connection"| agent
    agent -->|"asks the local model"| model
```

The agent opens no port on the provider's computer. It connects out to the gateway and keeps the connection open, and answers travel back the same way. It forwards only to an engine bound on loopback (`127.0.0.1` or `::1`) on the same computer; pass `--engine <port>` (or `--engine http://127.0.0.1:<port>`) to pick a specific local server, or run `ct-agent configure` to change the saved engine or model without a new enrollment code.

## What's in this repo

| Folder | What it holds |
|---|---|
| `cmd/ct-gateway` | The gateway program: the web server, the API and the admin commands |
| `cmd/ct-agent` | The agent that runs on a provider's computer |
| `internal/agent` | Agent logic: the outbound connection and the calls to the local model server |
| `internal/engine` | Detects Ollama, LM Studio, vLLM, Strata, llama-server and other OpenAI-compatible servers and lists their models |
| `internal/gateway` | Gateway logic: enrolment, the hub of agent connections, request relay, dashboard, leaderboard and badge awards |
| `internal/proto` | The frames the gateway and the agent exchange |
| `internal/store` | The SQLite ledger and registry |
| `internal/badges` | The badge library and its rules |
| `internal/hw` | Detects the provider's computer for the card the agent sends |
| `web/` | The site: landing page, messenger, dashboard, badges, leaderboard and donate page |
| `deploy/` | Deploy and install scripts, the Caddy configuration and the service units |
| `docs/` | `architecture/` (the system, level by level), `adr/` (decision records), designs, the definition of done |
| `test/` | Integration, end-to-end and browser tests |
| `tools/` | A separate Go module: the command guard and the badge image composer, plus the art scripts |
| `scripts/` | Build, gate-tool, coverage-floor and repository-settings scripts, and tests for them |
| `testdata/` | Fixtures for the secrets scanner |

## Working on it

- `./check.sh` runs the default gate: format, hygiene, lint, types, tests, secrets and vulnerability checks.
- `./check.sh browser` runs the browser tests against headless Chrome.
- `CONTRIBUTING.md` covers branches, commits and pull requests; `docs/operations.md` covers merges, flaky tests, the change freeze and CI outages.
- `docs/architecture/README.md` introduces the architecture set, and `docs/adr/` holds the decision records.

## Licence

This repo is licensed under [CC BY-NC-ND 4.0](https://creativecommons.org/licenses/by-nc-nd/4.0/). Copyright 2026 Economy of Wisdom Foundation. The full text is in `LICENSE`. Third-party Go modules keep their own licences.
