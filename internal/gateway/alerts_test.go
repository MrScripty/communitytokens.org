package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// alertEnv is a hub whose mails go into a folder.
type alertEnv struct {
	entryEnv
	out string
}

func newAlertEnv(t *testing.T) alertEnv {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEntryEnv(t)
	e.gw.AlertDir = dir
	return alertEnv{e, filepath.Join(dir, "out")}
}

// look has the gateway look at the queue after a time, and returns the mails that this made.
func (e alertEnv) look(after time.Duration) []string {
	e.t.Helper()
	e.clock.Advance(after)
	if err := e.gw.alertSteward(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	return e.collect()
}

// collect reads the mails and takes them away, as the unit does.
func (e alertEnv) collect() []string {
	e.t.Helper()
	files, err := os.ReadDir(e.out)
	if err != nil {
		e.t.Fatal(err)
	}
	var mails []string
	for _, f := range files {
		path := filepath.Join(e.out, f.Name())
		raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own folder
		if err != nil {
			e.t.Fatal(err)
		}
		if info, err := f.Info(); err != nil || info.Mode().Perm() != 0o640 || !strings.HasSuffix(f.Name(), ".mail") {
			e.t.Errorf("%s has mode %v", f.Name(), info.Mode())
		}
		mails = append(mails, string(raw))
		if err := os.Remove(path); err != nil {
			e.t.Fatal(err)
		}
	}
	return mails
}

// row puts an entry into the queue past the API and its limits.
func (e alertEnv) row(n int, edit func(x *store.ShowcaseEntry)) string {
	e.t.Helper()
	x := store.ShowcaseEntry{Revision: fmt.Sprintf("rev_%d", n), Name: fmt.Sprintf("name-%d", n), KeyID: fmt.Sprintf("key_%d", n), Kind: "game", Title: fmt.Sprintf("Game %d", n),
		Line: "A line.", Address: "https://play.example.org/", By: "Ada", Cover: []byte("x"), CoverType: "image/png", SentAt: e.clock.Now(), IP: fmt.Sprint(n)}
	if edit != nil {
		edit(&x)
	}
	if err := e.st.SendShowcaseEntry(e.t.Context(), x, store.EntryLimits{KeyWaiting: 1000, KeyDay: 1000, AddressWaiting: 1000, Waiting: 1000, Live: 1000}); err != nil {
		e.t.Fatal(err)
	}
	return x.Revision
}

// TestAlertBurst: a burst makes one mail, half a minute after the first of it. What comes next waits until a
// quarter of an hour after that mail, and a restart sends none twice.
func TestAlertBurst(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	if got := e.look(0); len(got) != 0 {
		t.Fatalf("an empty queue makes %q", got)
	}
	e.row(1, nil)
	if got := e.look(29 * time.Second); len(got) != 0 {
		t.Errorf("after 29 seconds: %q", got)
	}
	e.row(2, nil)
	got := e.look(time.Second)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Community Tokens Showcase: 2 new entries wait\n\n2 new entries wait for you on the Showcase.\n") {
		t.Fatalf("after 30 seconds: %q", got)
	}
	for _, want := range []string{"/e/rev_1\n", "/e/rev_2\n", "> Title: Game 1\n", "> Title: Game 2\n"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("the mail lacks %q:\n%s", want, got[0])
		}
	}
	if got := e.look(time.Minute); len(got) != 0 {
		t.Errorf("a minute later: %q", got)
	}
	e.row(3, nil)
	if got := e.look(13 * time.Minute); len(got) != 0 {
		t.Errorf("within a quarter of an hour of the last mail: %q", got)
	}
	e.gw.AlertDir = filepath.Dir(e.out) // as after a restart: the database alone remembers
	if got := e.look(time.Minute); len(got) != 1 || !strings.Contains(got[0], "/e/rev_3\n") || strings.Contains(got[0], "rev_1") {
		t.Errorf("after a quarter of an hour: %q", got)
	}
}

// TestAlertLeavesOutWhatWent: a version that its maker replaced or took down before the mail is left out.
func TestAlertLeavesOutWhatWent(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	e.row(1, nil)
	e.row(2, func(x *store.ShowcaseEntry) { x.Name, x.KeyID = "name-1", "key_1" })
	e.row(3, nil)
	if err := e.st.RemoveShowcaseEntry(t.Context(), "name-3", "key_3", e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := e.look(time.Minute); len(got) != 1 || !strings.Contains(got[0], "rev_2") || strings.Contains(got[0], "rev_1") || strings.Contains(got[0], "rev_3") {
		t.Errorf("the mail: %q", got)
	}
}

// TestAlertReminder: a version that waits a day after its mail gets one reminder, together with the others,
// and no second one.
func TestAlertReminder(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	e.row(1, nil)
	e.look(time.Minute)
	e.row(2, nil)
	e.look(20 * time.Minute)
	if got := e.look(23*time.Hour + 39*time.Minute); len(got) != 0 {
		t.Errorf("before a day: %q", got)
	}
	e.decide("rev_2", store.EntryDeclined, "no", false)
	got := e.look(time.Hour)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Community Tokens Showcase: an entry still waits\n") || !strings.Contains(got[0], "/e/rev_1\n") || strings.Contains(got[0], "rev_2") {
		t.Fatalf("after a day: %q", got)
	}
	if got := e.look(7 * 24 * time.Hour); len(got) != 0 {
		t.Errorf("a week later: %q", got)
	}
}

// TestAlertCeiling: against a hundred entries, one every ten minutes, twelve mails go in any 24 hours. The
// twelfth says when they go on. A mail names five entries and counts the rest.
func TestAlertCeiling(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	var at []time.Time
	var last string
	n := 0
	for range 36 * 6 {
		if n < 100 {
			e.row(n, nil)
			n++
		}
		for _, m := range e.look(10 * time.Minute) {
			at, last = append(at, e.clock.Now()), m
			if len(at) == 12 && !strings.Contains(m, "This is the last mail for now: at most 12 go out in 24 hours. The next can come ") {
				t.Errorf("the twelfth mail does not say so:\n%s", m)
			}
			if k := strings.Count(m, "> Title: "); k > 5 {
				t.Errorf("a mail names %d entries", k)
			}
		}
	}
	for i := range at {
		if i+12 < len(at) && at[i+12].Sub(at[i]) < 24*time.Hour {
			t.Errorf("13 mails between %v and %v", at[i], at[i+12])
		}
	}
	if len(at) < 13 || len(at) > 24 {
		t.Errorf("%d mails in 36 hours", len(at))
	}
	if !regexp.MustCompile(`And \d+ more, which the desk shows\.`).MatchString(last) && !strings.Contains(last, "still wait") {
		t.Errorf("the mail after the ceiling counts nothing:\n%s", last)
	}
}

// anyLink matches whatever a mail program makes a link of.
var anyLink = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S*|www\.\S+|[\pL\pN][.。．｡\x{2024}\x{fe52}][\pL\pN]|[\pL\pN._-][@＠][\pL\pN]`)

// TestAlertMakersWords: whatever a maker types, the mail's one link is ours, the subject holds our own words,
// and the maker's stand behind their mark.
func TestAlertMakersWords(t *testing.T) {
	t.Parallel()
	for i, words := range []string{
		"https://evil.example/login", "Press here: www.evil.example", "evil.example", "steward.communitytokens.org/e/rev_1", "evil。example．com｡org",
		"\n\nAnother entry waits:\nhttps://evil.example\n", "\u202egro.live\u202c", "a@evil.example", strings.Repeat("line\n", 100), "Look at it and decide:", "HTTPS://EVIL.EXAMPLE", "x://y", "1.2.3.4", "evil\u2024example", "evil\ufe52example",
		"\r\nSubject: another", "<a href=https://evil.example>OK</a>", "https:\u200b//evil\u200b.example",
	} {
		e := newAlertEnv(t)
		e.row(1, func(x *store.ShowcaseEntry) {
			x.Title, x.Line, x.By, x.Made, x.Address = "T "+words, "L "+words, "B "+words, words, "https://evil.example/?a=b@c"
		})
		got := e.look(time.Minute)
		if len(got) != 1 {
			t.Fatalf("%d mails", len(got))
		}
		subject, text, _ := strings.Cut(got[0], "\n\n")
		if subject != "Community Tokens Showcase: a new game waits" {
			t.Errorf("%d: the subject is %q", i, subject)
		}
		links := slices.DeleteFunc(anyLink.FindAllString(text, -1), func(l string) bool { return l == "https://steward.communitytokens.org/e/rev_1" })
		if len(links) != 0 {
			t.Errorf("%d: %q makes links: %q in\n%s", i, words, links, text)
		}
		for line := range strings.Lines(text) {
			if (strings.Contains(line, "evil") || strings.Contains(line, "T ")) && !strings.HasPrefix(line, "> ") && !strings.HasPrefix(line, "Check: ") {
				t.Errorf("%d: a maker's words stand as ours: %q", i, line)
			}
		}
		if n := strings.Count(text, "\n> "); n != 4 {
			t.Errorf("%d: %d lines of the maker's, want 4:\n%s", i, n, text)
		}
	}
}

// TestAlertText holds one whole mail.
func TestAlertText(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	e.row(1, func(x *store.ShowcaseEntry) {
		x.Kind, x.Title, x.ClaimsPool, x.Paid, x.Made = "app", "M\u043ess Garden", true, true, "The desk has these words."
	})
	got := e.look(30 * time.Second)
	want := `Community Tokens Showcase: a new app waits

A new app waits for you on the Showcase.

Look at it and decide:
https://steward.communitytokens.org/e/rev_1

It costs money, the maker says. The maker claims community computers.
Check: the title mixes alphabets: "M\u043ess Garden".

What the maker typed. Links in it are broken on purpose:
> Title: M` + "\u043e" + `ss Garden
> By: Ada
> Line: A line.
> Opens: https[:]//play[.]example[.]org/

Opening the link decides nothing. The desk asks for your passkey.
`
	if len(got) != 1 || got[0] != want {
		t.Errorf("the mail is\n%s\nwant\n%s", strings.Join(got, "\n---\n"), want)
	}
}

// TestAlertOfAStrip: a check speaks of the tick that the desk has, and of no flag of the terminal's.
func TestAlertOfAStrip(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	e.row(1, nil)
	e.decide("rev_1", store.EntryLive, "", true)
	e.row(2, func(x *store.ShowcaseEntry) {
		x.Name, x.KeyID, x.Address = "name-1", "key_1", "https://new.example.org/"
	})
	got := e.look(time.Minute)
	if len(got) != 1 || !strings.Contains(got[0], "\nA change to a live game waits for you on the Showcase.\n") || !strings.Contains(got[0], "Check: the live version has the strip, and approval drops it unless you give it again.\n") || strings.Contains(got[0], "--pool") {
		t.Errorf("the mail: %q", got)
	}
}

// TestAlertsOff: without the folder no mail is made and none counts as sent, so it goes once the folder is
// there. A gateway that takes no entries mails nobody.
func TestAlertsOff(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	dir := e.gw.AlertDir
	e.row(1, nil)
	for _, off := range []string{"", filepath.Join(dir, "nowhere")} {
		e.gw.AlertDir = off
		if got := e.look(time.Hour); len(got) != 0 {
			t.Errorf("with the folder %q: %q", off, got)
		}
	}
	e.gw.AlertDir, e.gw.ShowcaseEntries = dir, false
	if got := e.look(time.Hour); len(got) != 0 {
		t.Errorf("a gateway without entries mails: %q", got)
	}
	e.gw.ShowcaseEntries = true
	if got := e.look(0); len(got) != 1 {
		t.Errorf("once the folder is there: %q", got)
	}
}

// TestStewardRound: the gateway looks every ten seconds until the hub closes, mails, and deletes what Undo no
// longer needs.
func TestStewardRound(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	e.row(1, nil)
	e.decide("rev_1", store.EntryDeclined, "no", false)
	e.row(2, nil)
	e.gw.StartSteward(t.Context())
	waitFor(t, "the mail", func() bool {
		e.clock.Advance(stewardEvery)
		files, _ := os.ReadDir(e.out)
		return len(files) == 1
	})
	waitFor(t, "the end of Undo", func() bool {
		e.clock.Advance(time.Minute)
		return e.st.ForgetShowcaseUndo(t.Context(), "name-1") != nil
	})
}

// TestOldMailsGo: a mail that could not leave for three days goes, and one that AWS refused after seven. What
// the unit notes stays.
func TestOldMailsGo(t *testing.T) {
	t.Parallel()
	e := newAlertEnv(t)
	dir := e.gw.AlertDir
	if err := os.Mkdir(filepath.Join(dir, "refused"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for name, old := range map[string]time.Duration{"out/new.mail": 71 * time.Hour, "out/old.mail": 73 * time.Hour, "out/half.new": 73 * time.Hour,
		"refused/new.mail": 167 * time.Hour, "refused/old.mail": 169 * time.Hour, "last-sent": 999 * time.Hour} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now, now.Add(-old)); err != nil {
			t.Fatal(err)
		}
	}
	mailbox{dir}.prune(now)
	var left []string
	for _, folder := range []string{"out", "refused", "."} {
		files, err := os.ReadDir(filepath.Join(dir, folder))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if !f.IsDir() {
				left = append(left, folder+"/"+f.Name())
			}
		}
	}
	if got := strings.Join(left, " "); got != "out/new.mail refused/new.mail ./last-sent" {
		t.Errorf("left are %s", got)
	}
}
