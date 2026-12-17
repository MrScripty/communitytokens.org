# 0024. A supervisor may hand ct-agent the engine's key through a descriptor

## Status

Proposed

## Context

`ct-agent` forwards calls to an engine bound on loopback (`docs/architecture/3-components-agent.md`). Ollama, LM Studio, vLLM and llama-server accept those calls with no key by default, so the agent sends none.

A desktop model manager that starts `ct-agent` as a child process (ADR 0021) may protect its loopback gateway with a key, because other programs of the same user can reach loopback too. Pumas Library asked for this: it makes a fresh key for each launch of the agent and wants the agent to present it on every engine call. vLLM's `--api-key` and llama-server's `--api-key` already expect the same `Authorization: Bearer` header.

The key must not leave the computer, must not reach any engine other than the one it is for, and must not land in a file or a log.

## Decision

- `ct-agent enroll`, `configure` and `run` take `--engine-key-fd N`. The agent reads the key from the first line of inherited descriptor `N`, without its line ending, and then closes the descriptor. An empty first line, or one with anything but visible ASCII (no spaces, no control characters), exits 1, and no message repeats what was read. Descriptors 1 and 2 exit 2.
- The agent sends the key as `Authorization: Bearer <key>` on every request to the engine: detection's probes, the model reads, the start check of Ollama's native chat and every relayed call. It sends it on no request to the gateway.
- The key lives in the agent's memory for that one process. The agent writes it to no file, `config.json` included, and prints or logs it nowhere.
- `enroll` and `configure` refuse a key without `--engine`. Without it they probe the usual ports of Ollama, LM Studio, vLLM and llama-server, and the key would go to engines nobody named.
- `status` takes no key and probes without one. It reports a key-protected engine as not answering, since such an engine refuses a caller without the key.
- `--engine-key-fd` works on macOS and Linux, where `ct-agent` ships. A build for another system refuses it with exit 1.

## Consequences

- A supervisor can protect its loopback gateway with a key per launch and still share through `ct-agent`.
- The key crosses one pipe at each start; as with ADR 0021, another process of the same user can read neither the pipe nor the agent's memory without the rights to trace it.
- A producer who runs `ct-agent run` by hand against a key-protected engine gets the engine's 401 on detection, and the start line says the engine is not answering.

## Options turned down

- **The key in an environment variable or an argument.** Other processes of the same user can read both (ADR 0021).
- **The key saved in `config.json`.** A supervisor that makes a fresh key for each launch has nothing to save, and a saved key is a plain-text secret.
- **A key on every detection probe.** Detection without `--engine` scans ports of engines the producer did not name; the key is for one engine.
