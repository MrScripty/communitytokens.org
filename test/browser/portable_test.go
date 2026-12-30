// End-to-end headless Chrome test of portable conversations (#28) and portable AI personas (#29)
// in Public AI Messenger on both desktop (1920x1080) and phone (390x844) viewports under live CSP.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestChatSaveLoadAndPortablePersonas ./test/browser/
package browser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
)

func TestChatSaveLoadAndPortablePersonas(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startChatSite(t)

	var engineCalls atomic.Int32
	var lastBody atomic.Value
	var summaryRound atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen-portable","object":"model"}]}`)
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		engineCalls.Add(1)
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		body := string(b)
		lastBody.Store(body)
		stream := strings.Contains(body, `"stream":true`)

		// Dynamic persona synthesis: first round returns JSON persona (hitting length limit), second continues summary cleanly.
		if strings.Contains(body, "Synthesize a portable AI persona dynamically") || strings.Contains(body, "Continue the reconstructed context summary") {
			n := summaryRound.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				personaJSON, _ := json.Marshal(map[string]string{
					"name":          "Cedar Archivist",
					"system_prompt": "You are Cedar Archivist, a precise community archivist drawn from the conversation.",
					"summary":       "Part 1: Explored portable AI personas across community boxes.",
				})
				resp, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{{
						"index":         0,
						"finish_reason": "length",
						"message":       map[string]any{"role": "assistant", "content": string(personaJSON)},
					}},
				})
				_, _ = w.Write(resp)
				return
			}
			resp, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"index":         0,
					"finish_reason": "stop",
					"message":       map[string]any{"role": "assistant", "content": "Part 2: Emphasized transparency about the seam."},
				}},
			})
			_, _ = w.Write(resp)
			return
		}

		reply := "Hello from the portable community test."
		if strings.Contains(body, "RECONSTRUCTED CONTEXT") && strings.Contains(body, "Harrison") {
			reply = "Harrison responding with reconstructed context intact."
		} else if strings.Contains(body, "remember my cedar notebook") {
			reply = "Yes, I see your cedar notebook from the loaded conversation."
		}

		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": reply}}},
			})
			_, _ = w.Write([]byte("data: "))
			_, _ = w.Write(chunk)
			_, _ = w.Write([]byte("\n\n"))
			_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":30,\"completion_tokens\":14}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		resp, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": reply}}},
		})
		_, _ = w.Write(resp)
	})
	eng := httptest.NewServer(mux)
	t.Cleanup(eng.Close)

	env := chatEnrollNamed(t, s, "box-port", "Portable Box", eng.URL, "qwen-portable")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := agent.Run(ctx, env); err != nil {
			t.Errorf("run box-port: %v", err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	for deadline := time.Now().Add(10 * time.Second); ; pause(t.Context(), 100*time.Millisecond) {
		req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, s.server+"/api/boxes", nil)
		if rerr == nil {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if strings.Contains(string(b), `"box-port"`) && strings.Contains(string(b), `"status":"online"`) {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for box-port online")
		}
	}

	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true, "label": "portable-e2e"}, nil, &k)

	captureDownload := func(t *testing.T, p *chatTab, btnSel string) string {
		t.Helper()
		p.eval("arm download capture", `(() => {
			delete window.__ctCaptured;
			const orig = URL.createObjectURL;
			URL.createObjectURL = (blob) => {
				URL.createObjectURL = orig;
				if (blob && typeof blob.text === "function") {
					blob.text().then((txt) => { window.__ctCaptured = txt; });
				}
				return orig.call(URL, blob);
			};
			return "armed";
		})()`)
		p.click(btnSel)
		p.wait("download captured for "+btnSel, `typeof window.__ctCaptured === "string" && window.__ctCaptured.length > 0`, 5*time.Second)
		return p.eval("read captured "+btnSel, `(() => { const s = window.__ctCaptured; delete window.__ctCaptured; return s; })()`)
	}

	for _, vp := range []chatViewport{
		{name: "portable-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "portable-390x844", width: 390, height: 844, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			summaryRound.Store(0)
			p := newChatTab(t, vp)
			p.open(s.origin + "/messenger#k=" + k.Key)
			p.wait("box-port online", `document.querySelector("#load").textContent.includes("1 online box")`, 10*time.Second)

			// 1. Have a conversation turn, then save JSON and export Markdown (verify zero API key leak & zero network call).
			p.send("Notes about my cedar notebook.", true)
			p.wait("initial reply", `document.querySelector(".convo:not([hidden])").textContent.includes("Hello from the portable community test.")`, 10*time.Second)

			callsBeforeSave := engineCalls.Load()
			p.click(`.task a[href="#options-panel"]`)
			p.wait("options panel open", `!document.querySelector("#options-panel").hidden`, 5*time.Second)

			exportedJSON := captureDownload(t, p, "#save-chat")
			exportedMD := captureDownload(t, p, "#export-md")
			if engineCalls.Load() != callsBeforeSave {
				t.Fatalf("save/export made unexpected engine calls: got %d want %d", engineCalls.Load(), callsBeforeSave)
			}
			if strings.Contains(exportedJSON, k.Key) || strings.Contains(exportedMD, k.Key) {
				t.Fatal("exported conversation leaked API key")
			}
			if !strings.Contains(exportedJSON, `"communitytokens.conversation"`) || !strings.Contains(exportedJSON, `cedar notebook`) {
				t.Fatalf("unexpected exported JSON: %s", exportedJSON)
			}
			if !strings.Contains(exportedMD, "Public AI Messenger") || !strings.Contains(exportedMD, "box-port") {
				t.Fatalf("unexpected exported Markdown: %s", exportedMD)
			}

			// 2. Test malformed and future-version file rejection, then load the valid saved file after reload.
			tmpDir := t.TempDir()
			badPath := filepath.Join(tmpDir, "bad.json")
			futurePath := filepath.Join(tmpDir, "future.json")
			goodChatPath := filepath.Join(tmpDir, "saved.ctchat.json")
			if err := os.WriteFile(badPath, []byte("{not valid json"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(futurePath, []byte(`{"format":"communitytokens.conversation","version":99,"turns":[]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(goodChatPath, []byte(exportedJSON), 0o600); err != nil {
				t.Fatal(err)
			}

			p.do("upload malformed chat JSON", chromedp.SetUploadFiles(chromedp.CSS("#load-chat-file"), []string{badPath}))
			p.wait("malformed error shown", `document.querySelector(".convo:not([hidden])").textContent.includes("Could not read")`, 5*time.Second)

			p.do("upload future version chat JSON", chromedp.SetUploadFiles(chromedp.CSS("#load-chat-file"), []string{futurePath}))
			p.wait("future version error shown", `document.querySelector(".convo:not([hidden])").textContent.includes("newer format version")`, 5*time.Second)

			// Reload fresh tab, load saved conversation (0 engine calls), then send follow-up and verify history carried.
			p.open(s.origin + "/messenger#k=" + k.Key)
			p.wait("reloaded box online", `document.querySelector("#load").textContent.includes("1 online box")`, 10*time.Second)
			callsBeforeLoad := engineCalls.Load()
			p.do("upload saved conversation file", chromedp.SetUploadFiles(chromedp.CSS("#load-chat-file"), []string{goodChatPath}))
			p.wait("restored turn visible", `document.querySelector(".convo:not([hidden])").textContent.includes("Notes about my cedar notebook.")`, 5*time.Second)
			if engineCalls.Load() != callsBeforeLoad {
				t.Fatalf("loading conversation made unexpected engine calls: got %d want %d", engineCalls.Load(), callsBeforeLoad)
			}
			p.send("Do you remember my cedar notebook?", true)
			p.wait("follow-up reply", `document.querySelector(".convo:not([hidden])").textContent.includes("Yes, I see your cedar notebook")`, 10*time.Second)
			if body, _ := lastBody.Load().(string); !strings.Contains(body, "Notes about my cedar notebook.") {
				t.Fatalf("follow-up request did not carry restored conversation history: %s", body)
			}

			// 3. Export Persona (#29): generate summary (hits length -> Continue -> edit -> download).
			p.click(`.task a[href="#options-panel"]`)
			p.wait("options panel open for persona", `!document.querySelector("#options-panel").hidden`, 5*time.Second)
			p.click("#export-persona")
			p.wait("persona editor visible", `!document.querySelector("#persona-editor").hidden`, 5*time.Second)
			// Verify Generate from chat and Download .persona.json are actually inside the visible viewport (not clipped by 100dvh shell).
			p.wait("persona action buttons visible inside viewport", `(() => {
				const gen = document.querySelector("#persona-generate").getBoundingClientRect();
				const dl = document.querySelector("#persona-download").getBoundingClientRect();
				const vh = window.innerHeight;
				return gen.height > 0 && dl.height > 0 && gen.top >= 0 && gen.bottom <= vh && dl.top >= 0 && dl.bottom <= vh;
			})()`, 5*time.Second)
			// Opening Export persona with chat history automatically synthesizes name, system prompt, and summary from the conversation.
			p.wait("auto-synthesized persona & continue button", `document.querySelector("#persona-name").value === "Cedar Archivist" && document.querySelector("#persona-system").value.includes("Cedar Archivist") && document.querySelector("#persona-summary").value.includes("Part 1:") && !document.querySelector("#persona-continue").hidden`, 10*time.Second)
			p.click("#persona-continue")
			p.wait("continued summary appended", `document.querySelector("#persona-summary").value.includes("Part 2:")`, 10*time.Second)

			// Edit persona name & system prompt before saving.
			p.eval("edit persona name and prompt", `(() => {
				document.querySelector("#persona-name").value = "Harrison";
				document.querySelector("#persona-system").value = "You are Harrison, an eloquent historical philosopher.";
				document.querySelector("#persona-guardrails").checked = true;
				return "edited";
			})()`)

			callsBeforePersonaDL := engineCalls.Load()
			exportedPersona := captureDownload(t, p, "#persona-download")
			if engineCalls.Load() != callsBeforePersonaDL {
				t.Fatalf("persona download made unexpected engine call")
			}
			if strings.Contains(exportedPersona, k.Key) {
				t.Fatal("exported persona leaked API key")
			}
			if !strings.Contains(exportedPersona, `"communitytokens.persona"`) || !strings.Contains(exportedPersona, `"reconstructed_context"`) || !strings.Contains(exportedPersona, `"Harrison"`) {
				t.Fatalf("unexpected exported persona JSON: %s", exportedPersona)
			}

			// 4. Import Persona (#29) in fresh tab: zero network call, adds Harrison contact, shows seam + full prompt/summary before first message.
			personaPath := filepath.Join(tmpDir, "harrison.persona.json")
			if err := os.WriteFile(personaPath, []byte(exportedPersona), 0o600); err != nil {
				t.Fatal(err)
			}
			p.open(s.origin + "/messenger#k=" + k.Key)
			p.wait("reloaded for persona import", `document.querySelector("#load").textContent.includes("1 online box")`, 10*time.Second)
			callsBeforeImport := engineCalls.Load()
			p.do("import persona file", chromedp.SetUploadFiles(chromedp.CSS("#import-persona-file"), []string{personaPath}))
			p.wait("Harrison contact active with visible seam and prompt", `(() => {
				const seam = document.querySelector("#persona-seam");
				const txt = document.querySelector(".convo:not([hidden])").textContent || "";
				return document.querySelector("#chat-name").textContent === "Harrison" &&
					seam && !seam.hidden && seam.textContent.includes("reconstructed context") &&
					txt.includes("eloquent historical philosopher") &&
					txt.includes("Part 1:") && txt.includes("Part 2:");
			})()`, 5*time.Second)
			if engineCalls.Load() != callsBeforeImport {
				t.Fatalf("importing persona made unexpected engine calls")
			}

			// Send a message to Harrison -> verify labelled RECONSTRUCTED CONTEXT block arrives in system prompt.
			p.send("Good evening, Harrison.", true)
			p.wait("Harrison replied", `document.querySelector(".convo:not([hidden])").textContent.includes("Harrison responding with reconstructed context intact.")`, 10*time.Second)
			if body, _ := lastBody.Load().(string); !strings.Contains(body, "RECONSTRUCTED CONTEXT") || !strings.Contains(body, "Part 1:") {
				t.Fatalf("Harrison request missing labelled RECONSTRUCTED CONTEXT block: %s", body)
			}

			// 5. Save conversation from imported persona, reload, load it -> restores BOTH Harrison contact & turns (#29 AC 9).
			p.click(`.task a[href="#options-panel"]`)
			p.wait("options open for persona chat save", `!document.querySelector("#options-panel").hidden`, 5*time.Second)
			personaChatJSON := captureDownload(t, p, "#save-chat")
			personaChatPath := filepath.Join(tmpDir, "harrison-chat.ctchat.json")
			if err := os.WriteFile(personaChatPath, []byte(personaChatJSON), 0o600); err != nil {
				t.Fatal(err)
			}
			p.open(s.origin + "/messenger#k=" + k.Key)
			p.wait("reloaded for persona chat restore", `document.querySelector("#load").textContent.includes("1 online box")`, 10*time.Second)
			p.do("load Harrison conversation", chromedp.SetUploadFiles(chromedp.CSS("#load-chat-file"), []string{personaChatPath}))
			p.wait("Harrison persona and turns restored", `(() => {
				const txt = document.querySelector(".convo:not([hidden])").textContent || "";
				return document.querySelector("#chat-name").textContent === "Harrison" &&
					txt.includes("Good evening, Harrison.") &&
					txt.includes("Harrison responding with reconstructed context intact.");
			})()`, 5*time.Second)

			checkChatPage(t, p)
		})
	}
}
