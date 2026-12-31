# 0050. The gateway turns thinking off in each engine's form, and gives calls that think room

## Status

Proposed

Amended 2026-12-26: the gateway learns which models reason, and works out the limit of a call that thinks (the last section).

## Context

Many reasoning models think unless a call says otherwise. ct-agent reports `think_off` for an Ollama model that thinks, and the gateway merges it into a call that names no choice. On every other engine a call could spend its whole token limit on reasoning and return an empty answer (issue #356).

Each engine spells "off" its own way. llama-server, vLLM and SGLang read a template variable in `chat_template_kwargs`, named `enable_thinking` for most models and `thinking` for DeepSeek V3.1 and a few others. LM Studio ignores that field and reads `reasoning_effort: "none"`, and so does Ollama's `/v1` from 0.12.4. Sending every form at once fails on engines that refuse unknown or conflicting fields. Some models, such as DeepSeek-R1, QwQ and gpt-oss, have no switch.

A caller who wants reasoning meets the other half of the problem: `max_tokens` counts reasoning and answer together, so a limit chosen for the answer leaves too little for both.

Owners update ct-agent by hand. A rule kept at the gateway reaches every box with one deploy.

## Decision

- Callers choose, the gateway holds the rules and the limits, and ct-agent reports facts.
- ct-agent finds each model's switch when it starts, without generating a token. On llama-server, vLLM and SGLang it renders one line through the model's template with the variable on and off, and compares. On LM Studio it reads the reasoning options in `/api/v1/models`. The card carries the result as `think_switch`: `enable_thinking`, `thinking`, `effort`, `none`, or absent when the engine could not say.
- The gateway writes "off" in the form the serving model takes, for a call that names no choice and for one that asks for off in any form: `false`, `0`, `"none"` or `"off"`. For a card without `think_switch`, it goes by the model's name (Qwen 3 and 4, Gemma 4) and the engine's.
- For a call that asks for thinking on a model with a template variable, the gateway sets the variable and drops the effort level, since templates refuse each other's levels.
- An Ollama call whose caller sent "none" keeps it beside `think: false`: an agent before 0.1.17 passes such a call to `/v1` as it came, and `/v1` reads only the effort.
- A call that thinks gets a higher limit: four times the answer cap, at most 32,768, within the model's context, and never less than it would get otherwise. On llama-server it also gets `reasoning_budget_tokens`, the raised limit less the caller's own, so the answer keeps the length asked for. A call thinks when its caller asks, unless the card says `none`, and when its model is known by name to think on every call (DeepSeek-R1, QwQ, gpt-oss, GLM 5.3, MiniMax M2, and names that say thinking or reasoning), unless ct-agent found a switch that works. Ollama's `think_off` is no such proof: on 0.40.22, gpt-oss 20B and DeepSeek-R1 1.5B reason with `think: false`.
- `ct-gateway admin thinking-tokens N` sets that limit, from 1 to 32,768, and `off` turns the room off. For an N at or below the answer cap, the command says that only a call that asks for fewer than N tokens gets more room.
- ct-agent writes `think: false` as `reasoning_effort: "none"` when a call goes through Ollama's `/v1`, on 0.12.4 and later.

## Consequences

- Scripts and clients get answers without a change. Trials on 22 December 2026 with a Qwen 3 0.6B model and `max_tokens: 300`, on Ollama 0.40.22, llama-server b13642 and LM Studio's llmster 0.1.6: each engine answered with no reasoning by default, and reasoned and then answered when asked to. Before the switch was found, LM Studio returned 300 tokens of reasoning and an empty answer to the same call.
- With `think: false`, `max_tokens: 300` and an arithmetic question on Ollama, DeepSeek-R1 1.5B gave an empty answer in 3 of 3 calls and gpt-oss 20B in 1 of 3. With 16,384 tokens all six answered.
- vLLM and SGLang are covered by tests on their documented replies. They have had no live trial.
- An answer to a call that thinks can run past the number the caller sent. The messenger names the count such an answer stopped at.
- A call that thinks can hold a slot longer, up to the existing 10 minute cutoff. At 30 tokens a second, 16,384 tokens take about 9 minutes.
- The gateway deploys before anyone runs the new example scripts. They send `chat_template_kwargs` on the first try, and today's gateway leaves it in, which sends a call on an Ollama box to `/v1` with thinking on.
- ct-agent asks llama-server with `autoload=false`, since a server that routes to several models would load each one to render it. A model that is not loaded gets the rule by name.
- A renamed model on an older agent can be guessed wrongly. An updated agent replaces the guess with what it found.
- `ct-agent` becomes 0.1.17.

## Options turned down

- **Keep the rules in ct-agent.** Each rule would wait for every owner to update.
- **Fold `think_off` into `think_switch`.** Agents up to 0.1.16 send `think_off` alone, and ct-agent reads it to choose Ollama's native chat, so both fields stay.
- **Raise the ceiling alone.** A caller's small limit still returns an empty answer.
- **Treat `max_completion_tokens` as a strict total.** OpenCode, LangChain and Zed send a user's answer limit under that name, so their users would keep getting empty answers.
- **Limit the thinking on every engine.** Of the engines read, llama-server alone takes a budget per request without a start flag.
- **Have the gateway read prompts to judge how much room a call needs.** The gateway stays content-blind (ADR 0029).

## Amendment, 26 December 2026: who gets the room, and how much

Calls to an LM Studio box stopped at the 4,096-token answer cap although its model reasons before it answers. Two facts were missing. Its card said `think_switch` `none`, which agents send for a model that never reasons and for one that always does, and the gateway read it as the first, even when the caller asked for thinking. The limit itself was one number for every box, whatever its context and speed.

Sev, 26 December 2026: "raise that from thinking and reasoning, and depending on the context available. So it should be more dynamic also."

### Whether a call thinks

The rules above stay, with two additions.

- `think_switch` `always` says that the model reasons on every call and has no switch. Its calls think, asked or not, and go to the engine as sent.
- The gateway goes by what it has seen. When a call judged not to think comes back with reasoning, later calls to that model on that box think, asked or not. This holds for a card that says `none` and for a switch that did not work. The first such call still stops at the lower limit.
  - Reasoning counts as seen when a stream or a JSON answer carries reasoning text that is more than white space, or when the usage report counts reasoning tokens. A JSON answer over 1 MiB goes unread.
  - What was seen ends when the card says something else about the model or its engine: name, size, switch, engine or engine version. A reconnection with the same facts keeps it, and so does another context, which LM Studio can change each time it loads the model.
  - Three plain answers in a row to calls that did not ask for thinking end the room of such calls, since a caller's own setting, or a changed one in the engine, can make a model reason for a while. A caller who asks keeps the room. New reasoning on a call that did not ask starts it again.
  - The gateway keeps the fact alone, in memory, for at most 1,024 models. It stores and logs none of the reasoning (ADR 0029). A restart clears it.

### How much room

While `admin thinking-tokens` is unset, the limit is worked out for each call. It is the smaller of:

- what the prompt leaves of the model's context, counted as before, and
- what this box and model write in 8 minutes. The hub cuts a call off at 10 minutes and its answer is lost, so 2 minutes are left for reading the prompt and for a slower stretch.

It is at most 32,768. The speed never takes it below the answer cap, and the caller never gets less than without thinking. It passes four times the answer cap only when the engine serves that context (`context_label` `served`). A model's maximum can be more than the engine holds, so there four times the cap stays the most. With an unknown context or an unmeasured speed the limit is four times the cap, as before.

Above four times the answer cap, the limit leaves a third of the prompt's count free as well. The count is high for prose and code, and low for random letters such as base64: Qwen 3's tokenizer read 7,500 random bytes in base64 as 7,417 tokens, where the count gives about 5,900. An engine refuses a call whose prompt and limit together pass its context.

The speed is that of the writing alone: the answer tokens of the box's served chats over the seconds from the first reasoning or answer word to the last byte, with the fade of the performance score (ADR 0058). Time spent on the prompt stays out, since it would make a fast box that gives short answers look slow.

- A stream counts when it holds 128 answer tokens or more and its writing took a second or more. A shorter one says too little, and a fast box's short answers pass a second only when they stall.
- A chat in one body, or a stream of tool calls alone, shows no first word. It counts from 2,000 answer tokens, over its whole time from the slot. The prompt's part of that makes the box look slower: a box at 79 tokens a second, with 45 seconds of loading and prompt before 2,000 tokens, gets 13,521.
- The speed is known once 6 chats have counted. A box that gives short answers alone stays unmeasured and keeps four times the cap. Calls that do not count fade the speed with time alone.
- An engine that counts reasoning tokens and never streams them would look faster than it is. The ledger of 24 to 26 December 2026 shows no box like that: for each model with both, the speed of its streams is within 15 percent of the speed of its long answers in one body.

The gateway takes the speed from the scores it holds in memory, so a chat call reads the database no more than before.

A number set with `thinking-tokens` is a fixed limit, as before, and `off` stays off.

### What the agent reports

`ct-agent` 0.1.27 gives the gateway both missing facts from LM Studio's own list, `GET /api/v1/models`. The read loads no model and generates no token.

- `think_switch` is `always` for a model whose reasoning options hold neither `off` nor `none`: `on` alone, or levels. A model with no reasoning options stays `none`.
- The context is what a loaded instance runs with, labelled `served`, and the smallest when several instances of the model are loaded. A model that is not loaded has its maximum, labelled `model maximum`. A server without a name is asked too, since it can be LM Studio on another port.
- LM Studio can list a model whether it is loaded or not, and load it when a call comes. So each rescan (ADR 0030) reads the contexts again, and sends a card when one changed. A model that comes back on a rescan now gets its switch as well.
- On llama-server, vLLM and SGLang, a template that renders the same either way still gives `none`. The render alone does not say whether the model reasons, so the gateway goes by what it sees.

### What follows

- A box at 79 tokens a second with a long served context gets 32,768 tokens for a call that thinks, twice what it had.
- A slow box can get less than 16,384. At 19 tokens a second it gets 9,120. The old limit would have taken that box over 14 minutes, so a call that used it was cut off at 10 and its caller got no whole answer. A shorter answer that arrives is worth more. A box under 9 tokens a second gets the answer cap, which it too can fail to finish in time, as today.
- A slow box whose card gives no context keeps the old limit and its risk until its agent reports one.
- With `max-tokens` set low, a fast box still gets up to 32,768 tokens for a call that thinks. `thinking-tokens N` holds it lower.
- `admin thinking-tokens` takes a number or `off`, and has no form that returns to the worked-out limit.
- `reasoning_budget_tokens` on llama-server is the worked-out limit less the caller's own.
- An agent that still sends `none` for a model that always reasons costs one cut answer after each gateway restart or change of card. An agent that sends `always` costs none. A gateway from before this change reads `always` as an unknown switch and goes by the name. For a Qwen 3, Qwen 4 or Gemma 4 name on LM Studio it then writes `reasoning_effort: "none"`, a level such a model does not list, so the gateway deploys before this agent is released.
