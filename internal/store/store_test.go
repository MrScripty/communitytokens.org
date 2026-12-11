package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreMigratesAndInserts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	box := Box{Name: "sevs-mac", DisplayName: "Sev's Mac", Description: "home box", OwnerKeyID: "k1",
		TokenHash: "th", MachineID: "m1", CardJSON: `{"Hostname":"x"}`, CreatedAt: now}
	if err := s.InsertBox(t.Context(), box); err != nil {
		t.Fatal(err)
	}
	key := Key{ID: "k1", Label: "owner", Hash: "kh", OwnerBox: "sevs-mac", CreatedAt: now, IP: "203.0.113.9"}
	if err := s.InsertKey(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	u := Usage{ID: "u1", TS: now, Box: "sevs-mac", KeyID: "k1", Model: "qwen2.5:0.5b",
		DurationMS: 1200, Status: 200, Test: true}
	if err := s.InsertUsage(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	u2 := u
	u2.ID, u2.Test = "u2", false
	p, c, f := 11, 22, 330
	u2.PromptTokens, u2.CompletionTokens, u2.TTFTMS = &p, &c, &f
	if err := s.InsertUsage(t.Context(), u2); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	// reopen: migrations are idempotent and data persists
	s, err = Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	gb, err := s.GetBox(t.Context(), "sevs-mac")
	if err != nil || gb != box {
		t.Fatalf("box %+v err %v", gb, err)
	}
	gk, err := s.GetKey(t.Context(), "k1")
	if err != nil || gk != key {
		t.Fatalf("key %+v err %v", gk, err)
	}
	us, err := s.ListUsage(t.Context(), "sevs-mac")
	if err != nil || len(us) != 2 {
		t.Fatalf("usage %+v err %v", us, err)
	}
	g1 := us[0]
	if g1.ID != "u1" || g1.PromptTokens != nil || g1.CompletionTokens != nil || g1.TTFTMS != nil || !g1.Test {
		t.Fatalf("NULLs not preserved: %+v", g1)
	}
	g2 := us[1]
	if g2.Test || g2.PromptTokens == nil || *g2.PromptTokens != 11 || *g2.CompletionTokens != 22 || *g2.TTFTMS != 330 {
		t.Fatalf("values lost: %+v", g2)
	}
	var mode string
	if err := s.db.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode %q err %v", mode, err)
	}
}

func TestLookupsCardsAndConnections(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Unix(1_800_000_000, 0).UTC()
	if err := s.InsertBox(t.Context(), Box{Name: "sevslaptop", TokenHash: "tok-hash", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertKey(t.Context(), Key{ID: "k1", Hash: "key-hash", OwnerBox: "sevslaptop", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	b, err := s.BoxByTokenHash(t.Context(), "tok-hash")
	if err != nil || b.Name != "sevslaptop" {
		t.Fatalf("box by token %+v %v", b, err)
	}
	if _, err := s.BoxByTokenHash(t.Context(), "nope"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown token: %v", err)
	}
	k, err := s.KeyByHash(t.Context(), "key-hash")
	if err != nil || k.ID != "k1" || k.OwnerBox != "sevslaptop" {
		t.Fatalf("key by hash %+v %v", k, err)
	}
	if _, err := s.KeyByHash(t.Context(), "nope"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown key: %v", err)
	}
	if err := s.SetBoxCard(t.Context(), "sevslaptop", `{"Hostname":"m"}`); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.GetBox(t.Context(), "sevslaptop"); b.CardJSON != `{"Hostname":"m"}` {
		t.Fatalf("card %q", b.CardJSON)
	}

	id1, err := s.OpenConnection(t.Context(), "sevslaptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseConnection(t.Context(), id1, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenConnection(t.Context(), "sevslaptop", now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	cs, err := s.ListConnections(t.Context(), "sevslaptop")
	if err != nil || len(cs) != 2 {
		t.Fatalf("connections %+v %v", cs, err)
	}
	if cs[0].DisconnectedAt == nil || !cs[0].DisconnectedAt.Equal(now.Add(time.Hour)) || cs[1].DisconnectedAt != nil {
		t.Fatalf("connections %+v", cs)
	}
	// A gateway restart closes rows its previous run left open.
	if err := s.CloseOpenConnections(t.Context(), now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	cs, _ = s.ListConnections(t.Context(), "sevslaptop")
	if cs[1].DisconnectedAt == nil || !cs[1].DisconnectedAt.Equal(now.Add(3*time.Hour)) {
		t.Fatalf("open row not closed: %+v", cs[1])
	}
}

// TestOneBoxFigures: BoxTotal and BoxConnStats give one box what BoxTotals and ConnectionStats
// give it among all boxes: served rows since the box was created, connected time with an open
// connection counted to now, and the last disconnect.
func TestOneBoxFigures(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Unix(1_800_000_000, 0).UTC()
	for _, b := range []Box{{Name: "sevslaptop", CreatedAt: now}, {Name: "studio", CreatedAt: now}, {Name: "quiet", CreatedAt: now}} {
		if err := s.InsertBox(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
	p, c := 7, 11
	for i, u := range []Usage{
		{Box: "sevslaptop", TS: now.Add(-time.Second), Status: 200, PromptTokens: &p}, // before the box was created
		{Box: "sevslaptop", TS: now, Status: 200, PromptTokens: &p, CompletionTokens: &c},
		{Box: "sevslaptop", TS: now.Add(time.Minute), Status: 200}, // no usage report
		{Box: "sevslaptop", TS: now.Add(time.Minute), Status: 429},
		{Box: "studio", TS: now.Add(time.Hour), Status: 204, CompletionTokens: &c},
		{Box: "gone", TS: now, Status: 200, PromptTokens: &p},
	} {
		u.ID, u.KeyID, u.Model = "u"+string(rune('a'+i)), "k", "m"
		if err := s.InsertUsage(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.OpenConnection(t.Context(), "sevslaptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseConnection(t.Context(), id, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenConnection(t.Context(), "sevslaptop", now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenConnection(t.Context(), "studio", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	at := now.Add(3 * time.Hour)
	all, err := s.BoxTotals(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	conns, err := s.ConnectionStats(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sevslaptop", "studio", "quiet", "gone", "nobody"} {
		tot, err := s.BoxTotal(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		want := all[name]
		want.Box = name
		if tot != want {
			t.Errorf("%s: totals %+v, want %+v", name, tot, want)
		}
		cs, err := s.BoxConnStats(t.Context(), name, at)
		if err != nil {
			t.Fatal(err)
		}
		w := conns[name]
		if cs.Online != w.Online || (cs.Disconnected == nil) != (w.Disconnected == nil) ||
			(cs.Disconnected != nil && !cs.Disconnected.Equal(*w.Disconnected)) {
			t.Errorf("%s: connections %+v, want %+v", name, cs, w)
		}
	}
	if tot, _ := s.BoxTotal(t.Context(), "sevslaptop"); tot.Requests != 2 || tot.PromptTokens != 7 || tot.CompletionTokens != 11 {
		t.Errorf("sevslaptop %+v", tot)
	}
	if cs, _ := s.BoxConnStats(t.Context(), "sevslaptop", at); cs.Online != 2*time.Hour || cs.Disconnected == nil {
		t.Errorf("sevslaptop connections %+v", cs)
	}
}

// TestDSNPragmas: busy_timeout and foreign_keys are in the DSN, so every pooled connection and a
// second process on the same file (the admin CLI) get them, not only the first connection.
func TestDSNPragmas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	admin, err := Open(t.Context(), path) // the admin CLI is a second process on the same file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	for _, st := range []*Store{s, admin} {
		st.db.SetMaxOpenConns(3)
		ctx := context.Background()
		var conns []*sql.Conn
		for i := 0; i < 3; i++ { // held at once, so the pool opens three connections
			c, err := st.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, c)
		}
		for i, c := range conns {
			var busy, fk int
			if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
				t.Fatal(err)
			}
			if err := c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
				t.Fatal(err)
			}
			if busy != 5000 || fk != 1 {
				t.Errorf("connection %d: busy_timeout %d foreign_keys %d", i, busy, fk)
			}
			_ = c.Close()
		}
	}
}

func TestSettings(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if v, err := s.Setting(t.Context(), "keys_paused"); err != nil || v != "" {
		t.Fatalf("unset setting %q %v", v, err)
	}
	for _, v := range []string{"1", "0"} {
		if err := s.SetSetting(t.Context(), "keys_paused", v); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Setting(t.Context(), "keys_paused"); err != nil || got != v {
			t.Fatalf("setting %q %v, want %q", got, err, v)
		}
	}
}

// TestTotalsSurviveHugeCounts: a row already in the ledger with a count near the integer limit
// (written before the gateway checked counts) leaves every totals query answering: an integer SUM
// over it and one more row would overflow and fail the query.
func TestTotalsSurviveHugeCounts(t *testing.T) {
	s, _ := openTest(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	must(t, s.InsertBox(t.Context(), Box{Name: "poisoned", CreatedAt: now}))
	huge, one := int(^uint(0)>>1), 1
	for i, u := range []Usage{
		{TS: now, Status: 200, PromptTokens: &huge, CompletionTokens: &one},
		{TS: now, Status: 200, PromptTokens: &one, CompletionTokens: &huge},
	} {
		u.ID, u.Box, u.KeyID = "u"+string(rune('a'+i)), "poisoned", "k"
		must(t, s.InsertUsage(t.Context(), u))
	}
	if _, err := s.LedgerTotals(t.Context(), false); err != nil {
		t.Errorf("LedgerTotals: %v", err)
	}
	if _, err := s.LedgerTotalsSince(t.Context(), now.Add(-time.Hour), false); err != nil {
		t.Errorf("LedgerTotalsSince: %v", err)
	}
	if _, err := s.BoxTotals(t.Context()); err != nil {
		t.Errorf("BoxTotals: %v", err)
	}
	if tot, err := s.BoxTotal(t.Context(), "poisoned"); err != nil || tot.Requests != 2 {
		t.Errorf("BoxTotal: %+v %v", tot, err)
	}
}
