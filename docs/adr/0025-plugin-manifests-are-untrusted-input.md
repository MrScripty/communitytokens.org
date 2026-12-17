# 0025. Plugin manifests are untrusted input, and Validate is their boundary

## Status

Proposed

## Context

ADR 0018 has a steward review each plugin's manifest before `approve-plugin`
stores it, and the design treated an approved manifest as trusted from then
on. Its input schema had two checks: at most 16 384 bytes, and a resolve under
draft 2020-12 with `github.com/google/jsonschema-go` v0.4.3. Sev's review of
the stack found two schemas that pass both checks and then break the gateway:

- #211, `internal/plugin/manifest.go:150`: a schema whose `$ref` points back
  at itself passes `approve-plugin`, and `CheckArgs({})` on it ends in
  `fatal error: stack overflow`, which `recover` cannot catch. A 2.6 KB chain
  of `anyOf` refs passes too, and its check doubles in cost at each level.
  From #212 on the tool chain runs `CheckArgs` on every call, so one call ends
  the gateway or holds a CPU core.
- #212, `internal/gateway/toolchain.go:190`: a schema nested 1001 deep passes
  `approve-plugin`, and the MCP SDK's `AddTool` panics with `json: exceeded
  maximum nesting depth of 1000`. The keyed server adds every approved
  plugin's tool on each request, so every keyed `/mcp` request then drops its
  connection, the directory tools' included. Sev's schema holds its 1001
  levels inside the unknown keyword `x-note`, which jsonschema-go keeps in
  `Schema.Extra` and the SDK encodes again.

Both were reproduced at 004fc9d. The replies on the two threads (2026-12-16)
promised the rules below, and Sev agreed on #211.

## Decision

- `plugin.Manifest.Validate` is the boundary for a manifest. A steward's
  approval is a judgement on top of its checks and adds no trust of its own.
- `Validate` walks the input schema's raw JSON once, before it resolves the
  schema, and refuses:
  - any object key `$ref`, `$dynamicRef` or `$defs`, in any case, at any
    depth and under any keyword. `encoding/json` matches field names in any
    case, so `$REF` decodes as `$ref`;
  - nesting deeper than `maxSchemaDepth`, 32 levels, counting the schema as
    level 1 and every object and array below it under every key, unknown
    keywords such as `x-note` included.
- The error names the tool and the rule, and `approve-plugin` refuses the
  manifest with it.
- A stored manifest passes `Validate` again each time it is read for serving.
  The keyed server's `manifestOf` (stage 3) logs a row that fails and leaves
  it off the server, so a row approved before these rules cannot reach
  `AddTool` or `CheckArgs`.

With no reference, a schema is a tree, and a check visits each of its nodes at
most once for each value in the arguments. The schema's 16 384 bytes and the
gateway's request body limit then bound the cost of `CheckArgs`, and 32
levels sit far inside the SDK's 1000.

## Consequences

- A tool's input schema writes every subschema in place. A schema that
  repeats a part repeats its text, within the 16 384 bytes. Tool arguments
  are small and flat, so a manifest loses little.
- A recursive argument shape, such as a tree of any depth, cannot be
  described. A plugin that needs one takes the shape as a string and parses
  it itself.
- A manifest approved before these rules and broken by them stops serving its
  tool until the steward approves a fixed manifest; the directory tools keep
  answering.
- The walk costs one pass over at most 16 384 bytes, at approval and at each
  read for serving.

## Options turned down

- **Allow local `$ref` with cycle detection.** A cycle check stops the stack
  overflow, but an acyclic chain of `anyOf` refs still doubles the check's
  cost at each level, so a bound would need a cost model of the resolved
  graph. Refusing references keeps the bound simple and checkable.
- **Rely on the SDK's nesting limit.** The SDK refuses past 1000 levels by
  panicking inside `AddTool` on every keyed request, long after approval. The
  limit also says nothing about `$ref` cycles, which never nest in the JSON.
