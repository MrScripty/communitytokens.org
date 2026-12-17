# 0021. A supervisor may hold the box token and hand it to ct-agent through a pipe

## Status

Proposed

## Context

`ct-agent enroll` saves the box token in `~/.communitytokens/config.json` with mode 0600, and `ct-agent run` reads it from there (`docs/architecture/3-components-agent.md`, "The configuration file"). That suits a producer who types the install command in a terminal.

A desktop model manager can also start `ct-agent` as a child process and share the models it already serves. Pumas Library, a local model manager with an OpenAI-compatible gateway on loopback, asked for this. Such a program keeps its own secrets in the operating system's keyring and wants the box token there with them, out of a plain-text file. It needs four things from the agent: a way to receive the token at enrollment without the agent saving it, a way to pass it to each `run`, a clear failure when it is missing, and a `status` that says where the token lives.

ADR 0005 sets the token's format, `ctt_` and 52 base32 characters, and makes the token the proof of possession when a computer enrolls a taken name again.

## Decision

- `ct-agent enroll CODE --no-save-token` saves `config.json` without the `token` key and with `token_from_supervisor: true`. It prints the token once on standard output, on its own line, as `ct-box-token: <token>` (`agent.TokenLinePrefix`). The other lines of enroll's output stay as they are, so a supervisor reads the one line with that prefix.
- `ct-agent run --token-stdin` reads the token from the first line of standard input, trimmed. `ct-agent run --token-fd N` reads it from the first line of inherited descriptor `N` and then closes the descriptor. The two flags exclude each other. A first line that is empty, or that lacks the `ct` box token shape (`ctt_` and then letters and digits), stops the command with exit 1, and no message repeats what was read. Descriptors 1 and 2 are refused with exit 2.
- A token from either flag takes the place of any token in `config.json` for that run. The agent keeps it in memory: it writes it to no file, prints it nowhere, and leaves `config.json` unchanged.
- `enroll` takes the same two flags. The token goes to the gateway as `box_token`, the proof of possession of ADR 0005, so a supervisor can enroll its box again with no token on disk.
- `run` with no token in `config.json` and neither flag stops before it reaches the engine or the gateway. Its message names `--token-stdin` and `--token-fd N`, and names `--no-save-token` when `token_from_supervisor` is set.
- When the gateway refuses a token from the supervisor, `run` exits 1 and says to enroll again and restart it with the new token. It reads no token from the file in its place, since the supervisor chose the token this run serves with.
- `status` prints one of `Box token: saved in the configuration`, `Box token: supplied by the supervisor to ct-agent run (--token-stdin or --token-fd); not saved`, or `Box token: missing; enroll again or supply it with --token-stdin or --token-fd`.
- `--token-fd` works on macOS and Linux, where `ct-agent` ships. A build for another system refuses it with exit 1 and names `--token-stdin`, which works everywhere.

## Consequences

- A supervisor can keep the box token in the operating system's keyring. The token then lives in the supervisor's store and in `run`'s memory.
- The token crosses one pipe at each start. Another process of the same user can read neither that pipe nor the agent's memory without the rights to trace it.
- `enroll --no-save-token` writes the token to standard output once. A supervisor that logs its child's output whole would write it to that log, so the supervisor reads the line and keeps it out of its own logs.
- A box enrolled with `--no-save-token` needs its supervisor to serve: running `ct-agent run` by hand fails until the token is supplied.
- `config.json` gains one key, `token_from_supervisor`, left out when false. An older agent ignores it and finds no token, and its own message says to enroll again.

## Options turned down

- **The token in an environment variable.** Every process of the same user can read another's environment through `/proc/<pid>/environ` on Linux or `ps eww` on macOS, and child processes inherit it.
- **The token as a command-line argument.** Any user on the computer can read another process's arguments with `ps`.
- **The agent writing to the keyring itself.** Each operating system has its own keyring interface, and the supervisor already holds one; the agent would take a new dependency on each platform.
- **A JSON enrollment answer.** A structured answer on standard output is a larger change to every command's output. The single prefixed line serves a supervisor now, and a later JSON mode can carry the token as a field.
