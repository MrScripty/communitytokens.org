// BrowserNode.exe: first-party WebAssembly Llama2 transformer + browser built-in AI worker that
// can run locally in any tab and optionally join the community pool via a peer-vouched key.
// Uses zero third-party scripts and zero HTML sinks.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const { $, setText, say, call, poller } = CT;

  const MODEL_CATALOG = {
    "stories15M-wasm": {
      label: "TinyStories 15M (WASM)",
      weightsURL: "https://huggingface.co/karpathy/tinyllamas/resolve/main/stories15M.bin",
      tokURL: "https://huggingface.co/karpathy/tinyllamas/resolve/main/tokenizer.bin",
      cacheName: "ct-browser-node-v1",
    },
    "stories42M-wasm": {
      label: "TinyStories 42M (WASM)",
      weightsURL: "https://huggingface.co/karpathy/tinyllamas/resolve/main/stories42M.bin",
      tokURL: "https://huggingface.co/karpathy/tinyllamas/resolve/main/tokenizer.bin",
      cacheName: "ct-browser-node-v1",
    },
  };

  // Audited minimal MVP WebAssembly module exporting dot(aPtr, bPtr, n) -> f32 over imported
  // linear memory env.mem. Used by the in-browser transformer and verified at startup.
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
  let detectedGPU = "Browser CPU";
  let builtInAvailable = false;
  let activeEngine = null; // { kind, modelName, engineLabel, generate(prompt, maxTokens, temp, onToken) }
  let shareWS = null;
  let wakeLock = null;
  let busy = false;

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

  async function initWasmKernel() {
    if (typeof WebAssembly !== "object") {
      setText($("cap-wasm"), "Unavailable");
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
        setText($("cap-wasm"), "Verified (dot_f32 OK)");
      } else {
        setText($("cap-wasm"), "Self-test mismatch");
      }
    } catch (e) {
      setText($("cap-wasm"), "Blocked by browser");
    }
  }

  async function probeHardware() {
    setText($("cap-cores"), navigator.hardwareConcurrency ? String(navigator.hardwareConcurrency) + " logical cores" : "Unknown");
    if (navigator.gpu && typeof navigator.gpu.requestAdapter === "function") {
      try {
        const adapter = await navigator.gpu.requestAdapter();
        if (adapter) {
          const info = adapter.info || (typeof adapter.requestAdapterInfo === "function" ? await adapter.requestAdapterInfo() : null);
          const name = info ? [info.vendor, info.architecture, info.description].filter(Boolean).join(" ") : "";
          detectedGPU = name ? name + " (WebGPU)" : "WebGPU available";
          setText($("cap-webgpu"), detectedGPU);
        } else {
          setText($("cap-webgpu"), "CPU fallback (adapter unavailable)");
        }
      } catch (e) {
        setText($("cap-webgpu"), "CPU fallback");
      }
    } else {
      setText($("cap-webgpu"), "CPU fallback (WebGPU off)");
    }

    if (typeof window.LanguageModel === "object" && typeof window.LanguageModel.availability === "function") {
      try {
        const avail = await window.LanguageModel.availability();
        builtInAvailable = avail === "available" || avail === "readily" || avail === "downloadable";
        setText($("cap-builtin"), "LanguageModel (" + avail + ")");
      } catch (e) {
        setText($("cap-builtin"), "Unavailable in this browser");
      }
    } else {
      setText($("cap-builtin"), "Unavailable (use WebAssembly model)");
    }
  }

  // First-party llama2.c F32 transformer forward pass with WASM dot-product acceleration.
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
    off += seqLen * headSize * 4; // skip freq_cis_real + freq_cis_imag
    const wcls = sharedWeights ? tokenEmb : take(vocabSize * dim);

    // Parse llama2.c tokenizer.bin (max_token_length + vocabSize * (f32 score, i32 len, utf8 bytes)).
    const tView = new DataView(tokBuf);
    const decoder = new TextDecoder("utf-8");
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
      const tokens = [1]; // BOS
      const clean = text.length > 0 ? " " + text : "";
      for (const ch of clean) {
        const id = strToId.get(ch);
        if (id !== undefined) {
          tokens.push(id);
        } else {
          const bytes = new TextEncoder().encode(ch);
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

    function decodeToken(prev, tok) {
      let piece = vocab[tok] || "";
      if (prev === 1 && piece.startsWith(" ")) piece = piece.slice(1);
      const m = /^<0x([0-9A-Fa-f]{2})>$/.exec(piece);
      if (m) return String.fromCharCode(parseInt(m[1], 16));
      return piece;
    }

    // Ensure WASM scratch memory can hold two rows of max(dim, hiddenDim) floats.
    const maxRow = Math.max(dim, hiddenDim);
    let useWasmDot = false;
    if (wasmKernel && maxRow * 2 * 4 <= wasmKernel.mem.buffer.byteLength) {
      useWasmDot = true;
    }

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
      engineLabel: useWasmDot ? "WebAssembly dot_f32 + Llama2" : "Browser TypedArray Llama2",
      async generate(prompt, maxTokens, temp, onToken) {
        const promptTokens = encode(prompt);
        const steps = Math.min(seqLen - 1, promptTokens.length + Math.max(1, Math.min(maxTokens || 96, 160)));
        let token = promptTokens[0];
        let outText = "";
        let generated = 0;
        for (let pos = 0; pos < steps; pos++) {
          forward(token, pos);
          const next = pos < promptTokens.length - 1 ? promptTokens[pos + 1] : sample(temp === undefined ? 0.7 : temp);
          if (pos >= promptTokens.length - 1) {
            if (next === 1 || next === 2) break;
            const piece = decodeToken(token, next);
            outText += piece;
            generated++;
            if (onToken) onToken(piece);
            if (generated % 4 === 0) {
              await new Promise((r) => setTimeout(r, 0));
            }
          }
          token = next;
        }
        return { content: outText, promptTokens: promptTokens.length, completionTokens: generated };
      },
    };
  }

  async function fetchCachedBuffer(cacheName, url, label) {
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
      throw new Error("Download failed (" + resp.status + ") for " + label);
    }
    const buf = await resp.arrayBuffer();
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
    const choice = $("bn-model").value;
    const loadBtn = $("bn-load");
    loadBtn.disabled = true;
    try {
      if (choice === "browser-ai") {
        if (!builtInAvailable || typeof window.LanguageModel !== "object") {
          throw new Error("Browser built-in AI (LanguageModel) is unavailable here. Pick a WebAssembly model instead.");
        }
        say($("bn-load-status"), "Starting browser built-in on-device AI session...", false);
        const session = await window.LanguageModel.create();
        activeEngine = {
          kind: "browser-ai",
          modelName: "browser-ondevice-ai",
          engineLabel: "Browser Built-in On-Device AI",
          async generate(prompt, _maxTokens, _temp, onToken) {
            let full = "";
            if (typeof session.promptStreaming === "function") {
              const stream = session.promptStreaming(prompt);
              for await (const chunk of stream) {
                const delta = chunk.startsWith(full) ? chunk.slice(full.length) : chunk;
                full = chunk.startsWith(full) ? chunk : full + chunk;
                if (delta && onToken) onToken(delta);
              }
            } else {
              full = await session.prompt(prompt);
              if (onToken) onToken(full);
            }
            return {
              content: full,
              promptTokens: Math.max(1, Math.round(prompt.length / 4)),
              completionTokens: Math.max(1, Math.round(full.length / 4)),
            };
          },
        };
      } else if (choice === "local-bin-wasm") {
        const wf = $("bn-model-file").files && $("bn-model-file").files[0];
        const tf = $("bn-tok-file").files && $("bn-tok-file").files[0];
        if (!wf || !tf) {
          throw new Error("Select both a llama2.c weights .bin file and tokenizer.bin first.");
        }
        say($("bn-load-status"), "Reading local model files into WebAssembly memory...", false);
        const [wBuf, tBuf] = await Promise.all([wf.arrayBuffer(), tf.arrayBuffer()]);
        activeEngine = createLlama2Engine(wf.name.replace(/\.bin$/i, "") + "-wasm", wBuf, tBuf);
      } else {
        const spec = MODEL_CATALOG[choice];
        const [wBuf, tBuf] = await Promise.all([
          fetchCachedBuffer(spec.cacheName, spec.weightsURL, spec.label + " weights"),
          fetchCachedBuffer(spec.cacheName, spec.tokURL, spec.label + " tokenizer"),
        ]);
        activeEngine = createLlama2Engine(choice, wBuf, tBuf);
      }
      say($("bn-load-status"), "Ready: " + activeEngine.modelName + " (" + activeEngine.engineLabel + ").", false);
      $("bn-test-run").disabled = false;
      $("bn-share-start").disabled = false;
      addLog("Model ready: " + activeEngine.modelName);
    } catch (e) {
      say($("bn-load-status"), e && e.message ? e.message : "Could not load model.", true);
    } finally {
      loadBtn.disabled = false;
    }
  }

  function promptFromMessages(messages) {
    if (!Array.isArray(messages) || messages.length === 0) return "";
    const parts = [];
    for (const m of messages) {
      if (!m || typeof m.content !== "string") continue;
      parts.push(m.content.trim());
    }
    return parts.join("\n").trim();
  }

  async function runLocalTest() {
    if (!activeEngine || busy) return;
    const prompt = $("bn-test-prompt").value.trim();
    if (!prompt) return;
    busy = true;
    $("bn-test-run").disabled = true;
    const outEl = $("bn-test-out");
    outEl.textContent = "";
    const started = performance.now();
    try {
      const res = await activeEngine.generate(prompt, 96, 0.7, (delta) => {
        outEl.textContent += delta;
      });
      const secs = ((performance.now() - started) / 1000).toFixed(2);
      addLog("Local test: " + res.completionTokens + " tokens in " + secs + " s");
    } catch (e) {
      outEl.textContent = "Error: " + (e && e.message ? e.message : "generation failed");
    } finally {
      busy = false;
      $("bn-test-run").disabled = false;
    }
  }

  function setShareUI(sharing, label) {
    const pill = $("bn-share-pill");
    $("bn-share-start").hidden = sharing;
    $("bn-share-stop").hidden = !sharing;
    pill.textContent = label || (sharing ? "LIVE · VOUCHED TAB" : "LOCAL ONLY");
    pill.className = sharing ? "bn-pill online" : "bn-pill";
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
    setShareUI(false, "LOCAL ONLY");
    $("bn-endpoint-line").hidden = true;
    if (note) {
      say($("bn-share-status"), note, false);
      addLog(note);
    }
  }

  async function startSharing() {
    if (!activeEngine) {
      say($("bn-share-status"), "Load a local model first.", true);
      return;
    }
    const key = $("bn-share-key").value.trim();
    if (!key) {
      say($("bn-share-status"), "Paste a peer-vouched key or box owner key first.", true);
      $("bn-share-key").focus();
      return;
    }
    const displayName = $("bn-display-name").value.trim();
    $("bn-share-start").disabled = true;
    say($("bn-share-status"), "Verifying vouch and opening browser worker session...", false);

    try {
      const resp = await fetch("/api/browser-nodes/session", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: "Bearer " + key,
        },
        body: JSON.stringify({
          display_name: displayName,
          model: activeEngine.modelName,
          engine: activeEngine.engineLabel,
        }),
      });
      const data = await resp.json().catch(() => null);
      if (!resp.ok || !data || !data.session_token) {
        const msg = data && data.error && data.error.message ? data.error.message : "Session request rejected.";
        say($("bn-share-status"), msg, true);
        $("bn-share-start").disabled = false;
        return;
      }

      const wsScheme = location.protocol === "https:" ? "wss://" : "ws://";
      const ws = new WebSocket(wsScheme + location.host + "/agent/browser");
      shareWS = ws;

      ws.addEventListener("open", () => {
        ws.send(JSON.stringify({
          type: "auth",
          token: data.session_token,
          model: activeEngine.modelName,
          display_name: displayName,
          engine: activeEngine.engineLabel,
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
          const vouched = Array.isArray(msg.vouched_by) && msg.vouched_by.length ? " · Vouched by " + msg.vouched_by.join(", ") : "";
          setShareUI(true, "LIVE · " + msg.id);
          say($("bn-share-status"), "Connected as " + msg.id + " (" + msg.trust_label + vouched + "). Keep this tab open to serve community calls.", false);
          const epLine = $("bn-endpoint-line");
          epLine.textContent = "Opt-in chat endpoint: " + location.origin + msg.endpoint;
          epLine.hidden = false;
          addLog("Online as " + msg.id + vouched);
          pollPool();
          return;
        }
        if (msg.type === "req" && msg.req_id) {
          if (busy || !activeEngine) {
            ws.send(JSON.stringify({ type: "error", req_id: msg.req_id, message: "browser tab busy" }));
            return;
          }
          busy = true;
          const started = performance.now();
          try {
            const prompt = promptFromMessages(msg.messages);
            const res = await activeEngine.generate(prompt, msg.max_tokens || 128, msg.temperature, (delta) => {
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
                prompt_tokens: res.promptTokens,
                completion_tokens: res.completionTokens,
              }));
            }
            const secs = ((performance.now() - started) / 1000).toFixed(2);
            addLog("Served call: " + res.completionTokens + " tokens in " + secs + " s");
          } catch (err) {
            if (ws.readyState === WebSocket.OPEN) {
              ws.send(JSON.stringify({
                type: "error",
                req_id: msg.req_id,
                message: err && err.message ? err.message : "generation failed",
              }));
            }
            addLog("Call failed locally");
          } finally {
            busy = false;
            pollPool();
          }
        }
      });

      ws.addEventListener("close", (ev) => {
        if (shareWS === ws) {
          shareWS = null;
          releaseWakeLock();
          setShareUI(false, "LOCAL ONLY");
          $("bn-share-start").disabled = false;
          $("bn-endpoint-line").hidden = true;
          const reason = ev && ev.reason ? " (" + ev.reason + ")" : "";
          say($("bn-share-status"), "Disconnected from community pool" + reason + ".", false);
          addLog("Disconnected" + reason);
          pollPool();
        }
      });
    } catch (e) {
      say($("bn-share-status"), "Could not reach the gateway.", true);
      $("bn-share-start").disabled = false;
    }
  }

  function renderPool(nodes) {
    const list = $("bn-pool-list");
    const empty = $("bn-pool-empty");
    if (!list || !empty) return;
    const valid = Array.isArray(nodes) ? nodes : [];
    empty.hidden = valid.length > 0;
    const cards = valid.map((n) => {
      const card = el("article", "bn-card");
      const head = el("div", "bn-card-head");
      head.append(el("strong", "", n.display_name || n.id));
      head.append(el("span", n.busy ? "bn-pill busy" : "bn-pill online", n.busy ? "BUSY (1/1)" : "WASM TAB"));
      const vouchText = Array.isArray(n.vouched_by) && n.vouched_by.length
        ? (n.trust_label || "Vouched browser tab") + " · Vouched by " + n.vouched_by.join(", ")
        : (n.trust_label || "Vouched browser tab");
      card.append(
        head,
        el("p", "bn-card-trust", vouchText),
        el("p", "bn-card-meta", "Model: " + (n.model || "wasm") + " · Engine: " + (n.engine || "WebAssembly")),
        el("p", "bn-card-meta", "Device: " + (n.gpu || "Browser") + " · Calls served: " + String(n.calls_served || 0))
      );
      return card;
    });
    list.replaceChildren(...cards);
  }

  async function pollPool() {
    const r = await call("GET", "/api/browser-nodes");
    if (r.ok && Array.isArray(r.data)) {
      renderPool(r.data);
    }
  }

  $("bn-model").addEventListener("change", () => {
    $("bn-local-files").hidden = $("bn-model").value !== "local-bin-wasm";
  });
  $("bn-load").addEventListener("click", loadSelectedModel);
  $("bn-test-run").addEventListener("click", runLocalTest);
  $("bn-share-start").addEventListener("click", startSharing);
  $("bn-share-stop").addEventListener("click", () => stopSharing("Stopped sharing this browser tab."));

  initWasmKernel();
  probeHardware();
  const poolPoller = poller(pollPool, 4000);
  poolPoller.start();
  CT.siteInfo();
});
