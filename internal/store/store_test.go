package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	// Created now, so the reopen below keeps its address: Open blanks those older than KeyRateWindow.
	key := Key{ID: "k1", Label: "owner", Hash: "kh", OwnerBox: "sevs-mac", CreatedAt: time.Now().Truncate(time.Second).UTC(),
		IP: "203.0.113.9"}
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

// TestOpenMigratesInOneCommit checks that Open makes a fresh database in one transaction: the
// write-ahead log then holds each page once. A commit per statement writes the schema pages
// again for every table and column, and a test package that opens a fresh database per test
// pays for each write under -race.
func TestOpenMigratesInOneCommit(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var pages, busy, frames, moved int
	if err := s.db.QueryRowContext(t.Context(), "PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(t.Context(), "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &moved); err != nil {
		t.Fatal(err)
	}
	if frames > pages {
		t.Fatalf("the log holds %d frames for a database of %d pages; want at most one frame a page", frames, pages)
	}
}

// TestSchemaHoldsAddedColumns checks that schema makes every column of addedColumns with its
// definition, so a fresh database gets the same columns an older one gets through ALTER TABLE.
// Each ALTER TABLE parses the whole schema again, which a fresh database then skips.
func TestSchemaHoldsAddedColumns(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), schema); err != nil {
		t.Fatal(err)
	}
	type column struct {
		typ     string
		notNull bool
		dflt    sql.NullString
	}
	info := func(table, name string) (column, bool) {
		var c column
		err := db.QueryRowContext(t.Context(), `SELECT type, "notnull", dflt_value FROM pragma_table_info(?) WHERE name=?`,
			table, name).Scan(&c.typ, &c.notNull, &c.dflt)
		if errors.Is(err, sql.ErrNoRows) {
			return c, false
		}
		if err != nil {
			t.Fatal(err)
		}
		return c, true
	}
	for i, c := range addedColumns {
		got, ok := info(c[0], c[1])
		if !ok {
			t.Errorf("schema makes %s without %s %s", c[0], c[1], c[2])
			continue
		}
		probe := fmt.Sprintf("added_%d", i)
		if _, err := db.ExecContext(t.Context(), `CREATE TABLE `+probe+` (`+c[1]+` `+c[2]+`)`); err != nil {
			t.Fatal(err)
		}
		if want, _ := info(probe, c[1]); got != want {
			t.Errorf("%s.%s is %+v in schema, want %+v as %q makes it", c[0], c[1], got, want, c[2])
		}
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

func keyIP(t *testing.T, s *Store, id string) string {
	t.Helper()
	k, err := s.GetKey(t.Context(), id)
	must(t, err)
	return k.IP
}

// TestKeyAddressesForgotten: a key keeps the address it was requested from only for the hour the
// per-address key limit counts. Issuing a key blanks every older address, whether or not the
// limit lets the new key through, and opening the database blanks those a stopped gateway left.
func TestKeyAddressesForgotten(t *testing.T) {
	s, path := openTest(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	const addr = "203.0.113.9"
	must(t, s.InsertKey(t.Context(), Key{ID: "old", Hash: "h0", CreatedAt: now.Add(-KeyRateWindow - time.Second), IP: addr}))
	must(t, s.InsertKey(t.Context(), Key{ID: "owner", Hash: "h1", OwnerBox: "sevslaptop", CreatedAt: now.Add(-2 * KeyRateWindow), IP: addr}))
	must(t, s.InsertKey(t.Context(), Key{ID: "recent", Hash: "h2", CreatedAt: now.Add(-time.Minute), IP: addr}))
	ok, err := s.InsertKeyLimited(t.Context(), Key{ID: "new", Hash: "h3", CreatedAt: now, IP: addr}, now.Add(-KeyRateWindow), 2)
	if err != nil || !ok {
		t.Fatalf("second key in the hour: %v %v", ok, err)
	}
	for id, want := range map[string]string{"old": "", "owner": "", "recent": addr, "new": addr} {
		if got := keyIP(t, s, id); got != want {
			t.Errorf("key %s: address %q, want %q", id, got, want)
		}
	}

	// Refused by the limit, the issue still blanks what has aged out.
	later := now.Add(KeyRateWindow - 30*time.Second) // "recent" is past the hour, "new" is not
	ok, err = s.InsertKeyLimited(t.Context(), Key{ID: "refused", Hash: "h4", CreatedAt: later, IP: addr}, later.Add(-KeyRateWindow), 1)
	if err != nil || ok {
		t.Fatalf("over the limit: %v %v", ok, err)
	}
	if got := keyIP(t, s, "recent"); got != "" {
		t.Errorf("a refused issue left an old address: %q", got)
	}
	if got := keyIP(t, s, "new"); got != addr {
		t.Errorf("the limit lost an address within the hour: %q", got)
	}

	// A key the last run left with its address is blanked when the database opens again.
	stale := time.Now().Add(-KeyRateWindow - time.Minute).UTC()
	must(t, s.InsertKey(t.Context(), Key{ID: "stale", Hash: "h5", CreatedAt: stale, IP: addr}))
	must(t, s.InsertKey(t.Context(), Key{ID: "fresh", Hash: "h6", CreatedAt: time.Now().UTC(), IP: addr}))
	must(t, s.Close())
	s2, err := Open(t.Context(), path)
	must(t, err)
	defer func() { _ = s2.Close() }()
	if got := keyIP(t, s2, "stale"); got != "" {
		t.Errorf("open left an old address: %q", got)
	}
	if got := keyIP(t, s2, "fresh"); got != addr {
		t.Errorf("open blanked an address within the hour: %q", got)
	}
}

func TestRotateOwnerKey(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	must(t, err)
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	now := time.Now().Truncate(time.Second).UTC()

	must(t, s.InsertKey(ctx, Key{ID: "k-old", Label: "oldkey", Hash: "h-old", OwnerBox: "sev", CreatedAt: now.Add(-time.Hour)}))
	ok, err := s.InsertKeyLimited(ctx, Key{ID: "k-user", Label: "usr123", Hash: "h-user", CreatedAt: now.Add(-time.Hour), IP: "203.0.113.1"}, now.Add(-2*time.Hour), 10)
	must(t, err)
	if !ok {
		t.Fatal("InsertKeyLimited refused consumer key")
	}
	must(t, s.InsertBox(ctx, Box{
		Name: "sev", DisplayName: "Sev", OwnerKeyID: "k-old", TokenHash: "tok-hash",
		MachineID: "m1", CreatedAt: now.Add(-time.Hour),
	}))
	_, err = s.Award(ctx, Award{Box: "sev", Badge: "eow-founder", AwardedAt: now.Add(-30 * time.Minute), Source: SourceAdmin})
	must(t, err)
	must(t, s.AddVouch(ctx, VouchSubjectKey, "k-user", "sev", now.Add(-20*time.Minute)))
	// A self-call made under the old owner key must stay excluded from counted calls after rotation.
	pt, ct := 10, 20
	must(t, s.InsertUsage(ctx, Usage{
		ID: "u-self", TS: now.Add(-15 * time.Minute), Box: "sev", KeyID: "k-old",
		Model: "qwen", PromptTokens: &pt, CompletionTokens: &ct, DurationMS: 100, Status: 200,
	}))
	must(t, s.InsertUsage(ctx, Usage{
		ID: "u-user", TS: now.Add(-10 * time.Minute), Box: "sev", KeyID: "k-user",
		Model: "qwen", PromptTokens: &pt, CompletionTokens: &ct, DurationMS: 100, Status: 200,
	}))
	// An unconfirmed enrollment proven with the old owner key expires when the key rotates.
	must(t, s.InsertEnrollment(ctx, Enrollment{
		Code: "enr-1", Box: "sev", DisplayName: "Sev", Proof: "k-old",
		BrowserSecretHash: "bh", State: "waiting", ExpiresAt: now.Add(time.Hour),
	}))

	oldID, err := s.RotateOwnerKey(ctx, "sev", Key{ID: "k-new", Label: "newkey", Hash: "h-new", CreatedAt: now})
	must(t, err)
	if oldID != "k-old" {
		t.Fatalf("oldID = %q, want k-old", oldID)
	}

	b, err := s.GetBox(ctx, "sev")
	must(t, err)
	if b.OwnerKeyID != "k-new" || b.TokenHash != "tok-hash" || !b.CreatedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("box after rotate = %+v", b)
	}
	oldKey, err := s.GetKey(ctx, "k-old")
	must(t, err)
	if !oldKey.Disabled || oldKey.OwnerBox != "sev" {
		t.Fatalf("old key = %+v, want disabled=true and owner_box=sev", oldKey)
	}
	newKey, err := s.GetKey(ctx, "k-new")
	must(t, err)
	if newKey.Disabled || newKey.OwnerBox != "sev" || newKey.Hash != "h-new" {
		t.Fatalf("new key = %+v", newKey)
	}

	// Badges, vouches given, and consumer key counts stay intact.
	awards, err := s.Awards(ctx, "sev")
	must(t, err)
	if len(awards) != 1 || awards[0].Badge != "eow-founder" {
		t.Fatalf("awards = %+v, want eow-founder preserved", awards)
	}
	if n, err := s.CountActiveVouches(ctx, VouchSubjectKey, "k-user"); err != nil || n != 1 {
		t.Fatalf("vouches on k-user = %d %v, want 1", n, err)
	}
	if keysAll, err := s.CountEvents(ctx, EventKeyIssued, time.Time{}); err != nil || keysAll != 1 {
		t.Fatalf("consumer key count = %d %v, want 1 (owner keys excluded)", keysAll, err)
	}

	// Historical self-call with k-old stays excluded from rule badges and leaderboard totals.
	calls, _, _, err := s.CountedCalls(ctx, "sev", 1)
	must(t, err)
	if calls != 1 {
		t.Fatalf("CountedCalls = %d, want 1 (old owner self-call excluded)", calls)
	}
	totals, err := s.CountedTotals(ctx)
	must(t, err)
	if totals["sev"].Calls != 1 || totals["sev"].Tokens != 30 {
		t.Fatalf("CountedTotals[sev] = %+v, want 1 call / 30 tokens", totals["sev"])
	}

	en, err := s.GetEnrollment(ctx, "enr-1")
	must(t, err)
	if en.State != "expired" {
		t.Fatalf("pending enrollment state = %q, want expired", en.State)
	}

	// Unknown and disabled boxes return clear errors.
	if _, err := s.RotateOwnerKey(ctx, "nobody", Key{ID: "k-x", Hash: "hx", CreatedAt: now}); !errors.Is(err, ErrNoRows) {
		t.Fatalf("unknown box: err = %v, want ErrNoRows", err)
	}
	must(t, s.DisableBox(ctx, "sev"))
	if _, err := s.RotateOwnerKey(ctx, "sev", Key{ID: "k-y", Hash: "hy", CreatedAt: now}); !errors.Is(err, ErrBoxDisabled) {
		t.Fatalf("disabled box: err = %v, want ErrBoxDisabled", err)
	}
}
