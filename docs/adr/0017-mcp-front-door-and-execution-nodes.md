# 0017. /mcp becomes the keyed front door, and tools run on Execution Nodes

## Status

Proposed

## Context

Issues #103, #104 and #173 set the boundary for community tools: the gateway runs no tool and makes no outbound call, tools run on separate opt-in Execution Nodes, and the gateway checks each call before it forwards one. The person served is the one with no harness, such as a Messenger user on a phone.

`POST /mcp` today serves seven read-only directory tools from the gateway process, with no key (`internal/gateway/mcp.go`). The gateway's unit already bars outbound traffic (`deploy/ct-gateway.service`, `IPAddressDeny=any`), so tool code has to run elsewhere.

## Decision

- **One address.** `/mcp` stays the single MCP endpoint. Without a key it serves the seven directory tools as today. With a key it also lists the plugin tools the steward approved, and forwards calls to them.
- **The gateway relays.** It checks the call (ADR 0019), forwards it to a node and counts it. It runs no tool code and makes no outbound call.
- **Execution Nodes dial in.** A node runs `ct-exec`, which dials out to the gateway as `ct-agent` does. The steward's own host and a vouched volunteer's computer run the same binary. A node has its own token and its own table, apart from boxes.
- **The client runs the tool loop.** The Messenger page or the caller's harness reads the model's `tool_calls`, calls `/mcp` and returns the result to the model (#44). The gateway holds no conversation.
- **The official MCP Go SDK** (`modelcontextprotocol/go-sdk` v1.9.1) replaces the hand-written protocol code and serves both the current specification (2026-07-28) and older clients. `/mcp` gains Content-Type and Origin checks, a limiter and call counts. The key is a static bearer, and the endpoint serves no OAuth metadata.
- **One gateway.** A tool call stays inside the gateway that received it.

## Consequences

- MCP clients and the Messenger configure one address.
- The handler builds the tool list for each request from the key it carries.
- The SDK adds ten modules to `go.mod`, which is a gate file.
- A second binary, `ct-exec`, joins the release.
- A caller with neither a harness nor the Messenger gets no tool loop from the gateway.

## Options turned down

- **Tools in or beside the gateway process.** #104 rules it out, and the unit forbids outbound traffic.
- **A second MCP endpoint for plugin tools.** It gives one server two addresses, and #167 names one `mcp_url`.
- **A gateway-run tool loop.** The gateway would hold prompts and results in memory and become an orchestrator.
- **Hand-written protocol code.** The current revision and older clients need two handshakes kept current by hand.
