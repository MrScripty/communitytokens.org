# Live test log

Releases ad58334 and 81f05ce on https://communitytokens.org, tested on 11 December 2026 from Sev's laptop (MacBook Pro, Apple M4 Pro, 48 GB, macOS 15.7.4, Ollama 0.40.21) for the demo on Wednesday 16 December. Every run used the live gateway, a live agent on this laptop and a live model. Test boxes start with `test-`, so the cards, the totals and the dashboard's console leave them out. Each run released its box name and disabled the keys it made. Times are Vancouver time.

## End to end: `test/e2e/e2e.sh`

Box `test-e2e`, model `qwen2.5:0.5b`, the agent downloaded from the site and checked against its SHA256SUMS, Confirm through the API with the browser secret. Four runs.

| Step | Run 3 (04:20) | Run 4 (05:23) |
|---|---|---|
| `ct-agent enroll` started to confirmation code printed | 0.57 s | 0.69 s |
| Confirm to box token collected | 1.23 s | 1.24 s |
| `ct-agent run` started to card online | 1.05 s | 1.10 s |
| `ct-agent enroll` started to card online | 3.72 s | 3.95 s |
| First streamed token, curl on this laptop | 0.37 s | 1.19 s |
| First streamed token, the gateway's ledger | 0.10 s | 0.92 s |
| Ctrl-C to card offline | 0.37 s | 0.37 s |

- Run 1 (04:19) failed at its own ledger check, which expected a time to first token on the non-streamed call. The gateway stores none for a call without a stream, so the check now expects it on the streamed row only. The cleanup ran: agent stopped, name released, both keys disabled, temporary folder removed.
- Run 2 (04:20) failed at the timing summary, which read a ledger file the script had already replaced. Fixed in the script.
- Runs 3 and 4 ended `E2E PASS`. Run 4's slower first token is a cold load: the walk had loaded qwen4:35b-a3b into Ollama two minutes before.
- The first call to a box name that has never had a certificate waited 4.94 s for it (run 1); later calls answered `/v1/models` in 0.3 s.

## Onboarding walk: `test/browser/live_test.go`

Run with `cd test/browser && CT_LIVE=1 go test -v -count=1 -run TestLiveWalk -timeout 20m ./...`, then `python3 ../e2e/walk_gif.py ../../dist/walk`. Two fresh headless Chrome profiles: a producer at 1440x900 and a consumer at 390x844. Box `test-walk-1`. Screenshots, the terminal output and `walk.gif` are in `dist/walk/` (not in git); every secret in them is cut to its first characters.

The first walk (04:26) completed the producer half and stopped at the phone's key: "key limit reached: 5 keys an hour from one address" (friction 3). The second walk (05:21) passed in 88 s.

| Step | Result |
|---|---|
| Producer: invite (made over SSH), box name, title, city, Get the command, Copy | command copied from the clipboard, identical to the page's |
| The copied command run with an empty `HOME` | agent downloaded, checked and installed; confirmation code printed 2.34 s after the command started |
| The page shows the computer | 4.08 s |
| Confirmation code typed, Confirm | live panel at 4.30 s; owner key masked, saved with Copy |
| Card online | 5.20 s after the command started, 0.91 s after Confirm |
| Phone: notice ticked, key issued, Open the messenger | the site's messenger: "No box online yet.", key held in memory |
| The box's own messenger, `https://test-walk-1.communitytokens.org/#k=<key>` | "Connected to Community Compute"; the key left the address |
| One message, "Write two lines about sharing a laptop." | first token in 11.35 s (qwen4:35b-a3b cold), answered in 11.9 s, 56 prompt and 21 completion tokens |
| Agent frozen with SIGSTOP, as a sleeping laptop | card offline after 45.3 s; the messenger showed "test-walk-1 is offline" |
| Agent thawed | the agent saw the closed connection and reconnected; card online after 1.4 s |
| Phone dashboard with the key | loads; the console shows "Waiting for the first event." because the walk's calls went to a test box |
| Ctrl-C on the agent | card offline after 0.16 s |
| Page problems | none: no console errors, error answers, failed requests or CSP violations; every request went to communitytokens.org or test-walk-1.communitytokens.org |

## Rerun on release 81f05ce

Release 81f05ce (the fixes for frictions 1 and 2) was deployed at 05:44. The site's `ct-agent-darwin-arm64` hash begins 2565b43b6fd0a77b, and the agent reports `ct-agent 0.1.0 (81f05ce)`. Each check ran once, from 06:24, after the hour's key count from this address had returned to zero.

**The copied command, by hand in a terminal** (box `test-pty-1`; the command from the start call run under a pseudo-terminal with an empty `HOME`). The agent listed the three models, asked "Share which model? [1]" 2.27 s after the command started and was still waiting a second later. Typing 3 shared qwen2.5:0.5b:

```
  3. qwen2.5:0.5b: 494.03M, Q4_K_M, context 32768 (model maximum)
Share which model? [1] 3
Sharing qwen2.5:0.5b.
```

The confirmation code printed at 3.81 s, Confirm (API) at 4.38 s and the card was online with qwen2.5:0.5b at 6.93 s. Ctrl-C on the terminal set the card offline after 0.28 s. Name released, owner key disabled.

**End to end** ended `E2E PASS`:

| Step | Rerun (06:25) |
|---|---|
| `ct-agent enroll` started to confirmation code printed | 0.59 s |
| Confirm to box token collected | 1.20 s |
| `ct-agent run` started to card online | 1.13 s |
| `ct-agent enroll` started to card online | 3.91 s |
| First streamed token, curl on this laptop | 0.98 s |
| First streamed token, the gateway's ledger | 0.67 s |
| Ctrl-C to card offline | 0.42 s |

**Walk** passed in 83 s. The copied command ran in a session with no terminal, and the agent printed "Share which model? [1] 1 (no terminal to ask)" and "Sharing qwen4:35b-a3b.", the model its engine lists first. The page's machine summary read "qwen4:35b-a3b (56.8B, nvfp4, context 1,048,576, model maximum)", one pair of parentheses; the site's `app.js` and `dashboard.js` serve the new wording (the dashboard leaves test boxes off its cards, and the messenger shows no context). Command to card online 5.43 s (0.93 s after Confirm); qwen4:35b-a3b's first token from cold 11.18 s; frozen agent offline after 45.1 s and back 1.45 s after it thawed; Ctrl-C to offline 0.18 s. The page showed none of the problems the walk checks for.

## Frictions

### Fixed and deployed in 81f05ce

1. **The model question was never asked under install.sh.** install.sh runs `ct-agent enroll` with standard input from `/dev/null`, so the agent would read the producer's answer from the terminal. The agent took any character device on standard input for a terminal, and `/dev/null` is one, so it read an empty answer and shared model 1 without waiting. On this laptop model 1 is qwen4:35b-a3b, so the walk shared it. Fixed in `cmd/ct-agent/main.go`: the agent opens the terminal first and never reads `/dev/null` as one. `TestPromptInput` covers it. Checked through a pseudo-terminal with standard input from `/dev/null` and "3" typed after the question: the agent of release ad58334 shared qwen4:35b-a3b, the fixed build shared qwen2.5:0.5b. The rerun above checked the deployed agent the same way, live. With the fix, the live walk runs the copied command in a session of its own: in the test's session the agent's read of the terminal would stop it with SIGTTIN when a terminal runs the test.
2. **Doubled parentheses around the context label.** The landing page's machine summary and the dashboard's cards wrapped the label inside the model's own parentheses: "qwen4:35b-a3b (56.8B, nvfp4, context 1,048,576 (model maximum))". Both now read "qwen4:35b-a3b (56.8B, nvfp4, context 1,048,576, model maximum)" and "(..., context 32,768, served)". The browser suite pins both strings, and the rerun's walk saw the new form on the live page.

### Listed for the controller

3. **A released box's owner key counts toward the key limit.** An owner key carries the address of the Confirm that made it. The limit counts every key from an address that has no box and was made in the last hour, disabled keys included (`InsertKeyLimited` in `internal/store/store.go`), and `release-name` clears the owner key's box, so the key counts from then on. After three e2e runs the walk's phone was refused a key. The e2e and rehearsal cleanups disable their keys, and those keys still count until their hour is up. On Wednesday the room shares one address: raise the limit with `deploy/admin.sh key-rate N` before the doors open, and count every key a test or rehearsal made from that address in the last hour, its released owner key included. Disabling a key leaves it in the count; a fix would keep released owner keys out of the count, or count only enabled keys.
4. **Test boxes are invisible where the walk looked for them.** The site's messenger lists no test box, the key panel's examples fall back to BOX and MODEL, the "Your card is on the dashboard" link opens a dashboard without the card, and the dashboard's console leaves out test calls. The walk used the box's own messenger instead. The console line for a call needs a public box: Sev's enrollment of sevslaptop, held for him, covers it.
5. **The enrollment summary shows the model's maximum context.** The terminal lists qwen4:35b-a3b with "context 1048576 (model maximum)" and the page with "context 1,048,576, model maximum"; the card after the first hello shows 32,768 served. Known from Task 8b. (The doubled parenthesis that went with it on the page is fixed: item 2 above.)
6. **Two lines tell the producer how to serve again.** The agent prints "Serve it with: ct-agent run", which is not on the PATH, and install.sh follows with "To serve again later, run: ~/.communitytokens/bin/ct-agent run". Known from Task 7.
7. **A non-streamed call has no time to first token in the ledger.** The gateway measures it from the first streamed token, so the OpenAI SDK's non-streamed call has `null` there and the streamed call has a figure.
8. **A sleeping laptop stays online for 45 s.** The card showed the frozen agent's box online until the gateway's 45 s heartbeat limit closed the connection; a call sent in that window goes to a box that cannot answer (not tested). The agent reconnects by itself 1.4 s after it wakes.
9. **First calls are slow.** A box name's first call waits about 5 s for its certificate, and qwen4:35b-a3b's first token took 11.35 s from cold. Call sevslaptop once before going on stage.
