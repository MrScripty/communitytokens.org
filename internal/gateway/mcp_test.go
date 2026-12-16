package gateway

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// seedMCPEnv starts a gateway on a fake clock with the boxes, key, usage rows and vouch the
// directory tools read: sev online with chat, kkrig offline with images, test-hidden, key alice1.
func seedMCPEnv(t *testing.T) *gwEnv {
	t.Helper()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)

	chatCard := testCard("sev-mac")
	chatCard.AgentVersion = "0.1.11"
	chatCard.AllowTools = true
	chatCard.Capabilities = []string{proto.CapChat}
	chatCard.Models = []proto.Model{{Name: "qwen4:35b-a3b"}}

	imgCard := testCard("kk-rig")
	imgCard.AgentVersion = "0.1.11"
	imgCard.Capabilities = []string{proto.CapImages}
	imgCard.Models = []proto.Model{{Name: "flux-schnell"}}

	sev := e.enroll("sev", chatCard, "Sev MacBook")
	e.enroll("kkrig", imgCard, "KK Studio")
	e.enroll("test-hidden", testCard("test-host"), "Hidden Test Box")
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_alice", Hash: hashSecret("ctk_alice"), Label: "alice1", CreatedAt: fc.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	// Bring sev online, leave kk offline to test status filtering.
	e.connectCard("sev", sev.token, true, &chatCard)

	// Record one 200 chat call and one 503 error call for ledger filtering.
	pt, ct := 120, 45
	if err := e.st.InsertUsage(t.Context(), store.Usage{
		ID: "u1", TS: fc.Now(), Box: "sev", KeyID: "key_alice", Model: "qwen4:35b-a3b",
		PromptTokens: &pt, CompletionTokens: &ct, DurationMS: 820, Status: http.StatusOK,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.InsertUsage(t.Context(), store.Usage{
		ID: "u2", TS: fc.Now(), Box: "kkrig", KeyID: "key_alice", Model: "flux-schnell",
		DurationMS: 12, Status: http.StatusServiceUnavailable,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_alice", "sev", fc.Now()); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestMCPProtocolAndReadOnlyTools(t *testing.T) {
	e := seedMCPEnv(t)

	callMCP := func(body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		return e.serve(r)
	}

	// GET /mcp answers 405 with Allow: POST.
	getReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", nil)
	getReq.Host = "communitytokens.org"
	getRes := e.serve(getReq).want(t, http.StatusMethodNotAllowed)
	if allow := getRes.hdr.Get("Allow"); allow != "POST" {
		t.Errorf("GET /mcp Allow = %q, want POST", allow)
	}

	// initialize negotiates protocol and returns Cache-Control: no-store.
	initRes := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`).want(t, http.StatusOK)
	if cc := initRes.hdr.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var rpcResp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   *mcpError       `json:"error"`
	}
	initRes.decode(t, &rpcResp)
	if rpcResp.Error != nil || rpcResp.JSONRPC != "2.0" {
		t.Fatalf("initialize error: %+v", rpcResp)
	}
	if !strings.Contains(string(rpcResp.Result), `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("initialize result = %s", rpcResp.Result)
	}

	// Notification without id gets 202 Accepted and no body.
	notif := callMCP(`{"jsonrpc":"2.0","method":"notifications/initialized"}`).want(t, http.StatusAccepted)
	if len(notif.body) != 0 {
		t.Errorf("notification body = %q, want empty", notif.body)
	}

	// ping returns {}.
	callMCP(`{"jsonrpc":"2.0","id":"p1","method":"ping"}`).want(t, http.StatusOK)

	// tools/list returns all 7 read-only tools.
	listRes := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`).want(t, http.StatusOK)
	var listWrap struct {
		Result struct {
			Tools []mcpToolDef `json:"tools"`
		} `json:"result"`
	}
	listRes.decode(t, &listWrap)
	if len(listWrap.Result.Tools) != 7 {
		t.Fatalf("tools/list count = %d, want 7", len(listWrap.Result.Tools))
	}
	for _, td := range listWrap.Result.Tools {
		if !td.Annotations.ReadOnlyHint || td.Annotations.DestructiveHint {
			t.Errorf("tool %s annotations = %+v, want readOnlyHint=true destructiveHint=false", td.Name, td.Annotations)
		}
	}

	// Helper to call a tool and decode its structuredContent.
	toolCall := func(name, argsJSON string) mcpToolResult {
		t.Helper()
		payload := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `","arguments":` + argsJSON + `}}`
		var wrap struct {
			Result mcpToolResult `json:"result"`
			Error  *mcpError     `json:"error"`
		}
		callMCP(payload).want(t, http.StatusOK).decode(t, &wrap)
		if wrap.Error != nil {
			t.Fatalf("tool %s rpc error: %+v", name, wrap.Error)
		}
		if len(wrap.Result.Content) == 0 {
			t.Fatalf("tool %s returned empty content", name)
		}
		return wrap.Result
	}

	// ct_network_stats
	statsRes := toolCall("ct_network_stats", `{}`)
	if statsRes.IsError || !strings.Contains(statsRes.Content[0].Text, `"boxes_online": 1`) {
		t.Fatalf("ct_network_stats = %+v", statsRes)
	}

	// ct_list_boxes filters by status, capability, allow_tools_only and excludes test-* boxes.
	allBoxes := toolCall("ct_list_boxes", `{}`)
	if strings.Contains(allBoxes.Content[0].Text, "test-hidden") {
		t.Fatalf("ct_list_boxes leaked test box: %s", allBoxes.Content[0].Text)
	}
	onlineTools := toolCall("ct_list_boxes", `{"status":"online","allow_tools_only":true}`)
	if !strings.Contains(onlineTools.Content[0].Text, `"count": 1`) || !strings.Contains(onlineTools.Content[0].Text, `"sev"`) {
		t.Fatalf("ct_list_boxes online+tools = %s", onlineTools.Content[0].Text)
	}
	imgBoxes := toolCall("ct_list_boxes", `{"capability":"images"}`)
	if !strings.Contains(imgBoxes.Content[0].Text, `"count": 1`) || !strings.Contains(imgBoxes.Content[0].Text, `"kkrig"`) {
		t.Fatalf("ct_list_boxes images = %s", imgBoxes.Content[0].Text)
	}

	// ct_get_box found vs unknown/test
	sevBox := toolCall("ct_get_box", `{"name":"sev"}`)
	if sevBox.IsError || !strings.Contains(sevBox.Content[0].Text, `"qwen4:35b-a3b"`) {
		t.Fatalf("ct_get_box sev = %+v", sevBox)
	}
	if !toolCall("ct_get_box", `{"name":"test-hidden"}`).IsError {
		t.Errorf("ct_get_box test-hidden should return isError")
	}

	// ct_recent_ledger filters errors_only
	errLedger := toolCall("ct_recent_ledger", `{"errors_only":true,"limit":10}`)
	if errLedger.IsError || !strings.Contains(errLedger.Content[0].Text, `"count": 1`) || !strings.Contains(errLedger.Content[0].Text, `"kkrig"`) {
		t.Fatalf("ct_recent_ledger errors_only = %s", errLedger.Content[0].Text)
	}

	// ct_leaderboard
	boardRes := toolCall("ct_leaderboard", `{}`)
	if boardRes.IsError || !strings.Contains(boardRes.Content[0].Text, `"contributors"`) {
		t.Fatalf("ct_leaderboard = %+v", boardRes)
	}

	// ct_check_vouches for key label & unknown
	vouchRes := toolCall("ct_check_vouches", `{"subject_type":"key","subject_id":"alice1"}`)
	if vouchRes.IsError || !strings.Contains(vouchRes.Content[0].Text, `"sev"`) || !strings.Contains(vouchRes.Content[0].Text, `"count": 1`) {
		t.Fatalf("ct_check_vouches alice1 = %+v", vouchRes)
	}
	if !toolCall("ct_check_vouches", `{"subject_type":"box","subject_id":"nobody"}`).IsError {
		t.Errorf("ct_check_vouches nobody should return isError")
	}

	// Protocol error cases: bad JSON, unknown method, unknown tool, oversized body.
	var errWrap struct {
		Error *mcpError `json:"error"`
	}
	callMCP(`{bad`).want(t, http.StatusOK).decode(t, &errWrap)
	if errWrap.Error == nil || errWrap.Error.Code != mcpErrParse {
		t.Errorf("bad JSON error = %+v, want %d", errWrap.Error, mcpErrParse)
	}
	errWrap.Error = nil
	callMCP(`{"jsonrpc":"2.0","id":9,"method":"resources/list"}`).want(t, http.StatusOK).decode(t, &errWrap)
	if errWrap.Error == nil || errWrap.Error.Code != mcpErrMethodNotFound {
		t.Errorf("unknown method error = %+v, want %d", errWrap.Error, mcpErrMethodNotFound)
	}
	errWrap.Error = nil
	callMCP(`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"nope"}}`).want(t, http.StatusOK).decode(t, &errWrap)
	if errWrap.Error == nil || errWrap.Error.Code != mcpErrInvalidParams {
		t.Errorf("unknown tool error = %+v, want %d", errWrap.Error, mcpErrInvalidParams)
	}
	callMCP(strings.Repeat("x", maxJSONBody+10)).want(t, http.StatusRequestEntityTooLarge)
}

var updateMCPGolden = flag.Bool("update", false, "write the MCP golden files")

// mcpPost sends one JSON-RPC request through the gateway and decodes the result member.
func mcpPost(t *testing.T, e *gwEnv, body string) json.RawMessage {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	res := e.serve(r).want(t, http.StatusOK)
	var wrap struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	res.decode(t, &wrap)
	if wrap.Error != nil {
		t.Fatalf("rpc error for %s: %s", body, wrap.Error)
	}
	return wrap.Result
}

// checkMCPGolden compares got with the golden file as decoded JSON, or writes the file under -update.
func checkMCPGolden(t *testing.T, name string, got any) {
	t.Helper()
	path := filepath.Join("testdata", "mcp", name)
	if *updateMCPGolden {
		b, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v (run with -update to write it)", path, err)
	}
	var want any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	// Round-trip got so both sides hold plain decoded JSON.
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotAny any
	if err := json.Unmarshal(gb, &gotAny); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotAny, want) {
		gotPretty, _ := json.MarshalIndent(gotAny, "", "  ")
		t.Errorf("%s differs from the golden file; got:\n%s", name, gotPretty)
	}
}

// TestMCPDirectoryToolsGolden pins the seven directory tools: the tool list and one result per
// tool, plus two error results, so a change of handler keeps names, schemas, annotations and answers.
func TestMCPDirectoryToolsGolden(t *testing.T) {
	e := seedMCPEnv(t)

	var list struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(mcpPost(t, e, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 7 {
		t.Fatalf("tools/list holds %d tools, want 7", len(list.Tools))
	}
	checkMCPGolden(t, "tools.golden.json", list.Tools)

	calls := []struct{ label, name, args string }{
		{"ct_network_stats", "ct_network_stats", `{}`},
		{"ct_list_boxes", "ct_list_boxes", `{"status":"online","allow_tools_only":true}`},
		{"ct_get_box", "ct_get_box", `{"name":"sev"}`},
		{"ct_recent_ledger", "ct_recent_ledger", `{"errors_only":true,"limit":10}`},
		{"ct_leaderboard", "ct_leaderboard", `{}`},
		{"ct_check_vouches", "ct_check_vouches", `{"subject_type":"key","subject_id":"alice1"}`},
		{"ct_list_browser_nodes", "ct_list_browser_nodes", `{}`},
		{"ct_get_box_hidden", "ct_get_box", `{"name":"test-hidden"}`},
		{"ct_check_vouches_unknown_box", "ct_check_vouches", `{"subject_type":"box","subject_id":"nobody"}`},
	}
	type goldenCall struct {
		Text              string `json:"text"`
		StructuredContent any    `json:"structuredContent"`
		IsError           bool   `json:"isError"`
	}
	got := map[string]goldenCall{}
	for _, c := range calls {
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + c.name + `","arguments":` + c.args + `}}`
		var res struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent any  `json:"structuredContent"`
			IsError           bool `json:"isError"`
		}
		if err := json.Unmarshal(mcpPost(t, e, body), &res); err != nil {
			t.Fatalf("%s: %v", c.label, err)
		}
		if len(res.Content) == 0 {
			t.Fatalf("%s: empty content", c.label)
		}
		got[c.label] = goldenCall{Text: res.Content[0].Text, StructuredContent: res.StructuredContent, IsError: res.IsError}
	}
	checkMCPGolden(t, "calls.golden.json", got)
}
