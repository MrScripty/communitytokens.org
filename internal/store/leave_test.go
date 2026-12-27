package store

import (
	"errors"
	"testing"
	"time"
)

// TestLeaveBoxChecksAndReleasesInOneStep: LeaveBox releases a box only while it still has the owner
// key and the token the caller proved. A re-enrollment, a rotated owner key, a disabled key or a
// disabled box between the proof and the delete leaves the box as it is.
func TestLeaveBoxChecksAndReleasesInOneStep(t *testing.T) {
	at := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		between func(t *testing.T, s *Store)
		leaves  bool
	}{
		{"unchanged", func(*testing.T, *Store) {}, true},
		{"enrolled again, token uncollected", func(t *testing.T, s *Store) {
			_, err := s.db.ExecContext(t.Context(), `UPDATE boxes SET token_hash='' WHERE name='sev'`)
			must(t, err)
		}, false},
		{"enrolled again", func(t *testing.T, s *Store) {
			_, err := s.db.ExecContext(t.Context(), `UPDATE boxes SET token_hash='t2' WHERE name='sev'`)
			must(t, err)
		}, false},
		{"released, and the name taken by another", func(t *testing.T, s *Store) {
			must(t, s.ReleaseBox(t.Context(), "sev"))
			must(t, s.InsertKey(t.Context(), Key{ID: "k2", Hash: "h2", OwnerBox: "sev", CreatedAt: at}))
			must(t, s.InsertBox(t.Context(), Box{Name: "sev", OwnerKeyID: "k2", TokenHash: "t2", CreatedAt: at}))
		}, false},
		{"owner key rotated", func(t *testing.T, s *Store) {
			_, err := s.RotateOwnerKey(t.Context(), "sev", Key{ID: "k2", Hash: "h2", CreatedAt: at})
			must(t, err)
		}, false},
		{"owner key disabled", func(t *testing.T, s *Store) {
			_, err := s.DisableKey(t.Context(), "k1")
			must(t, err)
		}, false},
		{"box disabled", func(t *testing.T, s *Store) { must(t, s.DisableBox(t.Context(), "sev")) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTest(t)
			must(t, s.InsertKey(t.Context(), Key{ID: "k1", Hash: "h1", OwnerBox: "sev", CreatedAt: at}))
			must(t, s.InsertBox(t.Context(), Box{Name: "sev", OwnerKeyID: "k1", TokenHash: "t1", CreatedAt: at}))
			must(t, s.InsertBox(t.Context(), Box{Name: "studio", CreatedAt: at}))
			tc.between(t, s)
			before, berr := s.GetBox(t.Context(), "sev")
			err := s.LeaveBox(t.Context(), "sev", "k1", "t1")
			after, aerr := s.GetBox(t.Context(), "sev")
			if tc.leaves {
				if err != nil || !errors.Is(aerr, ErrNoRows) {
					t.Fatalf("LeaveBox: %v, then the box %+v %v", err, after, aerr)
				}
			} else if !errors.Is(err, ErrNoRows) || berr != nil || aerr != nil || after != before {
				t.Fatalf("LeaveBox: %v, want ErrNoRows and the box as it was\n%+v %v\n%+v %v", err, before, berr, after, aerr)
			}
			if err := s.LeaveBox(t.Context(), "studio", "", ""); !errors.Is(err, ErrNoRows) {
				t.Errorf("a box with no key and no token left on empty proof: %v", err)
			}
		})
	}
}

// TestBoxLeft: a box has left once no box has its name and an enrollment of that name issued the
// token. While someone holds the name, an old token of it proves no leave.
func TestBoxLeft(t *testing.T) {
	at := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	s, _ := openTest(t)
	must(t, s.InsertEnrollment(t.Context(), Enrollment{Code: "c1", Box: "sev", State: "confirmed", ExpiresAt: at, BoxTokenHash: "t1"}))
	must(t, s.InsertEnrollment(t.Context(), Enrollment{Code: "c2", Box: "apr", State: "waiting", ExpiresAt: at}))
	want := func(name, token string, left bool) {
		t.Helper()
		if got, err := s.BoxLeft(t.Context(), name, token); err != nil || got != left {
			t.Errorf("BoxLeft(%q, %q) = %v %v, want %v", name, token, got, err, left)
		}
	}
	want("sev", "t1", true)
	want("sev", "t2", false)
	want("apr", "t1", false)
	want("apr", "", false) // its token was never issued
	must(t, s.InsertBox(t.Context(), Box{Name: "sev", TokenHash: "t2", CreatedAt: at}))
	want("sev", "t1", false)
}
