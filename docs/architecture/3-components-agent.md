# ct-agent components

ct-agent is the small program a producer runs on their own computer, beside the engine that runs the local model (Ollama, LM Studio, vLLM, Strata, Pumas Library, llama.cpp's llama-server, or an OpenAI-compatible image or audio server). It opens one connection out to the Community Tokens gateway and keeps it open; consumers' requests arrive back down that connection. The agent's allowlist passes the engine only five OpenAI endpoints: `GET /v1/models`, `POST /v1/chat/completions`, `POST /v1/images/generations`, `POST /v1/audio/speech` and `POST /v1/audio/transcriptions`, for the shared models only. The gateway answers `GET /v1/models` itself from the box's card and relays the four `POST` endpoints to the agent. This page names the parts inside the agent, the commands a producer types, and the settings file it keeps.

Community Tokens, an initiative under the Economy of Wisdom Foundation, runs the gateway at communitytokens.org. This page is C4 level 3 for the agent. The level above it is [2-containers.md](2-containers.md), the gateway's own parts are in [3-components-gateway.md](3-components-gateway.md), and the order of messages is in [5-dynamic-enrollment.md](5-dynamic-enrollment.md) and [5-dynamic-chat-call.md](5-dynamic-chat-call.md). The index is [README.md](README.md).

## How the agent reaches the network

1. **Outbound only.** We haven't found a listening socket in the agent's code: a search of its five packages (`cmd/ct-agent`, `internal/agent`, `internal/engine`, `internal/hw`, `internal/proto`) for `net.Listen`, `ListenAndServe` and `http.Serve` outside the tests comes back empty. Every connection the agent makes, it opens itself.
2. **One WebSocket.** `ct-agent run` dials `wss://<server host>/agent/connect` within 15 s, with two headers: `Authorization: Bearer <box token>` and `User-Agent: ct-agent/<version>` (`internal/agent/agent.go:1019-1027`). Caddy on the AWS host terminates TLS and passes the connection to the gateway on `127.0.0.1:8080` with `flush_interval -1` (`deploy/Caddyfile:38-42`, `:50-57`); the gateway serves the route at `/agent/connect` (`internal/gateway/api.go:105`).
3. **Hello, then chat requests come down.** The agent's first frame is `hello` with its card; it waits for `welcome` (`agent.go:1043-1055`). From then on the gateway sends each consumer chat call, `POST /v1/chat/completions`, down the same connection as a `req` frame (`internal/gateway/proxy.go:194`, `:257-260`, `:321`; `internal/gateway/hub.go:577`; `agent.go:1134-1150`). A consumer's `GET /v1/models` stops at the gateway: it answers from the shared models on the box's latest card, takes no slot and sends the agent nothing (`internal/gateway/proxy.go:233-235`, `:267-283`; `internal/gateway/hub.go:190-198`).
4. **The engine on the same computer.** The agent checks each request against its allowlist (`agent.go:1181-1191`), then calls the engine through a client whose dialer refuses any address that is not a loopback IP, with no proxy and no redirects (`agent.go:274-286`).
5. **The answer goes back up.** The agent streams the engine's answer up the same connection as `head`, then `body` frames of up to 32 KiB as the bytes arrive, then `end` (`agent.go:1333-1362`). Frames are JSON text messages (`internal/proto/frame.go:105-114`).
6. **Plain HTTPS for setup.** Besides the WebSocket, `enroll` and `status` make ordinary HTTPS calls to the gateway's API (`agent.go:289-316`, `:578`, `:615-650`, `:689`).

## Component diagram

Blue boxes are systems outside the agent; sand-coloured cylinders are files on disk. Thick arrows leave the producer's computer. The unlabelled arrows from the commands to the setup parts are function calls; the table under the diagram names each one with its code.

```mermaid
flowchart LR
  producer["Producer<br/>types commands in a terminal"]

  subgraph laptop["Producer's computer, macOS or Linux"]
    subgraph agent["ct-agent, one Go binary"]
      subgraph cmds["Commands"]
        cli["CLI commands<br/>enroll, run, status,<br/>version, help"]
        enroll["Enroll<br/>trades the code<br/>for a box token"]
        status["Status<br/>box, engine and<br/>box status"]
        runloop["Run loop and connection<br/>lock, start-up, hello,<br/>heartbeat, reconnect,<br/>new enrollment, one<br/>goroutine per request"]
      end
      subgraph setup["Setup parts"]
        checks["Address checks<br/>checkServer,<br/>checkEngineURL"]
        edetect["Engine detection<br/>Ollama, LM Studio, vLLM, llama-server"]
        hwdetect["Hardware detection<br/>chip, memory, GPU,<br/>OS, hostname"]
        store["Config store<br/>load, atomic save,<br/>mode 0600"]
        lock["Run lock<br/>one run per config file"]
        apiclient["Gateway API client<br/>HTTPS, 30 s,<br/>no redirects"]
      end
      subgraph serving["Serving path"]
        ws["WebSocket client<br/>coder/websocket v1.8.14"]
        codec["Frame codec<br/>JSON text frames,<br/>one writer at a time"]
        allow["Request allowlist<br/>GET /v1/models, POST /v1/chat/completions,<br/>/v1/images/generations, /v1/audio/speech,<br/>/v1/audio/transcriptions (shared models only)"]
        pass["Ollama passthrough<br/>the engine's /v1 API"]
        native["Native chat translation<br/>to Ollama /api/chat,<br/>think false"]
        eclient["Engine client<br/>loopback IPs only,<br/>no proxy, no redirects"]
      end
    end
    engine["Engine<br/>Ollama at 127.0.0.1:11434, LM Studio at :1234,<br/>vLLM at :8000 or llama-server at :8080"]
    osinfo["Operating system probes<br/>sysctl, system_profiler,<br/>sw_vers, scutil, /proc,<br/>/etc/os-release, nvidia-smi"]
    cfg[("config.json<br/>holds the box token,<br/>a secret")]
    lockfile[("config.json.lock<br/>holder's process id<br/>and box")]
  end

  subgraph aws["communitytokens.org on AWS"]
    caddy["Caddy<br/>TLS and reverse proxy"]
    gw["ct-gateway<br/>127.0.0.1:8080"]
  end

  producer -->|"types a command"| cli
  cli -->|"enroll CODE"| enroll
  cli -->|"status"| status
  cli -->|"run"| runloop

  enroll --> checks
  status --> checks
  runloop --> checks
  enroll --> edetect
  status --> edetect
  runloop -->|"at start, and again when a<br/>new enrollment changes the<br/>models or the address"| edetect
  enroll --> hwdetect
  runloop --> hwdetect
  enroll -->|"reads, saves"| store
  status -->|"reads"| store
  runloop -->|"reads"| store
  runloop -->|"takes"| lock
  enroll -->|"redeem, token polls"| apiclient
  status -->|"box status"| apiclient
  enroll -->|"/api/show"| eclient
  runloop -->|"/api/show, native check"| eclient

  runloop -->|"dials, 15 s"| ws
  runloop -->|"hello, ping, pong,<br/>reads frames"| codec
  codec -->|"text messages"| ws
  runloop -->|"each req frame"| allow
  allow -->|"model list, other chats,<br/>chats with fields the<br/>native chat drops"| pass
  allow -->|"native model chat that<br/>the native chat can carry"| native
  allow -->|"refusals"| codec
  pass -->|"/v1/models,<br/>/v1/chat/completions"| eclient
  native -->|"/api/chat"| eclient
  pass -->|"head, body, end, error"| codec
  native -->|"head, body, end, error"| codec

  eclient -->|"HTTP on loopback"| engine
  edetect -->|"probes, 2 s each"| engine
  hwdetect -->|"runs or reads"| osinfo
  store -->|"reads, writes"| cfg
  lock -->|"flock, process id"| lockfile

  apiclient ==>|"HTTPS"| caddy
  ws ==>|"wss /agent/connect,<br/>Bearer box token"| caddy
  caddy -->|"reverse_proxy,<br/>flush_interval -1"| gw

  classDef ext fill:#e8eef8,stroke:#4a6a9a,color:#1c1814
  classDef data fill:#f6ecd6,stroke:#a07a2a,color:#1c1814
  classDef person fill:#efe8dc,stroke:#6b5a48,color:#1c1814
  class engine,osinfo,caddy,gw ext
  class cfg,lockfile data
  class producer person
```

### What each box is

| Box | What it does | Code |
|---|---|---|
| CLI commands | Reads the command and its flags, turns Ctrl-C and SIGTERM into a cancelled context, and calls Enroll, Run or Status | `cmd/ct-agent/main.go:45-133` |
| Enroll | Detects the engine and the hardware, asks which model to share, redeems the code, prints the confirmation code, polls for the box token, saves the config | `internal/agent/agent.go:503-650` |
| Status | Prints the saved box, server, API address, shared models, the engine's state and the box's status on the gateway | `internal/agent/agent.go:654-704` |
| Run loop and connection | Loads the config, takes the lock, detects the engine at start and builds the card (`prepare`), dials, sends `hello`, serves frames, pings every 15 s, reconnects with backoff, rereads the config after a refused token and takes a new enrollment for the same box from it (`reload`, which reads the engine again when the models or the engine address changed) | `internal/agent/agent.go:728-1165` |
| Address checks | `checkServer` accepts `https`, or `http` to a loopback host; `checkEngineURL` accepts `http` to a loopback IP and refuses host names, `localhost` included | `internal/agent/agent.go:233-270` |
| Gateway API client | `Env.call` through an `http.Client` with a 30 s timeout and no redirects; sets `User-Agent: ct-agent/<version>`; reads at most 1 MiB of an answer | `internal/agent/agent.go:176-178`, `:220`, `:289-329` |
| WebSocket client | `websocket.Dial` from `github.com/coder/websocket` v1.8.14 with the two headers; read limit 4 MiB | `go.mod:10`; `internal/agent/agent.go:1023-1041` |
| Frame codec | `proto.Codec`: `Send` writes one JSON text message under a mutex, so frames from many goroutines stay whole; `Recv` decodes one, and a malformed message ends the connection | `internal/proto/frame.go:97-131`; `internal/agent/agent.go:1120-1121` |
| Request allowlist | Matches the frame's method and path exactly; for chat, checks the body is a JSON object, names the model once as `model`, and names a shared model | `internal/agent/agent.go:1181-1191`, `:1285-1317`; `internal/proto/frame.go:67-95` |
| Ollama passthrough | Model list cut to the shared models; chat body forwarded byte for byte to the engine's `/v1/chat/completions`, answer streamed back in reads of up to 32 KiB; serves LM Studio, vLLM and llama-server the same way, and a native model's chat whose body holds a field the native chat would drop | `internal/agent/agent.go:1208-1271`, `:1308-1317`, `:1318-1365` |
| Native chat translation | For an Ollama model whose card turns thinking off, when the body holds only fields the native chat carries (`carriedNatively`): rebuilds the body for Ollama's `/api/chat` with `think: false`, then turns Ollama's answer back into OpenAI chat completion JSON or server-sent events | `internal/agent/ollama_native.go:132-217`, `:399-414`, `:447-469`, `:487-649` |
| Engine client | `engineClient`: its dialer refuses any address that is not a loopback IP; `Proxy: nil`; no redirects; 5 s dial timeout | `internal/agent/agent.go:272-286` |
| Engine detection | `engine.DetectAll` probes Ollama at `127.0.0.1:11434`, LM Studio at `:1234`, vLLM at `:8000` and llama-server or other OpenAI-compatible servers at `:8080` concurrently; `engine.DetectAt` probes one saved or `--engine` loopback address as Ollama, then as an OpenAI-shaped server, naming vLLM, llama-server, Strata or Pumas Library from its own replies (`owned_by` or `Server` header; a `Server` header naming Pumas wins over an `owned_by` that names a runtime behind it; LM Studio on port 1234, an OpenAI-compatible server elsewhere) and reading `max_model_len` or `context_length` when reported; from any OpenAI-shaped server it reads each `/v1/models` entry's `engine` (`{"name", "version"}`, or a bare name) and `capabilities` into the model, as ADR 0025 describes; Ollama models loaded in `/api/ps` sort ahead of unloaded models; every call has its own 2 s timeout | `internal/engine/engine.go` |
| Hardware detection | `hw.Detect` reads chip, memory, GPU (enumerating every NVIDIA GPU with VRAM on Linux, ordered by total VRAM descending), OS and architecture on macOS or Linux, and refuses other systems; `hw.Hostname` reads the computer's name. When the engine declares every shared model on the CPU (`"device": "cpu"` in `/v1/models`), the card leaves out the GPU and its cores (ADR 0026) | `internal/hw/hw_darwin.go`, `hw_linux.go`, `hw_other.go`, `hw.go` |
| Config store | Finds the default path, reads the file, writes it through a temporary file renamed into place | `internal/agent/agent.go:73-140` |
| Run lock | Takes an exclusive, non-blocking `flock` on `<config>.lock` on macOS and Linux, and writes the holder's process id and box into it | `internal/agent/lock_unix.go:14-35`; `internal/agent/lock_other.go:1-6` |
| Engine | Ollama, LM Studio, vLLM or llama.cpp's llama-server, at the addresses detection probes | `internal/engine/engine.go:21-24` |
| Operating system probes | `sysctl`, `system_profiler`, `sw_vers` and `scutil` on macOS; `/proc/cpuinfo`, `/proc/meminfo`, `/etc/os-release` and `nvidia-smi` on Linux | `internal/hw/hw_darwin.go:21-36`; `internal/hw/hw_linux.go:18-39`; `internal/hw/hw.go:91` |
| config.json | The settings file | `internal/agent/agent.go:83-90` |
| config.json.lock | The run lock's file | `internal/agent/agent.go:750`; `internal/agent/lock_unix.go:19` |
| Caddy | Terminates TLS for `communitytokens.org` and the box hosts | `deploy/Caddyfile:38-42`, `:50-57` |
| ct-gateway | Serves the enrollment and box routes and accepts the agent's WebSocket | `internal/gateway/api.go:90-105`; `internal/gateway/hub.go:299-403` |

### Where each arrow comes from

| From | To | What passes | Code |
|---|---|---|---|
| Producer | CLI commands | `ct-agent enroll CODE`, `run`, `status`, `version`, `help` | `cmd/ct-agent/main.go:54-71` |
| CLI commands | Enroll, Status, Run loop | the command | `cmd/ct-agent/main.go:114-127` |
| Enroll | Address checks | server and engine address | `internal/agent/agent.go:511`, `:532` |
| Status | Address checks | engine address | `internal/agent/agent.go:672` |
| Run loop | Address checks | saved server and engine address | `internal/agent/agent.go:737-743` |
| Enroll | Engine detection | `engine.Detect` | `internal/agent/agent.go:527` |
| Status | Engine detection | `engine.DetectAt` | `internal/agent/agent.go:674` |
| Run loop | Engine detection | `engine.DetectAt`, at start and again for a new enrollment that changes the models or the engine address | `internal/agent/agent.go:808`, `:995` |
| Enroll | Hardware detection | `hw.Detect`, `hw.Hostname` | `internal/agent/agent.go:538-542` |
| Run loop | Hardware detection | `hw.Detect`, `hw.Hostname` | `internal/agent/agent.go:832`, `:867` |
| Enroll | Gateway API client | redeem, then token polls every 2 s | `internal/agent/agent.go:578`, `:615-650` |
| Status | Gateway API client | `GET /api/boxes/{box}` | `internal/agent/agent.go:689` |
| Enroll | Config store | reads an old token, saves the new config | `internal/agent/agent.go:575`, `:600-601` |
| Status | Config store | reads | `internal/agent/agent.go:659` |
| Run loop | Config store | reads at start and after a refused token | `internal/agent/agent.go:733`, `:966`, `:973` |
| Run loop | Run lock | takes before serving, naming the box in the lock file | `internal/agent/agent.go:750-758` |
| Enroll, Run loop | Engine client | `/api/show`; the native chat check, in `run` only | `internal/agent/agent.go:559-566`, `:813`, `:824`, `:848`; `internal/agent/ollama_native.go:451-469` |
| Run loop | WebSocket client | dials within 15 s | `internal/agent/agent.go:1023-1027` |
| Run loop | Frame codec | `hello`, `ping`, `pong`; reads every frame | `internal/agent/agent.go:1044-1047`, `:1102`, `:1130`, `:1120` |
| Frame codec | WebSocket client | one frame per text message | `internal/proto/frame.go:106-123` |
| Run loop | Request allowlist | each `req` frame, in its own goroutine | `internal/agent/agent.go:1134-1150` |
| Request allowlist | Ollama passthrough | model list; chat for other shared models, and for a native model whose body holds a field the native chat drops | `internal/agent/agent.go:1183-1186`, `:1318` |
| Request allowlist | Native chat translation | chat for a native model, when the native chat carries every field of the body | `internal/agent/agent.go:1309-1311` |
| Request allowlist | Frame codec | refusals as `head`, `body`, `end` | `internal/agent/agent.go:1189`, `:1194-1205`, `:1287-1307` |
| Ollama passthrough | Engine client | `GET /v1/models`, `POST /v1/chat/completions` | `internal/agent/agent.go:1211-1216`, `:1321-1327` |
| Native chat translation | Engine client | `POST /api/chat` | `internal/agent/ollama_native.go:501-507` |
| Ollama passthrough, Native chat translation | Frame codec | `head`, `body`, `end` or `error` | `internal/agent/agent.go:1070-1074`, `:1238-1246`, `:1280`, `:1333-1362`; `internal/agent/ollama_native.go:522-639` |
| Engine client | Engine | HTTP on a loopback address | `internal/agent/agent.go:274-286` |
| Engine detection | Engine | `/api/version`, `/api/tags`, `/api/ps`, `/api/show`, or `/v1/models` on the other three (and `/version` or `/props`) | `internal/engine/engine.go:115`, `:131`, `:191`, `:236`, `:312` |
| Hardware detection | Operating system probes | runs or reads | `internal/hw/hw_darwin.go:21-31`; `internal/hw/hw_linux.go:18-32`; `internal/hw/hw.go:91` |
| Config store | config.json | reads and writes | `internal/agent/agent.go:95`, `:111-139` |
| Run lock | config.json.lock | `flock`, writes the process id | `internal/agent/lock_unix.go:19-33` |
| Gateway API client | Caddy | HTTPS | `internal/agent/agent.go:309`; `deploy/Caddyfile:38-42` |
| WebSocket client | Caddy | `wss /agent/connect` with the box token | `internal/agent/agent.go:1019-1026` |
| Caddy | ct-gateway | `reverse_proxy 127.0.0.1:8080`, `flush_interval -1` | `deploy/Caddyfile:39-40`, `:54-55` |

## What the allowlist passes to the engine

Every request from the gateway goes through these checks before the engine sees it. Red boxes are answers the agent writes itself; the engine never receives those requests. The gateway sends `POST /v1/chat/completions` alone, so the dotted `GET /v1/models` branch is agent code the gateway never reaches: the gateway answers a consumer's model list itself and sends the agent nothing for it (`internal/gateway/proxy.go:233-235`, `:257-258`, `:267-268`).

```mermaid
flowchart TB
  req["req frame from the gateway<br/>id, method, path, body"]
  route{"method and path"}
  list["Engine GET /v1/models<br/>answer cut to the shared models"]
  r404["404 not found<br/>prints refused method and path"]
  obj{"body is a JSON object?"}
  once{"model key appears once,<br/>spelled model?"}
  named{"model named?"}
  shared{"model is shared?"}
  nat{"model in the native map?"}
  carried{"body holds only fields<br/>the native chat carries?"}
  fwd["Engine POST /v1/chat/completions<br/>body forwarded byte for byte"]
  tr["Translate for Ollama /api/chat<br/>think false, listed fields only"]
  api["Engine POST /api/chat"]
  r400a["400 request body must be a JSON object"]
  r400b["400 request must name the model once"]
  r400c["400 model is required"]
  r400d["400 model not shared"]
  r400e["400 with the translation's reason"]
  eng["Engine on a loopback address<br/>through the engine client"]

  req --> route
  route -.->|"GET /v1/models,<br/>never sent by the gateway"| list
  route -->|"POST /v1/chat/completions"| obj
  route -->|"anything else"| r404
  obj -->|"no"| r400a
  obj -->|"yes"| once
  once -->|"no"| r400b
  once -->|"yes"| named
  named -->|"no"| r400c
  named -->|"yes"| shared
  shared -->|"no"| r400d
  shared -->|"yes"| nat
  nat -->|"no"| fwd
  nat -->|"yes"| carried
  carried -->|"yes"| tr
  carried -->|"no: tools, response_format,<br/>think, images and the like"| fwd
  tr -->|"refused"| r400e
  tr -->|"translated"| api
  list -.-> eng
  fwd --> eng
  api --> eng

  classDef ext fill:#e8eef8,stroke:#4a6a9a,color:#1c1814
  classDef refuse fill:#f6e0de,stroke:#9a1c1d,color:#1c1814
  class eng ext
  class r404,r400a,r400b,r400c,r400d,r400e refuse
```

| Method and path in the `req` frame | Engine call | Conditions | Code |
|---|---|---|---|
| `GET /v1/models`, which the gateway never sends | `GET <engine>/v1/models` | The answer keeps only entries whose `id` is a shared model; other fields stay | `internal/agent/agent.go:1183-1184`, `:1208-1271`; `internal/gateway/proxy.go:233-235` |
| `POST /v1/chat/completions`, model in the native map | `POST <engine>/api/chat`, body rebuilt | Body is a JSON object; `model` appears once, spelled `model`; the model is non-empty and shared; every field of the body is one the native chat carries (`carriedNatively`) | `internal/agent/agent.go:1285-1317`; `internal/agent/ollama_native.go:487-507` |
| `POST /v1/chat/completions`, other shared models | `POST <engine>/v1/chat/completions`, body byte for byte, `Content-Type: application/json` | Same checks; a native model's chat comes here when its body holds a field the native chat drops, and the agent prints `request N: <model>, through Ollama's OpenAI-compatible API: the native chat cannot carry the whole request` | `internal/agent/agent.go:1318-1327` |
| `POST` to an endpoint the named model does not serve | none | The model's engine named its capabilities (ADR 0025) and the endpoint is not among them after `--allow-endpoints`; answers 404 `model <name> does not serve <endpoint> on this box; it serves <capabilities>`, which the unified router fails over on (ADR 0016) | `internal/agent/agent.go`, `servesEndpoint` |
| Anything else | none | Prints `refused "<m>" "<p>": only the model list and chat completions are shared`; answers 404 `not found` | `internal/agent/agent.go:1187-1189` |

The agent reads `id`, `m`, `p` and `b` of a `req` frame and ignores `h` (`internal/agent/agent.go:1181-1191`, `:1285-1321`). The exact refusal messages are in `internal/agent/agent.go:1287-1307`; `request must name the model once, as "model"` is the full text of the second.

### Which models take the native path

An Ollama model goes native when Ollama's `/api/show` lists the capability `thinking`, which puts `think_off: {"think":false}` on its card (`internal/agent/agent.go:338-367`; `internal/agent/ollama_native.go:406-414`). When `run` starts with at least one native model, the agent asks the engine once whether it serves native chat: `POST /api/chat` with the body `{}`, which names no model, within 5 s (`internal/agent/agent.go:846-849`; `internal/agent/ollama_native.go:451-469`). A 4xx answer whose JSON body carries an `error` text counts as "native chat served". When the engine gives no answer, a closed connection or silence for 5 s, the agent asks once more after 1 s (`internal/agent/agent.go:876-882`). Any other answer gets no second check. The one result applies to every native model at once: unless the check counts as served, every native model leaves the native map and uses the passthrough (`internal/agent/agent.go:850-863`, `:883-889`). `enroll` asks no such question: its card's context is the figure engine detection read, the Modelfile's `num_ctx` or `/api/ps` for a model already loaded, else the model's maximum, which is also what `run`'s first `hello` carries (`internal/agent/agent.go:563-572`, `:850-859`). LM Studio, vLLM and llama-server models always use the passthrough (`internal/agent/ollama_native.go:409`; `internal/agent/agent.go:340-342`). A comment records why the native path exists: in the Ollama version the team tested (0.40.21), `/v1/chat/completions` ignored `{"think":false}` while `/api/chat` honoured `"think": false` (`internal/agent/ollama_native.go:3-13`).

The translation writes every key of the native body itself: `model`, each message's `role` and text content, `stream`, `think: false`, `options` (`num_predict` from the smaller valid `max_tokens` or `max_completion_tokens`, else 4096; `num_ctx` only when the model's own Modelfile sets one, and none otherwise, which leaves the size to Ollama, since a larger figure would reload the model with a bigger cache than the computer may hold; `temperature`, `top_p`, `seed`, `stop` when present) and `keep_alive` from `--keep-alive` (`internal/agent/ollama_native.go:38-189`, `:494-496`). Other caller keys are dropped. A message part other than text, an image for example, is refused with 400 (`internal/agent/ollama_native.go:191-217`).

A chat for a native model takes this path only when its body holds nothing the translation would drop. `carriedNatively` accepts `model`, `messages`, `max_tokens`, `max_completion_tokens`, `temperature`, `top_p`, `seed`, `stop` and `stream`; three more fields in the form the native chat gives anyway (`stream_options` asking for usage alone, `n` of 1 and `think: false`, which the gateway adds from the card when the caller sets neither `think` nor `reasoning_effort`); and messages made of a role and text or text parts. A null counts as left out. Any other field, such as `tools`, `response_format`, a `think` of true or a `reasoning_effort` the caller set, or `logprobs`, or an image part, sends the request through the passthrough unchanged, with the model's thinking left on (`internal/agent/ollama_native.go:58-130`; `internal/agent/agent.go:1308-1317`). A body the translation refuses as malformed counts as carried, so the caller gets the translation's 400. Qwen-family models sometimes open an answer with a stray `</think>` or an empty `<think></think>` block; the agent strips both, and the space after them, and passes a thinking block with words in it through (`internal/agent/ollama_native.go:288-342`).

## One chat request inside the agent

This follows one streamed chat through the agent's parts. [5-dynamic-chat-call.md](5-dynamic-chat-call.md) follows the same call from the consumer's side through the gateway.

```mermaid
sequenceDiagram
  autonumber
  participant gw as Gateway, through Caddy
  participant codec as Frame codec
  participant serve as Run loop, serve
  participant allow as Request allowlist
  participant path as Passthrough or native translation
  participant ec as Engine client
  participant eng as Engine on a loopback address

  gw->>codec: req frame with id, method, path, body
  codec->>serve: decoded frame
  serve->>allow: new goroutine with its own context, stored by id
  allow->>path: allowed path, shared model
  path->>ec: POST /v1/chat/completions or POST /api/chat
  ec->>eng: HTTP, loopback IPs only
  eng-->>path: status, then the answer as it is generated
  path->>codec: head frame with status and Content-Type
  codec->>gw: head
  loop each piece of the answer
    path->>codec: body frame
    codec->>gw: body
  end
  path->>codec: end frame
  codec->>gw: end
  Note over path,codec: Native path: one body frame per server-sent event, closing with data: [DONE]
  opt the gateway closes the call before the agent finished
    gw->>codec: cancel frame with the same id
    codec->>serve: decoded frame
    serve->>path: cancels that request's context
    path->>ec: aborts the engine call, which closes the engine connection
  end
```

| Step | Code |
|---|---|
| 1 to 3: frame read, goroutine started, context stored by `id`; a reused `id` cancels the older request | `internal/agent/agent.go:1118-1150` |
| 4: allowlist | `internal/agent/agent.go:1181-1191`, `:1285-1317` |
| 5 to 7: engine call through the loopback-only client, and the engine's answer | `internal/agent/agent.go:1321-1332`, `:274-286`; `internal/agent/ollama_native.go:501-512` |
| 8 to 13: `head`, `body` reads of up to 32 KiB, `end`; each write has a 10 s timeout and the codec's mutex | `internal/agent/agent.go:1070-1074`, `:1333-1362`; `internal/proto/frame.go:106-114` |
| Native note: `head` 200 `text/event-stream`, one `body` per event, `data: [DONE]`, `end` | `internal/agent/ollama_native.go:596-637` |
| 14 to 17, cancel: the gateway sends it when it closes a stream the agent is still working on | `internal/gateway/hub.go:713-733`; `internal/agent/agent.go:1151-1157`, `:1332` |
| An engine failure sends an `error` frame instead, unless the request was cancelled | `internal/agent/agent.go:1273-1281` |

Each request runs in its own goroutine; the agent sets no limit of its own on how many run at once, and the gateway's two slots per box bound them (`internal/agent/agent.go:1142-1150`; `internal/gateway/hub.go:97`). The agent prints model names, status codes, token counts and timings for each request; prompt and answer text stay off its output (`internal/agent/agent.go:1210`, `:1320`, `:1364`; `internal/agent/ollama_native.go:499`, `:520`).

## Frames the agent sends and reads

One frame per WebSocket text message, as JSON; every key except `t` is left out when empty (`internal/proto/frame.go:16-26`, `:97-123`).

| Type | Direction | Carries | Agent code |
|---|---|---|---|
| `hello` | agent to gateway | `card`: hostname, hardware, engine, shared models (each with its own `engine` and `capabilities` when the engine names them, ADR 0025), the box's capabilities (the probed endpoints after `--allow-endpoints`, narrowed to what the shared models serve when each names its own, ADR 0025), agent version | `internal/agent/agent.go:867`, `:1044` |
| `hello` (later) | agent to gateway | `card` with the shared models a rescan found, after `--allow-endpoints`, and the box's capabilities narrowed to them again; sent after a rescan (SIGHUP or a `--rescan-every` tick) when the set changed, at least 10 s after the last card | `internal/agent/agent.go` (`serve`, `rescan`) |
| `welcome` | gateway to agent | `h: {"box": <name>}`; the agent reads only `t` | `internal/agent/agent.go:1047-1055` |
| `req` | gateway to agent | `id`, `m` (method), `p` (path), `h`, `b` (body, base64 in JSON); the gateway sends `m` `POST`, `p` `/v1/chat/completions` and `h: {"Content-Type": "application/json"}` | `internal/agent/agent.go:1134-1150`; `internal/gateway/proxy.go:257-258` |
| `head` | agent to gateway | `id`, `s` (status), `h: {"Content-Type": ...}` | `internal/agent/agent.go:1333-1337`; `internal/agent/ollama_native.go:531`, `:596` |
| `body` | agent to gateway | `id`, `b` | `internal/agent/agent.go:1347`; `internal/agent/ollama_native.go:599` |
| `end` | agent to gateway | `id` | `internal/agent/agent.go:1360`; `internal/agent/ollama_native.go:635` |
| `error` | agent to gateway | `id`, `e`: `engine unavailable`, `engine stopped mid-answer`, or `engine sent an answer ct-agent cannot read` | `internal/agent/agent.go:1280`; `internal/agent/ollama_native.go:606`, `:645` |
| `cancel` | gateway to agent | `id` | `internal/agent/agent.go:1151-1157` |
| `ping` | both ways | `t` | `internal/agent/agent.go:1102`, `:1125` |
| `pong` | both ways | `t` | `internal/agent/agent.go:1130` |

The card holds no secret (`internal/proto/frame.go:28-65`). Frame types the agent does not handle are ignored (`internal/agent/agent.go:1124-1158`).

## Commands and flags

`cmd/ct-agent/main.go` reads the command from the first argument (`cmd/ct-agent/main.go:51`, `:59`). Flags may come before or after the positional argument: `enroll CODE --model NAME` and `enroll --model NAME CODE` both work (`cmd/ct-agent/main.go:135-149`). The installer runs `ct-agent enroll "<code>" --server "<server>"`, then `exec ct-agent run`, both with standard input from `/dev/null` (`deploy/install.sh:118`, `:120`); [4-deployment.md](4-deployment.md) covers the installer.

| Command | Positional arguments | Flags | What it does | Network calls | Code |
|---|---|---|---|---|---|
| `enroll CODE` | exactly 1 | `--config`, `--server`, `--engine`, `--model`, `--no-save-token`, `--token-stdin`, `--token-fd`, `--engine-key-fd`, `--json` | Enrolls this computer with the code from the page; [5-dynamic-enrollment.md](5-dynamic-enrollment.md) has the steps | `POST /api/enroll/redeem`, `GET /api/enroll/token` every 2 s; the engine on loopback | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `configure` | none | `--config`, `--engine`, `--model`, `--engine-key-fd`, `--json` | Updates the saved `engine_base_url`, `models` and `share_all` in `config.json` while keeping `server`, `box` and `token` unchanged, requiring no new enrollment code; the next `ct-agent run` publishes the refreshed card in its opening `hello` | the engine on loopback | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `run` | none | `--config`, `--keep-alive`, `--token-stdin`, `--token-fd`, `--engine-key-fd`, `--events`, `--drain-timeout` | Serves the box until Ctrl-C or SIGTERM | WebSocket `/agent/connect`; the engine on loopback | `cmd/ct-agent/main.go:41`, `:107`, `:120-121`; `internal/agent/agent.go:728-1165` |
| `status` | none | `--config`, `--json` | Prints the box, server, API address, shared models, engine, where run gets the box token and the box's status on the gateway | `GET /api/boxes/<box>`; the engine on loopback | `cmd/ct-agent/main.go:42`, `:107`, `:122-126`; `internal/agent/agent.go:654-704` |
| `version`, `--version` | | `--json` | Prints `ct-agent <Version> (<Revision>)`, or with `--json` a `version` line | none | `cmd/ct-agent/main.go:64-66` |
| `help`, `-h`, `-help`, `--help` | | | Prints the usage text to standard output | none | `cmd/ct-agent/main.go:61-63` |
| (no command) | | | Prints the usage text to standard error, exit 2 | none | `cmd/ct-agent/main.go:55-58` |
| anything else | | | Prints `ct-agent: unknown command "<x>"` and the usage text, exit 2 | none | `cmd/ct-agent/main.go:67-71` |

| Flag | Commands | Default | Meaning | Code |
|---|---|---|---|---|
| `--config PATH` | enroll, configure, run, status | `~/.communitytokens/config.json` | The settings file | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `--server URL` | enroll | `https://communitytokens.org` | The gateway's address: `https`, or `http` to a loopback host; no user, query, fragment, or path other than `/` | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `--engine URL` | enroll, configure | empty | Loopback port (`8080`, `:8080`) or address (`http://127.0.0.1:<port>` or `http://[::1]:<port>`) of the local engine; host names are refused, because `ct-agent` forwards only to loopback IPs on this computer | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `--model NAME` | enroll, configure | empty | The model to share, matching exact name or `<name>:latest` when `<name>` carries no tag; without it the command lists the engine's models (loaded models first) and asks `Share which model? [1]` | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `--engine-key-fd N` | enroll, configure, run | none | Reads the engine's key from the first line of inherited descriptor `N` (macOS and Linux) and sends it as `Authorization: Bearer <key>` on every request to the engine, from detection and from the relay, and on no other request; never printed or saved; enroll and configure need `--engine` with it; descriptors 1 and 2 exit 2; `status` has no such flag and probes without a key (ADR 0022) | `cmd/ct-agent/main.go`; `cmd/ct-agent/secret.go`; `internal/agent/agent.go`; `internal/engine/engine.go` |
| `--keep-alive DURATION` | run | `30m` | How long Ollama keeps a natively served model loaded after each call; `0` sends none and leaves Ollama's own setting; models on the passthrough keep the engine's own setting, and the start lines say which is which; a negative value exits 2 | `cmd/ct-agent/main.go:85-90`, `:102-106`; `internal/agent/agent.go:53`; `internal/agent/ollama_native.go:494-496` |
| `--no-save-token` | enroll | off | Saves `config.json` without the box token, with `token_from_supervisor: true`, and prints the token once on standard output, on its own line, as `ct-box-token: <token>`, for the program that ran enroll to keep (ADR 0021); with `--json` the token is the `enrolled` line's `box_token` instead, and the human lines on standard error leave it out | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `--token-stdin` | enroll, run | off | Reads the box token from the first line of standard input, trimmed. `run` serves with it in place of a saved token; `enroll` sends it as `box_token`, the proof of possession for a taken name. The token stays in memory: the agent writes it to no file and prints it nowhere (ADR 0021) | `cmd/ct-agent/main.go`, `cmd/ct-agent/secret.go` |
| `--token-fd N` | enroll, run | unset | As `--token-stdin`, from the first line of inherited descriptor `N`, which the agent then closes. Descriptors 1 and 2 exit 2; a descriptor that is not open exits 1. macOS and Linux only; another system exits 1 and names `--token-stdin` | `cmd/ct-agent/secret_fd_unix.go`, `cmd/ct-agent/secret_fd_other.go` |
| `--json` | enroll, configure, status, version | off | Writes JSON lines on standard output, the last one the result or an error line; human text goes to standard error; enroll and configure ask nothing and need `--model`. [JSON output for a supervisor](#json-output-for-a-supervisor) has the lines | `cmd/ct-agent/main.go`; `internal/agent/event/event.go` |
| `--events json` | run | off | Writes one JSON line per event on standard output and moves the human lines to standard error | `cmd/ct-agent/main.go`; `internal/agent/event/event.go` |
| `--drain-timeout DURATION` | run | `30s` | After SIGTERM, how long the calls in flight may finish before run stops them; a negative value exits 2 | `cmd/ct-agent/main.go`; `internal/agent/agent.go` |
| `-h`, `-help`, `--help` after a command | enroll, run, status | | Prints that command's usage to standard output, exit 0 | `cmd/ct-agent/main.go:75-77`, `:91-98` |

A flag given to a command that does not define it fails with `flag provided but not defined`, exit 2 (`cmd/ct-agent/main_test.go:119`).

| Case | Exit code | Code |
|---|---|---|
| Success, help, version | 0 | `cmd/ct-agent/main.go:62-66`, `:132` |
| Ctrl-C during `run`: the WebSocket closes with reason `ct-agent stopped`, engine calls are aborted, and `run` returns | 0 | `cmd/ct-agent/main.go` (`watchSignals`); `internal/agent/agent.go` (`serve`) |
| SIGTERM during `run`: new calls get 503 `box is shutting down`, the calls in flight finish for up to `--drain-timeout` (30 s), any still running are aborted, then the WebSocket closes with reason `ct-agent stopped` and `run` returns | 0 | `cmd/ct-agent/main.go` (`watchSignals`); `internal/agent/agent.go` (`serve`) |
| SIGTERM to `enroll`, `configure` or `status` | stops it as Ctrl-C does | `cmd/ct-agent/main.go` (`watchSignals`) |
| A second Ctrl-C, or any signal after a SIGTERM to `run` | stops at once; one more ends the program at once | `cmd/ct-agent/main.go` (`watchSignals`) |
| Missing or unknown command, flag error, wrong count of positional arguments, negative keep-alive or drain timeout, `--events` other than `json`, both `--token-stdin` and `--token-fd`, `--token-fd` or `--engine-key-fd` below 0 or naming standard output or error | 2 | `cmd/ct-agent/main.go:57`, `:70`, `:100`, `:105`, `:110` |
| `status` with no configuration | 1 | `cmd/ct-agent/main.go:124-126` |
| Any other error from enroll, run or status, printed as `ct-agent: <error>` | 1 | `cmd/ct-agent/main.go:128-131` |

With `--json` or `--events json` the exit code follows the error line's code instead: [Error codes and exit codes](#error-codes-and-exit-codes) lists them. Without those flags the codes stay 0, 1 and 2, as `install.sh` expects.

## JSON output for a supervisor

A program that runs `ct-agent`, such as a model manager that starts and stops it beside its own engine, reads JSON lines on standard output. `--json` on `enroll`, `configure`, `status` and `version`, and `--events json` on `run`, turn them on. Standard output then holds JSON lines and nothing else; the human lines go to standard error unchanged. The shapes live in one file, `internal/agent/event/event.go`, and `internal/agent/event/event_test.go` pins every field name. ADR 0023 records the decision.

Every line is one JSON object that opens with three fields:

| Field | Type | Meaning |
|---|---|---|
| `v` | number | The schema version, 1. A later release may add fields and types under version 1; a rename or a removal takes a new version |
| `type` | string | The line's type, from the tables below |
| `time` | string | When the line was written, RFC 3339 in UTC with milliseconds |

Lists are written as `[]` when empty. A field marked optional is left out when it has no value.

### Command results

| Command | Lines on standard output |
|---|---|
| `version --json` | one `version` line |
| `status --json` | one `status` line, or one `error` line |
| `configure --json --model NAME` | one `configured` line, or one `error` line |
| `enroll CODE --json --model NAME` | a `confirm` line, then an `enrolled` line; or an `error` line, after the `confirm` line when the failure came later |

| Type | Fields |
|---|---|
| `version` | `version`, `revision` |
| `status` | `box`, `server`, `api`, `models`, `allow_tools`, `allow_endpoints`, `vouched_only`, `engine` (an object: `url`, `answering`, and optional `name`, `version`, `missing`, `error`), `box_status` (the gateway's word for the box, such as `online`; empty when it gave none), optional `box_status_error`, `box_token_source` (`saved` in config.json, `supervisor` after `enroll --no-save-token`, or `missing`), `config` |
| `configured` | `box`, `config`, `engine` (an object: `name`, optional `version`, `url`), `models`, `allow_tools`, `allow_endpoints`, `vouched_only` |
| `confirm` | `confirm_code` (`XXX-XXX`), `expires_at` (RFC 3339, 10 minutes after redeem) |
| `enrolled` | `box`, `server`, `api`, `card`, `config`, `engine` (as in `configured`), `models`, `allow_tools`, `allow_endpoints`, `vouched_only`, and with `--no-save-token` the new `box_token` (ADR 0021) |
| `error` | `command`, `error` (a stable code), `message` (the text a person reads), `exit_code` |

The box token never appears in a line.

#### The confirmation code

Enrollment needs one act from the producer: typing the confirmation code on the page and pressing Confirm. The agent shows the code; it reads nothing back. With `--json`, enroll writes the code as the `confirm` line as soon as the gateway gives it, then waits up to 10 minutes for Confirm, polling as it does without the flag. A supervisor shows `confirm_code` to the producer beside the page and reads on until `enrolled` or `error`. With `--json`, enroll and configure open no terminal and read nothing from standard input, so `--model` must name the model, a comma-separated list or `all`. With no `--engine`, enroll looks on the usual ports and takes, without asking, the engine that has the model, else one with a model loaded, else the first one found, as it does with no terminal.

### Events of run

`run --events json` writes these lines as they happen. The last line of a run that ends without an error is `stopped`; a run that ends with an error writes an `error` line last.

| Type | When | Fields |
|---|---|---|
| `starting` | `run` took the configuration's lock | `box`, `server`, `config`, `agent_version`, `engine_url`, `models` (the models `config.json` shares) |
| `engine_detected` | `run` read the engine at start or after a new enrollment; or, with `recovered` true, a call reached the engine again after `engine_lost` | `engine` (`name`, optional `version`, `url`), `models` (the shared models the engine has), `capabilities` (the endpoints on the card), `recovered` |
| `engine_lost` | the engine did not answer at start (an `error` line follows), or a call could not reach it; written once until the engine answers again | `engine_url`, `reason` |
| `connected` | the gateway welcomed the agent: the box is online | `box`, `api`, `models` |
| `models_changed` | the shared models changed while `run` serves, when it reads the engine's model list again | `models` (the names shared now, `[]` for none), `count` (how many) |
| `disconnected` | the connection ended, or could not open | `reason`, `was_connected`, `token_refused` (the gateway refused the box token, and `run` reads `config.json` again), `retry_in_ms` (the wait before the next try) |
| `call` | one relayed call ended | see below |
| `shutting_down` | `run` began to stop | `mode` (`drain` after SIGTERM, `abort` otherwise), `in_flight` (calls running then), optional `drain_timeout_ms` |
| `stopped` | `run` is about to exit 0 | `box`, `reason`: `stopped` (Ctrl-C or a second signal), `drained` (every call finished), `drain_timeout` (the timeout stopped the rest), `already_serving` (another run serves this box from this configuration) |

A `call` line carries counts and timings, and never a word of a prompt or an answer:

| Field | Meaning |
|---|---|
| `request` | optional: the number in `run`'s `request N` lines; left out for a call refused before it got one |
| `endpoint` | the path the gateway sent, such as `/v1/chat/completions` |
| `model` | optional: the model the call named |
| `status` | optional: the HTTP status sent back to the gateway; left out when none was sent |
| `outcome` | `completed` (the engine's answer went back whole), `refused` (the agent answered itself and the engine never saw the call: a model not shared, a disabled endpoint, a call during a drain), `failed` (the call ended with an error frame) or `cancelled` (the gateway or a stop ended it first) |
| `error` | optional: the agent's own reason for a failed call, such as `engine unavailable` |
| `tokens_in`, `tokens_out` | optional: the engine's prompt and completion token counts; left out when the engine reported none, as the ledger leaves them empty |
| `duration_ms` | the time from the request reaching the agent to its end |

### Error codes and exit codes

| Code | Exit code | Meaning |
|---|---|---|
| `usage` | 2 | a command, flag or argument is wrong, including `--json` without `--model` on enroll or configure |
| `not_enrolled` | 3 | there is no `config.json` |
| `config_invalid` | 3 | `config.json` cannot be read or lacks what the command needs |
| `engine_address` | 4 | the engine address is not a loopback address |
| `engine_unavailable` | 4 | no engine answers |
| `model_unavailable` | 4 | enroll or configure: the engine lacks the model, or has none (`run` starts with no models instead) |
| `gateway_unreachable` | 5 | the gateway cannot be reached |
| `gateway_refused` | 5 | the gateway answered with an error, such as an unknown enrollment code |
| `token_refused` | 5 | the gateway no longer accepts the box token |
| `box_disabled` | 5 | the operator disabled the box |
| `confirm_timeout` | 5 | nobody pressed Confirm within 10 minutes |
| `locked` | 6 | another run serves another box from this configuration |
| `stopped` | 1 | a signal stopped the command before it finished |
| `internal` | 1 | anything else |

A code keeps its meaning; a later release may add codes.

### What the drain tells the gateway

The relay protocol has no frame that says a box is draining, and the gateway reads only `head`, `body`, `end`, `error`, `ping` and `hello` from an agent (`internal/gateway/hub.go`, `read`). During a drain the gateway keeps routing calls to the box, and the agent answers each new one with 503 `box is shutting down`. When the last call in flight ends, the agent closes the WebSocket with `ct-agent stopped`, and the box shows offline.

## The configuration file

| Property | Value | Code |
|---|---|---|
| Default path | `~/.communitytokens/config.json` | `internal/agent/agent.go:83-90` |
| Override | `--config PATH` | `cmd/ct-agent/main.go:78` |
| File mode | `0600`, set on the temporary file before anything is written | `internal/agent/agent.go:120-127` |
| Folder mode | `0700` when the folder is created | `internal/agent/agent.go:112-115` |
| Write method | JSON with two-space indent and a trailing newline, written to `.config-*.json` in the same folder, synced to disk, then renamed over the target | `internal/agent/agent.go:116-139` |
| Written by | `enroll`, after the producer presses Confirm | `internal/agent/agent.go:596-603` |
| Read by | `run` at start and after a refused token; `status`; `enroll`, to find an old token for the same server | `internal/agent/agent.go:733`, `:966`, `:973`, `:659`, `:575` |
| Missing file | `not enrolled: no configuration at <path>; run the command from communitytokens.org to enroll this computer` | `internal/agent/agent.go:96-99` |
| Incomplete file | `run` refuses one with an empty `box` or `models`. With no `token` and none from `--token-stdin` or `--token-fd`, `run` says how to supply one, naming `--no-save-token` when `token_from_supervisor` is set | `internal/agent/agent.go` |

| JSON key | Type | Secret | Meaning | Code |
|---|---|---|---|---|
| `server` | string | no | The gateway's address, as `scheme://host[:port]` | `internal/agent/agent.go:76`, `:600` |
| `box` | string | no | The box name the gateway assigned | `internal/agent/agent.go:77`, `:600` |
| `token` | string, left out when empty | **yes: the box token.** It lets this computer serve the box, and the agent prints it only once, at `enroll --no-save-token`, which leaves it out of the file | Sent as `Authorization: Bearer` on the WebSocket dial, and as `box_token` at a later redeem to the same server | `internal/agent/agent.go:74-78`, `:575-577`, `:1026` |
| `token_from_supervisor` | boolean, left out when false | no | Set by `enroll --no-save-token`: the file holds no `token`, and the supervisor of `ct-agent run` supplies it at each start. `status` then prints `Box token: supplied by the supervisor to ct-agent run (--token-stdin or --token-fd); not saved`, and `configure` accepts the file | `internal/agent/agent.go` |
| `models` | list of strings | no | The shared model names; enroll writes one | `internal/agent/agent.go:79`, `:600` |
| `engine_base_url` | string | no | The engine address enroll found, such as `http://127.0.0.1:11434` | `internal/agent/agent.go:80`, `:600` |

`status` and `enroll` print the config path and the box name; the token stays off the screen (`internal/agent/agent.go:607`, `:668-702`). `enroll --no-save-token` is the one exception, and prints it once for a supervisor (below).

### A supervisor keeps the box token

A program that starts and stops `ct-agent`, such as a desktop model manager, can keep the box token in its own secret store (ADR 0021):

1. It runs `ct-agent enroll CODE --no-save-token` and reads standard output. The one line that starts with `ct-box-token: ` carries the token to the end of the line; every other line is the usual enrollment text. `config.json` holds the rest of the configuration and `token_from_supervisor: true`.
2. At each start it runs `ct-agent run --token-stdin` and writes the token and a newline to the child's standard input, or passes a pipe as descriptor `N` and runs `ct-agent run --token-fd N`.
3. When the gateway refuses that token, `run` exits 1 with `the gateway refused the box token from the supervisor for <box>: enroll again, then restart ct-agent run with the new token`. It reads no token from the file in its place.
4. To enroll the same box again, the supervisor passes the token with `--token-stdin` or `--token-fd` to `enroll`, which sends it as `box_token`.

The agent takes no token from an environment variable, since another process of the same user can read a process's environment.

### The run lock file

| Property | Value | Code |
|---|---|---|
| Path | `<config path>.lock` | `internal/agent/agent.go:750` |
| Mode | `0600`, created when missing | `internal/agent/lock_unix.go:19` |
| Lock | `flock` exclusive and non-blocking, held until `run` returns or the process ends | `internal/agent/lock_unix.go:23`, `:34` |
| Contents | The holder's process id and box name, as `PID BOX`; a reader takes up to 128 bytes | `internal/agent/lock_unix.go:31-33` |
| Taken already, for the same box | `another ct-agent run (process <pid>) is already serving <box> from <path> and takes any new enrollment saved there, so this run ends here`, and the run returns success, so a second install command ends with exit 0 while the open run reads the new enrollment (`reload`) | `internal/agent/agent.go:750-753`, `:773-792` |
| Taken already, for another box | `another ct-agent run (process <pid>) is serving <old box> from <path>, which now names <box>: stop it, then run ct-agent run again` | `internal/agent/agent.go:786-788` |
| Taken already, with no box in the lock | The older text: `another ct-agent run (process <pid>) is already serving <box> from <path>: stop it first, since two runs on one box token knock each other offline`; the lock file of an agent older than this change names no box | `internal/agent/agent.go:790-791` |
| Platforms | macOS and Linux; a build for another system takes no lock | `internal/agent/lock_unix.go:1`; `internal/agent/lock_other.go:1-6` |

### Secrets the agent handles

| Item | Marker | Where it lives | How it travels | Code |
|---|---|---|---|---|
| Box token | **secret** | `token` in the config file, mode 0600; or, after `enroll --no-save-token`, the supervisor's own store, and the agent's memory while it runs | `Authorization: Bearer` header on the WebSocket dial; `box_token` in the redeem body when `--token-stdin` or `--token-fd` supplies it or the saved config is for the same server; the `ct-box-token:` line on standard output, once, at `enroll --no-save-token` | `internal/agent/agent.go:575-577`, `:1025-1026` |
| Enrollment code (`CODE`) | **secret** | Command-line argument | `code` in the redeem JSON body; `X-Enroll-Code` header on each token poll, kept out of the URL | `cmd/ct-agent/main.go:118`; `internal/agent/agent.go:574`, `:612-618` |
| Redeem secret | **secret** | Memory only, from the redeem answer | `X-Redeem-Secret` header on each token poll | `internal/agent/agent.go:585-589`, `:618` |
| Confirmation code | sensitive, short-lived | Printed as `XXX-XXX` for the producer to type on the page | Screen only | `internal/agent/agent.go:450-456`, `:592` |

Caddy's log filter deletes `Authorization`, `X-Redeem-Secret`, `X-Enroll-Code` and a `code` query parameter from logged requests (`deploy/Caddyfile:21-35`). [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md) covers the whole system's secrets.

## Timers and limits inside the agent

| Name | Value | Meaning | Code |
|---|---|---|---|
| `dialTimeout` | 15 s | WebSocket dial | `internal/agent/agent.go:59`, `:1023` |
| `welcomeTimeout` | 10 s | Send `hello` and receive `welcome` | `internal/agent/agent.go:60`, `:1043` |
| `sendTimeout` | 10 s | Each frame write while serving | `internal/agent/agent.go:61`, `:1070-1074` |
| `PingEvery` | 15 s | Heartbeat `ping` | `internal/agent/agent.go:191-193`, `:1087-1107` |
| `Silence` | 45 s | A gateway silent this long is treated as gone; the check runs at each heartbeat, so the close comes 45 to 60 s after the last frame | `internal/agent/agent.go:194-196`, `:1097-1101` |
| Reconnect delay | 1 s, doubling to a ceiling of 30 s | Resets to 1 s only after a connection that was welcomed and lasted 15 s | `internal/agent/agent.go:57`, `:67`, `:919-931` |
| `readLimit` | 4 MiB | Largest WebSocket message read | `internal/agent/agent.go:58`, `:1041` |
| `apiTimeout` | 30 s | Each gateway API call | `internal/agent/agent.go:62`, `:177` |
| `maxAPIBody` | 1 MiB | Gateway API answer read cap | `internal/agent/agent.go:63`, `:314` |
| `chunkSize` | 32 KiB | Passthrough read buffer, native reader buffer | `internal/agent/agent.go:66`, `:1342`; `internal/agent/ollama_native.go:600` |
| `maxEngineJSON` | 4 MiB | Read cap on engine JSON the agent parses: an `/api/show` answer, the model list (a branch the gateway does not reach), a native error answer, and a native non-streamed answer, which past the cap gets 502 `engine sent an answer ct-agent cannot read`. On the passthrough it limits the token meter's copy of a JSON answer; the passthrough forwards the whole answer whatever its size | `internal/agent/agent.go:64`, `:360`, `:1222`, `:1342-1351`, `:1385-1389`; `internal/agent/ollama_native.go:534`, `:559-568` |
| `maxSSELine` | 1 MiB | Longest line of a native stream; a longer line ends the answer with an `error` frame, `engine stopped mid-answer`. On the passthrough the token meter drops an unfinished line past this size; the passthrough forwards the stream whatever its line length | `internal/agent/agent.go:65`, `:1342-1351`, `:1401-1403`; `internal/agent/ollama_native.go:602`, `:641-646`, `:655-662` |
| `ShowWait` | 5 s | `/api/show` and the native chat check | `internal/agent/agent.go:197-199` |
| Engine dial timeout | 5 s | Engine client connect | `internal/agent/agent.go:275` |
| `probeTimeout` | 2 s | Each engine detection call | `internal/engine/engine.go:25`, `:89` |
| `PollEvery` | 2 s | Token polls during enroll | `internal/agent/agent.go:188-190` |
| `enrollWait` | 10 minutes | Token polling deadline | `internal/agent/agent.go:56`, `:616` |
| `nativeMaxTokens` | 4096 | `num_predict` when the request has no usable maximum; the gateway sets one, at most its answer cap | `internal/agent/ollama_native.go:38` |
| `DefaultKeepAlive` | 30 minutes | `run`'s default `--keep-alive` | `internal/agent/agent.go:53` |

## Where the messages and the code differ

The code decides in each case.

| Message or comment says | Code does | Code |
|---|---|---|
| A missing model "is not shared until it is back" | The engine is read at start, and again when a new enrollment changes the models or the engine address, so a model that comes back stays unshared until `run` starts again or such an enrollment arrives | `internal/agent/agent.go:819` against `:808`, `:814-844` |
| The engine must be "on 127.0.0.1" | Both the address check and the dialer accept any loopback IP: `127.0.0.0/8` and `::1` | `internal/agent/agent.go:264`, `:277` |
| The package comment says Run relays the two calls to the engine | For a native model the engine receives `POST /api/chat`. The agent accepts the two listed routes, and the gateway sends it the chat route alone, since it answers `GET /v1/models` itself | `internal/agent/agent.go:4-6` against `internal/agent/ollama_native.go:501` and `internal/gateway/proxy.go:233-235` |

## Source of truth

- `cmd/ct-agent/main.go`
- `cmd/ct-agent/main_test.go`
- `internal/agent/agent.go`
- `internal/agent/ollama_native.go`
- `internal/agent/lock_unix.go`
- `internal/agent/lock_other.go`
- `internal/proto/frame.go`
- `internal/engine/engine.go`
- `internal/hw/hw.go`
- `internal/hw/hw_darwin.go`
- `internal/hw/hw_linux.go`
- `internal/hw/hw_other.go`
- `go.mod`
- `deploy/Caddyfile`
- `deploy/install.sh`
- `internal/gateway/api.go`
- `internal/gateway/hub.go`
- `internal/gateway/proxy.go`

## Rescan on an interval or on SIGHUP

`ct-agent run` reads the engine's models when it starts. Most engines (vLLM, llama-server, Ollama run on its own) tell no one when their served models change, so `run --rescan-every DURATION` reads them again on that interval; it is off by default. On Linux and macOS a program that loads and unloads the engine's models can also send the run SIGHUP after a change for an instant rescan; Windows has no SIGHUP, so there the interval is the trigger. Each trigger runs the same rescan: it reads the engine's `/v1/models` once and shares the configured models it lists now (`rescan` in `internal/agent/agent.go`; `rescanSignal` in `cmd/ct-agent/main.go`).

- A configured model the engine no longer lists is withdrawn. The agent refuses its calls with 400 `model not shared: <name>`, and calls already running finish.
- A configured model the engine lists again returns, with the details engine detection reads.
- A returning model keeps its own engine and capabilities (ADR 0025). It passes `--allow-endpoints` as at start, so one that serves only left-out endpoints stays unshared; the relay refuses the others' calls to endpoints they do not serve, and the card's capabilities are narrowed to the shared models again. With `--engine-key-fd`, the rescan's requests carry the engine key as every other request to the engine does.
- A model the configuration does not name stays unshared.
- Each rescan reads every shared model's declared `device` again. When it changed, the agent sends a new card, and works out the card's GPU again: left out when every shared model is on the CPU, back when one is not (ADR 0026).
- When the set changed, the agent sends the new card in a later `hello`. The gateway takes such a hello at most once every 10 s (`Hub.CardEvery`), so the agent waits out the rest of those 10 s after the last card first. With `--events json` it also writes a `models_changed` line with the models shared now and their count.
- With no shared model left, the box stays online with no models and the log says so; the next rescan can bring them back.
- `run` starts the same way when the engine has none of the configured models at start: it logs `<engine> at <address> has none of the shared models (<names>)`, goes online with no models, and the next rescan after a model loads shares it.
- `enroll` and `configure` save the box when the engine answers but serves no model yet. They print `<engine> serves no model yet, so the box is saved with no models served` with what happens next. `enroll` sends a card with no models; the configured models are the names `--model` gives, unchecked, or none. `configure` without `--model` keeps the configured models. `run` with no configured models goes online with none and says to name them with `configure --model`. An engine that does not answer at all still stops both commands.
- When the engine does not answer, the shared set stays as it was and the log says why.
- A tick and a signal waiting together start one rescan, and triggers that come while a rescan waits count as one. A rescan that finds the same shared set sends no card.
- `--model all` on `enroll` or `configure` saves `"share_all": true` in `config.json`: `run` shares every model the engine lists, at start and on each rescan, and withdraws those it stops listing, even when the engine served none at enrolment. `models` still holds what the engine served then, which an agent that predates `share_all` shares instead. Explicit names save no such choice and clear one; `configure` without `--model` keeps it.
- `--rescan-every` takes any Go duration above 0 and refuses 0, a negative value or a non-duration with the reason. It has no floor of its own: however often it ticks, the agent sends at most one card every 10 s. It is a `run` flag only, as `--keep-alive` and `--slots` are; `configure` does not save it.
