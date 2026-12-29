// BrowserNode.exe: WebGPU + WebAssembly (WebLLM) worker supporting SmolLM2 and Qwen 2.5
// instruction-tuned chat models on the browser's GPU, plus Chrome built-in AI and a first-party
// CPU WebAssembly Llama2 fallback. Runs locally for anyone; community sharing requires a
// peer-vouched key or box owner key. WebLLM itself comes with the first model for the GPU
// (browser-node-engine.js).

// Mirror the worker's Cache.add() -> fetch() + Cache.put() + one-shot quota fallback for the
// main-thread WebGPU fallback path so multi-GB Hugging Face downloads never abort on quota.
if (typeof Cache !== "undefined" && Cache.prototype && typeof Cache.prototype.add === "function") {
  const origMatch = Cache.prototype.match;
  const ephemeral = new Map();
  Cache.prototype.add = async function addViaFetch(request) {
    const req = request instanceof Request ? request : new Request(request);
    const resp = await fetch(req);
    if (!resp.ok) {
      throw new TypeError("Failed to fetch " + req.url + " (" + resp.status + ")");
    }
    const buf = await resp.arrayBuffer();
    const ct = resp.headers.get("content-type") || "application/octet-stream";
    const mkResp = () => new Response(buf, {
      status: resp.status,
      statusText: resp.statusText,
      headers: { "content-type": ct },
    });
    try {
      await this.put(req, mkResp());
    } catch (e) {
      ephemeral.set(req.url, mkResp());
    }
  };
  Cache.prototype.match = async function matchWithFallback(request, options) {
    const url = typeof request === "string" ? request : request && request.url;
    if (url && ephemeral.has(url)) {
      const hit = ephemeral.get(url);
      ephemeral.delete(url);
      return hit;
    }
    return origMatch.call(this, request, options);
  };
}

document.addEventListener("DOMContentLoaded", () => {
  const { $, setText, say, call, poller } = window.CT;

  const WEBGPU_MODELS = new Set([
    "SmolLM2-360M-Instruct-q4f16_1-MLC",
    "Qwen2.5-0.5B-Instruct-q4f16_1-MLC",
    "Qwen2.5-1.5B-Instruct-q4f16_1-MLC",
    "SmolLM2-1.7B-Instruct-q4f16_1-MLC",
    "Qwen2.5-3B-Instruct-q4f16_1-MLC",
    "gemma-4-E2B-it-q4f16_1-MLC",
    "Qwen3.5-4B-q4f16_1-MLC",
    "Mistral-7B-Instruct-v0.3-q4f16_1-MLC",
    "Llama-3.1-8B-Instruct-q4f16_1-MLC",
    "DeepSeek-R1-Distill-Llama-8B-q4f16_1-MLC",
    "Qwen2.5-7B-Instruct-q4f16_1-MLC",
    "Qwen2.5-Coder-7B-Instruct-q4f16_1-MLC",
    "Qwen3-8B-q4f16_1-MLC",
    "Qwen3.5-9B-q4f16_1-MLC",
  ]);

  const CPU_CATALOG = {
    "stories15M-wasm": {
      label: "TinyStories 15M (CPU WASM)",
      weightsURL: "https://huggingface.co/karpathy/tinyllamas/resolve/main/stories15M.bin",
      tokURL: "https://raw.githubusercontent.com/karpathy/llama2.c/c02865df300f3bd9e567ce061000dc23bf785a17/tokenizer.bin",
      cacheName: "ct-browser-node-v1",
    },
  };

  // Audited minimal MVP WebAssembly module exporting dot(aPtr, bPtr, n) -> f32 over imported
  // linear memory env.mem, verified at startup and used by the CPU fallback transformer.
  const DOT_WASM_BODY = [
    0x02, 0x01, 0x7d, 0x01, 0x7f,
    0x02, 0x40,
    0x03, 0x40,
    0x20, 0x04, 0x20, 0x02, 0x4f, 0x0d, 0x01,
    0x20, 0x03,
    0x20, 0x00, 0x20, 0x04, 0x41, 0x02, 0x74, 0x6a, 0x2a, 0x02, 0x00,
    0x20, 0x01, 0x20, 0x04, 0x41, 0x02, 0x74, 0x6a, 0x2a, 0x02, 0x00,
    0x94, 0x92, 0x21, 0x03,
    0x20, 0x04, 0x41, 0x01, 0x6a, 0x21, 0x04,
    0x0c, 0x00,
    0x0b, 0x0b,
    0x20, 0x03,
    0x0b,
  ];
  const DOT_WASM_BYTES = new Uint8Array([
    0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
    0x01, 0x08, 0x01, 0x60, 0x03, 0x7f, 0x7f, 0x7f, 0x01, 0x7d,
    0x02, 0x0c, 0x01, 0x03, 0x65, 0x6e, 0x76, 0x03, 0x6d, 0x65, 0x6d, 0x02, 0x00, 0x01,
    0x03, 0x02, 0x01, 0x00,
    0x07, 0x07, 0x01, 0x03, 0x64, 0x6f, 0x74, 0x00, 0x00,
    0x0a, DOT_WASM_BODY.length + 2, 0x01, DOT_WASM_BODY.length, ...DOT_WASM_BODY,
  ]);

  let wasmKernel = null;
  let hasWebGPU = false;
  let detectedGPU = "Browser CPU";
  let builtInAvailable = false;
  // What the page asks of the browser's own model. availability() answers for the same options that
  // create() takes: https://developer.chrome.com/docs/ai/prompt-api
  const BUILT_IN = {
    expectedInputs: [{ type: "text", languages: ["en"] }],
    expectedOutputs: [{ type: "text", languages: ["en"] }],
  };
  // { kind, modelName, engineLabel, unload?, generate(messages, maxTokens, temp, onToken, signal) }.
  // generate returns { content, promptTokens?, completionTokens? }: a count its engine reported or
  // counted itself, undefined without one, never an estimate (ADR 0014). When signal aborts it ends
  // early, with what it has or an error.
  let activeEngine = null;
  let shareWS = null;
  let wakeLock = null;
  // The answer the engine is writing, null while it is idle: { ws, reqId, stop, ended }. A served call
  // has its socket and request id, and a local test has neither. stop is its AbortController, and
  // ended settles when the engine is done.
  let running = null;
  let loading = false; // a model is loading
  let joining = false; // a share is opening, up to the gateway's welcome
  let ownTab = ""; // the id of this tab while the pool has it
  let tested = false; // the model has answered a local prompt

  // syncButtons enables Run locally and Share this tab while the page has a model that no load is
  // about to replace. A step that is done has a lime number, the button of the next one is lime, and the
  // computer on the sill is awake while there is a model.
  function syncButtons() {
    const ready = !loading && !!activeEngine;
    $("bn-test-run").disabled = !ready;
    $("bn-share-start").disabled = !ready || joining;
    const done = { "bn-load-step": ready, "bn-test-step": ready && tested, "bn-share-step": !!ownTab };
    for (const id of Object.keys(done)) {
      $(id).classList.toggle("done", done[id]);
    }
    $("bn-load").classList.toggle("go", !activeEngine);
    $("bn-test-run").classList.toggle("go", ready && !tested && !ownTab);
    $("bn-share-start").classList.toggle("go", ready && tested);
    $("bn-pc").classList.toggle("lit", ready);
    if (ready) {
      $("bn-share-how").open = true; // now there is something to share
    }
  }

  // A link to the third step opens what lies folded in it.
  const openShare = () => {
    if (location.hash === "#bn-share-step") {
      $("bn-share-how").open = true;
    }
  };
  openShare();
  window.addEventListener("hashchange", openShare);

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }

  function addLog(line) {
    const logEl = $("bn-log");
    if (!logEl) return;
    const now = new Date().toLocaleTimeString("en-CA", { hour12: false });
    logEl.prepend(el("li", "", now + " · " + line));
    while (logEl.childElementCount > 40) {
      logEl.removeChild(logEl.lastElementChild);
    }
  }

  // cap shows what the browser can do: its words, and a shape for them out of frame.css.
  function cap(id, words, shape) {
    setText($(id), words);
    $(id).className = shape ? "mark " + shape : "";
  }

  // ---- The model that somebody chooses ----

  const chosen = () => document.querySelector('[name="bn-model"]:checked');

  // The note beside the button says what the first load of the model that is chosen downloads. NOTES are the words
  // for the choices that are not from Hugging Face, or not from there alone.
  const FROM_THE_HUB = $("bn-load-note").textContent;
  const NOTES = {
    "browser-ai": "The browser brings its own model, and may download it first.",
    "local-bin-wasm": "Pick both files first. They stay on this computer.",
    "stories15M-wasm": "The first load downloads ~61 MB. The model comes from Hugging Face and its word list from GitHub, and this browser keeps both for the next time while it has room.",
  };

  // Two choices download nothing of ours, so their rows have no size and their notes no place for one.
  const firstLoad = (words) => words.replace(/~[\d.]+ [MG]B/, () => chosen().closest(".row").querySelector(".first").textContent);

  function showChoice() {
    const choice = chosen().value;
    $("bn-local-files").hidden = choice !== "local-bin-wasm";
    const row = chosen().closest(".row");
    setText($("bn-picked").querySelector("b"), row.querySelector("b").textContent);
    setText($("bn-picked").querySelector("span"), row.closest("ul").previousElementSibling.textContent + ".");
    setText($("bn-load-note"), firstLoad(NOTES[choice] || FROM_THE_HUB));
  }

  // pickForCPU chooses the model that runs without a GPU, so that the first press works in this browser too.
  // It leaves a choice that somebody has made alone.
  function pickForCPU() {
    if (!chosen().defaultChecked) return;
    const small = document.querySelector('[value="stories15M-wasm"]');
    const list = small.closest(".models");
    small.checked = true;
    list.scrollTop += small.closest(".row").getBoundingClientRect().bottom - list.getBoundingClientRect().bottom + list.clientTop;
    showChoice();
    setText($("bn-load-note"), firstLoad("WebGPU is unavailable here, so a small model for the CPU is chosen. The first load downloads ~0 MB. It goes on with a story that you begin."));
    const prompt = $("bn-test-prompt");
    if (prompt.value === prompt.defaultValue) prompt.value = "Once upon a time, a computer";
  }

  // What the console says before the first answer.
  const LOAD_FIRST = $("bn-test-out").textContent;
  const RUN_IT = "The model is awake. Press Run locally, and it answers here.";

  // ---- The wait for a model ----

  // While a model loads, what loads now, how much of it there is and how long it has taken stand in place of
  // the list. Each figure is the engine's own or was counted here, and one that nobody gives is a dash. Only
  // the first and the last word of a load go to #bn-load-status, which a screen reader reads aloud.
  const wait = { began: 0, shows: 0, ticks: 0, mb: 0, fetched: false };

  // lasted is a time in words. Under a minute it has tenths when fine is set.
  function lasted(ms, fine) {
    const s = Math.floor(ms / 1000);
    if (fine && ms < 100) return "under 0.1 s";
    if (s >= 60) return Math.floor(s / 60) + " min " + (s % 60) + " s";
    return (fine ? (ms / 1000).toFixed(1) : s) + " s";
  }

  // waitSays writes what loads now, its size in MB as far as it has come, and which part of it that is, from
  // 0 to 1. Without a part the bar only says that something is under way.
  function waitSays(now, mb, part) {
    const known = typeof part === "number" && part >= 0 && part <= 1;
    const size = [mb ? window.CT.num(mb) + " MB" : "", known ? Math.floor(part * 100 + 1e-6) + "%" : ""];
    setText($("bn-wait-now"), now);
    setText($("bn-wait-size"), size.filter(Boolean).join(", ") || "–");
    if (known) $("bn-bar").value = part;
    else $("bn-bar").removeAttribute("value");
    if (mb) wait.mb = mb;
  }

  function beginWait() {
    const time = () => setText($("bn-wait-time"), lasted(performance.now() - wait.began));
    Object.assign(wait, { began: performance.now(), mb: 0, fetched: false });
    setText($("bn-wait-title"), "Loading " + chosen().closest(".row").querySelector("b").textContent);
    setText($("bn-load-took"), "");
    waitSays("Getting ready");
    time();
    wait.ticks = window.setInterval(time, 1000);
    wait.shows = window.setTimeout(() => { // a load that is over at once leaves the list where it is
      $("bn-others").hidden = true;
      $("bn-picked").hidden = true;
      $("bn-wait").hidden = false;
    }, 250);
  }

  function endWait(loaded) {
    window.clearTimeout(wait.shows);
    window.clearInterval(wait.ticks);
    $("bn-others").hidden = false;
    $("bn-picked").hidden = false;
    $("bn-wait").hidden = true;
    if (!loaded) return "";
    const took = "Loaded in " + lasted(performance.now() - wait.began, true);
    const from = wait.fetched ? "This browser keeps them for the next time while it has room." : "They came from this browser's own store.";
    setText($("bn-load-took"), took + (wait.mb ? ": " + window.CT.num(wait.mb) + " MB of model files. " + from : "."));
    return took;
  }

  // What WebLLM says of a load, in plainer words. What is not here shows as WebLLM wrote it.
  const WEBLLM_SAYS = [
    [/^Start to fetch params/, "Fetching the model's files"],
    [/^Fetching param cache\[(\d+)\/(\d+)\]: (\d+)MB/, "Downloading the model, part "],
    [/^Loading model from cache\[(\d+)\/(\d+)\]: (\d+)MB/, "Moving the model onto the GPU, part "],
    [/^Loading GPU shader modules\[(\d+)\/(\d+)\]/, "Building the GPU's programs, "],
  ];

  function webLLMSays(report) {
    for (const [words, plain] of WEBLLM_SAYS) {
      const m = words.exec(report.text);
      if (!m) continue;
      if (m[0].startsWith("Fetching")) wait.fetched = true;
      if (m[1]) waitSays(plain + m[1] + " of " + m[2], Number(m[3]) || 0, report.progress);
      else waitSays(plain);
      return;
    }
    waitSays(report.text, 0, report.progress);
  }

  // webLLM fetches the library with the first model that needs it.
  let library = null;
  function webLLM() {
    library = library || new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.type = "module";
      s.src = "/browser-node-engine.js";
      s.addEventListener("load", () => (window.CTWebLLM ? resolve(window.CTWebLLM) : s.dispatchEvent(new Event("error"))));
      s.addEventListener("error", () => reject(new Error("The WebLLM engine did not load. Check the connection, then reload the page and try again.")));
      document.head.append(s);
    });
    return library;
  }

  // orLate waits for a check of the browser, which may take long or never end. After eight seconds the page says
  // so in the check's place and goes on. An answer that comes later still counts.
  async function orLate(check, id) {
    const PATIENCE = 8000;
    const late = {};
    const first = await Promise.race([check, new Promise((ok) => { window.setTimeout(ok, PATIENCE, late); })]);
    if (first === late) cap(id, "The browser has not answered yet", "off");
    return first !== late;
  }

  async function initWasmKernel() {
    if (typeof WebAssembly !== "object") {
      cap("cap-wasm", "Unavailable", "off");
      return;
    }
    try {
      const mem = new WebAssembly.Memory({ initial: 4 });
      const { instance } = await WebAssembly.instantiate(DOT_WASM_BYTES, { env: { mem } });
      const f32 = new Float32Array(mem.buffer);
      f32.set([1, 2, 3, 4], 0);
      f32.set([5, 6, 7, 8], 4);
      const check = instance.exports.dot(0, 16, 4);
      if (Math.abs(check - 70) < 0.001) {
        wasmKernel = { mem, f32, dot: instance.exports.dot };
        cap("cap-wasm", "Verified (WASM ready)", "on");
      } else {
        cap("cap-wasm", "Self-test mismatch", "bad");
      }
    } catch (e) {
      cap("cap-wasm", "Blocked by browser", "bad");
    }
  }

  async function probeHardware() {
    cap("cap-cores", navigator.hardwareConcurrency ? String(navigator.hardwareConcurrency) + " logical cores" : "Unknown");
    if (navigator.gpu && typeof navigator.gpu.requestAdapter === "function") {
      try {
        const adapter = await navigator.gpu.requestAdapter();
        if (adapter) {
          hasWebGPU = true;
          const info = adapter.info || (typeof adapter.requestAdapterInfo === "function" ? await adapter.requestAdapterInfo() : null);
          const name = info ? [info.vendor, info.architecture, info.description].filter(Boolean).join(" ") : "";
          detectedGPU = name ? name + " (WebGPU)" : "WebGPU GPU";
          cap("cap-webgpu", detectedGPU, "on");
        } else {
          cap("cap-webgpu", "Unavailable (use CPU WASM fallback)", "off");
        }
      } catch (e) {
        cap("cap-webgpu", "Unavailable (use CPU WASM fallback)", "off");
      }
    } else {
      cap("cap-webgpu", "Unavailable in this browser", "off");
    }
    if (!hasWebGPU) pickForCPU();
  }

  // probeBuiltIn stands on its own: a browser may take long to answer for its model.
  async function probeBuiltIn() {
    if (window.LanguageModel && typeof window.LanguageModel.availability === "function") {
      try {
        const avail = await window.LanguageModel.availability(BUILT_IN);
        builtInAvailable = avail !== "unavailable"; // available, downloadable or downloading
        cap("cap-builtin", "LanguageModel (" + avail + ")", builtInAvailable ? "on" : "off");
      } catch (e) {
        cap("cap-builtin", "Unavailable in this browser", "off");
      }
    } else {
      cap("cap-builtin", "Unavailable (use WebGPU model)", "off");
    }
  }

  function normalizeMessages(input) {
    if (typeof input === "string") {
      return [{ role: "user", content: input }];
    }
    if (!Array.isArray(input) || input.length === 0) {
      return [{ role: "user", content: "" }];
    }
    const out = [];
    for (const m of input) {
      if (!m || typeof m.content !== "string") continue;
      const role = m.role === "system" || m.role === "assistant" ? m.role : "user";
      out.push({ role, content: m.content });
    }
    return out.length ? out : [{ role: "user", content: "" }];
  }

  function promptFromMessages(messages) {
    return normalizeMessages(messages).map((m) => m.content.trim()).filter(Boolean).join("\n");
  }

  async function createWebLLMEngine(modelId) {
    if (!hasWebGPU) {
      throw new Error("This browser cannot use the graphics chip here (WebGPU). Pick TinyStories 15M, which runs without it, or open this page in Chrome or Edge.");
    }
    waitSays("Fetching the WebLLM engine");
    const { CreateWebWorkerMLCEngine, CreateMLCEngine, prebuiltAppConfig } = await webLLM();
    if (wasmKernel) cap("cap-wasm", "Verified (WASM + WebLLM ready)", "on");
    let lastProgress = 0;
    const onProgress = (report) => {
      if (report && typeof report.progress === "number" && report.progress > lastProgress) {
        lastProgress = report.progress;
      }
      if (report && typeof report.text === "string") {
        webLLMSays(report);
      }
    };
    // Use Cache Storage backed by our fetch() + Cache.put() shim so multi-GB models (3B-9B)
    // bypass Chrome's Cache.add() cross-origin redirect failure, IndexedDB's ~1.3 GB transaction
    // abort, and OPFS's InvalidStateError handle races on concurrent/retried loads.
    const hasCache = typeof caches !== "undefined" && typeof caches.open === "function";
    const engineConfig = {
      initProgressCallback: onProgress,
      appConfig: Object.assign({}, prebuiltAppConfig, { cacheBackend: hasCache ? "cache" : "indexeddb" }),
    };
    let mlc = null;
    let worker = null;
    try {
      worker = new Worker("/browser-node-worker.js", { type: "module" });
      mlc = await CreateWebWorkerMLCEngine(worker, modelId, engineConfig);
    } catch (workerErr) {
      if (worker) {
        try { worker.terminate(); } catch (e) {}
        worker = null;
      }
      lastProgress = 0;
      say($("bn-load-status"), "Loading " + modelId + " directly on WebGPU...", false);
      mlc = await CreateMLCEngine(modelId, engineConfig);
    }
    if (lastProgress < 1) {
      try { await mlc.unload(); } catch (e) {}
      if (worker) {
        try { worker.terminate(); } catch (e) {}
      }
      throw new Error("The model did not load to its end. Check the connection and the free space on the disk, then try again, or pick a smaller model.");
    }
    return {
      kind: "webgpu-webllm",
      modelName: modelId,
      engineLabel: "WebGPU + WebAssembly (WebLLM)",
      async unload() {
        try { await mlc.unload(); } catch (e) {}
        if (worker) {
          try { worker.terminate(); } catch (e) {}
        }
      },
      async generate(messages, maxTokens, temp, onToken, signal) {
        const msgs = normalizeMessages(messages);
        signal.addEventListener("abort", () => mlc.interruptGenerate());
        const chunks = await mlc.chat.completions.create({
          messages: msgs,
          max_tokens: Math.max(1, Math.min(maxTokens || 256, 1024)),
          temperature: typeof temp === "number" ? temp : 0.7,
          stream: true,
          stream_options: { include_usage: true },
        });
        let content = "";
        let promptTokens;
        let completionTokens;
        for await (const chunk of chunks) {
          if (signal.aborted) mlc.interruptGenerate(); // WebLLM forgets an interrupt from before its first token
          const delta = chunk && chunk.choices && chunk.choices[0] && chunk.choices[0].delta
            ? (chunk.choices[0].delta.content || "")
            : "";
          if (delta) {
            content += delta;
            if (onToken) onToken(delta);
          }
          if (chunk && chunk.usage) {
            if (Number.isInteger(chunk.usage.prompt_tokens)) promptTokens = chunk.usage.prompt_tokens;
            if (Number.isInteger(chunk.usage.completion_tokens)) completionTokens = chunk.usage.completion_tokens;
          }
        }
        return { content, promptTokens, completionTokens };
      },
    };
  }

  // First-party llama2.c F32 transformer forward pass (CPU WebAssembly fallback).
  function createLlama2Engine(modelName, weightsBuf, tokBuf) {
    const hdr = new Int32Array(weightsBuf, 0, 7);
    const dim = hdr[0];
    const hiddenDim = hdr[1];
    const nLayers = hdr[2];
    const nHeads = hdr[3];
    const nKVHeads = hdr[4];
    const rawVocab = hdr[5];
    const seqLen = hdr[6];
    const sharedWeights = rawVocab > 0;
    const vocabSize = Math.abs(rawVocab);
    const headSize = dim / nHeads;
    const kvDim = (dim * nKVHeads) / nHeads;
    const kvMul = nHeads / nKVHeads;

    let off = 7 * 4;
    const take = (n) => {
      const view = new Float32Array(weightsBuf, off, n);
      off += n * 4;
      return view;
    };
    const tokenEmb = take(vocabSize * dim);
    const rmsAtt = take(nLayers * dim);
    const wq = take(nLayers * dim * dim);
    const wk = take(nLayers * dim * kvDim);
    const wv = take(nLayers * dim * kvDim);
    const wo = take(nLayers * dim * dim);
    const rmsFfn = take(nLayers * dim);
    const w1 = take(nLayers * dim * hiddenDim);
    const w2 = take(nLayers * hiddenDim * dim);
    const w3 = take(nLayers * dim * hiddenDim);
    const rmsFinal = take(dim);
    off += seqLen * headSize * 4;
    const wcls = sharedWeights ? tokenEmb : take(vocabSize * dim);

    const tView = new DataView(tokBuf);
    const decoder = new TextDecoder("utf-8");
    const encoder = new TextEncoder();
    let toff = 4;
    const vocab = new Array(vocabSize);
    const scores = new Float32Array(vocabSize);
    const strToId = new Map();
    for (let i = 0; i < vocabSize; i++) {
      scores[i] = tView.getFloat32(toff, true);
      toff += 4;
      const len = tView.getInt32(toff, true);
      toff += 4;
      const piece = decoder.decode(new Uint8Array(tokBuf, toff, len));
      toff += len;
      vocab[i] = piece;
      if (!strToId.has(piece)) strToId.set(piece, i);
    }

    function encode(text) {
      const tokens = [1];
      const clean = text.length > 0 ? " " + text : "";
      for (const ch of clean) {
        const id = strToId.get(ch);
        if (id !== undefined) {
          tokens.push(id);
        } else {
          const bytes = encoder.encode(ch);
          for (const b of bytes) tokens.push(b + 3);
        }
      }
      while (tokens.length >= 2) {
        let bestScore = -1e10;
        let bestId = -1;
        let bestIdx = -1;
        for (let i = 0; i < tokens.length - 1; i++) {
          const merged = vocab[tokens[i]] + vocab[tokens[i + 1]];
          const id = strToId.get(merged);
          if (id !== undefined && scores[id] > bestScore) {
            bestScore = scores[id];
            bestId = id;
            bestIdx = i;
          }
        }
        if (bestIdx === -1) break;
        tokens[bestIdx] = bestId;
        tokens.splice(bestIdx + 1, 1);
      }
      return tokens;
    }

    // tokenBytes is a token's text in UTF-8. A byte token holds one byte, often a part of a character.
    function tokenBytes(prev, tok) {
      let piece = vocab[tok] || "";
      if (prev === 1 && piece.startsWith(" ")) piece = piece.slice(1);
      const m = /^<0x([0-9A-Fa-f]{2})>$/.exec(piece);
      return m ? Uint8Array.of(parseInt(m[1], 16)) : encoder.encode(piece);
    }

    const maxRow = Math.max(dim, hiddenDim);
    const useWasmDot = Boolean(wasmKernel && maxRow * 2 * 4 <= wasmKernel.mem.buffer.byteLength);

    function matmul(out, x, w, wOff, n, d) {
      if (useWasmDot) {
        wasmKernel.f32.set(x.subarray(0, n), 0);
        const bStart = n;
        const bByte = bStart * 4;
        for (let i = 0; i < d; i++) {
          wasmKernel.f32.set(w.subarray(wOff + i * n, wOff + (i + 1) * n), bStart);
          out[i] = wasmKernel.dot(0, bByte, n);
        }
        return;
      }
      for (let i = 0; i < d; i++) {
        let sum = 0;
        const row = wOff + i * n;
        for (let j = 0; j < n; j++) sum += w[row + j] * x[j];
        out[i] = sum;
      }
    }

    function rmsnorm(out, x, w, wOff, size) {
      let ss = 0;
      for (let j = 0; j < size; j++) ss += x[j] * x[j];
      const inv = 1 / Math.sqrt(ss / size + 1e-5);
      for (let j = 0; j < size; j++) out[j] = w[wOff + j] * (inv * x[j]);
    }

    function softmax(x, offset, size) {
      let maxVal = x[offset];
      for (let i = 1; i < size; i++) {
        if (x[offset + i] > maxVal) maxVal = x[offset + i];
      }
      let sum = 0;
      for (let i = 0; i < size; i++) {
        x[offset + i] = Math.exp(x[offset + i] - maxVal);
        sum += x[offset + i];
      }
      for (let i = 0; i < size; i++) x[offset + i] /= sum;
    }

    const x = new Float32Array(dim);
    const xb = new Float32Array(dim);
    const xb2 = new Float32Array(dim);
    const hb = new Float32Array(hiddenDim);
    const hb2 = new Float32Array(hiddenDim);
    const q = new Float32Array(dim);
    const att = new Float32Array(nHeads * seqLen);
    const logits = new Float32Array(vocabSize);
    const keyCache = new Float32Array(nLayers * seqLen * kvDim);
    const valCache = new Float32Array(nLayers * seqLen * kvDim);

    function forward(token, pos) {
      x.set(tokenEmb.subarray(token * dim, (token + 1) * dim));
      for (let l = 0; l < nLayers; l++) {
        rmsnorm(xb, x, rmsAtt, l * dim, dim);
        const loff = l * seqLen * kvDim;
        const kOff = loff + pos * kvDim;
        const vOff = loff + pos * kvDim;
        matmul(q, xb, wq, l * dim * dim, dim, dim);
        matmul(keyCache.subarray(kOff, kOff + kvDim), xb, wk, l * dim * kvDim, dim, kvDim);
        matmul(valCache.subarray(vOff, vOff + kvDim), xb, wv, l * dim * kvDim, dim, kvDim);
        for (let i = 0; i < dim; i += 2) {
          const headDim = i % headSize;
          const freq = 1 / Math.pow(10000, headDim / headSize);
          const val = pos * freq;
          const fcr = Math.cos(val);
          const fci = Math.sin(val);
          const q0 = q[i];
          const q1 = q[i + 1];
          q[i] = q0 * fcr - q1 * fci;
          q[i + 1] = q0 * fci + q1 * fcr;
          if (i < kvDim) {
            const k0 = keyCache[kOff + i];
            const k1 = keyCache[kOff + i + 1];
            keyCache[kOff + i] = k0 * fcr - k1 * fci;
            keyCache[kOff + i + 1] = k0 * fci + k1 * fcr;
          }
        }
        for (let h = 0; h < nHeads; h++) {
          const qOff = h * headSize;
          const attOff = h * seqLen;
          const kvHead = Math.floor(h / kvMul);
          for (let t = 0; t <= pos; t++) {
            const ktOff = loff + t * kvDim + kvHead * headSize;
            let score = 0;
            for (let i = 0; i < headSize; i++) score += q[qOff + i] * keyCache[ktOff + i];
            att[attOff + t] = score / Math.sqrt(headSize);
          }
          softmax(att, attOff, pos + 1);
          xb.fill(0, qOff, qOff + headSize);
          for (let t = 0; t <= pos; t++) {
            const vtOff = loff + t * kvDim + kvHead * headSize;
            const a = att[attOff + t];
            for (let i = 0; i < headSize; i++) xb[qOff + i] += a * valCache[vtOff + i];
          }
        }
        matmul(xb2, xb, wo, l * dim * dim, dim, dim);
        for (let i = 0; i < dim; i++) x[i] += xb2[i];
        rmsnorm(xb, x, rmsFfn, l * dim, dim);
        matmul(hb, xb, w1, l * dim * hiddenDim, dim, hiddenDim);
        matmul(hb2, xb, w3, l * dim * hiddenDim, dim, hiddenDim);
        for (let i = 0; i < hiddenDim; i++) {
          const v = hb[i];
          hb[i] = (v / (1 + Math.exp(-v))) * hb2[i];
        }
        matmul(xb, hb, w2, l * hiddenDim * dim, hiddenDim, dim);
        for (let i = 0; i < dim; i++) x[i] += xb[i];
      }
      rmsnorm(x, x, rmsFinal, 0, dim);
      matmul(logits, x, wcls, 0, dim, vocabSize);
    }

    function sample(temp) {
      if (!temp || temp <= 0.05) {
        let best = 0;
        for (let i = 1; i < vocabSize; i++) {
          if (logits[i] > logits[best]) best = i;
        }
        return best;
      }
      for (let i = 0; i < vocabSize; i++) logits[i] /= temp;
      softmax(logits, 0, vocabSize);
      const r = Math.random();
      let cdf = 0;
      for (let i = 0; i < vocabSize; i++) {
        cdf += logits[i];
        if (r < cdf) return i;
      }
      return vocabSize - 1;
    }

    return {
      kind: "wasm-llama2",
      modelName,
      engineLabel: useWasmDot ? "WebAssembly dot_f32 (CPU)" : "Browser CPU",
      async generate(messages, maxTokens, temp, onToken, signal) {
        const prompt = promptFromMessages(messages);
        const promptTokens = encode(prompt);
        const steps = Math.min(seqLen - 1, promptTokens.length + Math.max(1, Math.min(maxTokens || 96, 160)));
        let token = promptTokens[0];
        const utf8 = new TextDecoder("utf-8"); // holds a character's bytes until its last one comes
        let outText = "";
        const write = (piece) => {
          outText += piece;
          if (piece && onToken) onToken(piece);
        };
        let generated = 0;
        let paused = performance.now();
        for (let pos = 0; pos < steps && !signal.aborted; pos++) {
          forward(token, pos);
          const next = pos < promptTokens.length - 1 ? promptTokens[pos + 1] : sample(temp === undefined ? 0.7 : temp);
          if (pos >= promptTokens.length - 1) {
            if (next === 1 || next === 2) break;
            write(utf8.decode(tokenBytes(token, next), { stream: true }));
            generated++;
            if (generated % 4 === 0) {
              await new Promise((r) => setTimeout(r, 0));
            }
          } else if (performance.now() - paused > 500) { // a long prompt: let the page answer a ping or take a cancel
            await new Promise((r) => setTimeout(r, 0));
            paused = performance.now();
          }
          token = next;
        }
        write(utf8.decode()); // a character cut short shows as a replacement mark
        return { content: outText, promptTokens: promptTokens.length, completionTokens: generated };
      },
    };
  }

  // counted reads a download to its end and says how far it has come. count holds the bytes of all files of
  // one load; whole is unknown as soon as one of them does not say how long it is.
  async function counted(resp, count) {
    const length = Number(resp.headers.get("content-length"));
    count.whole += length > 0 ? length : NaN;
    if (!resp.body || typeof resp.body.getReader !== "function") return resp.arrayBuffer();
    const reader = resp.body.getReader();
    const parts = [];
    for (let r = await reader.read(); !r.done; r = await reader.read()) {
      parts.push(r.value);
      count.got += r.value.byteLength;
      waitSays("Downloading the model", Math.ceil(count.got / (1024 * 1024)), count.got / count.whole);
    }
    return new Blob(parts).arrayBuffer();
  }

  async function fetchCachedBuffer(cacheName, url, label, count) {
    const canCache = typeof caches === "object" && typeof caches.open === "function";
    if (canCache) {
      const cache = await caches.open(cacheName);
      const hit = await cache.match(url);
      if (hit && hit.ok) {
        say($("bn-load-status"), "Loaded " + label + " from local browser cache.", false);
        return await hit.arrayBuffer();
      }
    }
    say($("bn-load-status"), "Downloading " + label + " into local browser cache...", false);
    const resp = await fetch(url);
    if (!resp.ok) {
      throw new Error("The download of " + label + " stopped (" + resp.status + "). Check the connection, then press Load model again.");
    }
    wait.fetched = true;
    const buf = await counted(resp, count);
    if (canCache) {
      try {
        const cache = await caches.open(cacheName);
        await cache.put(url, new Response(buf.slice(0)));
      } catch (e) {
        // Storage quota full: keep in memory for this tab session.
      }
    }
    return buf;
  }

  async function loadSelectedModel() {
    const loadBtn = $("bn-load");
    let loaded = false;
    loadBtn.disabled = true;
    loading = true;
    tested = false;
    syncButtons();
    await probed; // a press may come before the page knows its GPU
    const choice = chosen().value;
    beginWait();
    try {
      if (shareWS) stopSharing("Stopped sharing to load another model.");
      if (running) { // an unloaded engine would never end its answer
        running.stop.abort();
        await running.ended;
      }
      if (activeEngine && typeof activeEngine.unload === "function") {
        await activeEngine.unload();
        activeEngine = null;
      }
      if (WEBGPU_MODELS.has(choice)) {
        say($("bn-load-status"), "Initializing WebGPU + WebAssembly for " + choice + "...", false);
        activeEngine = await createWebLLMEngine(choice);
      } else if (choice === "browser-ai") {
        if (!builtInAvailable) {
          throw new Error("This browser brings no AI model of its own. Pick another model from the list.");
        }
        say($("bn-load-status"), "Starting browser built-in on-device AI session...", false);
        const first = await window.LanguageModel.create({
          ...BUILT_IN,
          monitor(m) {
            m.addEventListener("downloadprogress", (e) => { // also says 0 and 1 when there is no download
              if (e.loaded > 0 && e.loaded < 1) {
                waitSays("Downloading the browser's own model", 0, e.loaded);
              }
            });
          },
        });
        activeEngine = {
          kind: "browser-ai",
          modelName: "browser-ondevice-ai",
          engineLabel: "Browser Built-in On-Device AI",
          unload() {
            first.destroy();
          },
          async generate(messages, _maxTokens, _temp, onToken, signal) {
            const prompt = promptFromMessages(messages);
            const session = await first.clone({ signal }); // a session remembers its prompts, so each call has its own
            let full = "";
            try {
              for await (const chunk of session.promptStreaming(prompt, { signal })) {
                full += chunk;
                if (chunk && onToken) onToken(chunk);
              }
            } finally {
              session.destroy();
            }
            return { content: full }; // the API reports no token counts for a call
          },
        };
      } else if (choice === "local-bin-wasm") {
        const wf = $("bn-model-file").files && $("bn-model-file").files[0];
        const tf = $("bn-tok-file").files && $("bn-tok-file").files[0];
        if (!wf || !tf) {
          throw new Error("Pick both files first: the weights (.bin, llama2.c format) and tokenizer.bin.");
        }
        say($("bn-load-status"), "Reading local model files into WebAssembly memory...", false);
        const [wBuf, tBuf] = await Promise.all([wf.arrayBuffer(), tf.arrayBuffer()]);
        activeEngine = createLlama2Engine(wf.name.replace(/\.bin$/i, "") + "-wasm", wBuf, tBuf);
      } else {
        const spec = CPU_CATALOG[choice];
        const count = { got: 0, whole: 0 };
        const [wBuf, tBuf] = await Promise.all([
          fetchCachedBuffer(spec.cacheName, spec.weightsURL, spec.label + " weights", count),
          fetchCachedBuffer(spec.cacheName, spec.tokURL, spec.label + " tokenizer", count),
        ]);
        waitSays("Starting the model", Math.ceil((wBuf.byteLength + tBuf.byteLength) / (1024 * 1024)));
        activeEngine = createLlama2Engine(choice, wBuf, tBuf);
      }
      loaded = true;
      say($("bn-load-status"), "Ready: " + activeEngine.modelName + " (" + activeEngine.engineLabel + ").", false);
    } catch (e) {
      const cut = e && /^(Failed to fetch|NetworkError|Load failed)/.test(e.message); // the words of the browsers
      const why = cut ? "The download stopped. Check the connection, then press Load model again." : e && e.message ? e.message : "The model did not load. Try again, or pick a smaller one.";
      const left = activeEngine ? why.replace(/\.?$/, ". ") + activeEngine.modelName + " is still loaded." : why;
      say($("bn-load-status"), left, true);
    } finally {
      const took = endWait(loaded);
      const out = $("bn-test-out");
      if (out.textContent === LOAD_FIRST || out.textContent === RUN_IT) setText(out, activeEngine ? RUN_IT : LOAD_FIRST);
      if (loaded) addLog("Model ready: " + activeEngine.modelName + took.replace("Loaded", ", loaded"));
      loading = false;
      loadBtn.disabled = false;
      syncButtons();
    }
  }

  // logRun writes an answer's log line, with a token count only when the engine gave one.
  function logRun(kind, res, started, withRate) {
    const secs = ((performance.now() - started) / 1000).toFixed(2);
    if (!Number.isInteger(res.completionTokens)) {
      addLog(kind + ": done in " + secs + " s, no token count from the engine");
      return;
    }
    const tps = withRate && Number(secs) > 0 ? " (" + (res.completionTokens / Number(secs)).toFixed(1) + " tok/s)" : "";
    addLog(kind + ": " + res.completionTokens + " tokens in " + secs + " s" + tps);
  }

  // run has the engine write one answer. ws and reqId are a served call's, and null for a local test.
  async function run(ws, reqId, stop, messages, maxTokens, temp, onToken) {
    const answer = activeEngine.generate(messages, maxTokens, temp, onToken, stop.signal);
    running = { ws, reqId, stop, ended: answer.catch(() => {}) };
    try {
      return await answer;
    } finally {
      running = null;
    }
  }

  async function runLocalTest() {
    const outEl = $("bn-test-out");
    if (!activeEngine) return;
    if (running) { // the button is off during a local test, so this is a call from the pool
      setText(outEl, "This tab is answering a call. Try again when it ends.");
      return;
    }
    const prompt = $("bn-test-prompt").value.trim();
    if (!prompt) return;
    $("bn-test-run").disabled = true;
    outEl.textContent = "";
    const started = performance.now();
    try {
      const res = await run(null, null, new AbortController(), [{ role: "user", content: prompt }], 256, 0.7, (delta) => {
        outEl.textContent += delta;
      });
      logRun("Local test", res, started, true);
      tested = true;
    } catch (e) {
      outEl.textContent = "The answer stopped. Press Run locally to try again." + (e && e.message ? " (" + e.message + ")" : "");
    } finally {
      syncButtons();
    }
  }

  // setShareUI shows that the pool has this tab under id, or that it has not when id is "".
  function setShareUI(id) {
    ownTab = id;
    $("bn-share-start").hidden = !!id;
    $("bn-share-stop").hidden = !id;
    setText($("bn-share-pill"), id ? "LIVE · " + id : "LOCAL ONLY");
    $("bn-share-pill").className = id ? "mark on" : "mark off";
    for (const c of cards.values()) c.mine(id);
    syncButtons();
  }

  async function acquireWakeLock() {
    if (navigator.wakeLock && typeof navigator.wakeLock.request === "function") {
      try {
        wakeLock = await navigator.wakeLock.request("screen");
      } catch (e) {
        wakeLock = null;
      }
    }
  }

  function releaseWakeLock() {
    if (wakeLock) {
      wakeLock.release().catch(() => {});
      wakeLock = null;
    }
  }

  function stopSharing(note) {
    if (shareWS) {
      try { shareWS.close(1000, "contributor stopped sharing"); } catch (e) {}
      shareWS = null;
    }
    releaseWakeLock();
    joining = false;
    setShareUI("");
    $("bn-endpoint-line").hidden = true;
    if (note) {
      say($("bn-share-status"), note, false);
      addLog(note);
    }
  }

  async function startSharing() {
    const engine = activeEngine;
    if (!engine) {
      say($("bn-share-status"), "Load a model first, in step 1.", true);
      return;
    }
    const key = $("bn-share-key").value.trim();
    if (!key) {
      say($("bn-share-status"), "Paste your vouched key first, or a box's owner key.", true);
      $("bn-share-key").focus();
      return;
    }
    const displayName = $("bn-display-name").value.trim();
    joining = true;
    syncButtons();
    say($("bn-share-status"), "Checking your key and connecting this tab...", false);

    try {
      const resp = await fetch("/api/browser-nodes/session", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: "Bearer " + key,
        },
        body: JSON.stringify({
          display_name: displayName,
          model: engine.modelName,
          engine: engine.engineLabel,
        }),
      });
      const data = await resp.json().catch(() => null);
      if (!resp.ok || !data || !data.session_token) {
        const msg = window.CT.inWords(window.CT.errorOf(data)) || "This tab could not join. Try again in a minute.";
        say($("bn-share-status"), msg, true);
        joining = false;
        syncButtons();
        return;
      }
      if (loading || activeEngine !== engine) {
        say($("bn-share-status"), "The model changed. Press Share this tab again once it is ready.", true);
        joining = false;
        syncButtons();
        return;
      }

      const wsScheme = location.protocol === "https:" ? "wss://" : "ws://";
      const ws = new WebSocket(wsScheme + location.host + "/agent/browser");
      shareWS = ws;

      ws.addEventListener("open", () => {
        ws.send(JSON.stringify({
          type: "auth",
          token: data.session_token,
          model: engine.modelName,
          display_name: displayName,
          engine: engine.engineLabel,
          gpu: detectedGPU,
        }));
      });

      ws.addEventListener("message", async (ev) => {
        let msg = null;
        try { msg = JSON.parse(ev.data); } catch (e) { return; }
        if (!msg || !msg.type) return;
        if (msg.type === "ping") {
          ws.send(JSON.stringify({ type: "pong" }));
          return;
        }
        if (msg.type === "welcome") {
          await acquireWakeLock();
          if (shareWS !== ws) { // stopped meanwhile
            releaseWakeLock();
            return;
          }
          joining = false;
          const vouched = Array.isArray(msg.vouched_by) && msg.vouched_by.length ? " · Voucher: " + msg.vouched_by.join(", ") : "";
          setShareUI(msg.id);
          say($("bn-share-status"), "Connected as " + msg.id + " (" + msg.trust_label + vouched + "). Keep this tab open to serve community calls.", false);
          const apiBase = msg.api_base || (location.origin + "/api/browser-nodes/" + encodeURIComponent(msg.id) + "/v1");
          setText($("bn-endpoint"), apiBase);
          $("bn-endpoint-line").hidden = false;
          addLog("Online as " + msg.id + vouched);
          pollPool();
          return;
        }
        if (msg.type === "cancel") { // the caller left or the call ran out of time; done or error answers it
          if (running && running.ws === ws && running.reqId === msg.req_id) running.stop.abort();
          return;
        }
        if (msg.type === "req" && msg.req_id) {
          if (running || !activeEngine) {
            ws.send(JSON.stringify({ type: "error", req_id: msg.req_id, message: "browser tab busy" }));
            return;
          }
          const started = performance.now();
          const stop = new AbortController();
          const stopped = "Served call: stopped before its end";
          try {
            const res = await run(ws, msg.req_id, stop, msg.messages, msg.max_tokens || 256, msg.temperature, (delta) => {
              if (ws.readyState === WebSocket.OPEN && delta) {
                ws.send(JSON.stringify({ type: "chunk", req_id: msg.req_id, delta }));
              }
            });
            if (ws.readyState === WebSocket.OPEN) {
              ws.send(JSON.stringify({
                type: "done",
                req_id: msg.req_id,
                content: res.content,
                finish_reason: "stop",
                prompt_tokens: res.promptTokens, // left out of the frame when undefined
                completion_tokens: res.completionTokens,
              }));
            }
            if (stop.signal.aborted) addLog(stopped);
            else logRun("Served call", res, started, false);
          } catch (err) {
            if (ws.readyState === WebSocket.OPEN) {
              ws.send(JSON.stringify({
                type: "error",
                req_id: msg.req_id,
                message: err && err.message ? err.message : "generation failed",
              }));
            }
            addLog(stop.signal.aborted ? stopped : "Served call: this tab could not finish it");
          } finally {
            pollPool();
          }
        }
      });

      ws.addEventListener("close", (ev) => {
        if (running && running.ws === ws) running.stop.abort(); // its answer has nowhere to go
        if (shareWS === ws) {
          shareWS = null;
          releaseWakeLock();
          joining = false;
          setShareUI("");
          $("bn-endpoint-line").hidden = true;
          const reason = ev && ev.reason ? " (" + ev.reason + ")" : "";
          say($("bn-share-status"), "This tab is no longer shared" + reason + ". Press Share this tab to share it again.", false);
          addLog("Disconnected" + reason);
          pollPool();
        }
      });
    } catch (e) {
      say($("bn-share-status"), "Cannot reach the server. Check the connection and try again.", true);
      joining = false;
      syncButtons();
    }
  }

  // ---- The tabs that others share: each is a window of the house with its light on ----

  const ROOMS = 5; // the lit rooms of rooms.webp; the dark one stands for a window that waits for a tab
  const cards = new Map(); // by the id of the tab

  // roomFor finds a room by the id, so a name keeps its room from one visit to the next. While another tab
  // lives there it is the next free one.
  function roomFor(id) {
    let sum = 0;
    for (const c of id) sum = (sum * 31 + c.codePointAt(0)) % 9973;
    const taken = new Set([...cards.values()].map((c) => c.room));
    for (let i = 0; i < ROOMS; i++) {
      if (!taken.has((sum + i) % ROOMS)) return (sum + i) % ROOMS;
    }
    return sum % ROOMS;
  }

  // What a name may hold without showing anything: spaces, controls, marks alone and the letters that are blank.
  const UNSEEN = /[\s\p{C}\p{M}\u115f\u1160\u2800\u3164\uffa0]/gu;

  // apart keeps letters that turn the writing around from reaching past the words of a stranger.
  const apart = (words) => "\u2068" + words + "\u2069";

  // newCard is the lit window of one tab. show writes only what has changed since the last read, so a
  // selection in the card lasts.
  function newCard(id) {
    const li = el("li");
    const view = el("div", "room");
    const name = el("bdi");
    const title = el("h3");
    const own = el("span", "own", "This tab");
    const bar = el("div", "bar");
    const icon = Object.assign(el("img"), { src: "/img/showcase/mac-on.svg", width: 22, height: 20, alt: "" });
    const state = el("span", "mark");
    const lines = [el("p"), el("p"), el("p")];
    const pad = el("div", "pad");
    const win = el("div", "win");
    const room = roomFor(id);
    li.dataset.tab = id;
    li.dataset.room = String(room);
    view.setAttribute("aria-hidden", "true");
    view.append(el("i"));
    title.append(name);
    bar.append(icon, title);
    pad.append(el("p"), ...lines);
    pad.firstChild.append(state);
    win.append(bar, pad);
    li.append(view, win);
    window.CTFrame.rest([li]);
    return {
      li, room,
      mine(tab) {
        if (id !== tab) own.remove();
        else if (!own.isConnected) bar.append(own);
      },
      show(n) {
        const trust = n.trust_label || "Vouched browser tab";
        const vouched = Array.isArray(n.vouched_by) && n.vouched_by.length ? " · Voucher: " + n.vouched_by.join(", ") : "";
        setText(name, String(n.display_name || "").replace(UNSEEN, "") ? n.display_name : n.id);
        setText(state, n.busy ? "BUSY (1/1)" : "WASM TAB");
        state.className = n.busy ? "mark away" : "mark tab";
        view.toggleAttribute("data-on", !!n.busy);
        setText(lines[0], trust + vouched);
        setText(lines[1], "Model: " + apart(n.model || "wasm") + " · Engine: " + apart(n.engine || "WebGPU + WASM"));
        setText(lines[2], "Device: " + apart(n.gpu || "Browser") + " · Calls served: " + (Number.isInteger(n.calls_served) ? window.CT.num(n.calls_served) : "–"));
      },
    };
  }

  function renderPool(nodes) {
    const list = $("bn-pool-list");
    const here = nodes.filter((n) => n && typeof n.id === "string");
    for (const [id, c] of cards) {
      if (here.some((n) => n.id === id)) continue;
      c.li.remove();
      cards.delete(id);
    }
    here.forEach((n, i) => {
      if (!cards.has(n.id)) cards.set(n.id, newCard(n.id));
      const c = cards.get(n.id);
      c.show(n);
      c.mine(ownTab);
      if (list.children[i] !== c.li) list.insertBefore(c.li, list.children[i]); // the dark window stays last
    });
  }

  // The last list stays while the gateway does not answer, and after two reads without an answer the page says
  // how old it is.
  let failed = 0;
  let readAt = null;
  async function pollPool() {
    const r = await call("GET", "/api/browser-nodes");
    if (r.ok && Array.isArray(r.data)) {
      failed = 0;
      readAt = new Date();
      renderPool(r.data);
    } else {
      failed++;
    }
    const stale = $("bn-pool-stale");
    stale.hidden = failed < 2;
    if (stale.hidden) return;
    const at = readAt && readAt.toLocaleTimeString("en-CA", { hour: "2-digit", minute: "2-digit", hour12: false });
    setText(stale, at ? "The list has not refreshed since " + at + "." : "The list of shared tabs has not loaded yet. The page tries again every few seconds.");
  }

  $("bn-model").addEventListener("change", showChoice);
  $("bn-load").addEventListener("click", loadSelectedModel);
  $("bn-test-run").addEventListener("click", runLocalTest);
  $("bn-share-start").addEventListener("click", startSharing);
  $("bn-share-stop").addEventListener("click", () => stopSharing("Stopped sharing this browser tab."));

  showChoice(); // a reload may bring back a choice
  initWasmKernel();
  const probed = orLate(probeHardware(), "cap-webgpu").then((came) => came || pickForCPU());
  orLate(probeBuiltIn(), "cap-builtin");
  poller(pollPool, 4000).start();
  syncButtons();
  $("bn-load").disabled = false; // from here on a press does something
});
