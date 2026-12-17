# 0026. The card leaves out the GPU when the engine declares every shared model on the CPU

## Status

Proposed

## Context

`hw.Detect` reads the host's hardware: chip, memory, GPU and GPU cores
(`internal/hw/hw_linux.go`, `internal/hw/hw_darwin.go`). The agent puts it
on the card unchanged, at `enroll` and at each start of `run`. The probe
does not ask the engine. When the engine serves on the CPU, the card still
names the host's GPU, for example an RTX 5090 on a box whose engine runs
its model on the CPU.

The card's GPU is more than a label. The gateway publishes it on the box's
public card and in `/api/boxes` (`hardwareView` in
`internal/gateway/api.go`), counts it in the network's shared GPUs, VRAM
and GPU cores (`countHardwareGPUs`), and grants the GPU Contributor badge
from it (`gpuRule` in `internal/gateway/badges.go`). Routing does not read
it. A consumer who picks a box by its card, and the network totals, then
count hardware that does none of the work. The definition of done asks that
every figure on a card be detected or declared; this one is detected, but
for the wrong thing.

Issue #219 narrowed what public box views publish to what a consumer needs.
The GPU stays public: it is what a consumer weighs when picking a box, so it
must describe the hardware that serves.

What the engines expose today:

- vLLM: its `/v1/models` entries carry `max_model_len` and no device. vLLM
  runs on a GPU unless built for the CPU, and says neither in its API.
- llama.cpp's `llama-server`: `/v1/models` and `/props` give the context and
  the model path, not how many layers it offloaded to a GPU (`-ngl` is a
  launch flag only).
- Ollama: `/api/ps` gives each loaded model's `size` and `size_vram`; a
  `size_vram` of 0 means the CPU. Its `/v1/models` carries no device.

So no engine declares the device in `/v1/models` today. A program that
supervises the engine (a model manager such as Pumas Library) knows where it
placed each model and can say so.

## Decision

- The agent reads an optional `device` from each `/v1/models` entry,
  trimmed and lowercased, as `proto.Model.Device` (`cpu`, `cuda` and so on).
  Text longer than 32 bytes is dropped.
- When the engine declares every shared model on `cpu`, the card leaves out
  `Hardware.GPU` and `Hardware.GPUCores`, and the agent prints a line that
  says why. Chip, memory, OS and architecture stay.
- Any other case keeps the hardware the probe read, as before: an engine
  that declares nothing, or one model on any other device.
- The gateway does not change. A card without a GPU already shows none,
  counts none and earns no GPU badge.

## Consequences

- An engine or supervisor that declares `"device": "cpu"` gets an honest
  card with no producer flag and no gateway change.
- Engines that declare nothing keep today's card, GPU included. The fix
  reaches them only when they, or the program supervising them, add the
  field.
- A box with some models on the GPU and some on the CPU keeps its GPU: the
  card has one hardware block for the box, not one per model.
- The per-model device travels on the card in `Models`. The public views
  do not show it.

## Alternatives

- Read Ollama's `size_vram` from `/api/ps`. It covers Ollama alone, and
  only for loaded models; it can follow as a second source of the same
  field.
- Report the GPU only when the engine confirms GPU use. vLLM and
  llama-server confirm nothing, so every honest GPU box would lose its GPU.
- A producer flag to omit the GPU. It relies on the producer remembering it,
  and a declared value would need marking as declared on the card.
- One hardware block per model. It changes the card, the gateway and the
  pages for a case the decision above already covers.
