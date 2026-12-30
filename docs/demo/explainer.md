# Community Tokens: how it works

Community Tokens shares the computers people already have. A producer connects a computer that serves a local model, anyone with a free key can call it, and a public ledger counts the calls a box answered.

```mermaid
flowchart LR
  consumer["Consumer<br/>phone, laptop or code, with a key"]
  gateway["Gateway<br/>one server in Canada, answers every box's name,<br/>checks the key and limits, relays the call"]
  ledger["Ledger<br/>one row per answered call, no prompt or answer text"]
  dashboard["Dashboard<br/>cards, ledger, live console"]
  subgraph producer["Producer's computer: opens no port"]
    agent["ct-agent<br/>holds the box token, relays to the engine"]
    engine["Ollama, LM Studio, vLLM or llama-server<br/>serves the shared model"]
  end
  consumer -->|"HTTPS, OpenAI API"| gateway
  agent -->|"outbound WebSocket on HTTPS 443"| gateway
  gateway -.->|"each call goes down that connection"| agent
  agent -->|"127.0.0.1 only"| engine
  gateway -->|"token counts"| ledger
  ledger -->|"public"| dashboard
```

## Producers

With an invite code from the Foundation and a computer that runs Ollama, LM Studio, vLLM or llama.cpp's llama-server, a producer chooses a box name on communitytokens.org, such as `sevslaptop`, and gets one command:

`curl -fsSL https://communitytokens.org/install.sh | sh -s -- CODE`

It installs ct-agent without administrator rights, checks it against the published SHA256 checksums and asks which of the engine's models to share. The page shows the computer that ran the command; the producer types the confirmation code from the terminal, presses Confirm, and the box goes live at `sevslaptop.communitytokens.org`. A first enrollment shows an owner key once: it proves who owns the box and puts the producer's own calls first. Ctrl-C in the terminal takes the box offline.

## Consumers

Anyone can get a key on the landing page after accepting a notice: the producer's own computer processes each prompt and can read it. A key allows 120 calls a minute and 2,000 a day until the operator sets other limits, and the landing page shows the limits in force. Each box serves an OpenAI-compatible API at `https://<box>.communitytokens.org/v1`, so curl, an OpenAI SDK, the dashboard's Try it and the Public AI Messenger all call it. The site's key links carry the key in the address, and the browser's history keeps it. On a shared computer, use a private window or a fresh browser profile.

## The network

- **Box subdomains.** Every `<box>.communitytokens.org` points at the gateway, one server in Canada (AWS, ca-central-1), which holds an HTTPS certificate for the name, checks each call's key and limits, sends the call down that box's connection and writes the ledger.
- **The agent dials out.** ct-agent keeps one outbound WebSocket to the gateway over HTTPS 443 and passes the engine only the model list and chat completions for the shared model. The producer's computer opens no port, and its home address appears in no DNS record.
- **Limits.** A box runs two calls at once. Up to 20 more wait for up to 90 seconds, then get "box busy". The answer cap is a setting, 4,096 tokens unless set otherwise.
- **Online and offline.** A box goes offline when its connection closes or after 45 seconds of silence.

## The ledger

Each call a box answers is one row, and so is a call to an offline box: time, box, model, the key's first six characters after `ctk_`, prompt and completion tokens, time to first token, duration and status. A call the gateway refuses first, over a key's limit or for an unshared model, gets no row. Token counts come from the engine's report, or are NULL when it gives none. The gateway writes no prompt or answer text.

## The cards and the dashboard

communitytokens.org/dashboard lists the boxes and shows the card of the one you press, with its status, the location its producer declared, the hardware, engine and model the agent detected, the context the agent serves the model with, and the calls and tokens the ledger counted. Around the list sit the community totals, a network map, a live console of calls and the ledger's last 50 calls.

## What runs where

| Place | What runs there |
|---|---|
| Producer's computer | The engine and its model; ct-agent, with the box token in `~/.communitytokens/config.json` (mode 0600) |
| Gateway | Caddy for HTTPS; ct-gateway for the pages, keys, relay and the ledger in SQLite |
| Consumer's device | curl, an OpenAI SDK or a browser, which holds the key in the open page |
