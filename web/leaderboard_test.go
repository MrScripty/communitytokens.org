package web

import (
	"os"
	"strings"
	"testing"
)

// TestArcade: the leaderboard stands in the frame, its taskbar brings back each of the three windows it names, and
// the licence of the artwork covers its pictures.
func TestArcade(t *testing.T) {
	if !framed("leaderboard.html") {
		t.Fatal("the leaderboard does not stand in the frame")
	}
	page := squash(read(t, "leaderboard.html"))
	for _, want := range []string{`href="#hall-window" data-window="hall-window"`, `href="#contrib-window" data-window="contrib-window"`,
		`href="#players"`, `href="#join-window" data-window="join-window"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the taskbar lacks %s", want)
		}
	}
	b, err := os.ReadFile("../LICENSE-ARTWORK")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "web/img/arcade/") {
		t.Error("LICENSE-ARTWORK leaves out web/img/arcade/")
	}
}
