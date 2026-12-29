// WebLLM for BrowserNode.exe. It weighs several megabytes, so browser-node.js adds this script when somebody
// loads a model for the GPU, and the page itself opens without it.
import { CreateWebWorkerMLCEngine, CreateMLCEngine, prebuiltAppConfig } from "/vendor/web-llm.js";

window.CTWebLLM = { CreateWebWorkerMLCEngine, CreateMLCEngine, prebuiltAppConfig };
