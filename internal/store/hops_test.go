package store

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"
)

func hopInt(n int) *int { return &n }

// TestHopTimings: InsertUsage stores a call's per-hop marks, empty ones as NULL, and HopTimings
// returns the 2xx rows of non-test calls since a time with their box, model and marks. Rows
// written without marks come back with every mark empty, and the public reads stay as they were.
func TestHopTimings(t *testing.T) {
	s, _ := openTest(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	streamed, batch := true, false
	full := Hops{QueueMS: hopInt(0), SentMS: hopInt(1), FirstByteMS: hopInt(50), FirstReasoningMS: hopInt(250),
		FirstContentMS: hopInt(2250), LastByteMS: hopInt(2750), Streamed: &streamed,
		AgentEngineSentMS: hopInt(0), AgentEngineFirstByteMS: hopInt(40)}
	oneShot := Hops{QueueMS: hopInt(3000), SentMS: hopInt(3000), FirstByteMS: hopInt(5000), FirstReasoningMS: hopInt(5000),
		FirstContentMS: hopInt(5000), LastByteMS: hopInt(5000), Streamed: &batch}
	for _, u := range []Usage{
		{ID: "a", TS: now, Box: "sev", KeyID: "k1", Model: "qwen3.5:4b", Status: 200, DurationMS: 2750, Hops: full},
		{ID: "b", TS: now.Add(time.Minute), Box: "apr", KeyID: "k1", Model: "gemma3:4b", Status: 200, DurationMS: 5000, Hops: oneShot},
		{ID: "c", TS: now, Box: "sev", KeyID: "k1", Model: "qwen3.5:4b", Status: 200, DurationMS: 10}, // before the marks
		{ID: "d", TS: now, Box: "sev", KeyID: "k1", Model: "qwen3.5:4b", Status: 503, Hops: full},
		{ID: "e", TS: now, Box: "test-x", KeyID: "k1", Model: "m", Status: 200, Test: true, Hops: full},
		{ID: "f", TS: now.Add(-time.Hour), Box: "sev", KeyID: "k1", Model: "qwen3.5:4b", Status: 200, Hops: full},
	} {
		must(t, s.InsertUsage(t.Context(), u))
	}
	got, err := s.HopTimings(t.Context(), now)
	must(t, err)
	byBox := map[string][]HopTiming{}
	for _, h := range got {
		byBox[h.Box] = append(byBox[h.Box], h)
	}
	want := map[string][]HopTiming{
		"apr": {{Box: "apr", Model: "gemma3:4b", Hops: oneShot}},
		"sev": {{Box: "sev", Model: "qwen3.5:4b", Hops: full}, {Box: "sev", Model: "qwen3.5:4b"}},
	}
	if len(got) != 3 || !reflect.DeepEqual(byBox["apr"], want["apr"]) || len(byBox["sev"]) != 2 {
		t.Fatalf("HopTimings = %+v", got)
	}
	for _, h := range byBox["sev"] {
		if !reflect.DeepEqual(h, want["sev"][0]) && !reflect.DeepEqual(h, want["sev"][1]) {
			t.Fatalf("sev's row %+v, want one of %+v", h, want["sev"])
		}
	}
	rows, err := s.ListUsage(t.Context(), "sev")
	must(t, err)
	for _, u := range rows {
		if !reflect.DeepEqual(u.Hops, Hops{}) {
			t.Errorf("ListUsage reads the marks of row %s: %+v", u.ID, u.Hops)
		}
	}
}

// TestHopTimingsUseTheTimeIndex: the timings query searches usage_ts, however long the ledger
// grows.
func TestHopTimingsUseTheTimeIndex(t *testing.T) {
	s, _ := openTest(t)
	var plan []string
	must(t, scanRows(t.Context(), s.db, func(rows *sql.Rows) error {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return err
		}
		plan = append(plan, detail)
		return nil
	}, `EXPLAIN QUERY PLAN `+sqlHopTimings, 1))
	if joined := strings.Join(plan, "; "); strings.Contains(joined, "SCAN usage") || !strings.Contains(joined, "usage_ts") {
		t.Errorf("plan %q, want a search by usage_ts", joined)
	}
}
