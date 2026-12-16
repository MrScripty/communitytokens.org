package gateway

import (
	"bytes"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

const (
	mcpListBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	mcpPingBody = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
)

func mcpCallBody(tool string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":{"name":"sev"}}}`
}

// mcpFrom serves one POST /mcp in process from the given client address, with extra header pairs.
func mcpFrom(t *testing.T, e *gwEnv, addr, body string, hdr ...string) apiResp {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
	r.Host = "communitytokens.org"
	r.RemoteAddr = addr + ":4000"
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	return e.serve(r)
}

func mcpCounts(t *testing.T, e *gwEnv) []store.MCPCount {
	t.Helper()
	rows, err := e.st.MCPCounts(t.Context(), "2000-01-01")
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestMCPGuardContentType(t *testing.T) {
	e := seedMCPEnv(t)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box"), "Content-Type", "text/plain").
		wantError(t, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box"), "Content-Type", "application/json; charset=utf-8").want(t, http.StatusOK)
	if rows := mcpCounts(t, e); len(rows) != 1 || rows[0].Calls != 1 {
		t.Fatalf("counts = %+v, want one row from the accepted call", rows)
	}
}

func TestMCPGuardOrigin(t *testing.T) {
	e := seedMCPEnv(t)
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Origin", "https://evil.example").
		wantError(t, http.StatusForbidden, "cross-site requests are refused")
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Origin", e.gw.baseURL()).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpPingBody).want(t, http.StatusOK)
}

func TestMCPGuardKey(t *testing.T) {
	e := seedMCPEnv(t)
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_nobody").wantError(t, http.StatusUnauthorized, "invalid key")
	if err := e.st.InsertKey(t.Context(), store.Key{ID: "key_off", Hash: hashSecret("ctk_off"), Label: "off", Disabled: true, CreatedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_off").wantError(t, http.StatusUnauthorized, "invalid key")
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_alice").want(t, http.StatusOK)
}

func TestMCPServesNoOAuthMetadata(t *testing.T) {
	e := seedMCPEnv(t)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	r.Host = "communitytokens.org"
	e.serve(r).want(t, http.StatusNotFound)
	res := mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_nobody").want(t, http.StatusUnauthorized)
	if v := res.hdr.Get("WWW-Authenticate"); v != "" {
		t.Fatalf("WWW-Authenticate = %q, want none", v)
	}
}

func TestMCPGuardAnonLimit(t *testing.T) {
	e := seedMCPEnv(t)
	for i := 1; i <= mcpAnonPerMinute; i++ {
		mcpFrom(t, e, "203.0.113.1", mcpPingBody).want(t, http.StatusOK)
	}
	res := mcpFrom(t, e, "203.0.113.1", mcpPingBody)
	res.wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	if got := res.hdr.Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}
	mcpFrom(t, e, "203.0.113.2", mcpPingBody).want(t, http.StatusOK)
	e.clock.Advance(time.Minute)
	mcpFrom(t, e, "203.0.113.1", mcpPingBody).want(t, http.StatusOK)
}

func TestMCPGuardKeyLimit(t *testing.T) {
	e := seedMCPEnv(t)
	if err := e.st.InsertKey(t.Context(), store.Key{ID: "key_bob", Hash: hashSecret("ctk_bob"), Label: "bob1", CreatedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= mcpKeyPerMinute; i++ {
		mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_alice").want(t, http.StatusOK)
	}
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_alice").wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_bob").want(t, http.StatusOK)
}

func TestRateWindowForgets(t *testing.T) {
	w := newRateWindow(2)
	t0 := time.Unix(1_800_000_000, 0).UTC()
	for i, want := range []bool{true, true, false} {
		if got := w.allow("a", t0); got != want {
			t.Fatalf("hit %d allowed = %v, want %v", i+1, got, want)
		}
	}
	if !w.allow("b", t0.Add(61*time.Second)) {
		t.Fatal("b refused")
	}
	if _, held := w.hits["a"]; held || len(w.hits) != 1 {
		t.Fatalf("window holds %d ids after a aged out, want only b", len(w.hits))
	}
}

func TestMCPCounts(t *testing.T) {
	e := seedMCPEnv(t)
	mcpFrom(t, e, "203.0.113.1", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpListBody).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box")).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box")).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box"), "Authorization", "Bearer ctk_alice").want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("no_such_tool")).want(t, http.StatusOK)
	day := e.clock.Now().UTC().Format("2006-01-02")
	want := []store.MCPCount{
		{Day: day, Tool: "(unknown)", Keyed: false, Calls: 1},
		{Day: day, Tool: "ct_get_box", Keyed: false, Calls: 2},
		{Day: day, Tool: "ct_get_box", Keyed: true, Calls: 1},
	}
	if got := mcpCounts(t, e); !slices.Equal(got, want) {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
}

func TestMCPCountsAdmin(t *testing.T) {
	e := seedMCPEnv(t)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box")).want(t, http.StatusOK)
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box"), "Authorization", "Bearer ctk_alice").want(t, http.StatusOK)
	day := e.clock.Now().UTC().Format("2006-01-02")
	out := e.mustAdmin("mcp-counts", "7")
	for _, want := range []string{day, "ct_get_box"} {
		if !strings.Contains(out, want) {
			t.Fatalf("mcp-counts 7 = %q, want it to hold %q", out, want)
		}
	}
	if def := e.mustAdmin("mcp-counts"); def != out {
		t.Fatalf("mcp-counts = %q, want the 7-day output %q", def, out)
	}
	for _, bad := range []string{"0", "x"} {
		if _, err := e.admin("mcp-counts", bad); err == nil || !strings.Contains(err.Error(), "usage: ct-gateway admin") {
			t.Fatalf("mcp-counts %s error = %v, want the usage", bad, err)
		}
	}
}

func TestMCPGuardRefusesBatch(t *testing.T) {
	e := seedMCPEnv(t)
	batch := "\n [" + mcpCallBody("ct_get_box") + "," + mcpCallBody("ct_get_box") + "]"
	mcpFrom(t, e, "203.0.113.1", batch).wantError(t, http.StatusBadRequest, "batch requests are refused")
	if rows := mcpCounts(t, e); len(rows) != 0 {
		t.Fatalf("counts = %+v, want none after a refused batch", rows)
	}
	mcpFrom(t, e, "203.0.113.1", mcpCallBody("ct_get_box")).want(t, http.StatusOK)
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxJSONBody) + `"}}`
	mcpFrom(t, e, "203.0.113.1", big).want(t, http.StatusRequestEntityTooLarge)
}

func TestMCPGuardBadKeyCountsAgainstAddress(t *testing.T) {
	e := seedMCPEnv(t)
	for i := 1; i <= mcpAnonPerMinute; i++ {
		mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_nobody").wantError(t, http.StatusUnauthorized, "invalid key")
	}
	res := mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_nobody")
	res.wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	if got := res.hdr.Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}
}

func TestMCPGuardKeyLookupFailure(t *testing.T) {
	e := seedMCPEnv(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	mcpFrom(t, e, "203.0.113.1", mcpPingBody, "Authorization", "Bearer ctk_secretvalue").wantError(t, http.StatusInternalServerError, "internal error")
	if !strings.Contains(logged.String(), "mcp key lookup") || strings.Contains(logged.String(), "ctk_secretvalue") {
		t.Fatalf("log = %q, want one key lookup line without the key", logged.String())
	}
}

// TestDirectoryToolNames: the names countMCP counts under are the directory tools' names.
func TestDirectoryToolNames(t *testing.T) {
	e := newGatewayEnv(t, nil)
	names := map[string]bool{}
	for _, d := range e.gw.directoryTools() {
		names[d.def.Name] = true
	}
	if !maps.Equal(names, directoryToolNames) {
		t.Fatalf("directoryToolNames = %v, want %v", directoryToolNames, names)
	}
}
