# 0033. ct-agent carries tools through Ollama's native chat

## Status

Proposed

## Context

For a shared Ollama model whose card turns thinking off, ct-agent serves a chat through Ollama's
native `POST /api/chat` with `"think": false` and the keep-alive (`--keep-alive`, 30 minutes by
default). It sends a chat through Ollama's OpenAI-compatible `/v1/chat/completions` when the body
holds a field the native translation drops. Until this change `tools` was one of those fields. In
Ollama 0.40.21, `/v1/chat/completions` ignores `"think": false`, and a model that only `/v1` calls
loaded stops 300 s after its last call.

The chat latency design note (`docs/design/2026-12-18-chat-latency-design.md`, pull request #289,
"Tool schemas" in its baseline) measured the cost on 18 December 2026. The messenger attaches 7
tool schemas to default pool chats. On `/v1`, 64 of 64 tokens from warm qwen3.5:4b were reasoning.
Native `/api/chat` with the same 7 tools gave answer text at 61 ms, prompt cached. 64 of 66
qwen4-64k calls since 16 December took `/v1`. Issue #278 tracks it.

Ruling 3 in the chat latency ledger (`.superpowers/sdd/2026-12-18-chat-latency/progress.md`),
quoted because ledgers are untracked: "Asked how to fix #278, Sev chose: 'Agent carries tools
natively'. ct-agent sends tools and tool_choice through Ollama's native /api/chat, so think:false
and the keep-alive apply and the messenger's tools keep working. The messenger keeps attaching
tools as today."

Ollama's API documentation (`docs/api.md`, "Chat request (with tools)", "Chat request (Streaming
with tools)", "Chat request (With history, with tools)") shows `/api/chat` taking OpenAI's function
tools as they are, a tool call's arguments as a JSON object with no id and no index, and a tool
result as a message with role `tool` and `tool_name`. It names no `tool_choice`. Ollama's own `/v1`
code (`openai/openai.go` and `middleware/openai.go` on Ollama's main branch, read 18 December 2026)
passes the tools to the same chat unchanged, ignores `tool_choice`, fills `tool_name` from a tool
message's `name` or from the call its `tool_call_id` names, and writes each answer's tool call with
`id`, `index`, `type: "function"` and the arguments as a JSON string, finishing with `tool_calls`
when the answer called a tool and stopped.

## Decision

- A chat for a native model whose `tools` are all `function` tools with a named function goes to
  `/api/chat`, with `"think": false` and the keep-alive as for any native chat. The tools go as the
  caller sent them.
- `tool_choice` `"auto"`, what Ollama does with tools anyway, goes native. `"none"` goes native
  with no tools, so the model cannot call one. `"required"` and a `tool_choice` that names a
  function go to `/v1` unchanged: Ollama cannot force a call through either API, and `/v1` keeps
  today's behaviour. `parallel_tool_calls`, `functions`, `function_call`, `response_format` and
  the other fields the translation drops go to `/v1` as before.
- A follow-up turn goes native too. An assistant's `tool_calls` go with each call's `id`, name and
  arguments, turned from a JSON string into the object it holds with its keys in their order;
  arguments that are not a JSON object get Ollama's own 400, `invalid tool call arguments`. A tool
  result goes with `tool_call_id` and `tool_name`, filled as Ollama's `/v1` fills it, and its text
  parts merged with nothing between them, or, when an image is among them, a message a part, as
  Ollama's `/v1` builds it.
- Ollama's tool calls come back in the shape Ollama's `/v1` gives: `id` (Ollama's, or `call_` and
  eight random characters when Ollama sends none), `index` counted across the answer, a stream's
  lines included, `type: "function"`, and the arguments as a JSON string in the model's key order.
  A streamed call goes in its own delta with empty content. An answer that called a tool and
  stopped finishes with `tool_calls`, one cut at the token limit with `length`.
- When a native model's chat goes to `/v1`, its status line names the reason:
  `the native chat cannot carry "response_format"`, a message's field, `an image_url part` or
  `a content part`. A key outside the OpenAI and Ollama chat APIs is `an unknown field`, so no text
  a caller chose reaches the agent's output. Tool names, arguments and results stay off it.
- ADR 0012 holds: `integrations` and `mcp_servers` are refused on every box, and `tools`,
  `tool_choice`, `functions` and `function_call` on a box without `--allow-tools`, before any
  routing.

## Consequences

- The messenger's default chats with tools reach a native model with thinking off and the
  keep-alive, and need no keep-alive refresh after the call.
- The tools, tool calls and tool results reach Ollama's chat template as they did through `/v1`,
  with the same `tool_name` and `tool_call_id`. Other messages' text parts go joined with newlines,
  as on every native chat; Ollama's `/v1` makes a message of each.
- A model answers tool calls with thinking off. How often Qwen calls a tool well without reasoning
  is unmeasured: the tests use a stub engine, and the `engine` stage, which calls the laptop's
  Ollama, did not run for this change.
- `tool_choice: "none"` now holds on a native model. Through `/v1`, Ollama ignored it and could
  return a tool call.
- The agent now reads Ollama's native tool call shape. A change to that shape in a later Ollama
  needs the translation changed with it; the stub engines in `internal/agent` and
  `test/integration` follow Ollama 0.40.21's documented shape.

## Options turned down

- **Keep tools on `/v1` and ask it for `"think": false`.** Ollama 0.40.21's `/v1` ignores it, and
  its runners would still stop 300 s after the last call without the refresh from pull request #277.
- **The messenger stops sending tools by default.** Decision 1 in the design note offered it; Sev's
  ruling keeps the messenger's tools as they are.
- **Rebuild each tool from its name, description and parameters.** Ollama's `/v1` hands the tools
  over as sent, so passing them as sent keeps the prompt the same on both paths.
- **Narrow the tools to the one a `tool_choice` names.** That narrows the choice and still cannot
  make the model call the tool, so the agent would claim a behaviour it cannot give.
