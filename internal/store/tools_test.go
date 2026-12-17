package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var toolsT0 = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

func TestExecNodes(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	must(t, s.InsertExecNode(ctx, ExecNode{Name: "zed", TokenHash: "h2", CreatedAt: toolsT0}))
	must(t, s.InsertExecNode(ctx, ExecNode{Name: "alpha", TokenHash: "h1", CreatedAt: toolsT0}))
	if err := s.InsertExecNode(ctx, ExecNode{Name: "alpha", TokenHash: "h3", CreatedAt: toolsT0}); !errors.Is(err, ErrNodeTaken) {
		t.Fatalf("duplicate name: got %v, want ErrNodeTaken", err)
	}
	n, err := s.GetExecNode(ctx, "alpha")
	must(t, err)
	if want := (ExecNode{Name: "alpha", TokenHash: "h1", CreatedAt: toolsT0}); n != want {
		t.Fatalf("GetExecNode = %+v, want %+v", n, want)
	}
	if n, err = s.ExecNodeByTokenHash(ctx, "h2"); err != nil || n.Name != "zed" {
		t.Fatalf("ExecNodeByTokenHash = %+v %v", n, err)
	}
	if _, err = s.GetExecNode(ctx, "none"); !errors.Is(err, ErrNoRows) {
		t.Fatalf("absent node: %v", err)
	}
	if _, err = s.ExecNodeByTokenHash(ctx, "none"); !errors.Is(err, ErrNoRows) {
		t.Fatalf("absent hash: %v", err)
	}
	must(t, s.SetExecNodeDisabled(ctx, "alpha", true))
	if n, _ = s.GetExecNode(ctx, "alpha"); !n.Disabled {
		t.Fatal("alpha not disabled")
	}
	must(t, s.SetExecNodeDisabled(ctx, "alpha", false))
	if n, _ = s.GetExecNode(ctx, "alpha"); n.Disabled {
		t.Fatal("alpha not enabled")
	}
	if err = s.SetExecNodeDisabled(ctx, "none", true); !errors.Is(err, ErrNoRows) {
		t.Fatalf("disable absent: %v", err)
	}
	list, err := s.ListExecNodes(ctx)
	must(t, err)
	if len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "zed" {
		t.Fatalf("ListExecNodes = %+v", list)
	}
}

func TestPlugins(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	approve := func(p Plugin) {
		t.Helper()
		_, err := s.ApprovePlugin(ctx, p, false)
		must(t, err)
	}
	approve(Plugin{Name: "weather", ManifestJSON: `{"v":1}`, SHA256: "aa", ApprovedAt: toolsT0})
	must(t, s.SetPluginDisabled(ctx, "weather", true))
	later := toolsT0.Add(time.Hour)
	approve(Plugin{Name: "weather", ManifestJSON: `{"v":2}`, SHA256: "bb", ApprovedAt: later})
	p, err := s.GetPlugin(ctx, "weather")
	must(t, err)
	want := Plugin{Name: "weather", ManifestJSON: `{"v":2}`, SHA256: "bb", ApprovedAt: later, Disabled: true}
	if p != want {
		t.Fatalf("GetPlugin = %+v, want %+v", p, want)
	}
	must(t, s.SetPluginDisabled(ctx, "weather", false))
	if p, _ = s.GetPlugin(ctx, "weather"); p.Disabled {
		t.Fatal("not enabled")
	}
	if err = s.SetPluginDisabled(ctx, "none", true); !errors.Is(err, ErrNoRows) {
		t.Fatalf("disable absent: %v", err)
	}
	if _, err = s.GetPlugin(ctx, "none"); !errors.Is(err, ErrNoRows) {
		t.Fatalf("get absent: %v", err)
	}
	approve(Plugin{Name: "atlas", ManifestJSON: `{}`, SHA256: "cc", ApprovedAt: toolsT0})
	list, err := s.ListPlugins(ctx)
	must(t, err)
	if len(list) != 2 || list[0].Name != "atlas" || list[1].Name != "weather" {
		t.Fatalf("ListPlugins = %+v", list)
	}
}

func TestPluginNodes(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	must(t, s.BindPlugin(ctx, "weather", "n1"))
	must(t, s.BindPlugin(ctx, "weather", "n1"))
	must(t, s.BindPlugin(ctx, "weather", "n0"))
	got, err := s.PluginNodes(ctx, "weather")
	must(t, err)
	if !slices.Equal(got, []string{"n0", "n1"}) {
		t.Fatalf("PluginNodes = %v", got)
	}
	must(t, s.UnbindPlugin(ctx, "weather", "n1"))
	if err = s.UnbindPlugin(ctx, "weather", "n1"); !errors.Is(err, ErrNoRows) {
		t.Fatalf("second unbind: %v", err)
	}
	if got, err = s.PluginNodes(ctx, "weather"); err != nil || !slices.Equal(got, []string{"n0"}) {
		t.Fatalf("after unbind = %v %v", got, err)
	}

	must(t, s.BindPlugin(ctx, "weather", "n2"))
	must(t, s.BindPlugin(ctx, "news", "n0"))
	p := Plugin{Name: "weather", ManifestJSON: `{}`, SHA256: "aa", ApprovedAt: toolsT0}
	if removed, err := s.ApprovePlugin(ctx, p, false); err != nil || len(removed) != 0 {
		t.Fatalf("approve keeping bindings = %v %v, want none removed", removed, err)
	}
	if got, _ = s.PluginNodes(ctx, "weather"); !slices.Equal(got, []string{"n0", "n2"}) {
		t.Fatalf("weather bindings %v, want [n0 n2] kept", got)
	}
	p.SHA256 = "bb"
	removed, err := s.ApprovePlugin(ctx, p, true)
	if err != nil || !slices.Equal(removed, []string{"n0", "n2"}) {
		t.Fatalf("approve dropping bindings = %v %v, want [n0 n2]", removed, err)
	}
	if got, _ = s.PluginNodes(ctx, "weather"); len(got) != 0 {
		t.Fatalf("weather still bound to %v", got)
	}
	if got, _ = s.PluginNodes(ctx, "news"); !slices.Equal(got, []string{"n0"}) {
		t.Fatalf("news bindings %v, want [n0] untouched", got)
	}
	if q, _ := s.GetPlugin(ctx, "weather"); q.SHA256 != "bb" {
		t.Fatalf("approved hash %q, want bb", q.SHA256)
	}
	if removed, err = s.ApprovePlugin(ctx, p, true); err != nil || len(removed) != 0 {
		t.Fatalf("a second drop = %v %v, want none", removed, err)
	}
}

func TestToolCalls(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	for i, c := range []ToolCall{
		{ID: "1", TS: toolsT0.Add(-time.Hour), Node: "n1", Tool: "t", KeyID: "k", Status: ToolOK},
		{ID: "2", TS: toolsT0, Node: "n1", Tool: "t", KeyID: "k", Status: ToolOK, DurationMS: 5},
		{ID: "3", TS: toolsT0, Node: "n1", Tool: "t", KeyID: "k", Status: ToolTimeout},
		{ID: "4", TS: toolsT0, Node: "n2", Tool: "t", KeyID: "k", Status: ToolOK},
		{ID: "5", TS: toolsT0, Tool: "u", KeyID: "k", Status: ToolNoNode},
		{ID: "6", TS: toolsT0, Node: "n1", Tool: "u", KeyID: "k", Status: ToolError},
		{ID: "7", TS: toolsT0, Node: "n1", Tool: "u", KeyID: "k", Status: ToolNodeError},
	} {
		if err := s.InsertToolCall(ctx, c); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	got, err := s.ToolCallCounts(ctx, toolsT0)
	must(t, err)
	want := []ToolCallCount{
		{Tool: "t", Node: "n1", Status: ToolOK, N: 1},
		{Tool: "t", Node: "n1", Status: ToolTimeout, N: 1},
		{Tool: "t", Node: "n2", Status: ToolOK, N: 1},
		{Tool: "u", Node: "", Status: ToolNoNode, N: 1},
		{Tool: "u", Node: "n1", Status: ToolNodeError, N: 1},
		{Tool: "u", Node: "n1", Status: ToolError, N: 1},
	}
	sortCounts := func(c []ToolCallCount) {
		slices.SortFunc(c, func(a, b ToolCallCount) int {
			return strings.Compare(a.Tool+"/"+a.Node+"/"+a.Status, b.Tool+"/"+b.Node+"/"+b.Status)
		})
	}
	sortCounts(got)
	sortCounts(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ToolCallCounts = %+v\nwant %+v", got, want)
	}
	all, err := s.ToolCallCounts(ctx, toolsT0.Add(-2*time.Hour))
	must(t, err)
	total := 0
	for _, c := range all {
		total += c.N
	}
	if total != 7 {
		t.Fatalf("all rows = %d, want 7", total)
	}
	if err = s.InsertToolCall(ctx, ToolCall{ID: "x", TS: toolsT0, Tool: "t", KeyID: "k", Status: "weird"}); err == nil {
		t.Fatal("status outside the five accepted")
	}
}

func TestToolRefusals(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	must(t, s.InsertKey(ctx, Key{ID: "key_a", Label: "abc123", Hash: "h", CreatedAt: toolsT0}))
	must(t, s.InsertBox(ctx, Box{Name: "good", CreatedAt: toolsT0}))
	must(t, s.InsertBox(ctx, Box{Name: "off", CreatedAt: toolsT0, Disabled: true}))
	must(t, s.AddVouch(ctx, VouchSubjectKey, "key_a", "good", toolsT0))
	must(t, s.AddVouch(ctx, VouchSubjectKey, "key_a", "off", toolsT0))
	must(t, s.AddVouch(ctx, VouchSubjectKey, "key_a", VoucherSteward, toolsT0))
	must(t, s.RevokeVouch(ctx, VouchSubjectKey, "key_a", VoucherSteward, toolsT0))
	for i := range 3 {
		must(t, s.CountToolRefusal(ctx, "key_a", RefusedVouch, toolsT0.Add(time.Duration(i)*time.Minute)))
	}
	must(t, s.CountToolRefusal(ctx, "key_a", RefusedRate, toolsT0))
	got, err := s.ToolRefusals(ctx)
	must(t, err)
	if len(got) != 2 {
		t.Fatalf("ToolRefusals = %+v", got)
	}
	var r ToolRefusal
	for _, g := range got {
		if g.Step == RefusedVouch {
			r = g
		}
	}
	want := ToolRefusal{KeyID: "key_a", Label: "abc123", Step: RefusedVouch, N: 3, LastAt: toolsT0.Add(2 * time.Minute), Vouchers: []RefusalVoucher{
		{Voucher: "good", Counts: true},
		{Voucher: "off"},
		{Voucher: VoucherSteward, Revoked: true},
	}}
	if !reflect.DeepEqual(r, want) {
		t.Fatalf("vouch refusal = %+v\nwant %+v", r, want)
	}
	if err = s.CountToolRefusal(ctx, "key_a", "bogus", toolsT0); err == nil {
		t.Fatal("step outside the four accepted")
	}
}

func TestVouchNodeMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	db, err := sql.Open("sqlite", path)
	must(t, err)
	for _, q := range []string{
		`CREATE TABLE vouches (
  subject_type TEXT NOT NULL CHECK (subject_type IN ('box','key')),
  subject_id TEXT NOT NULL,
  voucher TEXT NOT NULL,
  vouched_at INTEGER NOT NULL,
  revoked_at INTEGER,
  PRIMARY KEY (subject_type, subject_id, voucher))`,
		`CREATE INDEX vouches_voucher ON vouches(voucher)`,
		`INSERT INTO vouches VALUES('box','b1','steward',100,NULL)`,
		`INSERT INTO vouches VALUES('key','k1','b1',200,300)`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	must(t, db.Close())
	ctx := t.Context()
	s, err := Open(ctx, path)
	must(t, err)
	must(t, s.AddVouch(ctx, VouchSubjectNode, "n1", VoucherSteward, toolsT0))
	count := func() (n int) {
		must(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vouches`).Scan(&n))
		return n
	}
	if n := count(); n != 3 {
		t.Fatalf("rows = %d, want 3", n)
	}
	var revoked sql.NullInt64
	must(t, s.db.QueryRowContext(ctx, `SELECT revoked_at FROM vouches WHERE subject_type='key'`).Scan(&revoked))
	if !revoked.Valid || revoked.Int64 != 300 {
		t.Fatalf("old row changed: %+v", revoked)
	}
	must(t, s.Close())
	s, err = Open(ctx, path)
	must(t, err)
	defer func() { _ = s.Close() }()
	if n := count(); n != 3 {
		t.Fatalf("rows after second Open = %d, want 3", n)
	}
	if got, err := s.ActiveVouchers(ctx, VouchSubjectNode, "n1"); err != nil || !slices.Equal(got, []string{VoucherSteward}) {
		t.Fatalf("node vouchers = %v %v", got, err)
	}
}

// TestToolTablesHoldCountsAlone: the tool tables hold no text beyond identifiers, so no column
// can carry a call's arguments or result (definition of done, item 5). Every column is an INTEGER
// except the identifier columns named here.
func TestToolTablesHoldCountsAlone(t *testing.T) {
	s, _ := openTest(t)
	idCols := map[string]bool{"id": true, "node": true, "tool": true, "key_id": true, "status": true, "step": true, "day": true}
	for _, table := range []string{"tool_calls", "tool_refusals", "mcp_counts"} {
		n := 0
		must(t, scanRows(t.Context(), s.db, func(r *sql.Rows) error {
			var cid, notnull, pk int
			var name, typ string
			var dflt sql.NullString
			if err := r.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
				return err
			}
			n++
			if typ != "INTEGER" && !idCols[name] {
				t.Errorf("%s.%s is %s, which could hold call text", table, name, typ)
			}
			return nil
		}, `PRAGMA table_info(`+table+`)`))
		if n == 0 {
			t.Errorf("table %s has no columns", table)
		}
	}
}
