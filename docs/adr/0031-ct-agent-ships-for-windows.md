# 0031. ct-agent ships for Windows

## Status

Proposed

## Context

`ct-agent` ships for macOS and Linux, on arm64 and amd64 (ADR 0002, `scripts/build.sh`). Many home computers with a GPU run Windows, and their owners can share a model only from a second system. The Go code cross-compiles for Windows already, but a Windows build would serve badly:

- The run lock takes no lock (`internal/agent/lock_other.go`), so two runs on one box token knock each other offline.
- `hw.Detect` refuses Windows, so `enroll` and `run` stop at "reading this computer's hardware".
- `--token-fd` and `--engine-key-fd` refuse to run (ADR 0021, ADR 0022), since a Windows handle is no descriptor number.
- Windows has no SIGTERM. A supervisor has no documented way to stop a run so it drains.
- Mode 0600 on `config.json` grants nothing on Windows: the file takes the access list of its folder.
- The prompts open `/dev/tty`, which Windows lacks.
- `install.sh` is a POSIX shell script.

The gateway, the Execution Node (`ct-exec`) and the tests that need a Unix host stay as they are. `GOOS=windows go vet ./...` fails on main in `internal/execnode` (`syscall.Flock`) and `test/browser` (`syscall.Kill`); neither is in ct-agent's import graph, so the Windows gates check ct-agent and the packages it imports.

## Decision

- `scripts/build.sh` builds `ct-agent-windows-amd64.exe` and `ct-agent-windows-arm64.exe`, listed in `SHA256SUMS`, and `deploy/deploy.sh` and `deploy/remote.sh` serve them from `/dl/` with the other agents. The other binaries stay on macOS and Linux.
- The run lock on Windows is `LockFileEx`, exclusive and failing at once, on one byte far past the `PID BOX` line, since a Windows lock also stops other handles reading the bytes it covers. A second run reads the line and behaves as on macOS and Linux.
- `hw.Detect` on Windows reads the processor's name from the registry, memory from `GlobalMemoryStatusEx`, the version from `RtlGetVersion` and NVIDIA GPUs from `nvidia-smi`.
- `--token-fd N` and `--engine-key-fd N` keep their names and shape. On Windows `N` is the decimal value of an inherited handle, such as the read end of a pipe. The agent checks the handle is open, reads the first line through the same `secret` reader, and closes it. The standard output and error handles are refused with exit 2, as descriptors 1 and 2 are elsewhere. This replaces the "macOS and Linux only" clauses of ADR 0021 and ADR 0022.
- The stop path stays one path. Go delivers Ctrl-C and Ctrl-Break as `os.Interrupt`, and closing the console, logging off and shutting down as `SIGTERM`, which `cmd/ct-agent/main.go` already turns into a cancelled context. A supervisor starts the agent with `CREATE_NEW_PROCESS_GROUP` and sends `CTRL_BREAK_EVENT` to that group.
- `internal/privfile` gives a file it writes on Windows a protected access list with one entry, full access for the user who writes it. It may import `golang.org/x/sys/windows` for this, and `.golangci.yml` allows that one package.
- The prompts open `CONIN$` on Windows.
- `install.sh` stays for macOS and Linux, and under Git Bash, MSYS2 or Cygwin it points to the README. The README gives PowerShell steps that download the agent and `SHA256SUMS`, refuse a mismatched checksum, enroll and run.
- `./check.sh types` builds ct-agent for windows/amd64 and windows/arm64 and vets it and the packages of this module it imports. `./check.sh lint` lints those packages for windows/amd64.

## Consequences

- A Windows producer can share from the computer with the GPU, and a desktop model manager on Windows can supervise `ct-agent` as on macOS and Linux.
- The gates check that the Windows build compiles, vets and lints. They run no test on Windows: CI has no Windows runner, and the Windows test files (`*_windows_test.go`, `stop_test.go`, `lock_test.go`) run only where a maintainer runs them on Windows.
- `privfile.Read` refuses every file on Windows, where every writable file reports mode 0666. Its callers, the gateway and `ct-exec`, do not ship for Windows.
- The `config.json` folder keeps the access list it inherits from the user's profile, which grants the user, SYSTEM and administrators access.
- The PowerShell steps are documentation. A change to `/dl/` names or `SHA256SUMS` format has to change them by hand.

## Options turned down

- **A PowerShell installer, `install.ps1`, served beside `install.sh`.** It needs a PowerShell test harness in the gates, and the README steps are short. A later change can add one with its tests.
- **A Windows Service.** It needs administrator rights to install, and a service runs with no console, so a supervisor could not send Ctrl-Break.
- **Named pipes for the secrets, with a `--token-pipe NAME` flag.** A second flag shape means a second code path; an inherited handle keeps one flag and one reader.
- **Windows builds of the gateway and `ct-exec` in the same change.** The gateway runs on the server alone. `ct-exec` takes its own `flock` and reads its files through `privfile.Read`, so it needs its own port, which a later change can make.
