package passkey

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// The answers of a phone are tested in test/browser, with Chrome's virtual authenticator. These tests hold
// what the door does by itself.

func testDoor(t *testing.T) (*Door, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	d, err := New("steward.example.org", "https://steward.example.org", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return d, &now
}

// TestCeremonies: a challenge works once and for five minutes, an address has ten open, and all have a
// thousand, of which the oldest leaves.
func TestCeremonies(t *testing.T) {
	d, now := testDoor(t)
	begin := func(address string) string {
		t.Helper()
		_, id, err := d.BeginOpen(address)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	is := func(what, id string, want bool) {
		t.Helper()
		if _, ok := d.take(id); ok != want {
			t.Errorf("%s: %v, want %v", what, ok, want)
		}
	}
	id := begin("a")
	is("the first use", id, true)
	is("the second use", id, false)
	is("an id that nobody has", "x", false)
	late := begin("a")
	*now = now.Add(Life)
	is("after five minutes", late, false)

	first, other := begin("a"), begin("b")
	for range maxOpenAddress - 1 {
		begin("a")
	}
	second := begin("a")
	is("the oldest of an address with too many", first, false)
	is("the newest of it", second, true)
	is("another address", other, true)

	oldest := begin("c")
	for i := range maxOpen {
		begin(fmt.Sprint("crowd ", i))
	}
	is("the oldest of all", oldest, false)
	if len(d.open) > maxOpen || len(d.order) > 2*maxOpen {
		t.Errorf("%d are open and %d in the list", len(d.open), len(d.order))
	}
}

// TestOddAnswers: whatever comes as an answer is refused, and the challenge is used up.
func TestOddAnswers(t *testing.T) {
	d, _ := testDoor(t)
	for _, answer := range []string{"", "{}", `{"id":"AA","rawId":"AA","type":"public-key","response":{}}`, "\x00"} {
		_, id, err := d.BeginOpen("a")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := d.FinishOpen(id, []byte(answer), nil); !errors.Is(err, ErrRefused) {
			t.Errorf("%q opens: %v", answer, err)
		}
		if _, _, err := d.FinishOpen(id, []byte(answer), nil); !errors.Is(err, ErrCeremony) {
			t.Errorf("%q a second time: %v, want ErrCeremony", answer, err)
		}
		_, id, err = d.BeginRegister("a", "note", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := d.FinishRegister(id, []byte(answer), nil); !errors.Is(err, ErrRefused) {
			t.Errorf("%q registers: %v", answer, err)
		}
	}
}
