# 0011. Relay OpenAI image generation, text-to-speech and audio transcription endpoints

## Status

Proposed. Superseded by 0014 in two decisions: running the token meter only on `application/json` and `text/event-stream` responses (0014 meters every relayed response, binary image and audio included), and leaving image and audio calls without a token figure, the option this record turned down as estimating token counts (0014 records measured media units and a disclosed equivalent in tokens, in a column of their own). The rest of this record stands.

## Context

Providers with more than one computer want to share specialized local models beside language models, such as image generation (Z-Image-Turbo through an OpenAI-compatible bridge), text-to-speech (Kokoro-82M) and speech-to-text transcription (Whisper). Both `ct-gateway` (`internal/gateway/proxy.go`) and `ct-agent` (`internal/agent/agent.go`) allowed only `GET /v1/models` and `POST /v1/chat/completions`, answering 404 to every other `/v1/` route.

Three constraints shaped the design:

1. **Dynamic discovery.** Model capabilities and engine names come from the local OpenAI-compatible server's `GET /v1/models` and response headers, without hardcoded engine lists or model-name heuristics.
2. **Response safety on `<box>.communitytokens.org`.** A modified agent could otherwise send `text/html` or `image/svg+xml` on a Foundation subdomain. Every relayed response stays restricted to safe non-executable media types with `X-Content-Type-Options: nosniff`.
3. **Privacy and bounded resources.** Prompts, speech text, audio clips and transcripts stay off disk and out of logs. Large audio uploads and image batches need explicit ceilings so one caller cannot exhaust a provider's box or the gateway.

## Decision

- Extend both the gateway proxy allowlist and the agent relay allowlist to pass three standard OpenAI endpoints alongside `GET /v1/models` and `POST /v1/chat/completions`:
  - `POST /v1/images/generations` (JSON body up to `MaxBody` = 1 MiB, single exact `"model"` key naming a shared model, optional `"n"` validated as a whole number from 1 to `MaxImageN` = 4 with case-folded variants refused).
  - `POST /v1/audio/speech` (JSON body up to `MaxBody` = 1 MiB, single exact `"model"` key naming a shared model).
  - `POST /v1/audio/transcriptions` (`multipart/form-data` body up to `MaxAudioBody` = 10 MiB, verified read-only via `proto.MultipartModel` for a single exact `"model"` field naming a shared model and a non-empty `"file"` part, forwarding the original `Content-Type` boundary and raw bytes unchanged).
- Keep chat-only shaping (`max_tokens`, `stream_options`, `think_off`) scoped exclusively to `POST /v1/chat/completions`.
- Enforce a per-endpoint allowlist of non-executable response media types in `Proxy.relay`, falling back to `application/json` for any other type (including `text/html` and `image/svg+xml`):
  - `/v1/chat/completions`: `application/json`, `text/event-stream`
  - `/v1/images/generations`: `application/json`, `text/event-stream`, `image/png`, `image/jpeg`, `image/webp`
  - `/v1/audio/speech`: `application/json`, `application/octet-stream`, `audio/mpeg`, `audio/wav`, `audio/x-wav`, `audio/ogg`, `audio/opus`, `audio/flac`, `audio/aac`, `audio/mp4`, `audio/webm`, `audio/pcm`
  - `/v1/audio/transcriptions`: `application/json`, `text/plain`, `text/vtt`, `application/x-subrip`, `text/srt`
- Raise the agent WebSocket `readLimit` from 4 MiB to 16 MiB so a 10 MiB multipart audio upload fits in a base64-encoded `req` frame. Responses already stream in 32 KiB `body` frames.
- Run the token meter only on `application/json` and `text/event-stream` responses so binary image and audio payloads bypass in-memory JSON buffering. Every relayed media call still counts toward rate limits, box slots and the public usage ledger (with `NULL` token counts when the engine sends none).
- Bump `agent.Version` to `0.1.6` and allow `ct-agent run --slots 1` (carried on `proto.Card.Slots`, clamped by the hub to `1..Hub.Slots`) so single-GPU image or audio rigs queue extra callers cleanly at the gateway instead of contending locally.

## Consequences

- Any provider running a loopback OpenAI-compatible image, TTS or STT server can connect it through `ct-agent enroll --engine <port>` or `ct-agent configure --engine <port>` without changes to the agent or gateway for specific model backends.
- All three media endpoints share the batch timeout (`Hub.Total`, 10 minutes), queue fairness and privacy guarantees (prompts, speech text, audio bytes and transcripts stay out of logs and SQLite).
- Producers sharing media endpoints must update to `ct-agent` `0.1.4` so the agent allowlist and 16 MiB frame limit accept the new routes.

## Options turned down

- **Passing arbitrary `/v1/*` paths to the local engine.** An open wildcard would expose admin or unvetted endpoints on local engines (such as `/api/pull`, `/v1/files`, or fine-tuning routes) and weaken the per-endpoint response `Content-Type` allowlist.
- **Re-encoding multipart uploads on the gateway.** Parsing and rebuilding multipart bodies risks altering filenames, part headers or audio framing that Whisper servers expect; read-only inspection via `proto.MultipartModel` validates the shared model while preserving the exact bytes and boundary.
- **Estimating token counts for images or audio.** The ledger records only counts an engine reports and leaves them `NULL` otherwise, keeping the ledger factual.

