# Writing a plugin

A plugin is one tool that a vouched key can call through `/mcp`. It runs on an Execution Node ([exec-node.md](exec-node.md)) in a WebAssembly sandbox. This page covers the interface, the Go kit, the manifest and how a plugin joins. The decisions behind it are ADR 0018 and ADR 0022 in `docs/adr/`.

## The interface

A plugin is a WASI preview 1 command module.

- The call's arguments arrive as JSON on standard input.
- The result is UTF-8 text on standard output, at most `limits.max_result_bytes`.
- Exit code 0 is a result. Exit code 1 is a tool error, and the text on standard output is its message. Any other end is a failure of the call: another exit code, a trap, the memory limit, output past its limit, text that is not valid UTF-8, or text that holds a refused character.
- The refused characters are the ones ADR 0021 lists under the node's checks: control characters other than tab, line feed and carriage return, direction marks, separators, overrides, isolates, every character that draws nothing (Unicode's default-ignorable code points, reserved ones included), a run of joiners, and a tag character outside the flags of England, Scotland and Wales. The gateway refuses arguments with the same rule (`args-control`) and fails a call whose result breaks it. The node answers `sandbox` for such a result (`plugin.SafeText`, `internal/plugin/text.go`).
- Each call runs in a fresh instance. State from one call is gone by the next.
- The guest gets the wall clock, the monotonic clock, sleep and `crypto/rand`. It gets no arguments, environment, files or sockets, and its standard error is discarded.
- The one way out is the host function `fetch`, which performs one HTTP request for the guest and returns the response.

## plugkit

`internal/plugkit` is the guest side for Go. It holds the standard library alone.

```go
package main

import (
	"encoding/json"

	"github.com/past5/communitytokens.org/internal/plugkit"
)

func handle(raw json.RawMessage) (string, error) {
	var a struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", err
	}
	resp, err := plugkit.Fetch(plugkit.Request{Method: "GET", URL: "https://api.example.org/v1/weather?q=" + a.City})
	if err != nil {
		return "", err
	}
	return string(resp.Body), nil
}

func main() { plugkit.Run(handle) }
```

- `plugkit.Run(handle)` reads the arguments from standard input, calls `handle`, writes the result and exits. A returned error prints its text and exits with code 1.
- `plugkit.Fetch(Request{Method, URL, Header, Body})` returns a `Response{Status, ContentType, Body}`. The host refuses a request outside the manifest's hosts, and `Fetch` then returns a `*plugkit.FetchError` whose `Code` names the reason, such as `not_allowed`.
- Outside the sandbox `Fetch` refuses every request, so a plugin's handler runs in an ordinary Go test.

## The manifest

A manifest is one JSON object. The parser refuses an unknown field and anything after the object.

```json
{
  "name": "weather_lookup",
  "description": "Current weather for a city.",
  "input_schema": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"], "additionalProperties": false},
  "sha256": "<hex SHA-256 of the .wasm file>",
  "hosts": [{"scheme": "https", "host": "api.example.org", "port": 443, "methods": ["GET"]}],
  "secrets": [],
  "limits": {"timeout_ms": 5000, "memory_mb": 64, "max_result_bytes": 4096, "max_requests": 4, "max_response_bytes": 65536}
}
```

| Field | Rule |
|---|---|
| `name` | The tool's name: `^[a-z][a-z0-9_]{2,47}$`, and not starting with `ct_`, which the seven directory tools use. |
| `description`, `input_schema` | What a client sees in the tool list. The schema is JSON Schema draft 2020-12, at most 16 384 bytes. The gateway checks every call's arguments against it, and refuses arguments over 16 384 bytes. |
| `sha256` | The SHA-256 of the module, in hex. The gateway sends only to nodes that announce this hash, and a node refuses a module that does not match. |
| `hosts` | At most 8 origins. Each names a `scheme`, `host`, `port` and the `methods` the plugin may use. Optional: `path_prefix`, and `secret` with `secret_header` for a value the node adds. A plugin with hosts runs only on nodes that the steward bound to it. |
| `secrets` | At most 8 names, `^[A-Z][A-Z0-9_]{1,47}$`. The operator supplies each value. The guest never sees it. |
| `limits` | The ceilings for one call, below. |

The manifest hash is the SHA-256 of the manifest file's bytes exactly as the steward approved them (`plugin.ManifestHash`, ADR 0021). Each node announces it for every plugin it runs, and the gateway sends a call only to a node whose module hash and manifest hash both match the approved ones. The node's `plugins/<name>.json` must be a byte-for-byte copy of the approved file: a reformatted copy has another hash. `shasum -a 256 <name>.json` prints the value. When the steward approves a new manifest for the same module, each node runs the plugin again once its operator installs the new file.

Allowed values for `limits`:

| Limit | Values |
|---|---|
| `timeout_ms` | 100 to 30 000 |
| `memory_mb` | 16 to 256 |
| `max_result_bytes` | 1 to 262 144 |
| `max_requests` | 1 to 16 requests per call with hosts, 0 without |
| `max_response_bytes` | 1 to 4 194 304 for one response with hosts, 0 without |

The fetch allows a request only when its method, scheme, host and port are in the manifest, every address the host resolves to is public, and the answer is text or JSON within the limits. It follows no redirect and refuses a response that echoes a secret. ADR 0022 holds the whole contract in its checked-fetch table: the optional `path_prefix` of a host, a body on POST alone and at most 65 536 bytes, the three request headers a guest may set, the content types a response may carry, and every error code a guest can see, with the step that sends it.

## Build

Build with the Go toolchain that `go.mod` names on its `toolchain` line, from a clean checkout:

```
GOTOOLCHAIN=go1.27.5 GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -trimpath -buildvcs=false -o weather_lookup.wasm ./path/to/plugin
shasum -a 256 weather_lookup.wasm
```

`-trimpath` keeps the build folder's path out of the module and `-buildvcs=false` keeps the version-control stamp out, so the steward's build in another folder gives the same bytes and the same hash. `scripts/build.sh` builds the binaries the same way, and `TestPluginBuildIsReproducible` (`internal/plugkit`) builds the test plugin in two folders and compares the bytes. Put the hash into the manifest's `sha256`. A minimal Go module is about 4 MiB.

A module from another language loads when it meets the same interface. `Load` refuses a module that uses reference types, so a toolchain that turns them on by default needs them turned off: ADR 0022 names the Rust flag.


## How a tool joins

A tool joins through a reviewed pull request that holds its source and its manifest. The review reads the source, the hosts and the limits. After the merge:

1. The steward builds the module from the merged source with the command above, checks that its hash equals the manifest's, and runs `ct-gateway admin approve-plugin manifest.json`.
2. For a plugin with hosts, the steward binds it to the nodes that may run it with `admin bind-plugin`.
3. Each operator puts `NAME.wasm` and a byte-for-byte copy of the approved `NAME.json` into the node's `plugins` folder and switches the plugin on with `ct-exec enable NAME`.

A new manifest with other hosts removes the plugin's bindings, so the steward binds again.
