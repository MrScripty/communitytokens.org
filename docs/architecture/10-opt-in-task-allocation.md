# Opt-in task allocation and the content-blind gateway (planned)

This page records the planned high-level architecture for multi-node task allocation while keeping the Community Tokens security, privacy and compliance model intact. It is tracked by [ADR 0029](../adr/0029-content-blind-gateway-and-opt-in-task-creation-nodes.md) and [#144](https://github.com/economyofwisdom/communitytokens.org/issues/144), alongside Execution Nodes ([ADR 0017](../adr/0017-mcp-front-door-and-execution-nodes.md), [#103](https://github.com/economyofwisdom/communitytokens.org/issues/103), [#173](https://github.com/economyofwisdom/communitytokens.org/issues/173)) and direct encrypted peer-to-peer connections ([#2](https://github.com/economyofwisdom/communitytokens.org/issues/2)).

The running single-gateway system is described in [2-containers.md](2-containers.md) and [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md).

## Request path and security model

![CommunityTokens.org Request Path and Security Model](../img/c4-task-allocation-security.jpg)

```mermaid
flowchart TB
  user(["User / Client<br/>Consumer<br/>Owns keys, consent and explicit opt-in"])

  subgraph net["CommunityTokens.org Network"]
    gw["Community Gateway<br/>Content-blind router<br/>Routes on keys, capabilities, slots and health.<br/>Plans no work; keeps prompt text out of logs and storage."]
    planner["Task Creation Node<br/>Opt-in sidecar or dedicated node<br/>Inspects opted-in tasks only.<br/>Splits work into subtasks and assembles results."]
    infer["Inference Nodes<br/>Inference network<br/>Pure model inference matched by capability."]
    exec["Execution Nodes<br/>Execution network<br/>Opt-in sandboxed tools gated by trust and safety checks."]
  end

  user -->|"A1: Default request"| gw
  gw -->|"A2: Route"| infer

  user -->|"B1: Explicit opt-in"| gw
  gw -->|"B2: Relay"| planner
  planner -->|"B3: Dispatch subtasks"| gw
  gw -->|"B4: Route to workers"| infer
  gw -->|"B4: Permission chain, then tools"| exec
  planner -.->|"B5: Final result (via Gateway)"| user

  classDef person fill:#dbe9f7,stroke:#2f6fb0,color:#111111
  classDef gwStyle fill:#e8edf2,stroke:#4a5568,color:#111111
  classDef optin fill:#fff1c7,stroke:#a07800,color:#111111
  classDef worker fill:#dcfce7,stroke:#15803d,color:#111111
  classDef tool fill:#e0f2fe,stroke:#0369a1,color:#111111
  class user person
  class gw gwStyle
  class planner optin
  class infer worker
  class exec tool
```

## Roles

| Role | Scope | Security boundary |
|---|---|---|
| **User / Client** | Chooses default inference (Path A) or explicitly opts in to task allocation (Path B). | Holds keys, approvals and explicit consent over which node inspects a workload. |
| **Community Gateway** | Content-blind router on the hot request path. | Routes on keys, vouching, capabilities, slots and health, and reads only the request fields that routing, limits and metering need. A tool call also passes ADR 0019's permission chain, which checks its arguments in memory against the manifest's schema and the community's rules. Keeps prompt, answer and tool argument text out of logs and storage. |
| **Task Creation Node** | Dedicated opt-in node or client-side sidecar for task decomposition and orchestration. | Inspects explicitly opted-in workloads alone, splits work into subtasks, dispatches them through the gateway and assembles results under operator-controlled gates. |
| **Inference Nodes** | Pure model inference worker pool. | Answers scoped inference calls matched by capability, without hosting gateway orchestration state. |
| **Execution Nodes** | Opt-in sandboxed tool network ([ADR 0017](../adr/0017-mcp-front-door-and-execution-nodes.md)). | Runs scoped tools gated by two-sided vouching, allowlists and pre-execution safety checks ([ADR 0019](../adr/0019-tool-permission-chain-and-accountability.md)). |

## Two request paths

- **Path A (default, content-blind):** A consumer sends a normal request (`A1`). The gateway checks keys, limits and availability, then forwards the request to an Inference Node (`A2`). It reads only the fields that routing, limits and metering need and keeps the prompt and answer text out of logs and storage.
- **Path B (explicit user opt-in):** A consumer explicitly targets a Task Creation Node (`B1`). The gateway relays the opted-in workload (`B2`) under the same checks. The Task Creation Node inspects that workload, breaks it into subtasks and dispatches those subtasks back through the gateway (`B3`). The gateway routes each subtask by capability to Inference Nodes, and each tool call through ADR 0019's permission chain to opt-in Execution Nodes (`B4`). The Task Creation Node audits and assembles the final result and returns it to the user (`B5`).

## Architectural invariants

1. **Content-blind gateway:** The shared routing path reads only the request fields that routing, limits and metering need, plans no work and keeps workload text out of logs and storage. A tool call also passes ADR 0019's checks, which read its arguments in memory before a node sees them. Separating routing from planning keeps default requests private and preserves the path to direct end-to-end encrypted peer-to-peer connections ([#2](https://github.com/economyofwisdom/communitytokens.org/issues/2)).
2. **Explicit user and operator opt-in:** Task allocation runs only when a consumer explicitly calls a Task Creation Node and an operator has explicitly opted in to host one.
3. **Clear compliance and trust boundaries:** Each party holds a defined scope: the gateway relays and enforces access controls, Task Creation Nodes inspect only opted-in workloads, Inference Nodes run pure inference and Execution Nodes run sandboxed tools under vouching and safety gates.

## Source of truth

- [ADR 0029](../adr/0029-content-blind-gateway-and-opt-in-task-creation-nodes.md)
- [ADR 0017](../adr/0017-mcp-front-door-and-execution-nodes.md)
- [ADR 0019](../adr/0019-tool-permission-chain-and-accountability.md)
- [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md)
- Issues [#2](https://github.com/economyofwisdom/communitytokens.org/issues/2), [#103](https://github.com/economyofwisdom/communitytokens.org/issues/103), [#144](https://github.com/economyofwisdom/communitytokens.org/issues/144), [#173](https://github.com/economyofwisdom/communitytokens.org/issues/173)

