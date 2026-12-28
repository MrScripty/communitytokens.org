package gateway

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

// goodEntry is an entry that passes every check; a case changes one field.
func goodEntry() entryInput {
	return entryInput{Kind: "game", Title: "Moss Garden", Line: "Grow moss on a wet stone.", Address: "https://moss.example.org/play",
		By: "Ada and Bo", Domain: "ct.example.net"}
}

func TestCleanEntry(t *testing.T) {
	t.Parallel()
	in := goodEntry()
	in.Title, in.Line, in.By = "  Moss \t Garden\u202e ", "Grow <b>moss</b>\non a wet stone.\x00", "\u200bAda & Bo\u2066"
	in.Made = "\r\nFirst  line.\r\nSecond\u2028third\u202e.\n\n\n\nLast.\n"
	in.Paid, in.Pool = true, true
	got, err := cleanEntry(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ field, got, want string }{
		{"kind", got.Kind, "game"},
		{"name", got.Name, "moss-garden"},
		{"title", got.Title, "Moss Garden"},
		{"line", got.Line, "Grow <b>moss</b> on a wet stone."},
		{"address", got.Address, "https://moss.example.org/play"},
		{"by", got.By, "Ada & Bo"},
		{"made", got.Made, "First line.\nSecond\nthird.\n\nLast."},
		{"state", got.State, ""},
		{"revision", got.Revision, ""},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.field, c.got, c.want)
		}
	}
	if !got.Paid || !got.ClaimsPool {
		t.Errorf("paid %v, claims pool %v, want both as the maker ticked them", got.Paid, got.ClaimsPool)
	}
	if got.Pool {
		t.Error("the maker's word alone gave the strip")
	}
}

func TestCleanEntryWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		edit func(*entryInput)
		want string // part of the refusal, or "" when the entry passes
	}{
		{"an app", func(in *entryInput) { in.Kind = "app" }, ""},
		{"no kind", func(in *entryInput) { in.Kind = "" }, "kind"},
		{"another kind", func(in *entryInput) { in.Kind = "Game" }, "kind"},
		{"no title", func(in *entryInput) { in.Title = " \n" }, "title"},
		{"a title of direction marks", func(in *entryInput) { in.Title = "\u202e\u200b" }, "title"},
		{"a title of blank letters", func(in *entryInput) { in.Title = "\u3164\u2800\u115f" }, "title"},
		{"a title of loose marks", func(in *entryInput) { in.Title, in.Name = "\u0301\ufe0f", "loose" }, "title"},
		{"a title of one letter", func(in *entryInput) { in.Title, in.Name = "Q", "letter-q" }, ""},
		{"a title of 60", func(in *entryInput) { in.Title = strings.Repeat("\u0416", 60); in.Name = "sixty" }, ""},
		{"a title of 61", func(in *entryInput) { in.Title = strings.Repeat("\u0416", 61); in.Name = "sixty" }, "title"},
		{"a title whose 61st is a space", func(in *entryInput) { in.Title = strings.Repeat("a", 60) + " b" }, "title"},
		{"no line", func(in *entryInput) { in.Line = "" }, "line"},
		{"a line of 140", func(in *entryInput) { in.Line = strings.Repeat("\u754c", 140) }, ""},
		{"a line of 141", func(in *entryInput) { in.Line = strings.Repeat("\u754c", 141) }, "line"},
		{"no maker", func(in *entryInput) { in.By = "" }, "by"},
		{"a maker of 60", func(in *entryInput) { in.By = strings.Repeat("a", 60) }, ""},
		{"a maker of 61", func(in *entryInput) { in.By = strings.Repeat("a", 61) }, "by"},
		{"made of 2,000", func(in *entryInput) { in.Made = strings.Repeat("ab\nc", 500) }, ""},
		{"made of 2,001", func(in *entryInput) { in.Made = strings.Repeat("ab\nc", 500) + "d" }, "made"},
	} {
		in := goodEntry()
		c.edit(&in)
		_, err := cleanEntry(in)
		checkRefusal(t, c.name, err, c.want)
	}
}

// checkRefusal reports an entry that passed or failed against want, and a refusal that starts with
// another word than the field it is about.
func checkRefusal(t *testing.T, name string, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Errorf("%s: refused: %v", name, err)
	case want != "" && err == nil:
		t.Errorf("%s: passed, want a refusal about %q", name, want)
	case want != "" && !strings.HasPrefix(err.Error(), want+" "):
		t.Errorf("%s: %q, want a refusal that starts with %q", name, err, want)
	}
}

func TestCleanEntryAddress(t *testing.T) {
	t.Parallel()
	long := "https://example.org/" + strings.Repeat("a", 280)
	for _, c := range []struct{ raw, want string }{
		{"https://example.org", "https://example.org"},
		{" https://example.org/ ", "https://example.org/"},
		{"HTTPS://Moss.Example.ORG/Play?a=1&b=%20", "https://moss.example.org/Play?a=1&b=%20"},
		{"https://example.org/a#level-2", "https://example.org/a#level-2"},
		{"https://xn--bcher-kva.example/", "https://xn--bcher-kva.example/"},
		{"https://mycommunitytokens.org/", "https://mycommunitytokens.org/"},
		{long, long},

		{"", ""},
		{long + "a", ""},
		{"https://example.org/" + strings.Repeat("{", 270), ""}, // 300 is counted as stored, with its escapes
		{"http://example.org/", ""},
		{"javascript:alert(1)", ""},
		{"data:text/html,hi", ""},
		{"//example.org/", ""},
		{"example.org", ""},
		{"https:example.org", ""},
		{"https:/example.org", ""},
		{"https:///example.org", ""},
		{"https://user:pass@example.org/", ""},
		{"https://user@example.org/", ""},
		{"https://@example.org/", ""},
		{"https://example.org:443/", ""},
		{"https://example.org:8443/", ""},
		{"https://example.org:/", ""},
		{"https://127.0.0.1/", ""},
		{"https://2130706433/", ""},
		{"https://0x7f.1/", ""},
		{"https://[2001:db8::1]/", ""},
		{"https://localhost/", ""},
		{"https://nas.local/", ""},
		{"https://example.org./", ""},
		{"https://b\u00fccher.example/", ""},
		{"https://example.org/\u202egnp", ""},
		{"https://example.org/a b", ""},
		{"https://example.org/a\nb", ""},
		{"https://example.org\\.example.net/", ""},
		{"https://example.org/\\example.net", ""},
		{"https://example.org/\"onclick=", ""},
		{"https://example.org/%zz", ""},
		{"https://communitytokens.org/", ""},
		{"https://CommunityTokens.org/x", ""},
		{"https://moss.communitytokens.org/", ""},
		{"https://a.app.communitytokens.org/", ""},
		{"https://ct.example.net/showcase", ""}, // the gateway's own domain
		{"https://box.ct.example.net/showcase", ""},
	} {
		in := goodEntry()
		in.Address = c.raw
		got, err := cleanEntry(in)
		if c.want == "" {
			checkRefusal(t, c.raw, err, "address")
			continue
		}
		if err != nil || got.Address != c.want {
			t.Errorf("address %q = %q, %v, want %q", c.raw, got.Address, err, c.want)
		}
	}
}

// A refused address says what is wrong with it.
func TestCleanEntryAddressReasons(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"https://moss.example.org/100%": "address has a % that is no part of a code like %20",
		"http://moss.example.org/":      "address must be a full web address that starts with https://",
		"https://":                      "address must be a full web address that starts with https://",
	} {
		if _, err := cleanEntryAddress(raw, ""); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("address %q: %v, want %q", raw, err, want)
		}
	}
}

func TestCleanEntryName(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ title, name, want string }{
		{"Moss Garden", "", "moss-garden"},
		{"Bear's Den: 2nd Night!", "", "bears-den-2nd-night"},
		{"Bear\u2019s Den", "", "bears-den"},
		{"Caf\u00e9 \u00c5ngstr\u00f6m \u00c6on", "", "cafe-angstrom-aeon"},
		{"Cafe\u0301 Noir", "", "cafe-noir"},
		{"\u0418\u0433\u0440\u0430 2048", "", "2048"},
		{"The Long and Winding Garden of the Mossy Stones", "", "the-long-and-winding-garden-of-the-mossy"},
		{strings.Repeat("a", 60), "", strings.Repeat("a", 40)},
		{"Moss Garden", "my-moss", "my-moss"},
		{"\u0421\u0430\u0434", "sad", "sad"},
		{"New", "new-moss", "new-moss"},
		{"abc", "", "abc"},

		{"\u0421\u0430\u0434", "", ""}, // no Latin letter to make a name from
		{"Go", "", ""},
		{"Moss", "Moss", ""},
		{"Moss", "-moss", ""},
		{"Moss", "moss-", ""},
		{"Moss", "mo", ""},
		{"Moss", "moss/../x", ""},
		{"Moss", "moss\n", ""},
		{"Moss", strings.Repeat("a", 41), ""},
		{"Entries", "", ""},
		{"Moss", "entries", ""},
		{"Moss", "mine", ""},
		{"Moss", "new", ""},
		{"Moss", "add", ""},
		{"Moss", "vancouver-pixels", ""},
		{"Moss", "box-fighters", ""},
		{"Moss", "bear-bunny-lizard", ""},
		{"Moss", "battlehorn", ""},
		{"Moss", "solnechnogorsk-pixels", ""},
		{"Moss", "project-picket", ""},
		{"Moss", "wisdom-orb", ""},
		{"Moss", "b0x-fighters", ""},
		{"Moss", "community-tokens", ""},
	} {
		in := goodEntry()
		in.Title, in.Name = c.title, c.name
		got, err := cleanEntry(in)
		if c.want == "" {
			checkRefusal(t, c.title+" as "+c.name, err, "name")
			continue
		}
		if err != nil || got.Name != c.want {
			t.Errorf("title %q, name %q: got %q, %v, want %q", c.title, c.name, got.Name, err, c.want)
		}
	}
}

// A title of one of our own games is refused under any name.
func TestCleanEntryOwnTitles(t *testing.T) {
	t.Parallel()
	for _, title := range []string{"Vancouver Pixels", "BOX FIGHTERS", "Bear, Bunny & Lizard", "Battle Horn", "Solnechnogorsk Pixels",
		"Project Picket", "Wisdom Orb", "B\u043ex Fighters", "V\u1ea1ncouver Pixels", "\u028bancouver Pixels", "B\u1ecdx Fighters",
		"Bear, Bunny and Lizard", "Bear Bunny AND Lizard", "Bear-Bunny-\u1ea1nd-Lizard"} {
		in := goodEntry()
		in.Title, in.Name = title, "moss"
		_, err := cleanEntry(in)
		checkRefusal(t, title, err, "title")
	}
}

func TestCleanEntryClaims(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"Community Tokens",
		"the community  tokens team",
		"COMMUNITYTOKENS.org",
		"C-o-m-m-u-n-i-t-y Tokens",
		"Economy of Wisdom",
		"Economy of Wisdom Foundation",
		"\u0421\u043emmunity \u0422okens", // Cyrillic
		"C\u03bfmmunity T\u03bfkens",      // Greek
		"Community T0kens",                // a digit
		"Communlty Tokens",                // a small L
		"C\u00f6mmunity Tok\u00e9ns",      // accents
		"Co\u0308mmunity Toke\u0301ns",    // accents as marks of their own
		"\uff23\uff4f\uff4d\uff4d\uff55\uff4e\uff49\uff54\uff59 Tokens",                                     // wide letters
		"\U0001d402\U0001d428\U0001d426\U0001d426\U0001d42e\U0001d427\U0001d422\U0001d42d\U0001d432 Tokens", // bold mathematical letters
		"\u24b8ommunity \u24c9okens", // letters in circles
		"Econorny of VVisdom",        // pairs that read as one letter
		"Community\u200bTokens",      // a mark that draws nothing
		"Community\u200cTokens",      // a joiner

		// Latin letters with a dot, a hook or another mark
		"C\u1ecdmmunity T\u1ecdkens", "Commun\u1ecbty Tokens", "Comm\u1ee5nity Tokens", "Community Tok\u1eb9ns", "Co\u1e43munity Tokens",
		"Economy of W\u1ecbsdom", "Comm\u028bnity Tokens", "C\u0254mmunity Tokens", "Community Tok\u025bns", "\u0187ommunity \u01acokens",
		"\u1d9c\u1d52\u1d50\u1d50\u1d58\u207f\u2071\u1d57\u02b8 \u1d40\u1d52\u1d4f\u1d49\u207f\u02e2", // raised letters
		"\u1d9c\u2092\u2098\u2098\u1d64\u2099\u1d62\u209cy T\u2070kens",                               // lowered letters and a raised zero
	} {
		in := goodEntry()
		in.Title, in.Name = s, "moss"
		_, err := cleanEntry(in)
		checkRefusal(t, "title "+s, err, "title")
		in = goodEntry()
		in.By = s
		_, err = cleanEntry(in)
		checkRefusal(t, "by "+s, err, "by")
	}
	in := goodEntry()
	in.Title, in.By = "Tokens of Moss", "A community of wise friends"
	in.Line = "Runs on Community Tokens."
	if _, err := cleanEntry(in); err != nil {
		t.Errorf("an entry that only speaks of us in its line: %v", err)
	}
}

func TestMixedAlphabets(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"":                                     false,
		"Moss Garden 2, caf\u00e9!":            false,
		"\u0421\u0430\u0434 2":                 false,
		"M\u043ess":                            true,
		"Moss \u0421\u0430\u0434":              true,
		"Moss \u03a9":                          true,
		"\u6771\u4eac\u3078\u30b2\u30fc\u30e0": false, // Japanese writes with three sets
		"\ud55c\uae00\u6f22":                   false, // Korean with Chinese characters
		"Moss \u6771\u4eac":                    true,
		"Moss \U0001f33f\u0301":                false, // a picture and a mark belong to every alphabet
	} {
		if got := mixedAlphabets(s); got != want {
			t.Errorf("mixedAlphabets(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestStrangeLetters: a letter that looksOf folds to no Latin one, from outside the alphabets that
// nobody takes for Latin, is one for the steward to look at.
func TestStrangeLetters(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"Moss Garden 2, caf\u00e9 & \U0001f33f":             false,
		"C\u1ecdmmunity":                                    false, // folded, so the checks saw through it
		"\u0421\u0430\u0434 \u0436\u0438\u0437\u043d\u0438": false, // Russian
		"\u6771\u4eac\u3078\u30b2\u30fc\u30e0":              false, // Japanese
		"\ud55c\uae00":                                      false, // Korean
		"\u0628\u0627\u0632\u06cc":                          false, // Persian
		"\u0916\u0947\u0932":                                false, // Hindi
		"\u13df\u13be\u13b7\u13b7":                          true,  // Cherokee, whose letters read as Latin capitals
		"\ua4da\ua4f3\ua4df\ua4df":                          true,  // Lisu, too
		"M\ua74fss":                                         true,  // a Latin letter that the tables lack
	} {
		if got := strangeLetters(s); got != want {
			t.Errorf("strangeLetters(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestCleanEntryLine: a joiner stays where writing needs it, inside a picture or between two letters
// of a script that uses it, and a letter keeps a few marks.
func TestCleanEntryLine(t *testing.T) {
	t.Parallel()
	const family, flag = "\U0001f468\u200d\U0001f469\u200d\U0001f467", "\U0001f3f3\ufe0f\u200d\U0001f308"
	const runner = "\U0001f3c3\U0001f3fd\u200d\u2640\ufe0f" // with a skin tone
	const persian = "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"
	const sinhala = "\u0dc1\u0dca\u200d\u0dbb\u0dd3"
	for _, c := range []struct{ typed, want string }{
		{"One " + family + " " + flag + " " + runner, "One " + family + " " + flag + " " + runner},
		{persian, persian},
		{sinhala, sinhala},
		{"\u200d" + family + "\u200d", family},
		{"\U0001f468 \u200d \U0001f469", "\U0001f468 \U0001f469"},
		{"\U0001f468\u200d\u200d\U0001f469", "\U0001f468\u200d\U0001f469"},
		{"\U0001f468\u200c\U0001f469", "\U0001f468\U0001f469"},
		{"\u200c" + persian + "\u200c", persian},
		{"Mo\u200css\u200d Garden", "Moss Garden"},
		{"e" + strings.Repeat("\u0301", 59), "e" + strings.Repeat("\u0301", 4)},
		{"e" + strings.Repeat("\u0301\u200b", 9) + "f\u0301", "e" + strings.Repeat("\u0301", 4) + "f\u0301"},
		{"\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd", "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd"}, // Hebrew with its points
	} {
		got := cleanEntryLine(c.typed)
		if got != c.want {
			t.Errorf("cleanEntryLine(%+q) = %+q, want %+q", c.typed, got, c.want)
		}
		if again := cleanEntryLine(got); again != got {
			t.Errorf("cleaned twice: %+q, want %+q", again, got)
		}
	}
}

// FuzzCleanEntry: whatever a maker sends, an entry that passes keeps the limits and holds no
// character that steers a terminal or turns a line around, and cleaning it again changes nothing.
//
//	go test ./internal/gateway/ -run '^$' -fuzz FuzzCleanEntry -fuzztime 20s
func FuzzCleanEntry(f *testing.F) {
	f.Add("Moss Garden", "Grow moss.", "https://moss.example.org/play", "Ada", "How\n\nit was made", "")
	f.Add("\u202eMoss\u3164", "a\u2028b", "https://example.org/?q=%20#x", "\u0410\u0434\u0430", "\r\n\ta\x1b[31m", "moss")
	f.Add("Caf\u00e9", "\ufe0f", "https://user@example.org:1/", "\U0001d402", "\n\n\n", "a--b")
	f.Fuzz(func(t *testing.T, title, line, address, by, made, name string) {
		in := entryInput{Kind: "app", Title: title, Line: line, Address: address, By: by, Made: made, Name: name}
		e, err := cleanEntry(in)
		if err != nil {
			if e.Title != "" || e.Address != "" {
				t.Fatalf("a refused entry came back filled: %+v", e)
			}
			return
		}
		checkCleanEntry(t, e)
		again, err := cleanEntry(entryInput{Kind: e.Kind, Title: e.Title, Line: e.Line, Address: e.Address, By: e.By, Made: e.Made, Name: e.Name})
		if err != nil || again.Title != e.Title || again.Line != e.Line || again.Address != e.Address || again.By != e.By || again.Made != e.Made ||
			again.Name != e.Name {
			t.Fatalf("cleaned twice: %+v, %v, want %+v", again, err, e)
		}
	})
}

func checkCleanEntry(t *testing.T, e store.ShowcaseEntry) {
	t.Helper()
	for _, c := range []struct {
		field, s string
		low, top int
	}{{"title", e.Title, 1, 60}, {"line", e.Line, 1, 140}, {"by", e.By, 1, 60}, {"made", e.Made, 0, 2000}, {"address", e.Address, 11, 300}, {"name", e.Name, 3, 40}} {
		if n := utf8.RuneCountInString(c.s); n < c.low || n > c.top {
			t.Errorf("%s %q has %d characters, want %d to %d", c.field, c.s, n, c.low, c.top)
		}
		for _, r := range c.s {
			joiner := r == 0x200c || r == 0x200d // TestCleanEntryLine says where one may stand
			if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) && !joiner && (r != '\n' || c.field != "made") {
				t.Errorf("%s %q holds %U", c.field, c.s, r)
			}
		}
		if strings.Contains(c.s, "\u200c\u200d") || strings.Contains(c.s, "\u200d\u200c") || strings.HasSuffix(c.s, "\u200d") || strings.HasPrefix(c.s, "\u200d") {
			t.Errorf("%s %+q holds a joiner that joins nothing", c.field, c.s)
		}
	}
	if !strings.HasPrefix(e.Address, "https://") {
		t.Errorf("address %q", e.Address)
	}
}

// TestOwnEntriesAreReserved: a maker takes neither the name nor the title of a box that the page
// shows as the project's own, so a box added to web/entries.json is reserved with it.
func TestOwnEntriesAreReserved(t *testing.T) {
	t.Parallel()
	entries := web.Entries()
	if len(entries) == 0 {
		t.Fatal("the showcase has no entries")
	}
	for _, e := range entries {
		if !ownEntry(e.Name) || !ownEntry(e.Title) {
			t.Errorf("%s (%q) is free to take", e.Name, e.Title)
		}
	}
}
