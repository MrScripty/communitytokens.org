package store

import (
	"reflect"
	"testing"
)

func TestCountMCP(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	for _, c := range []struct {
		day, tool string
		keyed     bool
	}{
		{"2026-12-15", "ct_get_box", false},
		{"2026-12-15", "ct_get_box", false},
		{"2026-12-15", "ct_get_box", true},
		{"2026-12-14", "ct_network_stats", false},
		{"2026-12-15", "(unknown)", false},
	} {
		must(t, s.CountMCP(ctx, c.day, c.tool, c.keyed))
	}
	got, err := s.MCPCounts(ctx, "2026-12-15")
	must(t, err)
	want := []MCPCount{
		{Day: "2026-12-15", Tool: "(unknown)", Keyed: false, Calls: 1},
		{Day: "2026-12-15", Tool: "ct_get_box", Keyed: false, Calls: 2},
		{Day: "2026-12-15", Tool: "ct_get_box", Keyed: true, Calls: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("since 12-15 = %+v, want %+v", got, want)
	}
	all, err := s.MCPCounts(ctx, "2026-12-01")
	must(t, err)
	if len(all) != 4 || all[0].Day != "2026-12-14" {
		t.Fatalf("since 12-01 = %+v, want 4 rows from 12-14", all)
	}
}
