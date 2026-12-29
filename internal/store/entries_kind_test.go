package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// olderEntries is the table as the gateway made it before makers chose from nine categories.
const olderEntries = `CREATE TABLE showcase_entries (
  revision TEXT PRIMARY KEY, name TEXT NOT NULL, key_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('game','app')),
  title TEXT NOT NULL DEFAULT '', line TEXT NOT NULL DEFAULT '', address TEXT NOT NULL DEFAULT '',
  made_by TEXT NOT NULL DEFAULT '', made TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('waiting','live','ask','declined','removed','replaced')),
  reason TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT '',
  pool INTEGER NOT NULL DEFAULT 0 CHECK (pool IN (0,1)), paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0,1)),
  claims_pool INTEGER NOT NULL DEFAULT 0 CHECK (claims_pool IN (0,1)),
  cover_type TEXT NOT NULL DEFAULT '', sent_at INTEGER NOT NULL, decided_at INTEGER NOT NULL DEFAULT 0, cover BLOB)`

// TestShowcaseEntryKinds: the word of a maker's category and the two links come back from every list, a
// word that this gateway has never heard included.
func TestShowcaseEntryKinds(t *testing.T) {
	s, _ := openTest(t)
	for _, kind := range []string{"game", "app", "book", "blog", "music", "film", "art", "interactive", "other", "hologram"} {
		e := testEntry("r-"+kind, kind+"-one", "k-"+kind)
		e.Kind, e.IP = kind, "of "+kind
		e.Trailer, e.Shop = "https://video.example/"+kind, "https://shop.example/"+kind
		sendEntry(t, s, e)
		same := func(where string, got ShowcaseEntry) {
			t.Helper()
			if got.Kind != kind || got.Trailer != e.Trailer || got.Shop != e.Shop {
				t.Errorf("%s: a %s comes back as a %q with %q and %q", where, kind, got.Kind, got.Trailer, got.Shop)
			}
		}
		same("the version", entryAt(t, s, e.Revision))
		queue, err := s.ShowcaseQueue(t.Context())
		must(t, err)
		same("the queue", queue[len(queue)-1])
		same("the decision", decideEntry(t, s, e.Revision, EntryLive, false))
		mine, err := s.ShowcaseEntriesOf(t.Context(), e.KeyID)
		must(t, err)
		same("the maker's list", mine[0])
		live, err := s.LiveShowcaseEntries(t.Context())
		must(t, err)
		for _, l := range live {
			if l.Revision == e.Revision {
				same("the shelf", l)
			}
		}
	}
}

// TestShowcaseEntryKindsBesideAnOlderGateway: a database from before the categories opens with its rows as
// they were. A gateway of that release, which a rollback brings back, goes on reading and writing it: it
// knows two words, and meets the nearer one.
func TestShowcaseEntryKindsBesideAnOlderGateway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	old, err := sql.Open("sqlite", path)
	must(t, err)
	t.Cleanup(func() { _ = old.Close() })
	send := func(revision, name, kind string) {
		t.Helper()
		_, err := old.ExecContext(t.Context(), `INSERT INTO showcase_entries(revision,name,key_id,kind,title,line,address,made_by,made,state,ip,paid,claims_pool,
cover,cover_type,sent_at) VALUES(?,?,'k1',?,'T','L','https://x.example/','Ada','','waiting','',0,0,X'00','image/png',?)`, revision, name, kind, entryDay.UnixNano())
		must(t, err)
	}
	_, err = old.ExecContext(t.Context(), olderEntries)
	must(t, err)
	send("r-game", "tide", "game")
	send("r-app", "clock", "app")

	s, err := Open(t.Context(), path)
	must(t, err)
	t.Cleanup(func() { _ = s.Close() })
	for revision, kind := range map[string]string{"r-game": "game", "r-app": "app"} {
		if e := entryAt(t, s, revision); e.Kind != kind || e.Trailer != "" || e.Shop != "" || e.Title != "T" {
			t.Errorf("%s after the upgrade: %+v", revision, e)
		}
	}
	for _, kind := range []string{"game", "app", "book", "film"} {
		e := testEntry("r-new-"+kind, "new-"+kind, "k2")
		e.Kind, e.IP = kind, "of "+kind
		must(t, s.SendShowcaseEntry(t.Context(), e, EntryLimits{9, 99, 9, 99, 99}))
	}

	// The rollback: the older release reads the column it knows, and sends as it always did.
	for revision, want := range map[string]string{"r-new-game": "game", "r-new-app": "app", "r-new-book": "app", "r-new-film": "app"} {
		var kind string
		must(t, old.QueryRowContext(t.Context(), `SELECT kind FROM showcase_entries WHERE revision=?`, revision).Scan(&kind))
		if kind != want {
			t.Errorf("an older gateway reads %s as a %q, want %q", revision, kind, want)
		}
	}
	send("r-later", "later", "game")
	if e := entryAt(t, s, "r-later"); e.Kind != "game" {
		t.Errorf("what the older gateway took comes back as a %q", e.Kind)
	}
}

// TestShowcaseEntryLinksAreForgotten: the two links are the maker's words, and go when the others do.
func TestShowcaseEntryLinksAreForgotten(t *testing.T) {
	s, _ := openTest(t)
	e := testEntry("r1", "moss", "k1")
	e.Title, e.Line, e.Address, e.By, e.Made = "", "", "", "", "" // so that the links alone call for it
	e.Trailer = "https://video.example/moss"
	sendEntry(t, s, e)
	must(t, s.RemoveShowcaseEntry(t.Context(), "moss", "k1", entryDay))
	must(t, s.PruneShowcaseEntries(t.Context(), entryDay.Add(1)))
	if got := entryAt(t, s, "r1"); got.Trailer != "" || got.Shop != "" || got.Kind != "game" {
		t.Errorf("after its time the row holds %+v", got)
	}
}
