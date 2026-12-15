# 0018. Tool plugins run in a WebAssembly sandbox with declared capabilities

## Status

Proposed

## Context

An Execution Node runs tools for many callers it does not know, and a tool may call an outside service such as a search API. #103 asks for a sandbox, scoped tools, allowlists and text-only results. The sandbox has to work on macOS, Linux and Windows home computers without root or containers.

## Decision

- **Runtime.** `ct-exec` runs each plugin as a WebAssembly module in wazero v1.12.0 (pure Go, no cgo). Every call gets a fresh instance with a memory cap and a deadline. A plugin starts with no files, network, environment or secrets.
- **Manifest.** Each plugin has a manifest reviewed in this repository: name, description, input schema, the file's SHA-256, the outbound hosts it may call (scheme, host, port, methods), the secrets it needs by name, and its limits.
- **Two switches.** The steward approves a manifest at the gateway. The operator enables the plugin on the node and supplies any API key. A plugin runs when both are on and the file's hash matches. The steward binds a plugin that has outbound hosts to named nodes.
- **Tool text comes from the manifest.** The gateway serves names, descriptions and schemas from approved manifests. A node's own text stays away from models.
- **One way out.** A plugin reaches the network through one host function. The host allows the manifest's hosts alone; refuses private, loopback, link-local and metadata addresses; dials the address it checked; follows no redirects; accepts text and JSON; and caps size, time and the number of requests. The host adds the API key, so the plugin and the caller hold no key.
- **Plugins are Go**, built with the standard toolchain (`GOOS=wasip1`). The repository ships the runtime and test plugins. Tools arrive later, each with its own review.
- **Outer layer.** `ct-exec` runs as its own user, under the operating system's confinement where one exists.

## Consequences

- One sandbox behaves the same on every platform.
- #103 says "OS/container sandbox". This record puts WebAssembly inside the node and treats OS confinement as the outer layer, so a runtime fault would land in the node's process.
- The deadline and a cap on concurrent calls bound CPU use.
- An existing MCP server has to be ported to the plugin interface before a node can host it.
- #173 says "block non-GET mutations". Here a method other than GET needs the approved manifest to name it, since several search APIs take POST.

## Options turned down

- **Subprocess MCP servers under each operating system's sandbox.** Three implementations, servers that keep state between callers, and tool text from third-party code.
- **Tools compiled into the node.** A tool and the node share one process with nothing between them, and a new tool needs a new release.
- **The Extism SDK.** Its last release is from March 2025, and its fetch matches the host name alone and follows redirects unchecked.
- **A runtime that needs cgo.** It breaks the reproducible CGO-off build.
