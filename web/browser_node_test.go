package web

import (
	"strings"
	"testing"
)

// TestBrowserNodePageCopy: what BrowserNode.exe says about itself, its engine and the trust in a shared tab
// stands in the page before any script runs, and so does every id that its script and the tests know.
func TestBrowserNodePageCopy(t *testing.T) {
	page := read(t, "browser-node.html")
	text := visible(page)
	for _, want := range []string{
		"Run a local AI model right inside this browser tab using WebGPU and WebAssembly.",
		"Best in desktop Chrome, Edge or Brave (full WebGPU support for 3B to 9B models); phones and Safari work best with the 360M to 1.7B models or the CPU WebAssembly fallback.",
		"Anyone can test locally without a key.",
		"Sharing your tab to the community pool requires a peer-vouched key or a box owner key so every browser worker stays accountable.",
		"Trust boundary: browser tabs carry the explicit label Vouched browser tab (wasm-tab)",
		"stay separate from dedicated boxes and the Founding Heroes leaderboard, serve 1 call at a time, and disconnect at once if the key or peer vouch is revoked.",
		"Session activity (metadata only; prompts stay private)",
		"Online vouched browser tabs appear here while their contributors keep BrowserNode.exe open.",
		"BrowserNode.exe needs JavaScript.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("browser-node.html lacks %q", want)
		}
	}
	for _, id := range []string{
		"bn-setup-window", "bn-live-window", "bn-caps", "cap-wasm", "cap-webgpu", "cap-builtin", "cap-cores",
		"bn-model", "bn-load", "bn-local-files", "bn-model-file", "bn-tok-file", "bn-load-status",
		"bn-test-prompt", "bn-test-run", "bn-test-out", "bn-share-key", "bn-display-name", "bn-share-start",
		"bn-share-stop", "bn-share-pill", "bn-share-status", "bn-endpoint-line", "bn-log", "bn-pool-empty", "bn-pool-list",
	} {
		if n := strings.Count(page, `id="`+id+`"`); n != 1 {
			t.Errorf("browser-node.html has %d elements with the id %s", n, id)
		}
	}
	// WebLLM weighs several megabytes. The page fetches it when somebody presses Load model.
	if strings.Contains(page, "web-llm.js") || strings.Contains(read(t, "browser-node.js"), "/vendor/web-llm.js") {
		t.Error("the page or its script fetches WebLLM as it opens")
	}
	if !strings.Contains(read(t, "browser-node-engine.js"), `from "/vendor/web-llm.js"`) {
		t.Error("browser-node-engine.js does not fetch WebLLM")
	}
}
