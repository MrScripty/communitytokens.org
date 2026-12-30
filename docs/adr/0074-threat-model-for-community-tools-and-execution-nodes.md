# 0074. Community tools and Execution Nodes have a written threat model, and the gateway judges no prompt text

## Status

Proposed. The decision that the gateway judges no prompt text waits for Sev to
confirm it.

## Context

Issue #173 asks for a record of the threats to the people who run community
tools: calls to private addresses, a volunteer's home address behind harmful
traffic, and prompt injection. It wants the record before a tool with network
access ships. Its comments of 15 December 2026 name an owner for each part of
the system.

The parts are built and each has its own record: the front door and the nodes
(ADR 0017), the sandbox (ADR 0018), the permission chain (ADR 0019) and the
checked fetch (ADR 0024). This record puts the threats, the controls and what is
left side by side. The repository holds one plugin, which the tests use.

The security page also promised wider checks "across general prompts" under
#173. ADR 0029 describes a gateway that routes without judging content, and the
code has no check of prompt text.

This is a description of the design as the code stands. It is no legal advice,
and it settles no question of who is liable for what.

## Decision

### Who runs and answers for each part

| Part | Who runs it | What they answer for |
|---|---|---|
| The consumer's own tools | The consumer, on their own device and network address | What their tools do when a model asks for a tool call. The gateway passes the model's request along and runs none of these tools |
| The gateway | The gateway steward | Keys, the steward's vouches, limits, approved plugins, the nodes each may run on, and the kill switches. The gateway runs no tool code (`TestGatewayLinksNoToolCode`) |
| A box, or a shared browser tab | The producer | The model and the engine they share. `ct-agent` refuses `mcp_servers` and `integrations`, and refuses tool fields until the producer passes `--allow-tools`. Tools wired inside an engine are out of its sight and are the producer's own (ADR 0012) |
| An Execution Node | The node's operator | The computer, the plugins they enable, the secrets they store, and requests sent from their network address ([exec-node.md](../exec-node.md)) |

The Community Rules on `/security#community-rules` cover all four.

### The threats, the controls and what is left

| Threat | Controls in the code today | What risk remains |
|---|---|---|
| A tool call reaches a private address: the operator's home network, the node itself or a cloud metadata service | A plugin has no sockets, and its one way out is the checked fetch. It takes `https` hosts from the approved manifest alone, refuses private, loopback, link-local and metadata ranges, checks the address again as it connects, and follows no redirect (`internal/fetch/fetch.go`, `internal/fetch/addr.go`). On Linux the unit denies private ranges too (`deploy/ct-exec.service`). The gateway's own unit allows loopback alone (`deploy/ct-gateway.service`) | The ranges cannot know which public addresses belong to the operator (ADR 0024, "The node's own networks"). On macOS the operating system adds no second layer |
| A volunteer's home address carries harmful traffic | A plugin reaches only the hosts in its manifest: at most 8, each with its methods (`GET` or `POST`) and, if wanted, a path prefix (`internal/plugin/manifest.go`). A steward approves the manifest, vouches for the node and binds an outbound plugin to it, and the operator enables the plugin. New hosts or methods remove the bindings. The fetch takes text and JSON alone, within the manifest's limits on size, time and number of requests. The node keeps a signed receipt for each call, which holds the call id (ADR 0023), and the gateway's `tool_calls` row with that id holds the caller's key id (`internal/gateway/toolchain.go`) | The approved host sees the operator's address and the request a caller shaped. A host that takes `POST` may change something on its side, so the review of the manifest carries that weight. Text from an approved host can itself be harmful, and no check reads its meaning. The admin commands lack a lookup by call id today: `admin tool-calls` prints counts by tool, node and status, so a steward who traces a receipt to a key has to read the gateway's database |
| Fetched text carries instructions for the caller's model (prompt injection) | Each call runs in a fresh sandbox with no files, environment or state from another call (`internal/sandbox/sandbox.go`). A tool's name, description and schema come from the approved manifest, and a node's own text for them stays unused. The node and the gateway refuse a result with hidden or control characters (`internal/plugin/text.go`, `internal/gateway/nodehub.go`). A tool with outbound hosts carries the MCP open-world hint (`internal/gateway/toolchain.go`) | Instructions in plain words pass. The caller's own program runs the tool loop and decides what its model may do next, so it has to treat a tool's result as untrusted. A node's operator can also read, keep and change a result |
| An abusive key, or a box that vouches for abusive keys | Every plugin call passes the permission chain: a vouched key or a box owner's key, the key's rate limit, the schema, the rule checks, then a vouched node (`internal/gateway/toolchain.go`, `internal/gateway/toolrules.go`). Three refusals by the rule checks within an hour pause the key's plugin calls for 24 hours. Refusals are counted by key and step with no arguments, and `admin tool-refusals` shows them by key label with every box that vouched (`internal/store/tools.go`). A box gives at most 20 key vouches at a time and 20 a day (`internal/gateway/vouch.go`). The steward can disable a key, a box, a plugin or a node, or pause all tools | Keys are free, so a pause slows one key. The rule checks read the form of the arguments: nesting, valid JSON and hidden characters. A harmful request in plain words passes them. The gateway logs a line when a pause starts and sends no message, so a steward has to look. Each gateway has its own keys and counts, so a pause on one leaves the others as they were |

### The gateway judges no prompt text

- The gateway reads a model call to route it, hold it to the limits and count it
  (ADR 0029). It does not judge what the prompt or the answer says. The same
  holds for calls to a shared browser tab.
- The arguments and the result of a community tool call pass the fixed rules
  above, which read their form and hold no list of subjects. A classifier
  can join them as one more `ToolCheck` (ADR 0019), and the gateway ships without
  one today.
- The Community Rules say what people may send. The controls behind them are
  vouching, `--vouched-only`, the limits, and the steward's power to disable a
  key or a box.
- The security page says this in place of the promise.

## Consequences

- A reviewer of the first tool with network access has one page to check it
  against. ADR 0019 also asks for counsel's review before such a tool ships, and
  this record does not stand in for it.
- A harmful prompt can reach a producer's computer and be answered there. The
  gateway will not see that it was harmful, and a steward learns of it when
  someone tells them.
- The database and the logs hold no prompt or argument text, so a steward who
  looks into abuse has counts, times, call ids, key ids and key labels to go on.
- The table goes out of date when a control moves. Item 3 of the definition of
  done asks the same pull request to update it.

## Options turned down

- **A classifier over all prompts at the gateway.** It would make the gateway a
  reader of what people ask, which ADR 0029 turns down, and its mistakes would
  refuse ordinary calls.
- **Keep the promise of wider checks on the page.** The pages promise only what
  is built, and this is unbuilt.
- **Repeat each control in full here.** The ADRs and
  [6-security-privacy-and-limits.md](../architecture/6-security-privacy-and-limits.md)
  hold the detail, and two copies would drift apart.
