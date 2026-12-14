// Dedicated module Web Worker for WebLLM WebGPU+WASM inference on /browser-node so GPU model
// loading and token generation never block the page UI thread.
import { WebWorkerMLCEngineHandler } from "/vendor/web-llm.js";

// Chrome's Cache.add() fails with NetworkError on Hugging Face's cross-origin Xet CDN redirects
// (us.aws.cdn.hf.co), and multi-GB models (5-6+ GB) can exceed Chrome's per-origin CacheStorage
// quota. Fetching via fetch() + Cache.put() with a one-shot in-memory fallback when disk cache
// quota is full keeps both small cached reloads and 6+ GB GPU loads working cleanly.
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

const handler = new WebWorkerMLCEngineHandler();
self.onmessage = (msg) => {
  handler.onmessage(msg);
};
