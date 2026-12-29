package web

import (
	"fmt"
	"strings"
	"testing"
)

// TestBrowserNodePageCopy: what BrowserNode.exe says about itself, its engine and the trust in a shared tab
// stands in the page before any script runs, and so does every id that its script and the tests know.
func TestBrowserNodePageCopy(t *testing.T) {
	page := read(t, "browser-node.html")
	text := visible(page)
	for _, want := range []string{
		"Load a small AI model into this browser tab and ask it something. It runs on your own device: what you ask stays here, and you need no account.",
		"Let others use the model in this tab for as long as it stays open.",
		"Each shared tab lights up a window of this house.",
		"Run a local AI model right inside this browser tab using WebGPU and WebAssembly.",
		"Best in desktop Chrome, Edge or Brave (full WebGPU support for 3B to 9B models); phones and Safari work best with the 360M to 1.7B models or the CPU WebAssembly fallback.",
		"Anyone can test locally without a key.",
		"Sharing your tab to the community pool requires a peer-vouched key or a box owner key so every browser worker stays accountable.",
		"Trust boundary: browser tabs carry the explicit label Vouched browser tab (wasm-tab)",
		"stay separate from dedicated boxes and the Founding Heroes leaderboard, serve 1 call at a time, and disconnect at once if the key or peer vouch is revoked.",
		"Session activity (metadata only)",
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
	// A newcomer reads what the page does for them and meets the button first. What the browser can do, in its
	// own exact words, comes after the steps.
	at := -1
	for _, mark := range []string{`class="lede"`, `id="bn-load"`, `id="bn-test-run"`, `id="bn-share-start"`, "using WebGPU and WebAssembly.", `id="bn-caps"`} {
		i := strings.Index(page, mark)
		if i <= at {
			t.Errorf("%s stands at %d, ahead of what should come before it", mark, i)
		}
		at = i
	}
	// WebLLM weighs several megabytes. The page fetches it when somebody presses Load model.
	if strings.Contains(page, "web-llm.js") || strings.Contains(read(t, "browser-node.js"), "/vendor/web-llm.js") {
		t.Error("the page or its script fetches WebLLM as it opens")
	}
	if !strings.Contains(read(t, "browser-node-engine.js"), `from "/vendor/web-llm.js"`) {
		t.Error("browser-node-engine.js does not fetch WebLLM")
	}
}

// downloads are the bytes that a browser fetches the first time for each model of BrowserNode.exe, asked for on
// 28 December 2026 at the addresses that the page uses. For WebLLM's models that is the sum of the parts in
// tensor-cache.json, the tokenizer of the model at huggingface.co/mlc-ai, and the model's program (.wasm) in
// v0_2_87/base of mlc-ai/binary-mlc-llm-libs. For TinyStories it is stories15M.bin and tokenizer.bin.
var downloads = map[string]int64{
	"SmolLM2-360M-Instruct-q4f16_1-MLC":        203_614_080 + 2_104_556 + 6_612_452,
	"Qwen2.5-0.5B-Instruct-q4f16_1-MLC":        277_996_288 + 7_031_645 + 5_742_843,
	"Qwen2.5-1.5B-Instruct-q4f16_1-MLC":        868_547_584 + 7_031_645 + 6_225_379,
	"SmolLM2-1.7B-Instruct-q4f16_1-MLC":        962_793_472 + 2_104_556 + 6_662_445,
	"Qwen2.5-3B-Instruct-q4f16_1-MLC":          1_736_187_904 + 7_031_645 + 6_440_745,
	"gemma-4-E2B-it-q4f16_1-MLC":               2_797_577_798 + 32_169_626 + 12_053_022,
	"Qwen3.5-4B-q4f16_1-MLC":                   2_367_117_312 + 12_807_982 + 7_671_593,
	"Mistral-7B-Instruct-v0.3-q4f16_1-MLC":     4_077_395_968 + 1_961_548 + 6_265_600,
	"Llama-3.1-8B-Instruct-q4f16_1-MLC":        4_517_404_672 + 9_084_449 + 7_106_226,
	"DeepSeek-R1-Distill-Llama-8B-q4f16_1-MLC": 4_517_404_672 + 9_084_480 + 7_106_226,
	"Qwen2.5-7B-Instruct-q4f16_1-MLC":          4_284_263_424 + 7_031_645 + 6_358_681,
	"Qwen2.5-Coder-7B-Instruct-q4f16_1-MLC":    4_284_263_424 + 7_031_645 + 6_358_681,
	"Qwen3-8B-q4f16_1-MLC":                     4_607_731_712 + 11_422_654 + 6_875_765,
	"Qwen3.5-9B-q4f16_1-MLC":                   5_038_040_064 + 12_807_982 + 7_693_529,
	"stories15M-wasm":                          60_816_028 + 433_869,
}

// TestBrowserNodeDownloads: beside each model's memory stands what its first load downloads, before anybody
// presses the button: a phone's plan pays for it. The library that runs WebLLM's models, which comes with the
// first of them, counts too.
func TestBrowserNodeDownloads(t *testing.T) {
	library := int64(len(newFile([]byte(read(t, "vendor/web-llm.js")), types[".js"]).pack().packed()))
	page := parsePage(t, "browser-node.html", read(t, "browser-node.html"))
	for _, row := range page.find(byClass("row")) {
		in := row.find(byTag("input"))
		if len(in) != 1 || in[0].attr["name"] != "bn-model" {
			continue
		}
		name := in[0].attr["value"]
		first := row.find(byClass("first"))
		n, known := downloads[name]
		if !known {
			if name != "browser-ai" && name != "local-bin-wasm" || len(first) != 0 {
				t.Errorf("%s: nobody has measured its download, and the page gives %d figures", name, len(first))
			}
			continue
		}
		if strings.HasSuffix(name, "-MLC") {
			n += library
		}
		want := fmt.Sprintf("~%.0f MB", float64(n)/1e6)
		if n >= 1e9 {
			want = fmt.Sprintf("~%.1f GB", float64(n)/1e9)
		}
		if len(first) != 1 || first[0].textContent() != want || !strings.Contains(squash(row.textContent()), want+" to download") {
			t.Errorf("%s: its row reads %q, want %s to download", name, squash(row.textContent()), want)
		}
	}
	if note := page.find(byID("bn-load-note"))[0].textContent(); !strings.HasPrefix(note, "The first load downloads ~215 MB.") {
		t.Errorf("beside the button stands %q, want the download of the model that is chosen", note)
	}
	// tinyllamas has the weights alone. The tokenizer stands in the repository of llama2.c, and the address names the
	// commit, so what visitors load stays the file that was tried. The note names both places.
	if js := read(t, "browser-node.js"); !strings.Contains(js, `tokURL: "https://raw.githubusercontent.com/karpathy/llama2.c/c02865df300f3bd9e567ce061000dc23bf785a17/tokenizer.bin"`) {
		t.Error("browser-node.js fetches the tokenizer of TinyStories from an address that does not have it, or that may change")
	} else if !strings.Contains(js, `"stories15M-wasm": "The first load downloads ~61 MB. The model comes from Hugging Face and its word list from GitHub, `) {
		t.Error("the note of TinyStories leaves out that a part of it comes from GitHub")
	}
}
