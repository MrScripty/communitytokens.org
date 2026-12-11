# 0008. The coverage floor is set again from the tree with the demo code merged

## Status

Proposed

## Context

`scripts/coverage-floor` held 83.5: 85.5% measured on 2026-12-10 at 73710a9,
when build/gates held the gates and the code build/demo had at the time, less
2 points. Gates Task G7 merged build/demo into build/gates on 2026-12-11. The
merge brought the agent's native chat, the gateway's dashboard, activity and
messenger API, the landing page, the dashboard and the messenger, and their
tests. Total coverage of the merged tree, `go test -race -shuffle=on`, go1.27.5:

| Commit | macOS (darwin/arm64, in the sandbox) | Linux CI (ubuntu-24.04) |
|---|---:|---:|
| 67c5d74 / 73b7dce | 80.6% | 80.5% |
| 1576ab1 | 80.8% | 80.8% |

The G7 brief, from the gates plan: "measure the total on Linux CI and macOS
after the merge, and set scripts/coverage-floor to the lower of the two minus
2 points." The file itself says lowering it needs a record; ADR 0001 repeats
that.

## Decision

- The floor is 78.8: the lower of macOS and Linux CI at 1576ab1, 80.8%, less 2
  points.
- The rule stays: the floor rises as coverage grows, and lowering it needs a
  record.

## Consequences

- A change can lower total coverage by up to 2 points before the test stage
  fails, as before.
- The merged code's gaps stay. On Linux CI at 1576ab1 the lowest packages are
  cmd/ct-gateway (34.2%), internal/hw (53.6%) and internal/store (66.9%). The
  profile counts each package's statements by that package's own tests, so
  the integration and browser tests, which drive the gateway, agent and store
  from other packages, add nothing to those figures.
- Changed-line coverage, planned after the demo, is the check that holds new
  code to a standard while the total stays near this floor.

## Options turned down

- Keep 83.5 and write tests for about 3 points of the merged code before the
  freeze on Tuesday 15 December. Those days go to rehearsal fixes, and the
  brief sets the floor from the measurement.
- Measure with the browser tests on. They need Chrome and run in their own
  stage, outside the 60-second default run.
