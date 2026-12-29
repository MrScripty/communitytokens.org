package store

import (
	"errors"
	"testing"
	"time"
)

// TestDeskCodes: a code registers one passkey within its time, however many wrong ones came before it.
func TestDeskCodes(t *testing.T) {
	s, _ := openTest(t)
	add := func(hash string) {
		t.Helper()
		must(t, s.AddDeskCode(t.Context(), hash, "Sev's phone", deskNow.Add(10*time.Minute)))
	}
	add("good")
	if label, err := s.DeskCode(t.Context(), "good", deskNow); err != nil || label != "Sev's phone" {
		t.Errorf("the code: %q, %v", label, err)
	}
	if _, err := s.DeskCode(t.Context(), "good", deskNow.Add(10*time.Minute)); !errors.Is(err, ErrNoRows) {
		t.Errorf("after its time: %v, want ErrNoRows", err)
	}
	for range 9 {
		if _, err := s.DeskCode(t.Context(), "bad", deskNow); !errors.Is(err, ErrNoRows) {
			t.Errorf("a wrong code: %v, want ErrNoRows", err)
		}
	}
	if _, err := s.DeskCode(t.Context(), "good", deskNow); err != nil {
		t.Errorf("after nine wrong codes: %v", err)
	}

	add("ends meanwhile") // between the first and the last step of a registration
	if _, err := s.AddDeskPasskey(t.Context(), "ends meanwhile", DeskPasskey{CredentialID: []byte{3}, Credential: "{}", CreatedAt: deskNow}, deskNow.Add(10*time.Minute)); !errors.Is(err, ErrNoRows) {
		t.Errorf("a code that ended before the last step: %v, want ErrNoRows", err)
	}

	add("one")
	id, err := s.AddDeskPasskey(t.Context(), "one", DeskPasskey{CredentialID: []byte{1}, Credential: "{}", CreatedAt: deskNow}, deskNow)
	must(t, err)
	if _, err := s.AddDeskPasskey(t.Context(), "one", DeskPasskey{CredentialID: []byte{2}, Credential: "{}", CreatedAt: deskNow}, deskNow); !errors.Is(err, ErrNoRows) {
		t.Errorf("a code used twice: %v, want ErrNoRows", err)
	}
	keys, err := s.DeskPasskeys(t.Context())
	must(t, err)
	if len(keys) != 1 || keys[0].ID != id || keys[0].Label != "Sev's phone" || !keys[0].UsedAt.IsZero() {
		t.Errorf("the passkeys: %+v", keys)
	}
}

// TestDeskSessions: a session lasts as long as its time and its passkey do.
func TestDeskSessions(t *testing.T) {
	s, _ := openTest(t)
	var ids []int64
	used := `{"used":true}`
	for i := range 2 {
		must(t, s.AddDeskCode(t.Context(), "code", "a phone", deskNow.Add(time.Minute)))
		id, err := s.AddDeskPasskey(t.Context(), "code", DeskPasskey{CredentialID: []byte{byte(i)}, Credential: "{}", CreatedAt: deskNow}, deskNow)
		must(t, err)
		ids = append(ids, id)
		must(t, s.OpenDesk(t.Context(), DeskPasskey{ID: id, Credential: used}, "hash"+string(rune('a'+i)), deskNow, deskNow.Add(time.Hour)))
	}
	open := func(hash string, at time.Duration) int64 {
		t.Helper()
		id, _, err := s.DeskSession(t.Context(), hash, deskNow.Add(at))
		if err != nil && !errors.Is(err, ErrNoRows) {
			t.Fatal(err)
		}
		return id
	}
	if open("hasha", 0) != ids[0] || open("hashb", 59*time.Minute) != ids[1] || open("hasha", time.Hour) != 0 || open("hashc", 0) != 0 {
		t.Error("the sessions are wrong")
	}
	// Use keeps it open for longer. One that is over, or that there never was, stays closed.
	must(t, s.KeepDeskSession(t.Context(), "hashb", deskNow, deskNow.Add(3*time.Hour)))
	must(t, s.KeepDeskSession(t.Context(), "hasha", deskNow.Add(time.Hour), deskNow.Add(3*time.Hour)))
	must(t, s.KeepDeskSession(t.Context(), "hashc", deskNow, deskNow.Add(3*time.Hour)))
	if open("hashb", 2*time.Hour) != ids[1] || open("hasha", 2*time.Hour) != 0 || open("hashc", 0) != 0 {
		t.Error("keeping a session open went wrong")
	}
	if _, until, err := s.DeskSession(t.Context(), "hashb", deskNow); err != nil || !until.Equal(deskNow.Add(3*time.Hour)) {
		t.Errorf("the session lasts until %v, %v", until, err)
	}
	keys, err := s.DeskPasskeys(t.Context())
	must(t, err)
	if keys[0].Credential != used || !keys[0].UsedAt.Equal(deskNow) {
		t.Errorf("the passkey after its use: %+v", keys[0])
	}
	must(t, s.RemoveDeskPasskey(t.Context(), ids[0]))
	if open("hasha", 0) != 0 || open("hashb", 0) != ids[1] {
		t.Error("a removed passkey keeps its session, or takes another's along")
	}
	if err := s.RemoveDeskPasskey(t.Context(), ids[0]); !errors.Is(err, ErrNoRows) {
		t.Errorf("removed twice: %v, want ErrNoRows", err)
	}
	if err := s.OpenDesk(t.Context(), DeskPasskey{ID: ids[0], Credential: "{}"}, "late", deskNow, deskNow.Add(time.Hour)); !errors.Is(err, ErrNoRows) {
		t.Errorf("a session for a passkey that was removed meanwhile: %v, want ErrNoRows", err)
	}
	must(t, s.CloseDesk(t.Context(), "hashb"))
	if open("hashb", 0) != 0 {
		t.Error("signing out left the session")
	}
	must(t, s.OpenDesk(t.Context(), DeskPasskey{ID: ids[1], Credential: "{}"}, "again", deskNow, deskNow.Add(time.Hour)))
	if n, err := s.CloseDeskSessions(t.Context()); err != nil || n != 1 || open("again", 0) != 0 {
		t.Errorf("closing all: %d, %v", n, err)
	}
}
