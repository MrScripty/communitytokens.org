package gateway

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// change sends a new version of an entry and returns it as its maker sees it.
func (e entryEnv) change(key, name string, edit map[string]any) entryJSON {
	e.t.Helper()
	var out entryJSON
	e.as(key, entryTestAddr, "PUT", entriesPath+"/"+name, entryBody(e.t, edit)).want(e.t, http.StatusOK).decode(e.t, &out)
	return out
}

func wantText(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s prints\n%s\nwant\n%s", what, got, want)
	}
}

// TestAdminShowcaseQueue: the queue gives the steward each version that waits, the oldest first,
// with the address in full, the maker's claim of community computers and the key to decline.
func TestAdminShowcaseQueue(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	wantText(t, "an empty queue", e.mustAdmin("showcase-queue"), "no entry waits\n")
	e.wantAdminError("showcase-queue takes no argument", "showcase-queue", "all")

	ada, bob := e.maker("ada"), e.maker("bob")
	address := "https://moss.example.org/" + strings.Repeat("a", 270)
	first := e.send(ada, map[string]any{"address": address})
	sent := e.clock.Now().UTC().Format("2006-01-02 15:04") + " UTC"
	e.clock.Advance(time.Hour)
	second := e.send(bob, map[string]any{"kind": "app", "title": "Rain Clock", "by": "Bob", "address": "https://rain.example.org/", "made": "",
		"pool": false, "paid": false})
	later := e.clock.Now().UTC().Format("2006-01-02 15:04") + " UTC"
	wantText(t, "the queue", e.mustAdmin("showcase-queue"), `2 entries wait, the oldest first

`+first.Revision+`  a new game
  title    Moss Garden
  line     Grow moss on a wet stone.
  address  `+address+`
  by       Ada
  made     One evening.

           Two mornings.
  name     moss-garden
  costs    money
  strip    claimed: the maker says that it calls community computers
  picture  PNG
  sent     `+sent+`, by key ada (key_ada)

`+second.Revision+`  a new app
  title    Rain Clock
  line     Grow moss on a wet stone.
  address  https://rain.example.org/
  by       Bob
  name     rain-clock
  costs    nothing
  strip    not claimed
  picture  PNG
  sent     `+later+`, by key bob (key_bob)
`)
	if out := e.mustAdmin("showcase-queue"); strings.Contains(out, entryTestAddr) {
		t.Errorf("the queue prints the maker's network address:\n%s", out)
	}

	// A change to a live entry says so, and what it does to the address and the strip.
	e.mustAdmin("showcase-decline", second.Revision, "It does not load.")
	e.mustAdmin("showcase-approve", first.Revision, "--pool")
	e.change(ada, "moss-garden", map[string]any{"address": address, "line": "More moss."})
	if out := e.mustAdmin("showcase-queue"); !strings.HasPrefix(out, "1 entry waits\n\n") || !strings.Contains(out, "  a change to a live game\n") ||
		!strings.Contains(out, "\n  strip    given, and it stays with this address\n") || strings.Contains(out, "\n  check ") {
		t.Errorf("a change at the same address:\n%s", out)
	}
	e.change(ada, "moss-garden", map[string]any{"address": "https://new.example.org/"})
	if out := e.mustAdmin("showcase-queue"); !strings.Contains(out, "\n  address  https://new.example.org/\n") ||
		!strings.Contains(out, "\n  check    the address is new: the live version is at "+address+"\n") ||
		!strings.Contains(out, "\n  check    the live version has the strip, and approval drops it unless you give\n           it again with --pool\n") {
		t.Errorf("a change of address:\n%s", out)
	}
}

// TestAdminShowcaseQueueIsSafeToPrint: whatever a row holds, the queue sends the terminal no control,
// direction or invisible character, and a maker's lines cannot pass for the queue's own. A title or
// a maker's name in two alphabets is marked, with its letters spelled out.
func TestAdminShowcaseQueueIsSafeToPrint(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	e.maker("ada")
	row := store.ShowcaseEntry{Revision: "rev_odd", Name: "odd", KeyID: "key_ada", Kind: "game", Title: "M\u043ess\x1b[2J \u202eGarden", Line: "one\nrev_fake  a new game",
		Address: "https://moss.example.org/\x1b]0;x\x07", By: "\u0410da\u200b", Made: "a\nrev_fake  a new game\r\x1b[1A", Cover: []byte("picture"), CoverType: "image/jpeg",
		SentAt: e.clock.Now()}
	if err := e.st.SendShowcaseEntry(t.Context(), row, store.DefaultEntryLimits); err != nil {
		t.Fatal(err)
	}
	out := e.mustAdmin("showcase-queue")
	if strings.ContainsAny(out, "\x1b\x07\r\u202e\u200b") {
		t.Errorf("the queue prints characters that steer a terminal: %q", out)
	}
	for _, want := range []string{
		"\n  title    M\u043ess[2J Garden\n",
		"\n  check    the title mixes alphabets: \"M\\u043ess[2J Garden\"\n",
		"\n  line     one rev_fake a new game\n",
		"\n  address  https://moss.example.org/\\x1b]0;x\\a\n",
		"\n  check    the maker's name mixes alphabets: \"\\u0410da\"\n",
		"\n  made     a\n           rev_fake a new game\n",
		"\n  picture  JPEG\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the queue lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count("\n"+out, "\nrev_"); n != 1 {
		t.Errorf("%d lines start with a revision, want 1:\n%s", n, out)
	}
}

// TestAdminShowcaseQueueWraps: each line but the address fits a terminal 80 columns wide, so the
// terminal starts no line with a maker's words.
func TestAdminShowcaseQueueWraps(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	const fake = "rev_aaaaaaaaaaaaaaaa  a new game"
	word := strings.Repeat("-", 67)
	sent := e.send(e.maker("ada"), map[string]any{"made": "x" + word + " " + fake + "\n\n" + strings.Repeat("moss and stone ", 20) + "\n" + strings.Repeat("\u754c", 90),
		"title": strings.Repeat("\u0436", 59) + "a", "name": "moss", "line": strings.Repeat("W", 140)})
	out := e.mustAdmin("showcase-queue")
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		width := 0
		for _, r := range line {
			width++
			if r >= 0x1100 {
				width++
			}
		}
		if width > 80 {
			t.Errorf("a line of %d columns: %s", width, line)
		}
		if strings.HasPrefix(line, "rev_") && !strings.HasPrefix(line, sent.Revision) {
			t.Errorf("a maker's words stand at the left edge: %s", line)
		}
	}
	for _, want := range []string{
		"\n  made     x" + word + "\n           rev_aaaaaaaaaaaaaaaa a new game\n\n           moss and stone moss", // broken at a space
		"\n  line     " + strings.Repeat("W", 69) + "\n           " + strings.Repeat("W", 69) + "\n           WW\n",
		"\n           " + strings.Repeat("\u754c", 34) + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the queue lacks %q:\n%s", want, out)
		}
	}
	if joined := strings.ReplaceAll(out, "\n           ", ""); !strings.Contains(joined, strings.Repeat(`\u0436`, 59)+`a"`) {
		t.Errorf("the spelled-out title is cut:\n%s", out)
	}
}

// TestAdminShowcaseQueueMarksStrangeLetters: a title in one alphabet, with letters that the checks
// cannot read, comes with its letters spelled out.
func TestAdminShowcaseQueueMarksStrangeLetters(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	e.send(e.maker("ada"), map[string]any{"title": "M\ua74fss", "name": "moss", "by": "\u13df\u13be\u13b7"})
	out := e.mustAdmin("showcase-queue")
	for _, want := range []string{
		"\n  check    the title has letters that the checks do not know: \"M\\ua74fss\"\n",
		"\n  check    the maker's name has letters that the checks do not know:",
		`"\u13df\u13be\u13b7"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the queue lacks %q:\n%s", want, out)
		}
	}
}

// TestAdminShowcaseDisabledKey: the queue marks an entry whose key is disabled, and the answers to a
// decision say that its maker cannot read the reason.
func TestAdminShowcaseDisabledKey(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada := e.maker("ada")
	one, two, three := e.send(ada, map[string]any{"title": "Game One"}), e.send(ada, map[string]any{"title": "Game Two"}), e.send(ada, map[string]any{"title": "Game Three"})
	if out := e.mustAdmin("showcase-queue"); strings.Contains(out, "disabled") {
		t.Errorf("the queue calls a working key disabled:\n%s", out)
	}
	e.mustAdmin("disable-key", "ada")
	if out := e.mustAdmin("showcase-queue"); strings.Count(out, "by key ada (key_ada), which is disabled\n") != 3 {
		t.Errorf("the queue lacks the mark of a disabled key:\n%s", out)
	}
	wantText(t, "a decline", e.mustAdmin("showcase-decline", one.Revision, "Junk."),
		"declined game-one ("+one.Revision+"); its key is disabled, so its maker cannot read the reason\n")
	wantText(t, "a key's entries declined", e.mustAdmin("showcase-decline-key", "ada", "Junk."),
		"declined game-three ("+three.Revision+")\ndeclined game-two ("+two.Revision+")\n"+
			"2 versions from key ada declined; the key is disabled, so their maker cannot read the reason\n")
}

// TestAdminShowcasePicture: the picture goes to standard output byte for byte, and stays off a
// terminal.
func TestAdminShowcasePicture(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	sent := e.send(e.maker("ada"), nil)
	picture := coverPNG(t, coverQuarters(96, 128)) // the one in entryBody, which newEntryEnv keeps as it was sent
	if got := e.mustAdmin("showcase-picture", sent.Revision); got != string(picture) {
		t.Errorf("the picture has %d bytes, want the %d sent", len(got), len(picture))
	}
	screen, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0) // a character device, as a terminal is
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = screen.Close() })
	if err := runAdmin(t.Context(), e.st, []string{"showcase-picture", sent.Revision}, screen, e.hub.now); err == nil ||
		!strings.Contains(err.Error(), "showcase-picture "+sent.Revision+" > cover.png") {
		t.Errorf("a picture to a terminal: %v, want a refusal that shows the redirect", err)
	}
	e.wantAdminError("no version rev_none", "showcase-picture", "rev_none")
	e.wantAdminError("showcase-picture needs one argument", "showcase-picture")
	e.mustAdmin("showcase-decline", sent.Revision, "It does not load.")
	e.wantAdminError(sent.Revision+" was declined, and its picture is gone", "showcase-picture", sent.Revision)
}

// TestAdminShowcaseApprove: an approval puts the version the steward names on the shelf, and gives
// the strip with --pool alone.
func TestAdminShowcaseApprove(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada := e.maker("ada")
	old := e.send(ada, nil)
	now := e.change(ada, "moss-garden", map[string]any{"title": "Moss Garden Two"})

	// Review focus 3: a version sent while the steward looked at the one before.
	e.wantAdminError(old.Revision+" was replaced: "+now.Revision+" waits, so look at that one first", "showcase-approve", old.Revision, "--pool")
	wantEntries(t, "the shelf after a refused approval", e.live(), "")

	wantText(t, "an approval without the strip", e.mustAdmin("showcase-approve", now.Revision), "moss-garden is live as "+now.Revision+", without the strip\n"+
		"the maker says that it calls community computers: once you have seen it do so, run showcase-approve "+now.Revision+" --pool\n")
	wantText(t, "the strip given later", e.mustAdmin("showcase-approve", "--pool", now.Revision), "moss-garden is live as "+now.Revision+", with the strip\n")
	if es := e.live(); len(es) != 1 || es[0].Title != "Moss Garden Two" || !es[0].Pool {
		t.Errorf("the shelf: %+v, want the second version with the strip", es)
	}
	e.wantAdminError(old.Revision+" was replaced, and no version of moss-garden waits", "showcase-approve", old.Revision)

	moved := e.change(ada, "moss-garden", map[string]any{"address": "https://new.example.org/", "pool": false})
	wantText(t, "a new address", e.mustAdmin("showcase-approve", moved.Revision), "moss-garden is live as "+moved.Revision+", without the strip\n"+
		"the address is new, so the strip is gone: once you have seen it call community computers there, run showcase-approve "+moved.Revision+" --pool\n")

	e.wantAdminError("no version moss-garden", "showcase-approve", "moss-garden")
	for _, args := range [][]string{{}, {"--pool"}, {moved.Revision, "--pol"}, {moved.Revision, "--pool", "--pool"}, {moved.Revision, old.Revision}, {""}} {
		e.wantAdminError("showcase-approve takes REVISION, and --pool", append([]string{"showcase-approve"}, args...)...)
	}
}

// TestAdminShowcaseReasons: a maker who is asked to change an entry, or declined, reads the reason.
func TestAdminShowcaseReasons(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada := e.maker("ada")
	sent := e.send(ada, nil)
	for _, cmd := range []string{"showcase-ask", "showcase-decline"} {
		e.wantAdminError(cmd+" needs REVISION and a \"REASON\"", cmd, sent.Revision)
		e.wantAdminError(cmd+" needs REVISION and a \"REASON\"", cmd, sent.Revision, " \x1b ")
		e.wantAdminError("a reason is at most 500 characters, and this one has 501", cmd, sent.Revision, strings.Repeat("é", 501))
		e.wantAdminError("no version rev_none", cmd, "rev_none", "why")
	}
	wantText(t, "an ask", e.mustAdmin("showcase-ask", sent.Revision, "The sound\tstarts by itself.\x1b"),
		"asked for a change to moss-garden ("+sent.Revision+"); its maker reads: The sound starts by itself.\n")
	if es := e.mine(ada); len(es) != 1 || es[0].State != store.EntryAsk || es[0].Reason != "The sound starts by itself." {
		t.Errorf("the maker sees %+v, want the ask with its reason", es)
	}
}

// TestAdminShowcaseDecline: a declined version goes, and a live one is named with the command that
// takes it down.
func TestAdminShowcaseDecline(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada := e.maker("ada")
	sent := e.send(ada, nil)
	wantText(t, "a decline", e.mustAdmin("showcase-decline", sent.Revision, "It", "does", "not", "load."),
		"declined moss-garden ("+sent.Revision+"); its maker reads: It does not load.\n")
	if es := e.mine(ada); len(es) != 1 || es[0].State != store.EntryDeclined || es[0].Reason != "It does not load." {
		t.Errorf("the maker sees %+v, want the decline with its reason", es)
	}
	again := e.send(ada, nil)
	e.mustAdmin("showcase-approve", again.Revision)
	e.wantAdminError(again.Revision+" is live: showcase-remove moss-garden takes it down", "showcase-decline", again.Revision, "why")
	next := e.change(ada, "moss-garden", nil)
	e.wantAdminError(again.Revision+" is live: "+next.Revision+" waits, so look at that one first", "showcase-ask", again.Revision, "why")
}

// TestAdminShowcaseDeclineKey: one command declines what a key has waiting, those asked to change
// included, leaves other makers' entries and names the live ones.
func TestAdminShowcaseDeclineKey(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada, bob := e.maker("ada"), e.maker("bob")
	live, asked, waits := e.send(ada, map[string]any{"title": "Game One"}), e.send(ada, map[string]any{"title": "Game Two"}), e.send(ada, map[string]any{"title": "Game Three"})
	e.mustAdmin("showcase-approve", live.Revision)
	e.mustAdmin("showcase-ask", asked.Revision, "Louder.")
	other := e.send(bob, map[string]any{"title": "Rain Clock"})

	e.wantAdminError("no key with id or label carol", "showcase-decline-key", "carol", "why")
	e.wantAdminError("showcase-decline-key needs LABEL and a \"REASON\"", "showcase-decline-key", "ada")
	wantText(t, "a key's entries declined", e.mustAdmin("showcase-decline-key", "ada", "Three copies of one game."),
		"declined game-three ("+waits.Revision+")\ndeclined game-two ("+asked.Revision+")\n"+
			"2 versions from key ada declined; their maker reads: Three copies of one game.\n"+
			"game-one is still live: showcase-remove game-one takes it down\n")
	for _, m := range e.mine(ada) {
		if want := map[bool]string{true: store.EntryLive, false: store.EntryDeclined}[m.Revision == live.Revision]; m.State != want {
			t.Errorf("%s is %s, want %s", m.Name, m.State, want)
		}
	}
	if es := e.mine(bob); len(es) != 1 || es[0].Revision != other.Revision || es[0].State != store.EntryWaiting {
		t.Errorf("another maker's entry: %+v, want it waiting", es)
	}
	wantText(t, "a key with no entry waiting", e.mustAdmin("showcase-decline-key", "key_ada", "why"),
		"no version from key ada waits\ngame-one is still live: showcase-remove game-one takes it down\n")

	if err := e.st.InsertKey(t.Context(), store.Key{ID: "key_twin", Hash: hashSecret("ctk_twin"), Label: "bob", CreatedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	e.wantAdminError("more than one key has the label bob: give the key's id, which showcase-queue shows", "showcase-decline-key", "bob", "why")
}

// TestAdminShowcaseRemove: a removal takes the entry off at the next request, with the version that
// waits.
func TestAdminShowcaseRemove(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	ada := e.maker("ada")
	sent := e.send(ada, nil)
	e.mustAdmin("showcase-approve", sent.Revision)
	e.change(ada, "moss-garden", nil)
	wantText(t, "a removal", e.mustAdmin("showcase-remove", "moss-garden"), "moss-garden is off the showcase; its name stays with its maker's key\n")
	wantEntries(t, "the shelf after a removal", e.live(), "")
	wantText(t, "the queue after a removal", e.mustAdmin("showcase-queue"), "no entry waits\n")
	e.wantAdminError("no entry moss-garden is live or waits", "showcase-remove", "moss-garden")
	e.wantAdminError("showcase-remove needs one argument", "showcase-remove")
	if _, err := e.st.LiveShowcaseEntry(t.Context(), "moss-garden"); !errors.Is(err, store.ErrNoRows) {
		t.Errorf("the live version after a removal: %v, want ErrNoRows", err)
	}
}

// TestAdminShowcaseUsage: the usage lists each command of the queue.
func TestAdminShowcaseUsage(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"showcase-queue ", "showcase-picture REVISION", "showcase-approve REVISION [--pool]", `showcase-ask REVISION "REASON"`,
		`showcase-decline REVISION "REASON"`, `showcase-decline-key LABEL "REASON"`, "showcase-remove NAME"} {
		if !strings.Contains(AdminUsage, "\n  "+line) {
			t.Errorf("the usage lacks %q", line)
		}
	}
}
