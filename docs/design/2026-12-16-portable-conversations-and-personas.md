# Portable Conversations and AI Personas (Issues #28 and #29)

Status: Implemented in Public AI Messenger (`web/chat/messenger.html`, `web/chat/messenger.js`, `web/chat/messenger.css`).

## Purpose

Public AI Messenger stores zero conversation text on the gateway and avoids `localStorage` or `sessionStorage`. Conversations live in tab memory until closed. To support long-running creative work, reproducible community research, and digital sovereignty without introducing server-side accounts or databases, users can save, export, and load portable plain-text files directly on their own device.

## Privacy and Security Guarantees

- **Zero server persistence:** Saving, exporting, loading, and importing make zero network requests beyond an explicit user-triggered model summary call during persona export. The gateway gains no new endpoints, tables, or columns for conversation text.
- **API keys excluded:** Exported conversation and persona files omit the user's `ctk_...` API key. The key remains in page memory only.
- **Files treated strictly as untrusted data:** Loaded text passes through the messenger's safe DOM Markdown renderer (`render`), which builds nodes with `createElement` and `textContent` only. Only `"user"` and `"assistant"` turns are accepted from conversation files.
- **Strict validation:** Malformed JSON, unsupported `format` identifiers, newer `version` numbers (`version > 1`), or files over the size limits (`5 MiB` for conversations, `512 KiB` for personas) are refused with a clear message explaining why.

## File Format 1: Saved Conversation (`.ctchat.json`, version 1)

Human-readable JSON intended to be opened in any text editor or loaded back into Public AI Messenger on any Hero Box or model.

```json
{
  "format": "communitytokens.conversation",
  "version": 1,
  "saved_at": "2026-12-16T17:00:00.000Z",
  "contact": {
    "id": "creative",
    "name": "Creative Assistant",
    "custom": false
  },
  "provenance": {
    "boxes": ["sev", "warden"],
    "models": ["qwen4-64k:latest", "bc-ai"],
    "note": "Saved locally on this device. Holds original prompts and model outputs; API key omitted."
  },
  "last_usage": {
    "prompt_tokens": 312,
    "completion_tokens": 148
  },
  "turns": [
    { "role": "user", "content": "Hello!" },
    { "role": "assistant", "content": "Hello from the community pool.", "box": "sev", "model": "qwen4-64k:latest" }
  ]
}
```

### Fields

- `format` (required): `"communitytokens.conversation"`.
- `version` (required): integer `1`. Higher versions are rejected cleanly.
- `saved_at` (string): ISO-8601 UTC timestamp of export.
- `contact` (object): target preset ID and name. When saved from an imported persona contact, `contact.custom` is `true` and `contact.persona` embeds the full version-1 persona object so loading restores both the persona contact and the conversation turns.
- `provenance` (object): distinct Hero Boxes and models observed in the conversation plus a plain-language provenance note.
- `last_usage` (optional object): last reported `prompt_tokens` and `completion_tokens`. On load, if `prompt_tokens + completion_tokens >= 80%` of the active model's reported `context_length`, Messenger warns the user before the next call because engines such as Ollama trim old turns silently.
- `turns` (required array): ordered list of `{ role, content, box?, model?, image_count?, tools? }` objects where `role` must be `"user"` or `"assistant"`.

Messenger also offers one-click **Markdown (`.md`)** transcript export containing a declared provenance header, per-turn timestamps/box/model credits, context handovers, and turn contents for archival and sharing.

## File Format 2: Portable Persona (`.persona.json`, version 1)

Human-readable JSON carrying a portable AI persona and its reconstructed context across models and community providers.

```json
{
  "format": "communitytokens.persona",
  "version": 1,
  "saved_at": "2026-12-16T17:10:00.000Z",
  "name": "Harrison",
  "system_prompt": "You are Harrison, a thoughtful, historically grounded conversationalist.",
  "summary": "Discussed distributed community compute and ethical archival practices.",
  "context_kind": "reconstructed_context",
  "summary_truncated": false,
  "integrity_guardrails": true,
  "voice": "",
  "provenance": {
    "box": "sev",
    "model": "qwen4-64k:latest",
    "written_at": "2026-12-16T17:09:42.000Z",
    "source_contact": "Creative Assistant"
  }
}
```

### Fields

- `format` (required): `"communitytokens.persona"`.
- `version` (required): integer `1`.
- `name` (required string): display name shown in the contact list (max 80 characters).
- `system_prompt` (required string): editable instructions for the persona.
- `summary` (string): reconstructed context from an earlier session, editable by the user before saving.
- `context_kind` (required string): `"reconstructed_context"`, explicitly marking the summary as reconstructed context rather than retained memory.
- `summary_truncated` (boolean): `true` if the model hit `finish_reason: "length"` while summarizing and the user saved before continuing.
- `integrity_guardrails` (boolean): when `true`, appends optional persona integrity guardrails ("Transparency About the Seam") distinguishing retrieved record from inference and prohibiting fabricated historical memories.
- `voice` (optional string): preferred TTS voice hint, kept explicitly distinct from LLM identity.
- `provenance` (object): Hero Box, model, timestamp, and source contact that produced the summary. Leaves out the API key.

## Design Decision: How Reconstructed Context Reaches the Model

When chatting with an imported persona contact, Messenger sends the persona's `summary` inside the **single leading `system` message**, separated from both the persona instructions and the new session's live `user`/`assistant` turns by explicit delimiters:

```text
<persona system_prompt>

[Optional Harrison Protocol integrity guardrails]

--- RECONSTRUCTED CONTEXT (from local persona file; not retained memory) ---
<summary>
--- END RECONSTRUCTED CONTEXT ---
```

### Rationale

1. **Cross-engine compatibility:** OpenAI-compatible community backends (Ollama, vLLM, LM Studio, llama.cpp, Warden) all reliably support a single leading `system` message, whereas mid-conversation `system` messages or synthetic `assistant` prefill turns are rejected or mishandled by several engines and chat templates.
2. **Clear boundary ("transparency about the seam"):** Keeping reconstructed context inside a labelled block in the system message prevents the model from mistaking prior-session notes for turns spoken in the live session, while keeping `convo.turns` strictly limited to actual messages exchanged in the current session.
3. **Human inspection before first call:** Because a `.persona.json` file may come from another person, importing it displays the entire `system_prompt` and `summary` through the safe Markdown renderer in the new contact's transcript and marks the contact header with a visible seam notice before the user sends a single message.
