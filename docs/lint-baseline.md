# Lint baseline

Findings that existed when the lint gate landed on 2026-12-10 (build/gates at 73710a9, golangci-lint 2.15.0 with the pre-demo set in `.golangci.yml`, shellcheck 0.11.0 with `--enable=all --severity=style`). Task G7 fixes them and removes this file and the comparison.

`./check.sh lint` keys each finding by linter, file and message, leaving out line and column because those move with every edit above them. Each key must occur exactly as often as the block at the end lists it. A key found more often is a new finding, and the stage prints it with its line. A key found less often is a fix, and the stage prints the count its line must drop to: a count left above the findings would let the next finding with that key through. New code is held to the full pre-demo set today.

The list only shrinks: a change that fixes a finding lowers its count, or deletes its line at zero, in the same change. Adding a line to let new code through is a gate change.

Its hole: a fix and a new finding with the same linter, file and message in one change cancel out. That needs the same mistake in the same file within one change, and G7 closes it.

## Counts per linter

golangci-lint runs once with GOOS=darwin and once with GOOS=linux; a finding both report counts once. 98 golangci-lint findings and 56 shellcheck findings, 154 in all.

| Linter | Findings |
|---|---:|
| errcheck | 39 |
| noctx | 21 |
| contextcheck | 11 |
| gosec | 9 |
| bodyclose | 8 |
| errorlint | 4 |
| forbidigo | 3 |
| depguard | 2 |
| staticcheck | 1 |
| shellcheck SC2250 | 51 |
| shellcheck SC2292 | 3 |
| shellcheck SC2310 | 2 |
| **Total** | **154** |

## Counts per file

| File | Linter | Findings |
|---|---|---:|
| `deploy/aws/create-infra.sh` | shellcheck SC2250 | 51 |
| `deploy/aws/create-infra.sh` | shellcheck SC2292 | 3 |
| `deploy/aws/create-infra.sh` | shellcheck SC2310 | 2 |
| `internal/engine/engine.go` | errcheck | 1 |
| `internal/engine/engine.go` | errorlint | 1 |
| `internal/engine/engine_test.go` | errcheck | 7 |
| `internal/engine/engine_test.go` | gosec | 1 |
| `internal/engine/engine_test.go` | noctx | 1 |
| `internal/gateway/hub.go` | contextcheck | 10 |
| `internal/gateway/hub.go` | depguard | 1 |
| `internal/gateway/hub.go` | errcheck | 9 |
| `internal/gateway/hub_test.go` | bodyclose | 6 |
| `internal/gateway/hub_test.go` | errcheck | 6 |
| `internal/gateway/hub_test.go` | forbidigo | 3 |
| `internal/gateway/hub_test.go` | gosec | 2 |
| `internal/gateway/proxy.go` | contextcheck | 1 |
| `internal/gateway/proxy.go` | depguard | 1 |
| `internal/gateway/proxy.go` | errcheck | 3 |
| `internal/gateway/proxy.go` | errorlint | 1 |
| `internal/gateway/proxy.go` | gosec | 3 |
| `internal/gateway/proxy.go` | staticcheck | 1 |
| `internal/gateway/proxy_test.go` | bodyclose | 1 |
| `internal/gateway/proxy_test.go` | errcheck | 5 |
| `internal/gateway/proxy_test.go` | noctx | 5 |
| `internal/hw/hw_darwin.go` | gosec | 1 |
| `internal/hw/hw_linux.go` | gosec | 1 |
| `internal/hw/hw_test.go` | gosec | 1 |
| `internal/proto/frame_test.go` | bodyclose | 1 |
| `internal/proto/frame_test.go` | errcheck | 2 |
| `internal/store/store.go` | errcheck | 3 |
| `internal/store/store.go` | noctx | 14 |
| `internal/store/store_test.go` | errcheck | 3 |
| `internal/store/store_test.go` | errorlint | 2 |
| `internal/store/store_test.go` | noctx | 1 |

## Baseline

One line per key: `<count> <linter> <path>: <message>`. check.sh reads the lines between the markers.

<!-- lint-baseline:begin -->
```text
6 bodyclose internal/gateway/hub_test.go: response body must be closed
1 bodyclose internal/gateway/proxy_test.go: response body must be closed
1 bodyclose internal/proto/frame_test.go: response body must be closed
4 contextcheck internal/gateway/hub.go: Function `Close->Close$1->send` should pass the context parameter
1 contextcheck internal/gateway/hub.go: Function `ServeAgent$2->heartbeat->send` should pass the context parameter
1 contextcheck internal/gateway/hub.go: Function `read$1->send` should pass the context parameter
2 contextcheck internal/gateway/hub.go: Function `send` should pass the context parameter
2 contextcheck internal/gateway/hub.go: Non-inherited new context, use function like `context.WithXXX` or `r.Context` instead
1 contextcheck internal/gateway/proxy.go: Function `Close->Close$1->send` should pass the context parameter
1 depguard internal/gateway/hub.go: import 'database/sql' is not allowed from list 'store': queries live in internal/store
1 depguard internal/gateway/proxy.go: import 'database/sql' is not allowed from list 'store': queries live in internal/store
1 errcheck internal/engine/engine.go: Error return value of `resp.Body.Close` is not checked
1 errcheck internal/engine/engine_test.go: Error return value of `(*encoding/json.Decoder).Decode` is not checked
1 errcheck internal/engine/engine_test.go: Error return value of `l.Close` is not checked
5 errcheck internal/engine/engine_test.go: Error return value of `w.Write` is not checked
4 errcheck internal/gateway/hub.go: Error return value of `ac.ws.CloseNow` is not checked
1 errcheck internal/gateway/hub.go: Error return value of `h.send` is not checked
1 errcheck internal/gateway/hub.go: Error return value of `old.ws.CloseNow` is not checked
1 errcheck internal/gateway/hub.go: Error return value of `s.h.send` is not checked
1 errcheck internal/gateway/hub.go: Error return value of `ws.CloseNow` is not checked
1 errcheck internal/gateway/hub.go: Error return value of `ws.Close` is not checked
1 errcheck internal/gateway/hub_test.go: Error return value of `a.ws.CloseNow` is not checked
2 errcheck internal/gateway/hub_test.go: Error return value of `resp.Body.Close` is not checked
1 errcheck internal/gateway/hub_test.go: Error return value of `silent.CloseNow` is not checked
1 errcheck internal/gateway/hub_test.go: Error return value of `st.Close` is not checked
1 errcheck internal/gateway/hub_test.go: Error return value of `ws.CloseNow` is not checked
1 errcheck internal/gateway/proxy.go: Error return value of `json.Unmarshal` is not checked
2 errcheck internal/gateway/proxy.go: Error return value of `w.Write` is not checked
1 errcheck internal/gateway/proxy_test.go: Error return value is not checked
4 errcheck internal/gateway/proxy_test.go: Error return value of `resp.Body.Close` is not checked
1 errcheck internal/proto/frame_test.go: Error return value of `cc.CloseNow` is not checked
1 errcheck internal/proto/frame_test.go: Error return value of `sc.CloseNow` is not checked
1 errcheck internal/store/store.go: Error return value of `db.Close` is not checked
2 errcheck internal/store/store.go: Error return value of `rows.Close` is not checked
3 errcheck internal/store/store_test.go: Error return value of `s.Close` is not checked
1 errorlint internal/engine/engine.go: non-wrapping format verb for fmt.Errorf. Use `%w` to format errors
1 errorlint internal/gateway/proxy.go: comparing with == will fail on wrapped errors. Use errors.Is to check for a specific error
2 errorlint internal/store/store_test.go: comparing with != will fail on wrapped errors. Use errors.Is to check for a specific error
3 forbidigo internal/gateway/hub_test.go: use of `time.Sleep` forbidden because "wait on a timer with a context, or on state the test can observe"
1 gosec internal/engine/engine_test.go: G304: Potential file inclusion via variable
2 gosec internal/gateway/hub_test.go: G115: integer overflow conversion int -> rune
1 gosec internal/gateway/proxy.go: G705: XSS via taint analysis
2 gosec internal/gateway/proxy.go: G706: Log injection via taint analysis
1 gosec internal/hw/hw_darwin.go: G204: Subprocess launched with variable
1 gosec internal/hw/hw_linux.go: G204: Subprocess launched with variable
1 gosec internal/hw/hw_test.go: G304: Potential file inclusion via variable
1 noctx internal/engine/engine_test.go: net.Listen must not be called. use (*net.ListenConfig).Listen
5 noctx internal/gateway/proxy_test.go: net/http.NewRequest must not be called. use net/http.NewRequestWithContext
8 noctx internal/store/store.go: (*database/sql.DB).Exec must not be called. use (*database/sql.DB).ExecContext
2 noctx internal/store/store.go: (*database/sql.DB).Query must not be called. use (*database/sql.DB).QueryContext
4 noctx internal/store/store.go: (*database/sql.DB).QueryRow must not be called. use (*database/sql.DB).QueryRowContext
1 noctx internal/store/store_test.go: (*database/sql.DB).QueryRow must not be called. use (*database/sql.DB).QueryRowContext
3 shellcheck deploy/aws/create-infra.sh: note: Prefer [[ ]] over [ ] for tests in Bash/Ksh/Busybox. [SC2292]
51 shellcheck deploy/aws/create-infra.sh: note: Prefer putting braces around variable references even when not strictly required. [SC2250]
1 shellcheck deploy/aws/create-infra.sh: note: This function is invoked in a ! condition so set -e will be disabled. Invoke separately if failures should cause the script to exit. [SC2310]
1 shellcheck deploy/aws/create-infra.sh: note: This function is invoked in an 'if' condition so set -e will be disabled. Invoke separately if failures should cause the script to exit. [SC2310]
1 staticcheck internal/gateway/proxy.go: QF1001: could apply De Morgan's law
```
<!-- lint-baseline:end -->
