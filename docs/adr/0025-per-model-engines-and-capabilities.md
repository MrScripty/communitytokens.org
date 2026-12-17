# 0022. A shared model may carry its own engine and capabilities on the card

## Status

Proposed

## Context

A box's card (`proto.Card`) has one `Engine` and one box-level `Capabilities` list, which `engine.ProbeCapabilities` reads from the engine's endpoints. That fits Ollama, LM Studio, vLLM, llama-server and Strata: one runtime serves every model at the address.

Pumas Library is a local model manager whose OpenAI-compatible gateway fronts several runtimes at one loopback address: llama.cpp for chat, sd.cpp or Torch for images, ONNX Runtime for speech, Strata, trellis.cpp for 3D. Each model it serves has its own runtime, runtime version, endpoints and served context. LiteLLM and LocalAI are gateways of the same kind. Behind one card, such a box shows one engine for every model and the union of every model's endpoints, so the unified router (ADR 0016) can send an images call to a chat model, and the box page cannot say which runtime serves a model.

The request came from the Pumas Library owner, who will make Pumas send, for each `/v1/models` entry: `{"id": "...", "object": "model", "owned_by": "pumas", "engine": {"name": "llama.cpp", "version": "b1234"}, "capabilities": ["chat"], "context_length": 32768}`, and a `Server: Pumas/<version>` header.

## Decision

- **Detection.** `engine.NamePumas` is `Pumas Library`. `engine.DetectAt` names an OpenAI-shaped server Pumas Library when a `/v1/models` entry's `owned_by` holds `pumas` or its `Server` header's product token is `Pumas` or `pumas-library` (in any case), with the version from that header. The header wins over an `owned_by` that names a runtime behind Pumas, such as `llamacpp`.
- **Per-model fields, read from any server.** From every OpenAI-shaped server's `/v1/models` entries, detection reads:
  - `engine`: `{"name": ..., "version": ...}`, or a bare string, which is the name. A name past 64 bytes or a value of another shape leaves the engine out; a version past 64 bytes is left out.
  - `capabilities`: a list of the existing capability names (`chat`, `images`, `speech`, `transcriptions`, `videos`). Unknown names are dropped, and the rest keep their canonical order. A value that is no list of strings is ignored.
  - `context_length`, `max_model_len` and `max_context_length`, as before.
- **Wire format.** `proto.Model` gains two optional keys, both `omitempty`: `engine` (`proto.ModelEngine`, `{"name", "version"}`, the version itself `omitempty`) and `capabilities`. A model without them encodes as before. `proto.Model`'s older keys keep their Go names (`Name`, `ContextLength`), and the new keys follow the later lowercase keys (`context_label`, `think_off`). An older gateway ignores both keys, and an older agent sends neither.
- **Absent means the box's.** A model with no `capabilities` takes the card's `Capabilities`; a model with no `engine` is served by the card's `Engine`. A list the engine sent empty counts as absent.
- **The producer's allowlist applies to each model (ADR 0012).** `ct-agent` intersects each model's capabilities with `--allow-endpoints` before it puts them on the card, as it does the box's. A model whose every capability the allowlist leaves out is left off the card and out of `config.json`, and the agent prints `<model> serves <capabilities>, which --allow-endpoints leaves out; it is not shared.` When that leaves no model, enroll and run stop with the reason.
- **The box offers what its models serve.** When every shared model names its own capabilities, the card's box-level `Capabilities` is the probe's answer after the allowlist, narrowed to the endpoints those models serve. A box that shares one chat model through Pumas Library then offers `chat`, though Pumas has image and audio routes. When any shared model names none, or the models serve none of the probed endpoints, the probe's answer stands.
- **Local enforcement.** The relay refuses a call for an endpoint a model with its own capabilities does not serve: HTTP 404, `model <name> does not serve <endpoint> on this box; it serves <capabilities>`. The engine never sees the call. The endpoint allowlist's 404 comes first. The status is the allowlist's, not 400, because the unified router fails over on 404 and cools only that model's endpoint on that box: a call another box can serve goes there, and the box keeps serving the model's other endpoints.
- **Gateway routing.** Where the gateway checks a box's capabilities for an endpoint, it prefers the model's own capabilities when they are present and falls back to the box's otherwise, box by box. That place is the unified router (ADR 0016):
  - A box is a candidate for a call when the named model serves the call's endpoint. A model that names its own capabilities is read by them, with unknown names dropped; any other model takes the box's capabilities, `chat` when the box reports none.
  - When no box is left and some box shares the model with capabilities of its own that lack the endpoint, the router answers 400 `model <name> does not serve <endpoint>; it serves <capabilities>`, after the vouch and tool-call refusals.
  - `model: "auto"` picks, on each box, the first model whose own capabilities hold the endpoint; a model whose own capabilities lack it is never picked, and the name patterns guess among the models without capabilities of their own. Among boxes, `auto` ranks a candidate whose model names the endpoint in its own capabilities with those whose model's name reads as the endpoint's, ahead of the rest, so a box behind Pumas Library shares the calls with a box whose model's name says what it serves.
  - The unified `GET /v1/models` lists each model's capabilities the same way, and `auto` holds them too.
  - The per-box proxy checks no capabilities today, for the box or the model; the agent refuses the call there, as it refuses a disabled endpoint.
- **Pages and API.** `/api/boxes`, `/api/boxes/{name}`, `/_/status` and the enrollment page's models carry each model's own `engine` (`{"name"}`; public views leave engine versions out, as they do the box's) and `capabilities` when the card has them, and leave both keys out otherwise. The view drops an engine whose name is past 64 bytes, as detection does. The dashboard card and the enrollment page show the model's engine first in its details, such as `flux2-klein (sd.cpp)`, and the card's Try it list offers only models that serve chat or name no capabilities.

## Consequences

- A box behind Pumas Library, LiteLLM or LocalAI tells the gateway which model serves which endpoint, and the page shows which runtime serves each model.
- Pumas Library and other gateways need no special case in `ct-agent` beyond the name: any server that sends the two keys gets the same treatment.
- An older gateway routes such a box by its box-level `Capabilities`, which names only the endpoints its shared models serve when each of them says. A box that mixes such models with models that name nothing keeps the probe's answer there, the union of endpoints.
- A model that the allowlist leaves nothing of drops out of `config.json` at enrollment; sharing it later takes a new `configure` once the allowlist allows one of its endpoints.
- A modified agent could claim capabilities a model lacks. The engine then answers the call with its own error, as it does today for a box that claims an endpoint.

## Options turned down

- **A Pumas-only field set.** Reading `engine` and `capabilities` only when `owned_by` is `pumas` would leave LiteLLM and LocalAI collapsed behind one engine. Reading them from any server costs nothing for servers that send neither.
- **One card per runtime.** Splitting a Pumas box into several boxes, one per runtime, would need one enrollment and one websocket per runtime for one computer, and would split its ledger and badges.
- **Deriving capabilities from model names.** The unified router's `capModelRE` guesses from names such as `whisper` or `flux`. A name says nothing reliable about a model behind a gateway; the gateway's own answer does.
