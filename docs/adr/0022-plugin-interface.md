# 0022. A plugin is a WASI command module with one host fetch, run fresh for every call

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
- The module exports `_start`, imports only the 46 function names of WASI preview 1 (the
  `sock_*` names included, since any Go guest that links `net` imports them) and `ct.fetch` and
  `ct.fetch_read`, and declares at most one table of at most 65 536 entries. `Load`
  refuses any other module.
- `Load` refuses a module that uses reference types. Go needs no flag. A toolchain that turns
  reference types on by default, such as Rust 1.82 and later on LLVM 19, builds modules that
  `Load` refuses; such a plugin is built with the feature off, for Rust with
  `-C target-feature=-reference-types` and a standard library rebuilt the same way
  (`-Z build-std`). The Rust build is untested here.

**The host.** `internal/sandbox` holds wazero; the depguard rule `wazero` keeps it there, and the
rule `gatewaytools` keeps `internal/gateway` and `cmd/ct-gateway` from importing the sandbox, the
fetch, the plugin kit or the node, and `TestGatewayLinksNoToolCode` checks every package the
gateway links. The rule `toolside` keeps the sandbox, the fetch and the plugin kit from importing
the gateway, the store or the agent, `fetchside` keeps the fetch from importing the sandbox, and
`plugkit` holds the plugin kit to the standard library.

- `Load` builds one runtime per plugin with `WithMemoryLimitPages(memory_mb * 16)`,
  `WithCloseOnContextDone(true)`, the WebAssembly 2.0 features with reference types turned off
  and a compilation cache shared by the process, instantiates WASI and the host module `ct` in
  it, compiles the plugin and checks its imports, exports and table. `Load` ends at its context's
  deadline; wazero's compile reads no context, so it runs on to its end and fills the cache. A
  load of a module that another load is compiling waits for that compile, then reads the cache.
  The node gives each load 30 seconds, and a plugin whose load ran past them loads again at each
  recheck until it loads. A plugin skipped for any other reason waits for a change to the node's
  files.
- `Call` runs a fresh anonymous instance under a deadline of `limits.timeout_ms`, which covers the
  whole call: the instance's start, the guest's runtime start and its main. Output past the
  cap stops the instance at once. The guest's sleep is a timer that also ends with the call, so a
  guest asleep in `poll_oneoff` stops at the deadline.
- Outcomes: a result, a tool error, `ErrTimeout`, `ErrTooLarge` or `ErrCrashed`, or the caller's
  context error when the caller cancels. `ErrTimeout` comes from the call context's own error,
  `context.DeadlineExceeded`. The guest's exit code decides nothing about timeout: an exit code
  above 1 while the call's deadline has not passed is `ErrCrashed`, wazero's reserved codes
  included. The contexts decide before the exit: once the call's deadline has passed, or `Close`
  or the caller has ended the call, `Call` answers that outcome also when the guest exited
  cleanly, since a fetch the end cut short may have shaped the guest's result. A node maps the caller's context error to
  `proto.ToolErrTimeout` and any other error besides the three sentinels to
  `proto.ToolErrSandbox`.
- `Close` cancels the plugin's lifetime context, which ends every running call through its
  context with `ErrCrashed`, waits for those calls to return, and then closes the runtime. A call
  asleep or waiting on its `Fetcher` wakes too; a `Fetcher` returns when its context ends. Every
  later call answers `ErrCrashed`. Closing through the context is the path wazero keeps free of
  races with a guest inside a WASI call.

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
`{"error":"<code>"}` with a code from the checked fetch below. A node that gives a call no
`Fetcher` answers every request `{"error":"not_allowed"}`. The files
`internal/plugkit/testdata/wire/request.json` and `response.json` hold one of each, and the
plugkit and fetch tests both read them.

**The checked fetch.** `internal/fetch` performs a guest's request. A `Guard` serves one plugin:
its manifest, the operator's secrets and the node's User-Agent. A `Session` serves one call and is
that call's `Fetcher`. The checks run in this order, and the first that fails answers its code:

| Step | Check | Code |
|---|---|---|
| 1 | The request JSON decodes with no unknown field; the URL is absolute with a host of ASCII, no userinfo, no fragment, no backslash or control character, and a port from 1 to 65 535; a body comes with `POST` alone and is at most 65 536 bytes; each guest header value holds no control character | `bad_request` |
| 2 | The call has a request left of `limits.max_requests`. Every request that passes step 1 counts, refused ones included | `too_many_requests` |
| 3 | A manifest host matches the method, scheme, host, port and `path_prefix`, and the scheme is `https`. A host with a secret needs the operator's value, or nothing is sent | `not_allowed` |
| 4 | The host name resolves to at least one address | `address_refused` |
| 5 | Every address passes `AddrAllowed` | `address_refused` |
| 6 | A TLS 1.2 or later connection to the first address, checked again by the dialler, with a certificate for the manifest's host from the system roots. HTTP/1.1, no proxy, no connection reuse | `unreachable` |
| 7 | The status is outside 300 to 399; the guard follows no redirect | `redirect` |
| 8 | The response carries no `Content-Encoding` the transport left undecoded; the transport asks for gzip and undoes it | `bad_response` |
| 9 | The content type is `text/*`, `application/json` or ends in `+json`, with no `charset` or a `charset` of `utf-8` or `us-ascii` in any case, quoted or bare; the guest gets the media type alone, in lower case, with its parameters dropped | `bad_content_type` |
| 10 | The body, after gzip, is at most `limits.max_response_bytes`; then it holds no NUL byte | `too_large`; `bad_response` |
| 11 | The body holds neither the secret sent on this request nor any field of 16 bytes or more in it, split on spaces and tabs, and the media type holds none of them in any case. The scan reads the body and the media type in at most ten ways: as sent, with JSON string escapes decoded, with percent-escapes decoded, with HTML character references decoded, and with each ordered pair of two different decoders composed one level | `secret_reflected` |

The call's deadline covers every step from 4 on, and a step that fails after it has passed answers
`timeout`. Every error answer is a fixed text that holds nothing from the request.

- The guest may set `Accept`, `Accept-Language` and `Content-Type`; every other header it sends is
  dropped. The node sets `User-Agent`, and the operator's secret header when the host has one.
- `path_prefix` is checked on the path as decoded. A path with an encoded slash or backslash, a
  segment of dots and spaces alone (also with a `;` parameter), an empty segment before the last,
  a control character, invalid UTF-8, or a `%` or backslash after decoding matches no prefix.
  Look-alike characters in valid UTF-8, such as full-width dots, pass, and stay under the prefix on
  a server that reads them as written. A host without `path_prefix` matches every
  path. A prefix is `/` or an absolute path of at most 256 bytes with no dot segment, empty segment,
  trailing slash, escape or `;`, and `/v1` holds `/v1` and `/v1/...` and leaves out `/v1x`.
- `New` refuses an operator secret with a control character other than tab, which no header can
  carry, so the operator learns at start. It refuses one with a space or tab at either end, which
  the transport trims on the wire, and one with no field of 16 bytes or more, so the scan of step 11
  cannot match ordinary text. The credential in `Bearer <credential>` is such a field. `New` keeps
  its own copy of the secrets the manifest names and their fields, and drops the rest.
- The JSON reading decodes `\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t` and `\uXXXX`, a
  surrogate pair included; the percent reading decodes `%XX` in either case and leaves `+` as it
  is. The HTML reading decodes `&#N;` and `&#xH;` (either case of the `x` and of the hex digits)
  up to U+10FFFF, and the five named references `&amp;`, `&lt;`, `&gt;`, `&quot;` and `&apos;`;
  a reference needs its `;`. All three are lenient: a malformed escape stays as its bytes and the
  scan goes on. Each reads the body once and answers at most as many bytes as it reads, so the
  scan stays within the response cap. PHP's `json_encode` writes `/` as `\/`, and .NET's default
  encoder escapes `+`; both are in standard base64, the usual shape of an API key. Go's
  `html/template` writes `+` as `&#43;`, and every HTML encoder writes `&` as `&amp;`; a debug
  page that prints the request's headers is the usual shape of an echo path.
- The composed readings run each decoder after each other one, one level: a JSON echo of a URL
  that holds the key (`\/` and `%2B` in one key), a percent-encoded JSON escape (`%5C%2F`), and an
  HTML page that prints a JSON or percent-encoded value (`&#92;/`, `&#37;2F`). That makes at most
  1 + 3 + 6 = 10 readings. A composed reading is left out when its first decoder changed nothing.
  Deeper nesting stays outside the scan, as an encoding the server chose on purpose does.
- A `charset` other than `utf-8` or `us-ascii` would carry the key in bytes the scan cannot read,
  such as UTF-16, so step 9 refuses it.
- UTF-16 sent with no `charset`, or under a wrong `charset=utf-8`, carries an ASCII key with a NUL
  after each byte, which the scan cannot read either. Text and JSON in UTF-8 hold no NUL, and
  step 9 lets no binary type through, so step 10 refuses a body that holds one with
  `bad_response`.

Every code a guest can see, and the side that sends it:

| Code | Sent by |
|---|---|
| `bad_request`, `too_many_requests`, `not_allowed`, `address_refused`, `unreachable`, `redirect`, `bad_response`, `bad_content_type`, `too_large`, `timeout`, `secret_reflected` | the checked fetch |
| `not_allowed` | the sandbox, for a call with no `Fetcher` |
| `too_large` | the sandbox, for a response whose length an int32 cannot carry |
| `bad_request` | plugkit, when the request does not encode or `ct.fetch` returns -1 |
| `bad_response` | plugkit, when `ct.fetch_read` returns -1 or the answer does not decode |
| `no_host` | plugkit, when the plugin runs outside `wasip1` |

**What a secret gives a plugin.** A host with a secret gives the plugin that key's authority on the
host for the listed methods and, with `path_prefix`, the listed paths. The plugin chooses the rest
of the URL and the body, and returns what it reads to its caller. Step 11 catches a plain echo of
the key, also when a JSON or URL encoder escapes its characters. An encoded echo, such as base64
or a hash, is outside the scan. So an operator approves a secret only for a key scoped to that
use, on a host with no echo or debug path under the prefix.

**The operator's key is random.** An operator's secret is a random key of 128 bits or more. On a
path that echoes the request body, step 11 tests a guess: a body that holds the key answers
`secret_reflected` and any other answers 200. A random key of 128 bits leaves that test nothing to
find. A weak key of 16 bytes can be searched, since one 64 KiB body holds about 4 000 guesses.

**The node's own networks.** The node's own LAN and public addresses are public by range, and so
is a network-specific NAT64 prefix, so they pass `AddrAllowed`. A hostile DNS answer can point the
manifest's host at one. The certificate check of step 6 then stops the request before any header
or secret is sent, so the guest learns at most whether the port is open, closed or filtered, from
`unreachable`, `timeout` and its clock.

**The manifest.** Each plugin has a manifest reviewed in this repository (`internal/plugin`,
Task 2.2):

| Field | Rule |
|---|---|
| `name` | `^[a-z][a-z0-9_]{2,47}$`, without the `ct_` prefix the directory tools hold |
| `description` | 1 to 1024 bytes of valid UTF-8 with no control character |
| `input_schema` | a JSON object of at most 16 384 bytes whose `type` is `object`, which resolves under draft 2020-12 |
| `sha256` | the module file's SHA-256, 64 lower-case hex characters |
| `hosts` | at most 8, each with `scheme` `https`, a lower-case DNS `host` with a dot, a `port` and `methods` from `GET` and `POST` |
| `secret`, `secret_header` | given together; the node adds the operator's value, at least 16 bytes, in that header. The header is none of `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Cookie`, `User-Agent`, `Accept-Encoding`, `Expect`, `Upgrade`, `TE`, `Trailer`, `Proxy-Authorization`, `Accept`, `Accept-Language` and `Content-Type` |
| `path_prefix` | optional; `/` or an absolute path of at most 256 bytes with no dot segment, empty segment, trailing slash, escape or `;`. Every request to the host has its decoded path at or under it |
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
  the checked fetch's `bad_request` is the refusal a plugin meets in practice.
- A secret is a grant of the key's authority to the plugin's author, within the host, methods and
  paths the manifest lists. Reviewing a manifest with a secret means reviewing what the key can do
  there.

## Options turned down

- **A reactor module with exported functions.** The host would call an export per request on one
  long-lived instance, and state would survive between callers.
- **One fetch import that the guest retries with a larger buffer.** The retry would send a second
  request. The two-step `fetch` and `fetch_read` performs each request once.
- **WASI sockets.** wazero's are listen-only, and a socket would bypass the checked fetch.
