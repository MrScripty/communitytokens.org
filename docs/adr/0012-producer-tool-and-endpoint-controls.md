# 0012. Enforce producer tool and endpoint policies locally in ct-agent

## Status

Proposed

## Context

`ct-agent` relays OpenAI-compatible requests from the gateway to a model server on loopback (`127.0.0.1` or `::1`). Plain inference servers (Ollama, llama-server, vLLM) treat `tools` and `tool_choice` as client-side schemas, returning JSON `tool_calls` for the caller to execute. Other local servers or wrappers can wire server-side tools or MCP servers onto the same OpenAI port, or expose endpoints a producer prefers to keep private.

Producers need local control inside `ct-agent` itself so they do not rely solely on gateway policy when deciding whether remote callers may submit tool-calling fields or reach media endpoints.

## Decision

- **Tool calls are disabled by default in `ct-agent` (`0.1.8+`):**
  - `ct-agent` scans the raw JSON token stream of every `POST /v1/chat/completions` body and refuses any non-null `tools`, `tool_choice`, `functions`, or `function_call` key (matched case-insensitively with `strings.EqualFold`, including duplicate top-level keys) with HTTP 400 (`tool calls are disabled on this box`).
  - Producers who want to serve coding agents or OpenAI tool-calling clients opt in explicitly via `--allow-tools` on `ct-agent enroll`, `configure`, or `run` (persisted in `config.json` when set via `enroll` or `configure`).
  - Vendor server-side integration keys (`integrations`, `mcp_servers`) are always refused locally by `ct-agent` with highest priority as well as by the gateway's `ShapeRequest`.
- **Per-endpoint allowlist (`--allow-endpoints`):**
  - Producers may pass `--allow-endpoints chat,images` (any subset of `chat`, `images`, `speech`, `transcriptions`, `videos`, or `all` to clear).
  - `ct-agent` enforces the allowlist locally (returning HTTP 404 for disabled endpoints) and intersects probed `Card.Capabilities` with it (returning empty when nothing was probed) so the gateway and Public AI Messenger only route permitted endpoints to the box.
- **Public card visibility and backward compatibility:**
  - `/api/boxes`, `/api/boxes/{name}` and `/_/status` show `allow_tools` as an agent of `0.1.8` or later reports it in `proto.Card.AllowTools` (`allow_tools`, `omitempty`), and leave the field out for an older agent or for an agent version the gateway cannot read. A `0.1.8` agent with tool calls off sends no `allow_tools` either, so the gateway reads the card's agent version to tell the two apart.
  - Older agents (`<= 0.1.7`) send no `allow_tools`, enforce no tool policy and continue running unchanged; newer agents advertise `allow_tools: true` only when the producer opted in.

## Consequences

- Producers gain local, fail-closed control over tool-calling fields and endpoints without opening ports or depending exclusively on gateway checks.
- API users who need client-side tool calls can check `allow_tools: true` on `/api/boxes` and select opted-in boxes. A card without `allow_tools` belongs to an older agent, which relays tool-calling fields with no local check, or to an agent whose version the gateway cannot read.
- Local enforcement inside `ct-agent` cannot inspect tools hard-wired inside a wrapper that runs on plain prompts; the warning from #89 remains active in `ct-agent` and setup documentation.

## Options turned down

- **Gateway-only tool blocking.** Keeping the check only on the gateway leaves the producer trusting gateway configuration for local safety. Enforcing the default inside `ct-agent` puts the decision on the machine running the model.
- **Allowing `tools` by default.** Leaving tool fields enabled by default makes it easier for a misconfigured local wrapper with MCP enabled to receive tool-calling prompts without explicit producer opt-in.
