package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var entryDay = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

// testEntry is a full entry as a maker sends it.
func testEntry(revision, name, key string) ShowcaseEntry {
	return ShowcaseEntry{Revision: revision, Name: name, KeyID: key, Kind: "game", Title: "Title " + name, Line: "One line",
		Address: "https://" + name + ".example/play", By: "Ada", Made: "First.\n\nThen.", IP: "203.0.113.7",
		Paid: true, ClaimsPool: true, Cover: []byte("picture " + revision), CoverType: "image/png", SentAt: entryDay}
}

func sendEntry(t *testing.T, s *Store, e ShowcaseEntry) {
	t.Helper()
	if err := s.SendShowcaseEntry(t.Context(), e, DefaultEntryLimits); err != nil {
		t.Fatalf("send %s: %v", e.Revision, err)
	}
}

func decideEntry(t *testing.T, s *Store, revision, state string, pool bool) ShowcaseEntry {
	t.Helper()
	e, err := s.DecideShowcaseEntry(t.Context(), revision, state, "because", pool, entryDay.Add(time.Hour))
	if err != nil {
		t.Fatalf("%s %s: %v", state, revision, err)
	}
	return e
}

func entryAt(t *testing.T, s *Store, revision string) ShowcaseEntry {
	t.Helper()
	e, err := s.ShowcaseEntryAt(t.Context(), revision)
	if err != nil {
		t.Fatalf("read %s: %v", revision, err)
	}
	return e
}

// entryStates lists each row as "revision state", in the order they were sent.
func entryStates(t *testing.T, s *Store) string {
	t.Helper()
	var out []string
	must(t, scanRows(t.Context(), s.db, scanString(&out), `SELECT revision || ' ' || state FROM showcase_entries ORDER BY sent_at, rowid`))
	return strings.Join(out, ", ")
}

func revisions(t *testing.T) func(es []ShowcaseEntry, err error) string {
	return func(es []ShowcaseEntry, err error) string {
		t.Helper()
		must(t, err)
		var out []string
		for _, e := range es {
			if e.Cover != nil {
				t.Errorf("%s came with its cover in a list", e.Revision)
			}
			out = append(out, e.Revision)
		}
		return strings.Join(out, " ")
	}
}

// TestShowcaseEntryKeepsWhatWasSent: every field a maker sends comes back, the state and the strip
// are the store's own, and an unknown revision is ErrNoRows.
func TestShowcaseEntryKeepsWhatWasSent(t *testing.T) {
	s, _ := openTest(t)
	sent := testEntry("r1", "moss", "k1")
	sent.State, sent.Pool, sent.Reason, sent.DecidedAt = "live", true, "mine", entryDay
	sendEntry(t, s, sent)
	want := testEntry("r1", "moss", "k1")
	want.State = EntryWaiting
	if got := entryAt(t, s, "r1"); fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, want)
	}
	if _, err := s.ShowcaseEntryAt(t.Context(), "r9"); !errors.Is(err, ErrNoRows) {
		t.Errorf("an unknown revision: %v, want ErrNoRows", err)
	}
	if _, err := s.DecideShowcaseEntry(t.Context(), "r9", EntryLive, "", false, entryDay); !errors.Is(err, ErrNoRows) {
		t.Errorf("a decision on an unknown revision: %v, want ErrNoRows", err)
	}
	for _, state := range []string{EntryWaiting, EntryRemoved, EntryReplaced, "", "odd"} {
		if _, err := s.DecideShowcaseEntry(t.Context(), "r1", state, "", false, entryDay); err == nil || errors.Is(err, ErrStale) {
			t.Errorf("a decision to %q: %v, want an error of its own", state, err)
		}
	}
	if got := entryStates(t, s); got != "r1 waiting" {
		t.Errorf("after the refused decisions: %s", got)
	}
}

// TestShowcaseEntryNewVersion: a second version takes the place of one that waits or was asked to
// change, and a decision on the first is ErrStale with the version that waits.
func TestShowcaseEntryNewVersion(t *testing.T) {
	s, _ := openTest(t)
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	sendEntry(t, s, testEntry("r2", "moss", "k1"))
	if got := entryStates(t, s); got != "r1 replaced, r2 waiting" {
		t.Fatalf("after two versions: %s", got)
	}
	if old := entryAt(t, s, "r1"); old.Cover != nil || old.IP != "" {
		t.Errorf("the replaced version keeps its cover (%q) or its network address (%q)", old.Cover, old.IP)
	}
	for _, state := range []string{EntryLive, EntryAsk, EntryDeclined} {
		if e, err := s.DecideShowcaseEntry(t.Context(), "r1", state, "", true, entryDay); !errors.Is(err, ErrStale) || e.Revision != "r2" {
			t.Errorf("%s on the replaced version: %v naming %q, want ErrStale naming r2", state, err, e.Revision)
		}
	}
	if asked := decideEntry(t, s, "r2", EntryAsk, false); asked.State != EntryAsk || asked.Reason != "because" || asked.Cover == nil || asked.IP != "" {
		t.Errorf("asked: %+v", asked)
	}
	if e, err := s.DecideShowcaseEntry(t.Context(), "r1", EntryLive, "", false, entryDay); !errors.Is(err, ErrStale) || e.Revision != "" {
		t.Errorf("a replaced version when none waits: %v naming %q, want ErrStale naming none", err, e.Revision)
	}
	sendEntry(t, s, testEntry("r3", "moss", "k1"))
	if got := entryStates(t, s); got != "r1 replaced, r2 replaced, r3 waiting" {
		t.Errorf("after the answer to the ask: %s", got)
	}
}

// TestShowcaseEntryApproval: the live version stays until the next one is approved, and then leaves
// in the same transaction.
func TestShowcaseEntryApproval(t *testing.T) {
	s, _ := openTest(t)
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	if _, err := s.LiveShowcaseEntry(t.Context(), "moss"); !errors.Is(err, ErrNoRows) {
		t.Errorf("a waiting entry read as live: %v, want ErrNoRows", err)
	}
	decideEntry(t, s, "r1", EntryLive, false)
	sendEntry(t, s, testEntry("r2", "moss", "k1"))
	sendEntry(t, s, testEntry("r3", "moss", "k1"))
	live, err := s.LiveShowcaseEntry(t.Context(), "moss")
	if err != nil || live.Revision != "r1" || string(live.Cover) != "picture r1" || live.IP != "" || !live.DecidedAt.Equal(entryDay.Add(time.Hour)) {
		t.Fatalf("the live entry while a change waits: %+v %v", live, err)
	}

	// The database refuses the second write of the approval: the first is undone with it.
	_, err = s.db.ExecContext(t.Context(), `CREATE TRIGGER refuse BEFORE UPDATE OF state ON showcase_entries
WHEN new.revision='r3' BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	must(t, err)
	if _, err := s.DecideShowcaseEntry(t.Context(), "r3", EntryLive, "", false, entryDay); err == nil {
		t.Fatal("the approval passed the refusing trigger")
	}
	if got := entryStates(t, s); got != "r1 live, r2 replaced, r3 waiting" {
		t.Fatalf("after an approval that failed half way: %s", got)
	}
	_, err = s.db.ExecContext(t.Context(), `DROP TRIGGER refuse`)
	must(t, err)

	decideEntry(t, s, "r3", EntryLive, false)
	if got := entryStates(t, s); got != "r1 replaced, r2 replaced, r3 live" {
		t.Errorf("after the change was approved: %s", got)
	}
	if old := entryAt(t, s, "r1"); old.Cover != nil {
		t.Error("the version that left the shelf keeps its cover")
	}
	for _, state := range []string{EntryAsk, EntryDeclined} {
		if _, err := s.DecideShowcaseEntry(t.Context(), "r3", state, "", false, entryDay); !errors.Is(err, ErrStale) {
			t.Errorf("%s on a live version: %v, want ErrStale", state, err)
		}
	}
	sendEntry(t, s, testEntry("r4", "moss", "k1"))
	decideEntry(t, s, "r4", EntryDeclined, false)
	if got := entryStates(t, s); got != "r1 replaced, r2 replaced, r3 live, r4 declined" {
		t.Errorf("after a declined change: %s", got)
	}
}

// TestShowcaseEntryStrip: the strip comes from the approval alone, stays through a change that keeps
// the address, goes with a new address, and can be given to a version that is live already.
func TestShowcaseEntryStrip(t *testing.T) {
	s, _ := openTest(t)
	step := func(revision, address string, pool, want bool) {
		t.Helper()
		e := testEntry(revision, "moss", "k1")
		e.Address, e.Pool = address, true
		sendEntry(t, s, e)
		if entryAt(t, s, revision).Pool {
			t.Errorf("%s has the strip while it waits", revision)
		}
		if got := decideEntry(t, s, revision, EntryLive, pool); got.Pool != want {
			t.Errorf("%s at %s approved with pool %v: strip %v, want %v", revision, address, pool, got.Pool, want)
		}
	}
	step("r1", "https://a.example/", false, false)
	if got := decideEntry(t, s, "r1", EntryLive, true); !got.Pool {
		t.Error("a live version approved again with the strip has none")
	}
	if got := decideEntry(t, s, "r1", EntryLive, false); !got.Pool {
		t.Error("a second approval without the strip took it")
	}
	step("r2", "https://a.example/", false, true)
	step("r3", "https://b.example/", false, false)
	step("r4", "https://c.example/", true, true)
	sendEntry(t, s, testEntry("r5", "moss", "k1"))
	if got := decideEntry(t, s, "r5", EntryDeclined, true); got.Pool {
		t.Error("a declined version has the strip")
	}
}

// TestShowcaseEntryNameStaysWithItsKey: a name belongs to the first key that sent it, whatever
// became of the entry, its text cleared included.
func TestShowcaseEntryNameStaysWithItsKey(t *testing.T) {
	for _, become := range []string{EntryWaiting, EntryLive, EntryAsk, EntryDeclined, EntryRemoved} {
		t.Run(become, func(t *testing.T) {
			s, _ := openTest(t)
			sendEntry(t, s, testEntry("r1", "moss", "k1"))
			switch become {
			case EntryLive, EntryAsk, EntryDeclined:
				decideEntry(t, s, "r1", become, false)
			case EntryRemoved:
				must(t, s.RemoveShowcaseEntry(t.Context(), "moss", "", entryDay))
			}
			must(t, s.PruneShowcaseEntries(t.Context(), entryDay.AddDate(0, 2, 0)))
			before := entryStates(t, s)
			if err := s.SendShowcaseEntry(t.Context(), testEntry("r2", "moss", "k2"), DefaultEntryLimits); !errors.Is(err, ErrShowcaseOwner) {
				t.Errorf("another key's entry: %v, want ErrShowcaseOwner", err)
			}
			if err := s.RemoveShowcaseEntry(t.Context(), "moss", "k2", entryDay); !errors.Is(err, ErrShowcaseOwner) {
				t.Errorf("another key's removal: %v, want ErrShowcaseOwner", err)
			}
			if got := entryStates(t, s); got != before {
				t.Errorf("another key changed %s into %s", before, got)
			}
			sendEntry(t, s, testEntry("r3", "moss", "k1"))
		})
	}
}

// TestShowcaseEntryRemoval: a removal takes the live version and the one that waits, and an approval
// of either comes too late.
func TestShowcaseEntryRemoval(t *testing.T) {
	for _, key := range []string{"k1", ""} {
		s, _ := openTest(t)
		sendEntry(t, s, testEntry("r1", "moss", "k1"))
		decideEntry(t, s, "r1", EntryLive, true)
		sendEntry(t, s, testEntry("r2", "moss", "k1"))
		sendEntry(t, s, testEntry("r3", "fern", "k1"))
		must(t, s.RemoveShowcaseEntry(t.Context(), "moss", key, entryDay))
		if got := entryStates(t, s); got != "r1 removed, r2 removed, r3 waiting" {
			t.Errorf("removed by %q: %s", key, got)
		}
		if _, err := s.LiveShowcaseEntry(t.Context(), "moss"); !errors.Is(err, ErrNoRows) {
			t.Errorf("removed by %q and still live: %v", key, err)
		}
		if _, err := s.DecideShowcaseEntry(t.Context(), "r2", EntryLive, "", false, entryDay); !errors.Is(err, ErrStale) {
			t.Errorf("an approval after the removal: %v, want ErrStale", err)
		}
		for _, name := range []string{"moss", "unknown"} {
			if err := s.RemoveShowcaseEntry(t.Context(), name, key, entryDay); !errors.Is(err, ErrNoRows) {
				t.Errorf("removing %s with none there: %v, want ErrNoRows", name, err)
			}
		}
	}
}

// TestShowcaseEntryForgets: a declined, removed or replaced version loses its cover and its network
// address at once and its text at the first prune after its time. A live, waiting or asked one keeps
// its text.
func TestShowcaseEntryForgets(t *testing.T) {
	s, _ := openTest(t)
	for i, name := range []string{"declined", "removed", "live", "ask", "waiting", "replaced"} {
		e := testEntry("r-"+name, name, fmt.Sprintf("k%d", i))
		e.IP = fmt.Sprintf("203.0.113.%d", i)
		sendEntry(t, s, e)
	}
	next := testEntry("r-next", "replaced", "k5")
	next.SentAt = entryDay.Add(time.Hour)
	sendEntry(t, s, next)
	decideEntry(t, s, "r-declined", EntryDeclined, false)
	decideEntry(t, s, "r-live", EntryLive, false)
	decideEntry(t, s, "r-ask", EntryAsk, false)
	must(t, s.RemoveShowcaseEntry(t.Context(), "removed", "k1", entryDay.Add(time.Hour)))
	text := func(e ShowcaseEntry) string {
		return e.Title + e.Line + e.Address + e.By + e.Made + e.Reason
	}
	for _, revision := range []string{"r-declined", "r-removed", "r-replaced"} {
		e := entryAt(t, s, revision)
		if e.Cover != nil || e.CoverType != "" || e.IP != "" {
			t.Errorf("%s keeps its cover or its network address: %+v", revision, e)
		}
		if e.Title == "" || e.Line == "" || e.Address == "" {
			t.Errorf("%s lost its text at once: %+v", revision, e)
		}
	}
	if e := entryAt(t, s, "r-waiting"); e.IP == "" {
		t.Error("a waiting entry lost the network address its limit counts")
	}

	must(t, s.PruneShowcaseEntries(t.Context(), entryDay.Add(time.Hour))) // decided at this moment, so not before it
	for _, revision := range []string{"r-declined", "r-removed", "r-replaced"} {
		if text(entryAt(t, s, revision)) == "" {
			t.Errorf("%s was pruned too early", revision)
		}
	}
	must(t, s.PruneShowcaseEntries(t.Context(), entryDay.Add(2*time.Hour)))
	for _, revision := range []string{"r-declined", "r-removed", "r-replaced"} {
		e := entryAt(t, s, revision)
		if text(e) != "" {
			t.Errorf("%s keeps text after its time: %+v", revision, e)
		}
		if e.Name == "" || e.KeyID == "" || e.State == "" || e.SentAt.IsZero() || e.DecidedAt.IsZero() {
			t.Errorf("%s lost more than its text: %+v", revision, e)
		}
	}
	for _, revision := range []string{"r-live", "r-ask", "r-waiting", "r-next"} {
		if e := entryAt(t, s, revision); e.Title == "" || e.Cover == nil {
			t.Errorf("%s was pruned: %+v", revision, e)
		}
	}
}

// TestShowcaseEntryLeavesNoTrace: what the rows drop is gone from the database file too, since a
// backup copies the file's free pages with the rest. What a decision drops goes once Undo is over.
func TestShowcaseEntryLeavesNoTrace(t *testing.T) {
	s, path := openTest(t)
	fields := []string{"title", "line", "address", "maker", "made", "reason", "network", "cover"}
	marked := func(name, field string) string { return "<" + field + " of " + name + ">" }
	entry := func(name, key string) ShowcaseEntry {
		e := testEntry("r-"+name, name, key)
		e.Title, e.Line, e.Address, e.By = marked(name, "title"), marked(name, "line"), marked(name, "address"), marked(name, "maker")
		e.Made, e.IP = marked(name, "made"), marked(name, "network")
		e.Cover = bytes.Repeat([]byte(marked(name, "cover")), 5000)
		return e
	}
	for i, name := range []string{"gone", "refused", "older"} {
		sendEntry(t, s, entry(name, fmt.Sprintf("k%d", i)))
	}
	must(t, s.SetShowcaseLook(t.Context(), "r-refused", ShowcaseLook{ID: "x", Cover: bytes.Repeat([]byte(marked("refused", "cover")), 5000)}))
	must(t, s.RemoveShowcaseEntry(t.Context(), "gone", "", entryDay))
	_, err := s.DecideShowcaseEntry(t.Context(), "r-refused", EntryDeclined, marked("refused", "reason"), false, entryDay)
	must(t, err)
	sendEntry(t, s, testEntry("r-newer", "older", "k2"))
	must(t, s.PruneDesk(t.Context(), entryDay.Add(UndoTime))) // what the steward could undo until then
	must(t, s.PruneShowcaseEntries(t.Context(), entryDay.Add(time.Hour)))
	sendEntry(t, s, entry("stays", "k3"))
	must(t, s.Close()) // which writes every page from the write-ahead log to the file

	file, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary database
	must(t, err)
	if n := bytes.Count(file, []byte(marked("stays", "cover"))); n < 4000 {
		t.Fatalf("the file holds a kept cover's mark %d times, so this test looks in the wrong place", n)
	}
	for _, name := range []string{"gone", "refused", "older"} {
		for _, field := range fields {
			if n := bytes.Count(file, []byte(marked(name, field))); n != 0 {
				t.Errorf("the file still holds the %s of the entry %q, %d times", field, name, n)
			}
		}
	}
}

// TestShowcaseEntryRename: a version under a new name takes the place of the one that waits under
// the old name, in one transaction and in the counts. A live entry keeps its name.
func TestShowcaseEntryRename(t *testing.T) {
	s, _ := openTest(t)
	rename := func(revision, old, name, key string) error {
		return s.RenameShowcaseEntry(t.Context(), testEntry(revision, name, key), old, DefaultEntryLimits)
	}
	for i, name := range []string{"moss", "fern", "rock"} { // as many as a key may have waiting
		sendEntry(t, s, testEntry(fmt.Sprintf("r%d", i+1), name, "k1"))
	}
	must(t, rename("r4", "moss", "moor", "k1"))
	if got := entryStates(t, s); got != "r1 removed, r2 waiting, r3 waiting, r4 waiting" {
		t.Fatalf("after a rename at the key's limit: %s", got)
	}
	if old := entryAt(t, s, "r1"); old.Cover != nil || old.IP != "" || !old.DecidedAt.Equal(entryDay) {
		t.Errorf("the version under the old name: %+v, want no cover and no network address", old)
	}
	if err := s.SendShowcaseEntry(t.Context(), testEntry("r5", "sand", "k1"), DefaultEntryLimits); !errors.Is(err, ErrEntryKeyWaiting) {
		t.Errorf("a fourth entry after the rename: %v, want ErrEntryKeyWaiting", err)
	}

	other := testEntry("r6", "lake", "k2")
	other.IP = "198.51.100.1"
	sendEntry(t, s, other)
	before := entryStates(t, s)
	if err := rename("r7", "moor", "lake", "k1"); !errors.Is(err, ErrShowcaseOwner) {
		t.Errorf("a rename to another key's name: %v, want ErrShowcaseOwner", err)
	}
	if err := rename("r7", "lake", "pond", "k1"); !errors.Is(err, ErrShowcaseOwner) {
		t.Errorf("a rename of another key's entry: %v, want ErrShowcaseOwner", err)
	}
	if err := rename("r7", "none", "pond", "k1"); !errors.Is(err, ErrNoRows) {
		t.Errorf("a rename of an entry that never was: %v, want ErrNoRows", err)
	}
	decideEntry(t, s, "r4", EntryLive, false)
	if err := rename("r7", "moor", "pond", "k1"); !errors.Is(err, ErrEntryNameKept) {
		t.Errorf("a rename of a live entry: %v, want ErrEntryNameKept", err)
	}
	if got, want := entryStates(t, s), strings.Replace(before, "r4 waiting", "r4 live", 1); got != want {
		t.Errorf("after the refused renames: %s, want %s", got, want)
	}

	// A name that was sent back or declined can change too.
	decideEntry(t, s, "r2", EntryAsk, false)
	decideEntry(t, s, "r3", EntryDeclined, false)
	must(t, rename("r8", "fern", "heath", "k1"))
	must(t, rename("r9", "rock", "stone", "k1"))
	if got := entryStates(t, s); got != "r1 removed, r2 removed, r3 declined, r4 live, r6 waiting, r8 waiting, r9 waiting" {
		t.Errorf("after the renames of what was answered: %s", got)
	}
}

// TestShowcaseEntryFromADisabledKey: a key that was disabled a moment before sends no entry.
func TestShowcaseEntryFromADisabledKey(t *testing.T) {
	s, _ := openTest(t)
	must(t, s.InsertKey(t.Context(), Key{ID: "k1", Hash: "h1", CreatedAt: entryDay}))
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	_, err := s.DisableKey(t.Context(), "k1")
	must(t, err)
	if err := s.SendShowcaseEntry(t.Context(), testEntry("r2", "moss", "k1"), DefaultEntryLimits); !errors.Is(err, ErrEntryKeyDisabled) {
		t.Errorf("a change: %v, want ErrEntryKeyDisabled", err)
	}
	if got := entryStates(t, s); got != "r1 waiting" {
		t.Errorf("after the refusal: %s", got)
	}
}

// TestShowcaseEntryLists: who sees which versions, and in which order.
func TestShowcaseEntryLists(t *testing.T) {
	s, _ := openTest(t)
	list := revisions(t)
	if got, err := s.LiveShowcaseEntries(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("an empty shelf: %v %v, want an empty list", got, err)
	}
	for i, name := range []string{"a", "b", "c", "d", "e"} {
		e := testEntry("r-"+name, name, "k"+name)
		e.IP, e.SentAt = "203.0.113."+name, entryDay.Add(time.Duration(i)*time.Minute)
		sendEntry(t, s, e)
	}
	for i, d := range []struct {
		revision string
		pool     bool
	}{{"r-b", true}, {"r-a", false}, {"r-c", false}} {
		_, err := s.DecideShowcaseEntry(t.Context(), d.revision, EntryLive, "", d.pool, entryDay.Add(time.Duration(i+1)*time.Hour))
		must(t, err)
	}
	change := testEntry("r-a2", "a", "ka")
	change.SentAt = entryDay.Add(4 * time.Hour)
	sendEntry(t, s, change)
	next := testEntry("r-a3", "a", "ka")
	next.SentAt = entryDay.Add(5 * time.Hour)
	sendEntry(t, s, next)
	if got := list(s.LiveShowcaseEntries(t.Context())); got != "r-b r-c r-a" {
		t.Errorf("the shelf: %s, want the strip first and then the newest", got)
	}
	if got := list(s.ShowcaseQueue(t.Context())); got != "r-d r-e r-a3" {
		t.Errorf("the queue: %s, want the oldest first", got)
	}
	if got := list(s.ShowcaseEntriesOf(t.Context(), "ka")); got != "r-a3 r-a" {
		t.Errorf("the maker's own: %s, want the newest first and no replaced version", got)
	}
	if got := list(s.ShowcaseEntriesOf(t.Context(), "nobody")); got != "" {
		t.Errorf("a key with none: %s", got)
	}
}

// TestShowcaseEntryLimits: each limit lets the last one in and refuses the next with its own error,
// and a new version of a waiting entry takes the place of the old one in the counts.
func TestShowcaseEntryLimits(t *testing.T) {
	if want := (EntryLimits{KeyWaiting: 3, KeyDay: 10, AddressWaiting: 5, Waiting: 100, Live: 500}); DefaultEntryLimits != want {
		t.Fatalf("the limits are %+v, want the design's %+v", DefaultEntryLimits, want)
	}
	// Each case fills one limit of the design and leaves the others out of the way.
	const far = 1 << 30
	for _, tc := range []struct {
		name string
		lim  EntryLimits
		n    int // sent before the one refused
		make func(i int, e *ShowcaseEntry)
		live bool // each is approved
		want error
	}{
		{"a key's waiting", EntryLimits{3, far, far, far, far}, 3, func(i int, e *ShowcaseEntry) { e.KeyID = "k" }, false, ErrEntryKeyWaiting},
		{"a key's day", EntryLimits{far, 10, far, far, far}, 10, func(i int, e *ShowcaseEntry) { e.KeyID = "k" }, false, ErrEntryKeyDay},
		{"an address's waiting", EntryLimits{far, far, 5, far, far}, 5, func(i int, e *ShowcaseEntry) { e.IP = "198.51.100.1" }, false, ErrEntryAddressWaiting},
		{"the queue", EntryLimits{far, far, far, 100, far}, 100, func(int, *ShowcaseEntry) {}, false, ErrEntryQueueFull},
		{"the shelf", EntryLimits{far, far, far, far, 20}, 20, func(int, *ShowcaseEntry) {}, true, ErrEntryShelfFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTest(t)
			at := func(i int) ShowcaseEntry {
				e := testEntry(fmt.Sprintf("r%d", i), fmt.Sprintf("n%d", i), fmt.Sprintf("k%d", i))
				e.IP = fmt.Sprintf("10.0.%d.%d", i/250, i%250)
				tc.make(i, &e)
				return e
			}
			for i := range tc.n {
				if err := s.SendShowcaseEntry(t.Context(), at(i), tc.lim); err != nil {
					t.Fatalf("entry %d of %d: %v", i+1, tc.n, err)
				}
				if tc.live {
					decideEntry(t, s, fmt.Sprintf("r%d", i), EntryLive, false)
				}
			}
			before := entryStates(t, s)
			if err := s.SendShowcaseEntry(t.Context(), at(tc.n), tc.lim); !errors.Is(err, tc.want) {
				t.Fatalf("entry %d: %v, want %v", tc.n+1, err, tc.want)
			}
			again := at(0)
			again.Revision = "again"
			err := s.SendShowcaseEntry(t.Context(), again, tc.lim)
			if errors.Is(tc.want, ErrEntryKeyDay) {
				if !errors.Is(err, ErrEntryKeyDay) {
					t.Errorf("a new version past the day's limit: %v", err)
				}
				if got := entryStates(t, s); got != before {
					t.Errorf("a refused version changed %s into %s", before, got)
				}
				again.SentAt = entryDay.Add(24 * time.Hour)
				err = s.SendShowcaseEntry(t.Context(), again, tc.lim)
			}
			if err != nil {
				t.Errorf("a new version of an entry already counted: %v", err)
			}
		})
	}
}

// TestShowcaseEntryDayCountsWhatWentAway: taking an entry down and sending again does not pass the
// day's limit.
func TestShowcaseEntryDayCountsWhatWentAway(t *testing.T) {
	s, _ := openTest(t)
	for i := range DefaultEntryLimits.KeyDay {
		sendEntry(t, s, testEntry(fmt.Sprintf("r%d", i), "moss", "k1"))
		must(t, s.RemoveShowcaseEntry(t.Context(), "moss", "k1", entryDay))
	}
	if err := s.SendShowcaseEntry(t.Context(), testEntry("last", "moss", "k1"), DefaultEntryLimits); !errors.Is(err, ErrEntryKeyDay) {
		t.Errorf("one more after ten that went away: %v, want ErrEntryKeyDay", err)
	}
}

// TestShowcaseShelfFullAtApproval: entries sent while the shelf had room cannot fill it past its
// limit, and a change to a live entry still passes.
func TestShowcaseShelfFullAtApproval(t *testing.T) {
	s, _ := openTest(t)
	fill := func(n int) {
		t.Helper()
		_, err := s.db.ExecContext(t.Context(), `WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<?)
INSERT INTO showcase_entries(revision,name,key_id,kind,state,sent_at) SELECT 'f'||i,'f'||i,'filler','app','live',0 FROM c`, n)
		must(t, err)
	}
	fill(MaxLiveShowcaseEntries - 1)
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	sendEntry(t, s, testEntry("r2", "fern", "k1"))
	decideEntry(t, s, "r1", EntryLive, false)
	if _, err := s.DecideShowcaseEntry(t.Context(), "r2", EntryLive, "", false, entryDay); !errors.Is(err, ErrEntryShelfFull) {
		t.Errorf("an approval past the limit: %v, want ErrEntryShelfFull", err)
	}
	if e := entryAt(t, s, "r2"); e.State != EntryWaiting {
		t.Errorf("the refused approval left it %s", e.State)
	}
	sendEntry(t, s, testEntry("r3", "moss", "k1"))
	decideEntry(t, s, "r3", EntryLive, false)
}

// TestShowcaseEntrySendsAtOnce: makers who send at the same moment, through two processes on one
// database, cannot pass a limit together.
func TestShowcaseEntrySendsAtOnce(t *testing.T) {
	s, path := openTest(t)
	other, err := Open(t.Context(), path)
	must(t, err)
	t.Cleanup(func() { _ = other.Close() })
	const senders = 12
	errs := make([]error, senders)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range senders {
		wg.Go(func() {
			<-start
			errs[i] = []*Store{s, other}[i%2].SendShowcaseEntry(context.WithoutCancel(t.Context()),
				testEntry(fmt.Sprintf("r%d", i), fmt.Sprintf("n%d", i), "k1"), DefaultEntryLimits)
		})
	}
	close(start)
	wg.Wait()
	sent := 0
	for i, err := range errs {
		switch {
		case err == nil:
			sent++
		case !errors.Is(err, ErrEntryKeyWaiting):
			t.Errorf("sender %d: %v", i, err)
		}
	}
	if sent != DefaultEntryLimits.KeyWaiting {
		t.Errorf("%d entries got in together, want %d", sent, DefaultEntryLimits.KeyWaiting)
	}
}

// TestOpenAddsShowcaseEntries: a database from before the table gets it at the next open, keeps
// every row it had, and a further open changes nothing.
func TestOpenAddsShowcaseEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	old, err := sql.Open("sqlite", path)
	must(t, err)
	for _, q := range []string{schemaBeforeAddedColumns,
		`INSERT INTO showcases (id, owner_id, title, updated_at, html) VALUES ('story', 'key:k1', 'A story', 1800000000, '<p>one</p>')`,
		`INSERT INTO boxes (name, created_at) VALUES ('studio', 1800000000)`} {
		_, err := old.ExecContext(t.Context(), q)
		must(t, err)
	}
	must(t, old.Close())

	s, err := Open(t.Context(), path)
	must(t, err)
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	if sc, err := s.GetShowcase(t.Context(), "story"); err != nil || sc.Title != "A story" || sc.HTML != "<p>one</p>" {
		t.Errorf("the published page after the upgrade: %+v %v", sc, err)
	}
	if _, err := s.GetBox(t.Context(), "studio"); err != nil {
		t.Errorf("the box after the upgrade: %v", err)
	}
	before := dumpDatabase(t, s.db)
	must(t, s.Close())
	again, err := Open(t.Context(), path)
	must(t, err)
	t.Cleanup(func() { _ = again.Close() })
	if after := dumpDatabase(t, again.db); after != before {
		t.Errorf("a further open changed the database:\n%s\nwas\n%s", after, before)
	}
}

// TestReleaseKeepsShowcaseEntries: a box whose name is released, or whose producer leaves, takes no
// entry with it, even when an entry has the box's name or its former owner key.
func TestReleaseKeepsShowcaseEntries(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	for _, n := range []string{"1", "2"} {
		must(t, s.InsertKey(ctx, Key{ID: "k" + n, Hash: "h" + n, OwnerBox: "box" + n, CreatedAt: entryDay}))
		must(t, s.InsertBox(ctx, Box{Name: "box" + n, OwnerKeyID: "k" + n, TokenHash: "t" + n, CreatedAt: entryDay}))
		sendEntry(t, s, testEntry("r"+n, "box"+n, "k"+n))
	}
	decideEntry(t, s, "r1", EntryLive, true)
	read := func() []string {
		return []string{fmt.Sprintf("%+v", entryAt(t, s, "r1")), fmt.Sprintf("%+v", entryAt(t, s, "r2"))}
	}
	before := read()
	must(t, s.ReleaseBox(ctx, "box1"))
	must(t, s.LeaveBox(ctx, "box2", "k2", "t2"))
	if after := read(); !slices.Equal(after, before) {
		t.Errorf("after the release and the leave:\n%v\nwant\n%v", after, before)
	}
}

// TestLiveEntriesReadOnce: the shelf is read once, however many ask for it at once, and again only after
// an entry changed, in this process or in the one of an admin command. A call that is written to the
// ledger meanwhile costs no read. The list leaves out how an entry was made, which no list shows.
func TestLiveEntriesReadOnce(t *testing.T) {
	s, path := openTest(t)
	other, err := Open(t.Context(), path) // the admin command's process
	must(t, err)
	t.Cleanup(func() { _ = other.Close() })
	list := revisions(t)
	want := func(when, shelf string, reads int) {
		t.Helper()
		if got := list(s.LiveShowcaseEntries(t.Context())); got != shelf || s.live.reads != reads {
			t.Errorf("%s: the shelf holds %q after %d reads, want %q after %d", when, got, s.live.reads, shelf, reads)
		}
	}
	sendEntry(t, s, testEntry("r1", "moss", "k1"))
	sendEntry(t, s, testEntry("r2", "fern", "k2"))
	decideEntry(t, s, "r1", EntryLive, false)
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if es, err := s.LiveShowcaseEntries(t.Context()); err != nil || len(es) != 1 || es[0].Made != "" || es[0].Title != "Title moss" {
				t.Errorf("the shelf holds %+v, %v", es, err)
			}
		})
	}
	wg.Wait()
	want("forty at once", "r1", 1)
	must(t, s.InsertUsage(t.Context(), Usage{Box: "b", KeyID: "k1", Model: "m", TS: entryDay}))
	want("after a call", "r1", 1)

	decideEntry(t, s, "r2", EntryLive, false)
	want("approved here", "r2 r1", 2)
	decideEntry(t, other, "r1", EntryLive, true)
	want("given the strip by an admin command", "r1 r2", 3)
	must(t, other.RemoveShowcaseEntry(t.Context(), "moss", "", entryDay))
	want("removed by an admin command", "r2", 4)
	must(t, s.RemoveShowcaseEntry(t.Context(), "fern", "k2", entryDay))
	want("taken down by its maker", "", 5)
	want("and nothing since", "", 5)
}
