# 0029. The gateway stays content-blind, and task allocation runs on opt-in Task Creation Nodes

## Status

Proposed

## Context

Issue #144 explores distributed task decomposition and model routing, where a high-level user workload is broken into subtasks and dispatched across multiple community nodes. ADR 0017 and issues #103 and #173 already establish that the gateway runs no plugin code and keeps its security boundary around access control, vouching, rate limits and pre-execution safety checks. Issue #2 sets the longer-term path toward direct end-to-end encrypted peer-to-peer connections between consumers and producers.

Placing workload inspection, task planning or automatic pipeline fan-out inside the gateway's default request path would conflict with all three boundaries:

- **Privacy:** A gateway that plans work from prompts becomes a content inspector: it reads what users ask and fans it out to multiple boxes without explicit consent, and it blocks end-to-end encryption where payloads stay unreadable to the gateway.
- **Security:** Silent background pipelines turn a single inference call into multi-step, multi-node execution with state and side effects the caller did not authorize.
- **Compliance:** Inspecting, holding and redistributing user workloads by default creates data-handling and liability obligations that the community gateway is architected to avoid.

## Decision

- **Content-blind hot path.** The gateway routes default requests on keys, vouching, available slots, advertised capabilities and box health. From the request it reads only the fields that routing, limits and metering need, such as the model, whether the call carries tools or images (ADR 0016), the token limits and `n` it caps, the `stream_options` it sets so the engine reports token counts, and on media calls the length of a speech input or an uploaded WAV file (ADR 0014). It plans no work from a prompt, fans out nothing, and keeps prompt and answer text out of logs and storage (definition of done, item 5). That is what content-blind means in this record.
- **Dedicated opt-in Task Creation Nodes.** Any workload inspection, task decomposition, subtask allocation or result assembly runs outside the gateway on a dedicated Task Creation Node (or a client-side sidecar) that a user explicitly chooses to call.
- **Two-sided opt-in.** Consumers retain full control and explicitly opt in when sending a workload to a Task Creation Node. Operators explicitly opt in to host a Task Creation Node with their own limits and approval gates, leaving standard inference boxes dedicated to pure model inference.
- **Subtask dispatch through the same checks.** A Task Creation Node dispatches its generated subtasks back through the gateway (or future direct peer-to-peer links) using capability metadata, reaching Inference Nodes and opt-in Execution Nodes (ADR 0017). A subtask that calls a tool passes ADR 0019's permission chain, which checks its arguments against the manifest's schema and the community's rules before the call reaches a node.
- **End-to-end privacy compatibility.** Separating planning from routing keeps planning off the gateway, so neither path depends on the gateway reading a workload to plan it. That keeps the request path compatible with direct encrypted consumer-to-producer connections (#2). Until that work ships, Caddy ends TLS on the gateway host (6-security-privacy-and-limits.md).

## Consequences

- Default inference requests stay fast, with no hidden task fan-out, and their prompt and answer text stays out of the gateway's logs and storage.
- Users who want automated task decomposition and multi-node orchestration explicitly target an opt-in Task Creation Node (or run a local sidecar) and know which node plans their workload. The producers and operators whose nodes answer its subtasks can read those subtasks, as the notice a consumer accepts says of every box.
- Specialized planner models and task state live on dedicated opt-in hardware, apart from the shared gateway and apart from plain inference nodes.
- Task Creation Nodes require a planned opt-in capability advertisement, trust and safety policy before broad deployment (#144, #173).

## Options turned down

- **Inspecting payloads inside the gateway by default.** Doing so breaks content-blind routing, the promise that calls are logged as counts and never as text, compliance boundaries and compatibility with end-to-end encrypted peer-to-peer connections.
- **Running background task loops on every inference node by default.** Plain GPU boxes should remain stateless inference workers; hosting stateful task loops is an explicit operator choice.

