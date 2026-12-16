# MCP basework: proposed design

15 December 2026. A proposal for review, covering #103, #104 and #173. The decisions are in ADRs 0017, 0018 and 0019. It adds no tool: it is the base that tools plug into.

## The main point

`/mcp` becomes the one keyed front door. The gateway checks and counts each tool call and forwards it to an Execution Node. The node runs the tool as a plugin in a WebAssembly sandbox that starts with no access to anything. A plugin runs when the steward has approved it and the node's operator has enabled it.

## How a call flows

```
MCP client (Messenger page or a harness)          runs the tool loop
   |  POST /mcp, key optional
Gateway                                            no outbound traffic, no tool code
   |  no key: the seven directory tools, as today
   |  key:    plus the plugin tools the steward approved
   |  checks: key, tools not paused, tool approved, caller vouched, rate limit,
   |          arguments match the schema, NSFC rules, a vouched node hosts the tool
   |  signed call, over the connection the node dialled out
Execution Node (ct-exec)                           the steward's host or a vouched volunteer's
   |  plugin enabled here, file hash matches the approved manifest
   |  fresh sandbox per call: no files, network, environment or secrets
   |  outbound HTTP through the host alone, to the manifest's hosts
   v
text result, size-capped, then one ledger row: node, tool, key, status, duration
```

## What the basework holds

- The upgraded `/mcp` on the official MCP Go SDK, with the seven directory tools unchanged.
- The node connection and `ct-exec`, with the sandbox and the checked fetch.
- The plugin manifest and the two switches.
- The permission chain, the tool-call ledger, signed receipts and the kill switches.
- Test plugins, inside tests alone.

Left for later work: every tool, the Messenger's tool loop (#44), the NSFC guidelines text (#173) and calls across gateways (#167).

## Sev's requirements, and how the design meets them

| Requirement | Design |
|---|---|
| The gateway runs no tool and makes no outbound call (#104) | The gateway checks, forwards and counts. Its unit already denies outbound traffic. |
| GPU boxes never execute tools (#103) | Unchanged. `ct-agent` is untouched. |
| Nodes are opt-in and vouched on both sides (#103) | A node needs a vouch to list. A caller needs a vouch to call. Both are checked on every call. |
| The gateway checks key, vouches, allowlist, rate limit and NSFC first (#173) | One chain, in that order. |
| Scoped tools, with no open URL fetching (#103, #173) | A plugin reaches the hosts in its approved manifest and no others. |
| Private addresses blocked, text only, timeouts and size caps (#173) | The host's fetch enforces each one. |
| Sandboxed, with CPU, memory and time caps (#103) | A fresh WebAssembly instance per call, with a memory cap and a deadline. |
| Deterministic rules first, classifier optional (#173) | Rules are the gate. The classifier hook ships empty. |
| Counts alone, with no prompts, arguments or results stored (#103) | One ledger row per call. Refusal counts by key. |
| Kill switches for the operator and the steward (#103) | Pause all tools, one tool, one node or one plugin, effective on the next call. |

## Where it differs from the issues

| The issues say | The design says | Why |
|---|---|---|
| "OS/container sandbox" | A WebAssembly sandbox in the node, with OS confinement of the node as the outer layer | One sandbox for macOS, Linux and Windows, with no root |
| "block non-GET mutations" | GET by default; another method when the approved manifest names it | Several search APIs take POST |
| Refusal counts "by key label" | Counted by key id, shown to the steward by label, off the public ledger | A label can collide, and a public count names a key as abusive |
| A caller may bring their own search key | Left out of the base | The key would pass through a volunteer's node |

## Main risks

| Risk | Control | What remains |
|---|---|---|
| A caller uses a tool to reach or attack a third party | Fixed hosts per manifest, schema-checked arguments, vouched callers, limits | Abuse inside what an approved tool allows |
| A tool result carries instructions for the model | Text only, size cap, the client treats results as data | Prompt injection has no complete defence |
| A hostile node returns false results or keeps what it sees | Provider vouch, tool text from the manifest, kill switch | An operator can change results, and can read and keep arguments and results |
| Deployment integrity: a cooperating node runs a module or manifest other than the approved one | Hash-pinned plugins: the node announces each plugin under its module and manifest SHA-256, and the gateway sends a call only under the approved pair | The operator controls the computer that checks the hashes, so pinning protects a cooperating node's deployment alone |
| Free keys and friendly vouches | Vouched callers, a cap of 20 key vouches per box, refusals counted against vouchers | One vouch from any box owner still opens tools |
| A fault in the sandbox runtime | Deny-by-default grants, a node user with few rights, a pinned wazero | A runtime escape reaches the node's process |
| Outbound requests bent toward private addresses | The host resolves, checks and dials the checked address, with redirects off | Bugs in that check, which gets its own security tests |
| A legal request reaches a steward or an operator | Signed receipts for operators, a stated list of what is stored | Counsel's review, before a tool with outbound access ships |

## Recommendations

1. **Accept a WebAssembly sandbox** where #103 says "OS/container sandbox", with OS confinement of the node as the outer layer.
2. **Bind each plugin that has outbound hosts to named nodes.** The first such node is one the steward runs. Home-hosted nodes start with plugins that make no outbound call.
3. **Reuse the existing vouch for tool calls**, and cap the key vouches one box gives at 20.
4. **Allow POST** for a tool whose approved manifest names it.
5. **Take the SDK's modules** into `go.mod`. They serve `/mcp` alone.
6. **Use one gateway key** for receipts and for the gateway identity that #167 plans.
7. **Leave caller-supplied API keys out of the base.** The operator's key is the supported way.

## Build order, once the ADRs are accepted

1. `/mcp` on the SDK with its new checks, limiter and counts; the seven tools unchanged.
2. Tables, admin commands and the node connection, with receipts.
3. The permission chain and the NSFC rule hook.
4. `ct-exec`: the sandbox, the fetch and the manifest.
5. The plugin kit, test plugins and an end-to-end test.
