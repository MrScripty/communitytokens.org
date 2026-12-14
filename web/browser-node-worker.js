// Dedicated module Web Worker for WebLLM WebGPU+WASM inference on /browser-node so GPU model
// loading and token generation never block the page UI thread.
import { WebWorkerMLCEngineHandler } from "/vendor/web-llm.js";

const handler = new WebWorkerMLCEngineHandler();
self.onmessage = (msg) => {
  handler.onmessage(msg);
};
