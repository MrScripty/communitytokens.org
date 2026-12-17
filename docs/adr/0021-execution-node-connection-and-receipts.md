# 0021. Execution Nodes dial /exec/connect, and the gateway signs a receipt for each call

## Status

Proposed

## Context

ADR 0017 sends plugin tool calls to Execution Nodes that dial out to the
gateway, and ADR 0019 has the gateway sign each forwarded call: "node, tool,
call id, time and a digest of the arguments." The design
(`docs/design/2026-12-15-mcp-basework-design.md`, "How a call flows") puts a
signed call on the connection the node dialled. Neither fixes the frames, the
token format, the bytes a receipt signs or where the key lives. The plan's
Task 2.4 pins them, with this rule for the argument bytes:

> json.Marshal compacts ToolFrame.Args, so the bytes on the wire are the
> compact form. NodeHub.Call compacts c.Args once (json.Compact; invalid JSON
> is an error before anything is sent), hashes those bytes for ArgsSHA256 and
> sends those bytes; the node hashes the Args it receives.

## Decision

- **The connection.** A node runs `ct-exec`, which dials a websocket to
  `wss://<domain>/exec/connect` with `Authorization: Bearer <node token>`. A
  missing or unknown token answers 401 and a disabled node 403. The node sends
  `hello` with its card within 10 s, and the gateway answers `welcome` with
  the node's name and the gateway's public key. A second connection on one
  token replaces the first. A later `hello` replaces the card. Each plugin
  entry in the card names the plugin, `sha256` (its module hash) and
  `manifest_sha256` (the manifest hash of the manifest it runs under). The
  gateway keeps the entries whose name and two hashes a manifest could carry,
  and holds `max_calls` to 0 through 64. The read limit is 2 MiB:
  `json.Marshal` writes `<`, `>`, `&`, control characters, U+2028 and U+2029
  as 6-byte escapes, so a result at the 262144-byte ceiling can take
  1,572,864 bytes. The heartbeat is the agent hub's: a ping every 15 s, the
  connection closed after 45 s of silence, and closed when the database shows
  the node disabled, deleted or given another token.
- **The frames** (`internal/proto/tool.go`): `hello`, `welcome`, `call`,
  `result`, `ping` and `pong`, as JSON text messages. A `call` carries a
  frame id, the tool, `sha256` (the plugin's approved module hash),
  `manifest_sha256` (the approved manifest hash), the arguments, the receipt
  bytes and the signature. The node answers `hash_mismatch` when the module
  it loaded or the manifest it runs under hashes to another value. A
  `result` carries the id and the text, `is_error` when the tool reported an
  error, or a code in `e` when the node could not run the call: `busy`,
  `unknown_plugin`, `hash_mismatch`, `bad_receipt`, `timeout`, `sandbox` or
  `too_large`.
- **The manifest hash.** The manifest hash is the SHA-256, in lower-case
  hex, of the manifest file's bytes exactly as the steward approved them
  (`plugin.ManifestHash`). The gateway stores those bytes as `approve-plugin`
  read them, and the node hashes its `plugins/<name>.json` as it reads it.
  The bytes count as they are, whitespace, key order and escapes included, so
  a node's manifest must be a byte-for-byte copy of the approved file, and
  `shasum -a 256 <name>.json` gives the same value. The steward's limits,
  hosts, secrets and path prefixes reach the call only through the manifest,
  so the hash ties the call to them: a re-approval with the same module and a
  changed manifest leaves out every node that still runs the older one until
  its operator installs the new file.
- **Which nodes may run a call.** The gateway sends a call to a node whose
  latest card lists the plugin with the approved module hash and the approved
  manifest hash, both equal.
- **The call's checks.** The gateway refuses a call with no timeout, a
  result limit under 1 byte or a malformed module or manifest hash before
  anything reaches the node. Empty or null arguments travel as `{}`, as the manifest's
  schema check counts them.
- **The call's end.** The gateway waits for the result until the plugin's
  timeout plus 2 s. Past that the call has timed out, and a result that
  arrives later is dropped. The connection ending first fails every call in
  flight on it. A call whose frame went out has been seen by that node, so
  the gateway sends it to no other node and records the failure against that
  node. A write of the frame that fails part way counts as sent: the node may
  have read the arguments near the frame's front, and the websocket does not
  say how much went out. So a send that fails on a connection that had not
  ended before the write answers `ErrNodeLost`, also a send timeout. A node
  whose connection had ended before the write began passes the call to the
  next node, and so does a busy node. A busy node received the arguments, and
  the ledger row names only the node that answered last. A node that answers
  `unknown_plugin` or `hash_mismatch` received the arguments as well, so the
  call goes to no other node and its `node_error` row names that node, as for
  `ErrNodeLost`. Those answers arise only in a race with the hosting list the
  node announced. A node that fails to keep the receipt answers `sandbox`
  under the same rule. This reverses the stage 3 rule that passed those two
  answers on; the cost is a call in that race that fails where a second node
  could have run it. "Ended" here means the hub's close of the socket had
  returned. A reader that has finished leaves the socket open until the
  handler closes it, so it does not count. When the reader returns, on a
  frame the gateway cannot decode as on any other end, the handler closes the
  socket and marks it closed before it fails the calls in flight. A result whose message is not UTF-8, or whose text passes the
  call's result limit, fails the call.
- **The token.** A node token is `cte_` plus 52 base32 characters (32 random
  bytes), stored as a SHA-256 hash. This extends ADR 0005's table, and
  `.gitleaks.toml` holds rule `ct-node-token` for it. The steward issues
  tokens with an admin command; self-service enrolment for nodes is left for
  later work.
- **The receipt.** For each call the gateway marshals `proto.Receipt` with
  `encoding/json`: `v` (1), `gateway` (the domain), `kid` (the first 16 hex
  characters of the SHA-256 of the public key), `call` (the tool call's id,
  which is its ledger row's id), `node`, `tool`, `plugin_sha256` (the
  plugin's approved module hash), `manifest_sha256` (the approved manifest
  hash), `ts` (Unix seconds) and `args_sha256`. The receipt carries no key
  label: the `call` id resolves to the key at the gateway, and a label would
  let a node operator link every call from one key (yboily's review of #211).
  It signs those bytes with
  Ed25519, and the call frame carries the bytes as they were signed. The
  arguments travel as `json.Marshal` writes a raw message: compact, with `<`,
  `>` and `&` escaped as `\u003c`, `\u003e` and `\u0026`. `args_sha256` is the
  SHA-256 of those bytes, which are the bytes the node decodes from the frame.
- **The node's checks.** The node answers `busy` past its `max_calls`, then
  `bad_receipt` unless the receipt verifies under the pinned key with `v` 1,
  the key's id, its own name, the frame's tool, plugin hash and manifest
  hash, the SHA-256
  of the frame's `args` bytes as they arrived (the node hashes them without
  decoding them), a time within 120 s of its clock and a call id it has not
  seen in the last 5 minutes. It keeps each accepted receipt and its
  signature as one line of `receipts.jsonl`. Before a result leaves the node
  it refuses text that is not valid UTF-8 or that breaks the rule the
  gateway's `args-control` rule applies, with `sandbox`. The rule refuses every
  control character (C0, DEL and C1) other than tab, line feed and carriage
  return, the line and paragraph separators, and every character that draws
  nothing, read from Go's Unicode tables: the format characters (Cf, which
  hold the direction marks, overrides and isolates),
  Other_Default_Ignorable_Code_Point, reserved code points included (such
  as U+2065, U+FFF0 to U+FFF8 and the rest of plane 14), and the variation
  selectors. That covers every Default_Ignorable_Code_Point. The prepended
  concatenation marks, such as U+0600, pass, since each draws a sign over
  the digits after it. It also refuses a tag character outside an emoji tag sequence. A tag
  sequence passes when it is U+1F3F4, the tag letters of `gbeng`, `gbsct` or
  `gbwls`, then U+E007F: the three sequences in Unicode's recommended set,
  so a flag carries no hidden sentence. The joiners U+200C and U+200D pass
  singly, since Persian spelling and emoji sequences use them; a joiner
  directly after a joiner is refused. A variation selector, U+FE00 to
  U+FE0F, passes only directly after a character that draws something (a
  letter, a digit, a punctuation mark or a symbol), so ❤️ and 👨‍❤️‍👨 pass.
  A run of selectors, a selector after a joiner, and joiners alternating
  with selectors are refused, so at most two invisible characters, a
  selector and a joiner, follow each visible one. The gateway applies the same rule
  to each result it receives and fails the call when the text breaks it, so the rule holds through a node
  version skew (`plugin.TextScan`).
- **What a receipt proves.** Whoever holds the public key can check that this
  gateway sent this node a call to this tool, built from the module with
  this hash under the manifest with this hash, as the call with this id, at
  this time, with arguments that hash to this value. It holds no argument
  text. It proves nothing about what the node did with the call.
- **The key.** The gateway's Ed25519 seed sits in one file beside the
  database, named `receipt-ed25519.key` unless `--receipt-key` names another
  path. The file holds the 32-byte seed in base64 and a newline, with
  mode 0600. The gateway makes it at its first start and refuses to start on a
  file that group or others can read. `GET /api/gateway-key` answers
  `{"alg":"ed25519","key_id":...,"public_key":...}`.
- **Rotation.** A node pins the key from its first `welcome`, and a
  `welcome` with another key is fatal: the node runs no call. Replacing the
  file and restarting the gateway rotates the key, and every node stops until
  its operator re-runs `ct-exec enroll`, which clears the pin. The next
  `welcome` then pins the new key.

## Consequences

- The gateway holds its first long-lived private key. A copy of the file
  signs receipts as this gateway, so it stays out of the repository, the
  database and the deploy job's database copies.
- The deploy job's backups copy `ct.db` alone, so the key needs its own place
  in the host's backups. A lost key means a new one, and receipts signed
  before then verify only under the old public key.
- A plugin sees its arguments in compact form, with `<`, `>` and `&`
  escaped. The JSON means the same.
- A node token is one more secret format for gitleaks to catch.
- A re-approved manifest takes a node out of the hosting list until its
  operator installs the new file byte for byte. A reformatted copy of the
  same manifest counts as another manifest.
- A key rotation stops every node until each operator enrols it again, so a
  rotation is planned with the node operators.

## Options turned down

- **The key in the settings table.** Every copy of the database, the deploy
  job's backups among them, would then hold a private key.
- **A key per node.** A third party would then need the key for each node,
  and a receipt would stop tying the call to one published gateway key.
- **The module hash alone.** A node with an older manifest would then run
  the approved module under hosts, limits or path prefixes the steward had
  since removed.
- **A canonical form for the manifest hash** (parsed and re-encoded, or
  whitespace removed). Gateway and node would then need the same encoder in
  the same version, and an operator could not check the value with
  `shasum`.
- **Reusing the agent's frames.** They carry a machine card and streamed
  bodies, which a node has no use for, and a tool call needs the receipt and
  the result codes they lack.
