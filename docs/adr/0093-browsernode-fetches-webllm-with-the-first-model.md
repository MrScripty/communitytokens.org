# 0093. BrowserNode.exe fetches WebLLM with the first model

## Status

Proposed.

## Context

BrowserNode.exe runs a model in a browser tab, for most models through the vendored WebLLM library,
`web/vendor/web-llm.js`. It is 6.8 MB, or 2.3 MB packed. `browser-node.js` imported it, so the browser
fetched all of it for everybody who opened the page, and Load model did nothing until it had arrived.
The two other engines, the browser's own model and the one for the CPU, have no use for it.

The page moves into the frame (ADR 0082), whose tests allow 1.5 MB before anybody scrolls on a laptop
and 700 KB on a phone. `TestNoHTMLSinks` refuses `import()` in our scripts.

## Decision

- **The library comes with the first model for the GPU.** `browser-node.js` adds
  `/browser-node-engine.js` to the page when somebody presses Load model. That module of three lines
  imports the library and hands it on. `showcase.js` fetches the form for makers in the same way.
- **The page says what it has.** The check of the kernel reads "Verified (WASM ready)", and
  "Verified (WASM + WebLLM ready)" once the library is there.
- **The wait shows the engine's own figures.** What loads, how much of it and for how long stand in
  place of the list of models. The figures are WebLLM's reports, or the bytes that the page counts for
  the CPU's model, and a figure that nobody gives is a dash. One line afterwards says how long the load took.
- **Each model says what its first load downloads,** beside the memory it takes and before the press,
  since a phone's plan pays for it. The figures are sums of bytes, asked for on 28 December 2026 at the
  addresses that the page uses: the parts in the model's `tensor-cache.json`, its tokenizer, its program and
  our packed library. `web/browser_node_test.go` has them, and the test holds the page to them. The browser's
  built-in model has no such figure, since the browser gives none.
- **Without WebGPU the page chooses the model for the CPU,** so the first press works there too. It
  leaves a choice that somebody has made alone.
- **A check of the browser has eight seconds.** A browser may take long to answer for its GPU or for
  its own model, or never do it. The page then says "The browser has not answered yet" and chooses the
  model for the CPU, so a press never waits longer. An answer that comes later still counts.
- **What it does for a visitor comes first.** The page opens with one plain sentence and the button.
  What the browser can do, in its own exact words, stands below the three steps.

## Consequences

- The page answers a press as soon as its own script has run.
- The first load of a model takes longer by the time the library needs. The wait names it.
- When the library does not arrive, the page asks for a reload: a browser may keep a module that
  failed for as long as the page is open.

## Options turned down

- **`import()` in `browser-node.js`.** It would take an exception in the check that keeps code from
  being loaded unseen.
- **Fetching the library as soon as the page is idle.** A visitor on a phone would pay for it without
  asking for a model.
