package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// proven adds an enabled box that has answered one call for another key.
func proven(t *testing.T, s *Store, name string, at time.Time) {
	t.Helper()
	must(t, s.InsertBox(t.Context(), Box{Name: name, OwnerKeyID: "owner-" + name, CreatedAt: at}))
	must(t, s.InsertKey(t.Context(), Key{ID: "owner-" + name, Hash: "h-" + name, OwnerBox: name, CreatedAt: at}))
	must(t, s.InsertUsage(t.Context(), Usage{ID: "call-" + name, TS: at, Box: name, KeyID: "k-consumer", Status: 200}))
}

// TestOwnerInvitesAtOnce: requests that arrive together make no more invites than the box may have.
func TestOwnerInvitesAtOnce(t *testing.T) {
	s, _ := openTest(t)
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	proven(t, s, "kk-box", now)
	var wg sync.WaitGroup
	errs := make([]error, 12)
	for i := range errs {
		wg.Go(func() {
			_, _, errs[i] = s.CreateOwnerInvite(t.Context(), fmt.Sprintf("code-%02d", i), "kk-box", "owner-kk-box", now)
		})
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		if err == nil {
			made++
		} else if !errors.Is(err, ErrInvitesFull) {
			t.Error(err)
		}
	}
	if made != DefaultOwnerInvites {
		t.Errorf("%d made, want %d", made, DefaultOwnerInvites)
	}
}

// TestCreateOwnerInviteChecksTheKey: an owner key that was replaced, or a box that went, between the
// check and the insert makes no invite.
func TestCreateOwnerInviteChecksTheKey(t *testing.T) {
	s, _ := openTest(t)
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	proven(t, s, "kk-box", now)
	for _, tc := range [][2]string{{"kk-box", "owner-old"}, {"gone-box", "owner-kk-box"}} {
		if _, _, err := s.CreateOwnerInvite(t.Context(), "code", tc[0], tc[1], now); !errors.Is(err, ErrNoRows) {
			t.Errorf("%v: %v", tc, err)
		}
	}
	proven(t, s, "key-box", now)
	_, err := s.DisableKey(t.Context(), "owner-key-box")
	must(t, err)
	if _, _, err := s.CreateOwnerInvite(t.Context(), "code", "key-box", "owner-key-box", now); !errors.Is(err, ErrNoRows) {
		t.Errorf("a disabled key: %v", err)
	}
	must(t, s.DisableBox(t.Context(), "kk-box"))
	if _, _, err := s.CreateOwnerInvite(t.Context(), "code", "kk-box", "owner-kk-box", now); !errors.Is(err, ErrNoRows) {
		t.Errorf("a disabled box: %v", err)
	}
}

// TestOwnerInvitesOnAnOlderDatabase: Open adds what invites need to a database from before them, with
// its rows kept, and the statements of the release before go on working on the result.
func TestOwnerInvitesOnAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	s, err := Open(t.Context(), path)
	must(t, err)
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	proven(t, s, "kk-box", now)
	// As the release before left it.
	for _, q := range []string{`DROP TABLE owner_invites`, `ALTER TABLE boxes DROP COLUMN invites_off`} {
		_, err := s.db.ExecContext(t.Context(), q)
		must(t, err)
	}
	must(t, s.Close())

	s, err = Open(t.Context(), path)
	must(t, err)
	defer func() { _ = s.Close() }()
	if _, _, err := s.CreateOwnerInvite(t.Context(), "code", "kk-box", "owner-kk-box", now); err != nil {
		t.Fatal(err)
	}
	// The release before reads an invite from invites alone, so it refuses an owner's.
	if _, err := s.GetInvite(t.Context(), "code"); !errors.Is(err, ErrNoRows) {
		t.Errorf("the release before would take an owner's invite: %v", err)
	}
	_, err = s.db.ExecContext(t.Context(), `INSERT INTO boxes(name,display_name,owner_key_id,machine_id,card_json,created_at,enrollment,location,referred_by)
VALUES('old-way','','k','','',1800000000,'','','kk-box')`)
	must(t, err)
}

// TestFirstCallReadsOneBox: finding a box's first call for another key walks that box's own calls in
// order, so it stops at the first, and never the whole ledger.
func TestFirstCallReadsOneBox(t *testing.T) {
	s, _ := openTest(t)
	var plan string
	must(t, scanRows(t.Context(), s.db, func(r *sql.Rows) error {
		var id, parent, unused int
		var d string
		err := r.Scan(&id, &parent, &unused, &d)
		plan += d + "\n"
		return err
	}, `EXPLAIN QUERY PLAN SELECT `+sqlFirstCall+` FROM boxes b WHERE b.name='kk-box'`))
	if want := "SEARCH e USING INDEX events_box_kind_ts (box=? AND kind=?)"; !strings.Contains(plan, want) {
		t.Errorf("plan\n%s\nlacks %q", plan, want)
	}
	if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Errorf("the plan sorts:\n%s", plan)
	}
}

// TestInviteTreeWalksEveryBoxOnce: two names that were released and taken again within one second can
// each say that the other invited them. The reading holds both, once, and stopping a branch stops both.
func TestInviteTreeWalksEveryBoxOnce(t *testing.T) {
	s, _ := openTest(t)
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	for _, b := range [][2]string{{"a-box", "b-box"}, {"b-box", "a-box"}} {
		must(t, s.InsertBox(t.Context(), Box{Name: b[0], ReferredBy: b[1], CreatedAt: now}))
	}
	for _, root := range []string{"", "a-box"} {
		boxes, err := s.InviteTree(t.Context(), root, now)
		must(t, err)
		if len(boxes) != 2 || boxes[0].Box != "a-box" || boxes[1].Box != "b-box" || boxes[1].Depth != 1 {
			t.Errorf("from %q: %+v", root, boxes)
		}
	}
	if n, _, err := s.SetBranchInvitesOff(t.Context(), "b-box", true, now); err != nil || n != 2 {
		t.Errorf("stopped %d, %v", n, err)
	}
}

// TestConfirmTakesTheInviterFromTheInvite: the enrollment's own word on who referred it, which came with
// the request, does not count beside an owner's invite.
func TestConfirmTakesTheInviterFromTheInvite(t *testing.T) {
	s, _ := openTest(t)
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	proven(t, s, "kk-box", now)
	proven(t, s, "other-box", now)
	_, _, err := s.CreateOwnerInvite(t.Context(), "code", "kk-box", "owner-kk-box", now)
	must(t, err)
	must(t, s.InsertEnrollment(t.Context(), Enrollment{Code: "enr", Box: "pal-box", State: "waiting", ExpiresAt: now.Add(time.Minute),
		Invite: "code", ReferredBy: "other-box"}))
	must(t, s.RedeemEnrollment(t.Context(), "enr", "rs", "ch", "{}", "", now))
	_, _, err = s.ConfirmEnrollment(t.Context(), Confirm{Code: "enr", OwnerKey: Key{ID: "k", Hash: "h", CreatedAt: now}, TokenUntil: now.Add(time.Minute), Now: now})
	must(t, err)
	b, err := s.GetBox(t.Context(), "pal-box")
	must(t, err)
	if b.ReferredBy != "kk-box" {
		t.Errorf("referred by %q, want kk-box", b.ReferredBy)
	}
}
