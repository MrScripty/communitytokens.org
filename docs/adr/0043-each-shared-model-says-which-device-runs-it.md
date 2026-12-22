# 0043. Each shared model says which device runs it, and the card keeps the machine's hardware

## Status

Proposed

## Context

`ct-agent` reads the computer's hardware with `hw.Detect` and puts it on the card as one `Hardware` block per box. The gateway shows that block on the public card and in `/api/boxes` (`hardwareOf`), counts its GPUs, VRAM and cores in `/api/stats` (`countHardwareGPUs`), and grants GPU Contributor from it (`gpuRule`). It does not route or score by hardware. The card does not say which device runs a model: a box whose engine runs its one shared model on the CPU still reads as a GPU box, adds its GPU to the network's shared GPUs and earns GPU Contributor. On a box with one model on the GPU and another on the CPU, the page lists both under the same hardware, and nothing tells a consumer which is which.

An engine that places models knows where each one runs and can say so in its `/v1/models` entry, as `"device": "cpu"` or the GPU kind (`"cuda"`, `"rocm"`, `"vulkan"`, `"metal"`, `"sycl"`, `"opencl"`).

## Decision

- **Wire format.** `proto.Model` gains `device`, optional and `omitempty`. A card without it encodes as before; an older gateway ignores it, and an older agent sends none.
- **One list.** `proto.NormalizeDevice` is the one list of device names: `cpu` and the GPU kinds above, in lower case. A value outside it is no device, so no text an engine chose reaches a page.
- **Detection.** `engine.DetectAt` reads each OpenAI-shaped `/v1/models` entry's `device` through that list. A value that is no string leaves the device out and the rest of the list still reads. Ollama's model list names no device, so its models carry none.
- **The card keeps the machine's hardware.** `Hardware` stays what `hw.Detect` read, GPU included, whatever the models' devices say.
- **The gateway reads the model's device where it matters, and the box's hardware where the model says nothing.**
  - Each model in `/api/boxes`, `/api/boxes/{name}`, the enrollment status and the MCP directory tools gains `device`, `""` when the engine said nothing. The dashboard and the enrollment page add `on the CPU` or `on the GPU (<kind>)` to the model's line.
  - `proto.Card.ServesOnGPU` says whether the card's GPU does a shared model's work: the card reports a GPU, and some shared model runs on a GPU or names no device. GPU Contributor and the shared GPUs, VRAM and cores in `/api/stats` read it. The totals count every enrolled box's hardware, as before.
  - A model that names no device counts as one that may run on the GPU, so a box whose engine says nothing keeps today's badge and counts.
- **Freshness.** The device is read wherever detection is read: at `enroll` and when `run` builds its card. Each rescan (ADR 0030) also reads it from the same `/v1/models` read that lists the names, and compares each shared model by name and device. A model the engine moves to another device goes out in the next `hello`, and `run` prints `rescan: <model> runs on <device> now`.

## Consequences

- A box whose shared models all run on the CPU still shows its real GPU, and its card says each model runs on the CPU; it adds nothing to the network's shared GPUs and earns no GPU Contributor while that holds. An award already made stays, as every rule badge does.
- In a box with models on both, each model names its own device, and the box earns and counts its GPU, since a shared model uses it.
- A modified agent could claim `cpu` or a GPU for a model; it can already claim any hardware, and the device changes no routing.
- A multi-GPU box says which kind of GPU runs a model, not which of its GPUs.

## Options turned down

- **Leave the GPU off the card when every shared model runs on the CPU.** The first version of this change did that. It makes the card's hardware a guess about use rather than the machine, it hides the GPU from the box page, and it cannot describe a box with models on both: the GPU had to stay, and the CPU model still read as a GPU model.
- **One hardware block per model.** It repeats the machine on every model and changes the card, the gateway and the pages, where one device name per model says what differs.
- **Read Ollama's `size_vram` from `/api/ps`.** It covers Ollama alone and loaded models only; it can fill the same field later.
- **A GPU index or name per model.** Engines report neither in their model lists today; a later optional field can add one.
