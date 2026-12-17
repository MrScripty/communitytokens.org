# 0021. The gateway stays content-blind, and task allocation runs on opt-in Task Creation Nodes

## Status

Proposed

## Context

Issue #144 explores distributed task decomposition and model routing, where a high-level user workload is broken into subtasks and dispatched across multiple community nodes. ADR 0017 and issues #103 and #173 already establish that the gateway runs zero tool code and keeps its security boundary around access control, vouching, rate limits and pre-execution safety checks. Issue #2 sets the longer-term path toward direct end-to-end encrypted peer-to-peer connections between consumers and producers.

Placing workload inspection, task planning or automatic pipeline fan-out inside the gateway's default request path would conflict with all three boundaries:

- **Privacy:** A gateway that reads prompts by default ceases to be a blind relay. It becomes a content inspector that reads user workloads and fans them out to multiple boxes without explicit consent, and it blocks end-to-end encryption where payloads stay unreadable to the gateway.
- **Security:** Silent background pipelines turn a single inference call into multi-step, multi-node execution with state and side effects the caller did not authorize.
- **Compliance:** Inspecting, holding and redistributing user workloads by default creates data-handling and liability obligations that the community gateway is architected to avoid.

## Decision

- **Content-blind hot path.** The gateway routes default requests on metadata alone: keys, vouching, available slots, advertised capabilities and box health. It avoids payload inspection and keeps prompt text out of logs and storage.
- **Dedicated opt-in Task Creation Nodes.** Any workload inspection, task decomposition, subtask allocation or result assembly runs outside the gateway on a dedicated Task Creation Node (or a client-side sidecar) that a user explicitly chooses to call.
- **Two-sided opt-in.** Consumers retain full control and explicitly opt in when sending a workload to a Task Creation Node. Operators explicitly opt in to host a Task Creation Node with their own limits and approval gates, leaving standard inference boxes dedicated to pure model inference.
- **Blind subtask dispatch.** A Task Creation Node dispatches its generated subtasks back through the gateway (or future direct peer-to-peer links) using standard capability and tier metadata, reaching Inference Nodes and opt-in Execution Nodes (ADR 0017, ADR 0019) while the gateway remains blind to payload content.
- **End-to-end privacy compatibility.** Separating planning from routing keeps the request path compatible with direct encrypted consumer-to-producer connections (#2), because the gateway requires zero access to plaintext workloads on either path.

## Consequences

- Default inference requests stay fast, private and content-blind, with zero hidden task fan-out.
- Users who want automated task decomposition and multi-node orchestration explicitly target an opt-in Task Creation Node (or run a local sidecar) and know which node inspects their workload.
- Specialized planner models and task state live on dedicated opt-in hardware, apart from the shared gateway and apart from plain inference nodes.
- Task Creation Nodes require a planned opt-in capability advertisement, trust and safety policy before broad deployment (#144, #173).

## Options turned down

- **Inspecting payloads inside the gateway by default.** Doing so breaks content-blind routing, zero-logging privacy guarantees, compliance boundaries and compatibility with end-to-end encrypted peer-to-peer connections.
- **Running background task loops on every inference node by default.** Plain GPU boxes should remain stateless inference workers; hosting stateful task loops is an explicit operator choice.

