package store

import (
	"errors"
	"testing"
	"time"
)

// TestSetBoxComputer: a box keeps the computer its agent last named, for as long as that agent's
// token is the box's. An agent on an older token changes no row, and a release takes the value with
// the box, so the name's next holder starts with none.
func TestSetBoxComputer(t *testing.T) {
	s, _ := openTest(t)
	computer := func() string {
		t.Helper()
		b, err := s.GetBox(t.Context(), "sev")
		must(t, err)
		return b.ComputerID
	}
	must(t, s.InsertBox(t.Context(), Box{Name: "sev", TokenHash: "t1", CreatedAt: time.Now()}))
	if got := computer(); got != "" {
		t.Fatalf("a new box has computer %q", got)
	}
	for _, id := range []string{"c1", "c2", "", "c1"} {
		must(t, s.SetBoxComputer(t.Context(), "sev", "t1", id))
		if got := computer(); got != id {
			t.Fatalf("computer %q, want %q", got, id)
		}
	}
	must(t, s.SetBoxComputer(t.Context(), "sev", "t0", "c3"))
	if got := computer(); got != "c1" {
		t.Fatalf("an older token's agent set the computer to %q", got)
	}
	must(t, s.ReleaseBox(t.Context(), "sev"))
	if _, err := s.GetBox(t.Context(), "sev"); !errors.Is(err, ErrNoRows) {
		t.Fatalf("the released box: %v", err)
	}
	must(t, s.InsertBox(t.Context(), Box{Name: "sev", TokenHash: "t2", CreatedAt: time.Now()}))
	if got := computer(); got != "" {
		t.Fatalf("the name's next holder has computer %q", got)
	}
}
