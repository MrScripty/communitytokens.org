# 0021. A plugin is a WASI command module with one host fetch, run fresh for every call

## Status

Proposed

## Context

ADR 0018 puts tool plugins in a wazero sandbox on the Execution Node and leaves the interface
between the plugin and the node open. The MCP basework plan (`docs/superpowers/plans/2026-12-15-mcp-basework.md`,
Tasks 2.2, 4.1 and 4.2) fixes it. A probe of wazero v1.12.0 with a Go 1.27.5 `wasip1` guest on
darwin/arm64 measured what the plan relies on:

- A plain `func main` guest runs under `InstantiateModule`, and one runtime with one compiled
  module served 640 concurrent instances.
- A minimal guest is 4.2 MiB. Compiling it takes about 0.6 s, 17 ms from a shared compilation
  cache, and a fresh instance runs in about 1.4 ms.
- The memory cap is a runtime option, so a cap per plugin means a runtime per plugin.
- A guest that loops forever stops at the context's deadline only with
  `WithCloseOnContextDone(true)`.
- The default module configuration gives the guest no arguments, environment, files or sockets.

## Decision

**The module.** A plugin is a WASI preview 1 command module, built from Go with
`GOOS=wasip1 GOARCH=wasm`. The guest side lives in `internal/plugkit`.

- The call's arguments arrive as JSON on stdin.
- The result is UTF-8 text on stdout, at most `limits.max_result_bytes`.
- Exit code 0 is a result. Exit code 1 is a tool error whose message is the text on stdout. Any
  other end is a failure of the call: another exit code, a trap, the memory cap, output past its
  cap or text that is invalid UTF-8.
- The guest gets the wall clock, the monotonic clock, sleep and `crypto/rand`. It gets no
  arguments, environment, files or sockets, and its stderr is discarded.
- The module exports `_start`, imports WASI preview 1 functions and `ct.fetch` and
  `ct.fetch_read` alone, and declares at most one table of at most 65 536 entries. `Load`
  refuses any other module.

**The host.** `internal/sandbox` holds wazero; the depguard rule `wazero` keeps it there, and the
rule `gatewaytools` keeps `internal/gateway` and `cmd/ct-gateway` from importing the sandbox, the
fetch or the node.

- `Load` builds one runtime per plugin with `WithMemoryLimitPages(memory_mb * 16)`,
  `WithCloseOnContextDone(true)`, the WebAssembly 2.0 features with reference types turned off
  and a compilation cache shared by the process, instantiates WASI and the host module `ct` in
  it, compiles the plugin and checks its imports, exports and table.
- `Call` runs a fresh anonymous instance under a deadline of `limits.timeout_ms`. Output past the
  cap stops the instance at once. The guest's sleep is a timer that also ends with the call, so a
  guest asleep in `poll_oneoff` stops at the deadline.
- Outcomes: a result, a tool error, `ErrTimeout`, `ErrTooLarge` or `ErrCrashed`, or the caller's
  context error when the caller cancels. A node maps any error other than the three sentinels to
  `proto.ToolErrSandbox`.
- `Close` ends a call still running in the plugin with `ErrCrashed`, and every later call fails.

**Host memory outside the cap.** The memory cap counts the guest's linear memory alone.

- Tables are host memory at 8 bytes an entry. With reference types off no instruction grows a
  table, and the bound of one table of 65 536 entries holds it to 512 KiB. The Go test plugin
  declares 7 310 entries.
- wazero's call stack is host memory too. A guest that recurses with no end fails the call, after
  the stack has taken about 170 MiB.
- A call also holds the request JSON it copies out of the guest (at most 1 MiB) and the response
  JSON it holds for the guest (about 5.6 MiB at the 4 MiB response cap).
- So a node sizes `max_calls` on `memory_mb` plus about 180 MiB for each call in flight.

**The host module `ct`.** It exports two functions:

- `fetch(req, reqLen) int32` copies `reqLen` bytes of request JSON from the guest's memory, hands
  them to the call's `Fetcher`, holds the response JSON for this instance and returns its length.
  An unreadable request returns -1 and reaches no `Fetcher`: a range outside the guest's memory, a
  length of 0 or a length over 1 MiB.
- `fetch_read(out, outCap) int32` copies the held response into the guest's memory and returns
  the bytes written. It returns -1 when none is held, when `outCap` is smaller than the response,
  or when the range lies outside the guest's memory. The response stays held until a copy
  succeeds, so a guest with too small a buffer can read it again with no second request.

Request JSON: `{"method":"GET","url":"https://...","headers":{"Accept":"..."},"body":"<base64>"}`.
Response JSON: `{"status":200,"content_type":"application/json","body":"<base64>"}`, or
`{"error":"<code>"}` with a code from the checked fetch (Task 4.3). A node that gives a call no
`Fetcher` answers every request `{"error":"not_allowed"}`.

**The manifest.** Each plugin has a manifest reviewed in this repository (`internal/plugin`,
Task 2.2):

| Field | Rule |
|---|---|
| `name` | `^[a-z][a-z0-9_]{2,47}$`, without the `ct_` prefix the directory tools hold |
| `description` | 1 to 1024 bytes of valid UTF-8 with no control character |
| `input_schema` | a JSON object of at most 16 384 bytes whose `type` is `object`, which resolves under draft 2020-12 |
| `sha256` | the module file's SHA-256, 64 lower-case hex characters |
| `hosts` | at most 8, each with `scheme` `https`, a lower-case DNS `host` with a dot, a `port` and `methods` from `GET` and `POST` |
| `secret`, `secret_header` | given together; the node adds the operator's value in that header |
| `secrets` | at most 8 names, each used by a host |
| `limits.timeout_ms` | 100 to 30 000 |
| `limits.memory_mb` | 16 to 256 |
| `limits.max_result_bytes` | 1 to 262 144 |
| `limits.max_requests` | 1 to 16 with hosts, 0 without |
| `limits.max_response_bytes` | 1 to 4 194 304 with hosts, 0 without |

## Consequences

- Each call starts from the module's initial state, so one caller's data cannot reach the next.
  A plugin pays about 1.4 ms of instance start per call for it.
- A plugin's memory cap costs one wazero runtime per plugin. The shared cache keeps the compile
  cost to one per module.
- Any language that targets WASI preview 1 and can import two functions can write a plugin. The
  repository ships the Go guest side alone.
- The request size bound of 1 MiB sits above the checked fetch's body cap of 65 536 bytes, so
  Task 4.3's `bad_request` is the refusal a plugin meets in practice.

## Options turned down

- **A reactor module with exported functions.** The host would call an export per request on one
  long-lived instance, and state would survive between callers.
- **One fetch import that the guest retries with a larger buffer.** The retry would send a second
  request. The two-step `fetch` and `fetch_read` performs each request once.
- **WASI sockets.** wazero's are listen-only, and a socket would bypass the checked fetch.
