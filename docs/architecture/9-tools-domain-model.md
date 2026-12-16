# The tools domain model

This page names each concept of the MCP tools work, the package that owns its type, where it is stored and what always holds. It also fixes the direction of imports between packages. The design is `docs/design/2026-12-15-mcp-basework-design.md` and the decisions are ADRs 0017 to 0019 and 0021. Stage 3 to 5 changes and architecture reviews are judged against this page. A row marked planned names the stage that builds it.

## Concepts

| Concept | What it is | Type and package | Stored | Always true |
|---|---|---|---|---|
| Execution Node | A computer that dials `/exec/connect` and runs approved plugins. | `store.ExecNode` (`internal/store/tools.go`); the live connection is `gateway.nodeConn`, held by `gateway.NodeHub` | `exec_nodes`: name, token hash, created time, disabled flag | The `cte_` token is stored as its SHA-256 and shown once. A disabled node takes no call. The name is unique (`store.ErrNodeTaken`). |
| Plugin | An approved tool, held as its manifest and the hash of its module. | `store.Plugin`; the parsed form is `plugin.Manifest` (`internal/plugin/manifest.go`) | `plugins`: name, manifest JSON, `sha256`, approval time, disabled flag | The hash names one exact module. Approving again replaces manifest, hash and time and keeps the disabled flag. The name passes `plugin.ValidName`, which refuses a `ct_` prefix. |
| Manifest | The plugin's tool name, description, input schema, module hash, hosts, secrets and limits. | `plugin.Manifest`, with `plugin.Host` and `plugin.Limits` | Inside `plugins.manifest_json` | `plugin.Parse` refuses unknown fields and trailing data, then `Validate` checks every rule. Limits stay at or under the ceilings in the design. `Manifest.CheckArgs` checks a call's arguments against the schema. `Manifest.Allows` answers for one method, scheme, host and port. |
| Binding | The record that a node may run a plugin that has outbound hosts. | `store.BindPlugin`, `UnbindPlugin`, `DropPluginBindings`, `PluginNodes` | `plugin_nodes`: plugin, node | A plugin with outbound hosts runs only on a bound node. Approving a manifest whose hosts or methods changed drops that plugin's bindings, and the admin command says so. A binding can be recorded twice and holds one row. |
| Tool call | One plugin call the gateway forwarded or failed. | `store.ToolCall` (the ledger row); `gateway.NodeCall` (the request to the hub, carrying the plugin's SHA-256) | `tool_calls`: id, time, node, tool, key id, duration, status | One row per call. The status is one of five: `ok`, `tool_error`, `node_error`, `timeout`, `no_node`, and the database refuses any other. The row holds counts and timings and no arguments or results. |
| Refusal | A call the permission chain refused, counted by key and step. | `store.ToolRefusal`; steps are the `store.Refused*` constants | `tool_refusals`: key id, step, count, last time | One row per key and step. It holds a count and a time and no call text. A refused call answers with one fixed text whatever the step. |
| Receipt | What the gateway signs for one call. | `proto.Receipt`, `proto.SignReceipt`, `proto.VerifyReceipt` (`internal/proto/tool.go`) | Not stored. The call frame carries it. | It names gateway, key id of the signing key, call id (the ledger row's id), node, tool, `plugin_sha256`, key label, time and the hash of the arguments, and holds none of the argument text. Verification checks the signature over the exact bytes, then decodes strictly. |
| Call frame | One message on the node connection. | `proto.ToolFrame`, `proto.NodeCard`, `proto.NodePlugin`, `proto.ToolCodec` | Not stored | A `call` frame carries the plugin's SHA-256, the arguments, the receipt and its signature. Decoding treats the peer as untrusted. |
| Gateway key | The Ed25519 key that signs receipts. | `gateway.NodeHub` holds the private key; `proto.GatewayKeyID` names the public key; `GET /api/gateway-key` serves it | A 0600 file the operator names with `--receipt-key`, read by `gateway.LoadOrCreateReceiptKey` (`internal/gateway/gwkey.go`) | The file is refused when group or others can read it. A node that enrols keeps the key it was given, and a changed key is fatal on the node. Rotation means each operator enrols again (ADR 0020, `docs/operations.md`). |
| Trust | Whether a key counts as vouched, from the vouches that count now. | `store.ActiveVouchers`, `store.VoucherCounts`, `store.CountActiveVouches`; `gateway.keyTrustOf` (`internal/gateway/vouch.go`) gives `trustOwner`, `trustVouched` or `trustNone` | `vouches` | The store holds the one definition of a vouch that counts. A revoked vouch or a voucher that no longer counts is left out. `keyTrustOf` reads that definition and adds none. The vouched-only proxy, the unified route, browser nodes and the showcase take their answer from it, each with its own extra rule, and the chain (stage 3) will too. |
| Directory tool | One of the seven gateway-owned `ct_` tools. | `gateway.directoryTool` (`internal/gateway/mcp_tools.go`) | Not stored | The gateway answers it from its own data and runs no plugin. Names, descriptions, schemas, annotations and results stay as the golden files hold them. No plugin takes a `ct_` name. |
| MCP count | The calls to directory tools the gateway answered on one UTC day. | `store.MCPCount`; written by `Store.CountMCP` from `gateway.countToolCall` | `mcp_counts`: day, tool, keyed, calls | A count and nothing else. A call that names no directory tool counts under `(unknown)`. |
| Permission chain | The ordered checks one plugin call passes: kill switches, schema, rate, vouch, binding. | Planned, stage 3 (`internal/gateway`) | Reads `settings`, `plugins`, `exec_nodes`, `plugin_nodes`, `vouches` on every call | Planned. A kill switch or revoked vouch applies on the next call with no restart. |
| Tool check | A rule hook that inspects one tool call before it is forwarded and names the rule the call breaks. | `gateway.ToolCheck`, `gateway.baseToolChecks`, `gateway.runToolChecks` (`internal/gateway/toolrules.go`); the list is `Gateway.toolChecks`, set in `NewGateway` | Not stored | The permission chain (Task 3.4) runs the list in order and stops at the first refusal. The base rules are pure functions over the argument bytes, with no store and no HTTP, and hold no content list: `args-size` refuses arguments over 16 384 bytes, `args-depth` refuses JSON nested deeper than 8 (the top-level object is depth 1), and `args-control` refuses U+0000 to U+001F other than tab, line feed and carriage return, U+007F, U+202A to U+202E and U+2066 to U+2069 in a key or string value, raw or as a `\u` escape. A rule that names content (#173) or a classifier is one more `ToolCheck` appended to the list. |
| Sandbox | The WebAssembly runtime that runs one call in a fresh instance. | Planned, stage 4 (`internal/sandbox`) | Not stored | Planned. It is the only importer of wazero. |
| Fetch | The host function that makes a plugin's one outbound request. | Planned, stage 4 (`internal/fetch`) | Not stored | Planned. It allows the manifest's hosts and refuses private addresses. |
| `ct-exec` | The Execution Node program. | Planned, stage 5 (`cmd/ct-exec`, `internal/execnode`) | Not stored on the gateway | Planned. It is thin and holds the node's logic in `internal/execnode`. |

## Packages and the direction of imports

An arrow means "may import". Rows marked planned arrive with the stage named.

| Package | Owns | May import | Must not import |
|---|---|---|---|
| `internal/store` | Persistence and every SQL statement | The standard library and the SQLite driver | `internal/gateway` (lint rule `storelayer`), and the other `internal/` packages |
| `internal/plugin` | `Manifest`, its parser, validation and argument check | The standard library and the JSON schema library | `internal/gateway`, `internal/store`, `internal/agent` (lint rule `pure`) |
| `internal/proto` | Wire frames, the codecs, the receipt | The standard library and the websocket library | `internal/gateway`, `internal/store`, `internal/agent` (lint rule `pure`) |
| `internal/gateway` | HTTP, the hubs, the admin commands, `/mcp`, the permission chain | `store`, `plugin`, `proto` | `internal/sandbox`, `internal/fetch`, `internal/execnode`, wazero. The gateway runs no tool code. |
| `cmd/ct-gateway` | The gateway's entry point | `gateway`, `store` | The same four as the gateway |
| `internal/sandbox` (planned, stage 4) | The wazero runtime | `plugin`, wazero | `gateway`, `store` |
| `internal/fetch` (planned, stage 4) | The host fetch and its address checks | `plugin` | `gateway`, `store`, `sandbox` |
| `internal/execnode` (planned, stage 5) | The node's connection, receipt check and call loop | `proto`, `plugin`, `sandbox`, `fetch` | `gateway`, `store` |
| `cmd/ct-exec` (planned, stage 5) | The node's entry point | `execnode` | Everything else under `internal/` |

The lint stage enforces the rows marked with a rule name. Because `gateway` imports `plugin`, `proto` and `store`, an import from those packages back to `gateway` is also a Go import cycle and fails to compile. The depguard rules for `sandbox`, `fetch`, `execnode` and wazero arrive with Task 4.2.

## Decisions and I/O

Policy that decides lives in functions that take values and return a verdict, with no HTTP and no SQL, so tests call them directly: the permission chain's step order, manifest validation (`plugin.Parse`, `Manifest.Validate`, `Manifest.CheckArgs`, `Manifest.Allows`), receipt signing and verification (`proto.SignReceipt`, `proto.VerifyReceipt`) and the address checks of the fetch. The code around them loads the facts, calls the function and writes the rows. A handler or an admin command that holds a rule inline moves the rule into such a function.

## What stays out of storage and logs

- Tool arguments and tool results stay out of the database, the logs and Caddy's logs. The ledger row, the refusal row and the receipt carry counts, timings, names and a hash of the arguments.
- Node tokens are stored as SHA-256 hashes. Tokens, keys and the receipt signing key stay out of files in the repository, commits, logs and chat.
- A log line about a call carries the node, the tool, the status and the duration.
