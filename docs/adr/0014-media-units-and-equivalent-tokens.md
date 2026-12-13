# 0014. Record measured media units and disclosed equivalent tokens for image and audio calls

## Status

Proposed

## Context

ADR 0011 added OpenAI-compatible image generation (`/v1/images/generations`), text-to-speech (`/v1/audio/speech`), and speech-to-text (`/v1/audio/transcriptions`) endpoints, leaving `prompt_tokens` and `completion_tokens` as `NULL` whenever a media engine reported no token usage. Keeping engine-reported text tokens free of estimates remains essential for factual accounting, yet providers sharing image and audio rigs (such as Z-Image-Turbo, Kokoro-82M, and Whisper) had zero visible compute volume in ledger rows, box totals, and exported telemetry reports.

## Decision

- **Separate factual media columns in SQLite (`usage` table):**
  - `prompt_tokens` and `completion_tokens` stay strictly for engine-reported token counts (including OpenAI's `input_tokens` and `output_tokens` usage fields when a media engine reports them).
  - Add four columns via `addedColumns`: `media_kind` (`image`, `speech`, `transcription`, or `""`), `media_unit` (`image`, `second`, `character`, or `""`), `media_qty` (`REAL`), and `equivalent_tokens` (`INTEGER`).
- **Gateway-measured media units (zero content stored):**
  - **Images (`/v1/images/generations`, 2xx):** count images from JSON `data` when within the meter limit, `1` for binary `image/*` replies, or the validated request `n` (`1..4`) for large base64 JSON replies (`media_unit = "image"`).
  - **Speech (`/v1/audio/speech`, 2xx):** parse the RIFF/WAVE header from the first 4 KiB of the streamed response (`media_unit = "second"`, rounded to 0.1 s). Only PCM (format tag 1) and IEEE float (format tag 3) headers give a duration: the byte rate comes from channels, sample rate and bits per sample, and a header whose stated byte rate differs is refused. Every other format tag gives none. The `data` chunk length is bounded by the bytes delivered. A forged header can still declare a lower rate than its audio holds, down to 4,000 bytes per second (8-bit mono at 4 kHz), so a measured duration is at most the delivered bytes at that rate, and at most 7,200 s. For non-WAV formats (such as MP3 or Opus), fall back to the UTF-8 rune count of the request's `input` text (`media_unit = "character"`, integer only, text stays out of storage and logs).
  - **Transcription (`/v1/audio/transcriptions`, 2xx):** use engine-reported JSON `duration` or `usage.seconds` when plausible (`<= 7200 s`), else parse the RIFF/WAVE duration of the uploaded `file` part (`media_unit = "second"`, rounded to 0.1 s), covering plain-text and `.srt` caption responses.
- **Disclosed deterministic equivalent tokens (`v1`):**
  - Compute `equivalent_tokens` only when a successful media call has a measured `media_qty` and the engine reported no `prompt_tokens` or `completion_tokens`:
    - `1,500` equivalent tokens per generated image
    - `30` equivalent tokens per second of audio (aligned with neural audio codec and Whisper frame rates)
    - `1` equivalent token per `4` speech characters (rounded up, used only when audio duration is unavailable)
- **Explicit disclosure in API, JSON report, and dashboard:**
  - `/api/ledger` returns a top-level `equivalent_formula` object (`version`, `image_tokens`, `audio_second_tokens`, `speech_chars_per_token`) alongside separate raw token fields, measured media fields, and `equivalent_tokens` on rows and totals.
  - `totalsView` (on `/api/boxes`, `/api/boxes/{name}`, and `/api/ledger`) adds `omitempty` fields `images_generated`, `audio_seconds`, and `equivalent_tokens`, preserving full backward compatibility.
  - The dashboard Ledger and box cards display factual measured units alongside `eq.` labels and disclose the `v1` rates in the Ledger footnote. The downloadable JSON network report carries both the formula and per-row media fields.

## Consequences

- Image, Kokoro speech, and Whisper transcription boxes show verifiable measured work (`images`, `audio_seconds`) and transparent equivalent compute volume without mixing estimates into engine-reported text token counts.
- Existing `ct-agent` binaries (`<= 0.1.8`) require zero changes; all measurement happens in `ct-gateway`.
- Future formula adjustments can bump `equivalent_formula.version` while historical `media_qty` rows stay exact.
- Trade-offs accepted: `usage` gains four nullable/defaulted columns; JSON image responses larger than `MaxBody` (1 MiB) fall back to the validated request `n` and skip trailing engine `usage`; non-WAV transcription uploads whose engine omits JSON `duration` record no duration; and a WAV header gives no duration when its format tag is other than PCM or IEEE float, or when its `byteRate` differs from the rate its channels, sample rate and bit depth give.

## Options turned down

- **Writing estimates into `prompt_tokens` or `completion_tokens`.** Mixing estimated numbers into engine-reported columns would corrupt factual text-token totals and obscure provenance.
- **Buffering full image or audio bodies in gateway memory.** Reading only the first 4 KiB of streamed WAV responses and counting delivered bytes keeps memory bounded and holds a WAV header's duration to the bytes delivered.
