# 0042. A shared model may carry its own engine and capabilities on the card

## Status

Proposed

## Context

`ct-agent` takes one engine address (`--engine`), and a box's card (`proto.Card`) has one `Engine` and one box-level `Capabilities` list, which `engine.ProbeCapabilities` reads from that address. That fits Ollama, LM Studio, vLLM, llama-server and Strata: one runtime serves every model there.

A producer who runs more than one engine, Ollama for chat and an image or speech server beside it, can share them all from one box only by putting one OpenAI-compatible router in front of them (llama-swap, LiteLLM's proxy, LocalAI) and giving `ct-agent` the router's address. The card then names one engine for every model and offers the union of every model's endpoints. The unified router (ADR 0016) can send an images call to a chat model, it fails on the engine, and the box page cannot say which runtime serves which model.

Such a router knows what serves each model and can say so in its `/v1/models` entries.

## Decision

- **Per-model fields, read from any OpenAI-shaped server.** From each `/v1/models` entry, detection reads:
  - `engine`: `{"name": ..., "version": ...}`. A value of another shape, an empty name, or a name past 64 bytes leaves the engine out; a version past 64 bytes is left out.
  - `capabilities`: a list of the existing capability names (`chat`, `images`, `speech`, `transcriptions`, `videos`). Unknown names are dropped and the rest keep their canonical order (`proto.NormalizeCapabilities`). A value that is no list of strings is ignored.
- **Wire format.** `proto.Model` gains two optional keys, both `omitempty`: `engine` (`proto.ModelEngine`, `{"name", "version"}`, the version itself `omitempty`) and `capabilities`. A model without them encodes as before. An older gateway ignores both keys, and an older agent sends neither.
- **Absent means the box's.** A model with no `capabilities` takes the card's `Capabilities`; a model with no `engine` is served by the card's `Engine`. A list the engine sent empty counts as absent.
- **The producer's allowlist applies to each model (ADR 0012).** `ct-agent` intersects each model's capabilities with `--allow-endpoints` before it puts them on the card, as it does the box's. A model whose every capability the allowlist leaves out is left off the card and out of `config.json`, and the agent prints `<model> serves <capabilities>, which --allow-endpoints leaves out; it is not shared.` When that leaves none of the models `enroll` was given, it stops with the reason; `run` goes online with the models left, none included, as it does when the engine serves none (ADR 0030).
- **The box offers what its models serve.** When every shared model names its own capabilities, the card's box-level `Capabilities` is the probe's answer after the allowlist, narrowed to the endpoints those models serve. When any shared model names none, or the models serve none of the probed endpoints, the probe's answer stands.
- **The rescan keeps them fresh (ADR 0030).** Each rescan reads `engine` and `capabilities` from the same `/v1/models` read that lists the names, and compares each shared model by name, engine and capabilities. A model that stays listed takes the engine and capabilities listed now, and keeps the details read at start, such as its context. A model that returns, and one listed again with other values, goes through the allowlist as at start; one it now leaves nothing of is withdrawn, with the line above, once. The card's box-level `Capabilities` follows from the probe's answer at start and the models shared now. When any of this changed, the next `hello` carries it, and `run` prints `rescan: <model>: its engine or endpoints changed; sharing what the engine lists now` for a model that stayed.
- **Local enforcement.** The relay refuses a call for an endpoint that a model with its own capabilities does not serve: HTTP 404, `model <name> does not serve <endpoint> on this box; it serves <capabilities>`. The engine never sees the call. The endpoint allowlist's 404 comes first. The status is the allowlist's, not 400, because the unified router fails over on 404 and cools only that model's endpoint on that box: a call another box can serve goes there, and the box keeps serving the model's other endpoints.
- **The engine key.** Every engine request, detection's included, carries the one key from `--engine-key-fd` (ADR 0022), since the router is one address.
- **Gateway routing and pages** that read a model's own capabilities and engine land in a later pull request; until then the gateway routes such a box by its box-level `Capabilities` and the relay's 404.

## Consequences

- A box behind a router tells the gateway which model serves which endpoint, and the card names the runtime of each model.
- Servers need no special case in `ct-agent`: any server that sends the two keys gets the same treatment, and one that sends neither is unchanged. The router itself is named as any OpenAI-compatible server is, from its `owned_by` or `Server` header.
- An older gateway routes such a box by its box-level `Capabilities`, which names only the endpoints its shared models serve when each of them says. A box that mixes such models with models that name nothing keeps the probe's answer, the union of endpoints.
- A model that the allowlist leaves nothing of drops out of `config.json` at enrollment; sharing it later takes a new `configure` once the allowlist allows one of its endpoints.
- A modified agent could claim capabilities a model lacks. The engine then answers the call with its own error, as it does today for a box that claims an endpoint.

## Options turned down

- **Several `--engine` addresses, one per runtime.** The card has one `Engine` and one `BaseURL`; the relay, detection, the context and think-off reads, the keep-alive and preload, the engine key (one descriptor per address) and the model polling of ADR 0030 would each become per-address. A router already does that job, and the card then needs only to say what is behind it.
- **One card per runtime.** Splitting a box into several, one per runtime, needs one enrollment and one connection per runtime for one computer, and splits its ledger and badges.
- **Deriving capabilities from model names.** The unified router's `capModelRE` guesses from names such as `whisper` or `flux`. A name says nothing reliable about a model behind a router; the router's own answer does.
