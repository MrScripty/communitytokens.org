package gateway

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const adminManifest = `{
 "name": "weather_lookup",
 "description": "Looks up the weather.",
 "input_schema": {"type":"object","properties":{"city":{"type":"string"}},"additionalProperties":false},
 "sha256": "0000000000000000000000000000000000000000000000000000000000000000",
 "hosts": [{"scheme":"https","host":"api.example.org","port":443,"methods":["GET"]}],
 "secrets": [],
 "limits": {"timeout_ms":5000,"memory_mb":64,"max_result_bytes":4096,"max_requests":4,"max_response_bytes":65536}
}`

func (e *gwEnv) manifestFile(body string) string {
	e.t.Helper()
	p := filepath.Join(e.t.TempDir(), "plugin.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *gwEnv) wantAdminError(want string, args ...string) {
	e.t.Helper()
	out, err := e.admin(args...)
	if err == nil {
		e.t.Fatalf("admin %v succeeded with %q, want an error naming %q", args, out, want)
	}
	if !strings.Contains(err.Error(), want) {
		e.t.Fatalf("admin %v: %v, want it to name %q", args, err, want)
	}
}

func TestAddNodeToken(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	out := e.mustAdmin("add-node", "node-one")
	tok := strings.TrimSuffix(out, "\n")
	if !proto.ValidNodeToken(tok) {
		t.Fatalf("add-node printed %q, want cte_ plus 52 base32 characters alone", out)
	}
	n, err := e.st.GetExecNode(t.Context(), "node-one")
	if err != nil {
		t.Fatal(err)
	}
	if n.TokenHash != hashSecret(tok) || n.Disabled {
		t.Fatalf("node row %+v, want the token's hash and enabled", n)
	}
	for _, args := range [][]string{{"nodes"}, {"disable-node", "node-one"}, {"enable-node", "node-one"}} {
		if o := e.mustAdmin(args...); strings.Contains(o, tok) || strings.Contains(o, n.TokenHash) {
			t.Fatalf("admin %v printed the token or its hash: %q", args, o)
		}
	}
	e.wantAdminError("taken", "add-node", "node-one")
	e.wantAdminError("invalid", "add-node", "No")
	e.wantAdminError("invalid", "add-node", "bad name")
	e.wantAdminError("needs one argument", "add-node")
}

func TestAdminNodeSwitches(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.mustAdmin("add-node", "node-one")
	e.mustAdmin("add-node", "node-two")
	if out := e.mustAdmin("disable-node", "node-one"); !strings.Contains(out, "node-one") {
		t.Fatalf("disable-node printed %q", out)
	}
	n, _ := e.st.GetExecNode(t.Context(), "node-one")
	if !n.Disabled {
		t.Fatal("node-one still enabled")
	}
	e.mustAdmin("vouch", "node", "node-two")
	list := e.mustAdmin("nodes")
	if !regexp.MustCompile(`(?m)^node-one\s+0\s+disabled$`).MatchString(list) || !regexp.MustCompile(`(?m)^node-two\s+1\s*$`).MatchString(list) {
		t.Fatalf("nodes = %q, want node-one with 0 vouches marked disabled and node-two with 1", list)
	}
	e.mustAdmin("enable-node", "node-one")
	if n, _ := e.st.GetExecNode(t.Context(), "node-one"); n.Disabled {
		t.Fatal("node-one still disabled")
	}
	e.wantAdminError("no node", "disable-node", "ghost")
	e.wantAdminError("no node", "enable-node", "ghost")
	e.wantAdminError("needs one argument", "enable-node")
}

func TestAdminPlugins(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	file := e.manifestFile(adminManifest)
	out := e.mustAdmin("approve-plugin", file)
	if !strings.Contains(out, "weather_lookup") || !strings.Contains(out, "manifest sha256 "+plugin.ManifestHash([]byte(adminManifest))) {
		t.Fatalf("approve-plugin printed %q, want the name and the manifest hash an operator checks with shasum", out)
	}
	p, err := e.st.GetPlugin(t.Context(), "weather_lookup")
	if err != nil {
		t.Fatal(err)
	}
	if p.ManifestJSON != adminManifest || p.SHA256 != strings.Repeat("0", 64) || p.Disabled {
		t.Fatalf("plugin row %+v", p)
	}
	if _, err := plugin.Parse([]byte(p.ManifestJSON)); err != nil {
		t.Fatal(err)
	}

	// An approval in place of an earlier one replaces the manifest and keeps the disabled flag.
	e.mustAdmin("disable-plugin", "weather_lookup")
	replaced := strings.Replace(adminManifest, `"timeout_ms":5000`, `"timeout_ms":6000`, 1)
	e.mustAdmin("approve-plugin", e.manifestFile(replaced))
	p, _ = e.st.GetPlugin(t.Context(), "weather_lookup")
	if p.ManifestJSON != replaced || !p.Disabled {
		t.Fatalf("after re-approval: %+v", p)
	}
	e.mustAdmin("enable-plugin", "weather_lookup")
	if p, _ = e.st.GetPlugin(t.Context(), "weather_lookup"); p.Disabled {
		t.Fatal("plugin still disabled")
	}

	e.mustAdmin("add-node", "node-one")
	e.mustAdmin("bind-plugin", "weather_lookup", "node-one")
	e.mustAdmin("bind-plugin", "weather_lookup", "node-one")
	list := e.mustAdmin("plugins")
	for _, want := range []string{"weather_lookup", strings.Repeat("0", 64), "api.example.org", "node-one"} {
		if !strings.Contains(list, want) {
			t.Fatalf("plugins = %q, want it to hold %q", list, want)
		}
	}
	e.mustAdmin("disable-plugin", "weather_lookup")
	if list = e.mustAdmin("plugins"); !strings.Contains(list, "disabled") {
		t.Fatalf("plugins = %q, want the disabled mark", list)
	}
	e.mustAdmin("unbind-plugin", "weather_lookup", "node-one")
	if bound, _ := e.st.PluginNodes(t.Context(), "weather_lookup"); len(bound) != 0 {
		t.Fatalf("bound nodes after unbind: %v", bound)
	}

	e.wantAdminError("no binding", "unbind-plugin", "weather_lookup", "node-one")
	e.wantAdminError("no plugin", "bind-plugin", "ghost", "node-one")
	e.wantAdminError("no node", "bind-plugin", "weather_lookup", "ghost")
	e.wantAdminError("no plugin", "disable-plugin", "ghost")
	e.wantAdminError("no plugin", "enable-plugin", "ghost")
	e.wantAdminError("needs", "bind-plugin", "weather_lookup")
}

func TestAdminApprovePluginRefusals(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.wantAdminError("sha256", "approve-plugin", e.manifestFile(strings.Replace(adminManifest, strings.Repeat("0", 64), "abc", 1)))
	e.wantAdminError("manifest", "approve-plugin", e.manifestFile(`{"name":`))
	e.wantAdminError("plugin.json", "approve-plugin", filepath.Join(t.TempDir(), "plugin.json"))
	e.wantAdminError("needs one argument", "approve-plugin")
	for _, d := range e.gw.directoryTools() {
		e.wantAdminError("ct_", "approve-plugin", e.manifestFile(strings.Replace(adminManifest, "weather_lookup", d.def.Name, 1)))
	}
	if ps, _ := e.st.ListPlugins(t.Context()); len(ps) != 0 {
		t.Fatalf("a refused manifest left %d plugins", len(ps))
	}
}

// TestApprovePluginRefusesUnboundedSchema: Sev's three schemas from the #211 and #212 reviews, a
// self-referencing $ref, a chain of anyOf refs and 1001 levels under x-note, are refused at
// approve-plugin and leave no plugin behind (ADR 0025).
func TestApprovePluginRefusesUnboundedSchema(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	const schemaLine = `"input_schema": {"type":"object","properties":{"city":{"type":"string"}},"additionalProperties":false},`
	if !strings.Contains(adminManifest, schemaLine) {
		t.Fatal("adminManifest lost its input_schema line")
	}
	for file, rule := range map[string]string{
		"schema-self-ref.json":         `"$ref"`,
		"schema-anyof-ref-chain.json":  `"$`,
		"schema-x-note-1001-deep.json": "deeper than 32 levels",
	} {
		schema, err := fs.ReadFile(os.DirFS(filepath.Join("..", "plugin", "testdata")), file)
		if err != nil {
			t.Fatal(err)
		}
		body := strings.Replace(adminManifest, schemaLine, `"input_schema": `+strings.TrimSpace(string(schema))+`,`, 1)
		e.wantAdminError(rule, "approve-plugin", e.manifestFile(body))
		e.wantAdminError("weather_lookup", "approve-plugin", e.manifestFile(body))
		if ps, _ := e.st.ListPlugins(t.Context()); len(ps) != 0 {
			t.Fatalf("%s: a refused manifest left %d plugins", file, len(ps))
		}
	}
}

func TestAdminPauseTools(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.mustAdmin("pause-tools", "on")
	if v, _ := e.st.Setting(t.Context(), settingToolsPaused); v != "1" {
		t.Fatalf("setting = %q, want 1", v)
	}
	e.mustAdmin("pause-tools", "off")
	if v, _ := e.st.Setting(t.Context(), settingToolsPaused); v != "0" {
		t.Fatalf("setting = %q, want 0", v)
	}
	e.wantAdminError("on or off", "pause-tools", "maybe")
	e.wantAdminError("pause-tools needs", "pause-tools")
}

func TestAdminToolCalls(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	now := time.Now().UTC()
	for i, c := range []store.ToolCall{
		{ID: "a", TS: now.Add(-time.Hour), Node: "node-one", Tool: "weather_lookup", Status: store.ToolOK},
		{ID: "b", TS: now.Add(-2 * time.Hour), Node: "node-one", Tool: "weather_lookup", Status: store.ToolOK},
		{ID: "c", TS: now.Add(-3 * time.Hour), Node: "node-one", Tool: "weather_lookup", Status: store.ToolTimeout},
		{ID: "d", TS: now.AddDate(0, 0, -10), Node: "node-one", Tool: "weather_lookup", Status: store.ToolOK},
	} {
		if err := e.st.InsertToolCall(t.Context(), c); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	out := e.mustAdmin("tool-calls")
	if !regexp.MustCompile(`(?m)^weather_lookup\s+node-one\s+ok\s+2$`).MatchString(out) ||
		!regexp.MustCompile(`(?m)^weather_lookup\s+node-one\s+timeout\s+1$`).MatchString(out) {
		t.Fatalf("tool-calls = %q", out)
	}
	if out = e.mustAdmin("tool-calls", "30"); !regexp.MustCompile(`(?m)^weather_lookup\s+node-one\s+ok\s+3$`).MatchString(out) {
		t.Fatalf("tool-calls 30 = %q, want the old row counted", out)
	}
	e.wantAdminError("days", "tool-calls", "0")
	e.wantAdminError("days", "tool-calls", "x")
	e.wantAdminError("at most one", "tool-calls", "1", "2")
}

// TestAdminDaysAreCalendarDays: DAYS counts UTC calendar days including today, for tool-calls and
// mcp-counts alike, so DAYS 1 holds today's rows alone.
func TestAdminDaysAreCalendarDays(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(demoNow))
	midnight := time.Date(demoNow.Year(), demoNow.Month(), demoNow.Day(), 0, 0, 0, 0, time.UTC)
	for i, c := range []store.ToolCall{
		{ID: "a", TS: midnight, Node: "node-one", Tool: "weather_lookup", Status: store.ToolOK},
		{ID: "b", TS: midnight.Add(-time.Second), Node: "node-one", Tool: "weather_lookup", Status: store.ToolOK},
	} {
		if err := e.st.InsertToolCall(t.Context(), c); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	for days, want := range map[string]string{"1": "1", "2": "2"} {
		if out := e.mustAdmin("tool-calls", days); !regexp.MustCompile(`(?m)^weather_lookup\s+node-one\s+ok\s+` + want + `$`).MatchString(out) {
			t.Fatalf("tool-calls %s = %q, want %s calls", days, out, want)
		}
	}
	yesterday := midnight.Add(-time.Second).Format("2006-01-02")
	for _, day := range []string{yesterday, midnight.Format("2006-01-02")} {
		if err := e.st.CountMCP(t.Context(), day, "ct_get_box", false); err != nil {
			t.Fatal(err)
		}
	}
	if out := e.mustAdmin("mcp-counts", "1"); strings.Contains(out, yesterday) {
		t.Fatalf("mcp-counts 1 = %q, want today alone", out)
	}
	if out := e.mustAdmin("mcp-counts", "2"); !strings.Contains(out, yesterday) {
		t.Fatalf("mcp-counts 2 = %q, want yesterday too", out)
	}
}

func TestVouchNode(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.mustAdmin("add-node", "node-one")
	aliceCard := testCard("alice-host")
	e.enroll("alice", aliceCard, "Alice Rig")

	e.mustAdmin("vouch", "node", "node-one")
	e.mustAdmin("vouch", "node", "node-one", "alice")
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectNode, "node-one"); err != nil || n != 2 {
		t.Fatalf("vouches = %d, %v, want steward and alice", n, err)
	}
	e.wantAdminError("no node", "vouch", "node", "ghost")
	e.wantAdminError("no node", "revoke-vouch", "node", "ghost")
	e.wantAdminError("no active voucher box", "vouch", "node", "node-one", "ghost")

	e.mustAdmin("revoke-vouch", "node", "node-one", "alice")
	if n, _ := e.st.CountActiveVouches(t.Context(), store.VouchSubjectNode, "node-one"); n != 1 {
		t.Fatalf("vouches after revoke = %d, want 1", n)
	}
	e.wantAdminError("no active vouch", "revoke-vouch", "node", "node-one", "alice")
	e.mustAdmin("revoke-vouch", "node", "node-one")
	e.wantAdminError("box, key or node", "vouch", "thing", "x")
}

func TestToolRefusalsOutput(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.enroll("alice", testCard("alice-host"), "Alice Rig")
	ctx := t.Context()
	if err := e.st.InsertKey(ctx, store.Key{ID: "key_secretid", Label: "ab12cd", Hash: hashSecret("ctk_x"), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("vouch", "key", "key_secretid", "alice")
	for range 3 {
		if err := e.st.CountToolRefusal(ctx, "key_secretid", store.RefusedRate, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	out := e.mustAdmin("tool-refusals")
	if !regexp.MustCompile(`(?m)^ab12cd\s+rate\s+3\s+alice$`).MatchString(out) {
		t.Fatalf("tool-refusals = %q, want label, step, count and vouchers", out)
	}
	if strings.Contains(out, "key_secretid") {
		t.Fatalf("tool-refusals printed the key id: %q", out)
	}
	e.wantAdminError("takes no argument", "tool-refusals", "x")
}

// TestToolRefusalsKeepRevokedVouchers: a box that vouched for a key stays on the key's refusal
// line after it revokes, marked revoked, and a box that no longer counts is marked so.
func TestToolRefusalsKeepRevokedVouchers(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.enroll("alice", testCard("alice-host"), "Alice Rig")
	e.enroll("bob", testCard("bob-host"), "Bob Rig")
	ctx := t.Context()
	if err := e.st.InsertKey(ctx, store.Key{ID: "key_secretid", Label: "ab12cd", Hash: hashSecret("ctk_x"), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("vouch", "key", "key_secretid", "alice")
	e.mustAdmin("vouch", "key", "key_secretid", "bob")
	if err := e.st.CountToolRefusal(ctx, "key_secretid", store.RefusedNSFC, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("revoke-vouch", "key", "key_secretid", "alice")
	e.mustAdmin("disable-box", "bob")
	out := e.mustAdmin("tool-refusals")
	if !regexp.MustCompile(`(?m)^ab12cd\s+nsfc\s+1\s+alice \(revoked\),bob \(not counting\)$`).MatchString(out) {
		t.Fatalf("tool-refusals = %q, want alice marked revoked and bob marked not counting", out)
	}
}

// TestDirectoryToolNamesStartCt: every directory tool's name starts with ct_, which the manifest
// rules refuse, so no plugin can take a directory tool's name.
func TestDirectoryToolNamesStartCt(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	for _, d := range e.gw.directoryTools() {
		if !strings.HasPrefix(d.def.Name, "ct_") || plugin.ValidName(d.def.Name) {
			t.Errorf("directory tool %q: a plugin could take its name", d.def.Name)
		}
	}
}

// TestApprovePluginHostChange: approving a manifest whose hosts differ from the approved one drops
// the plugin's bindings and says which; the same hosts keep them.
func TestApprovePluginHostChange(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.mustAdmin("approve-plugin", e.manifestFile(adminManifest))
	e.mustAdmin("add-node", "node-one")
	e.mustAdmin("add-node", "node-two")
	e.mustAdmin("bind-plugin", "weather_lookup", "node-one")
	e.mustAdmin("bind-plugin", "weather_lookup", "node-two")

	same := strings.Replace(adminManifest, `"timeout_ms":5000`, `"timeout_ms":6000`, 1)
	if out := e.mustAdmin("approve-plugin", e.manifestFile(same)); strings.Contains(out, "binding") {
		t.Fatalf("same hosts: approve-plugin printed %q", out)
	}
	if bound, _ := e.st.PluginNodes(t.Context(), "weather_lookup"); len(bound) != 2 {
		t.Fatalf("same hosts: bound %v, want both nodes kept", bound)
	}

	moved := strings.Replace(same, "api.example.org", "api.example.net", 1)
	out := e.mustAdmin("approve-plugin", e.manifestFile(moved))
	if !strings.Contains(out, "removed the bindings of weather_lookup to node-one, node-two") {
		t.Fatalf("changed hosts: approve-plugin printed %q", out)
	}
	if bound, _ := e.st.PluginNodes(t.Context(), "weather_lookup"); len(bound) != 0 {
		t.Fatalf("changed hosts: still bound to %v", bound)
	}

	e.mustAdmin("bind-plugin", "weather_lookup", "node-one")
	methods := strings.Replace(moved, `"methods":["GET"]`, `"methods":["GET","POST"]`, 1)
	if out := e.mustAdmin("approve-plugin", e.manifestFile(methods)); !strings.Contains(out, "node-one") {
		t.Fatalf("changed methods: approve-plugin printed %q", out)
	}
	if bound, _ := e.st.PluginNodes(t.Context(), "weather_lookup"); len(bound) != 0 {
		t.Fatalf("changed methods: still bound to %v", bound)
	}
}
