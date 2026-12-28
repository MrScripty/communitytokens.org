package gateway

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// heroNow is the moment most of these tests ask at: 28 December 2026, 11:57 a.m. in Vancouver.
var heroNow = time.Date(2026, 12, 28, 18, 57, 0, 0, time.UTC)

func (e *gwEnv) heroes() heroesView {
	e.t.Helper()
	var v heroesView
	e.do("GET", "/api/heroes", nil).want(e.t, 200).decode(e.t, &v)
	return v
}

// wantDayHero asks for the hero as a page does; "" is a day with none.
func (e *gwEnv) wantDayHero(when, want string) {
	e.t.Helper()
	v, got := e.heroes(), ""
	if v.Hero != nil {
		got = v.Hero.Name
	}
	if got != want {
		e.t.Fatalf("%s: the hero of %s is %q, want %q", when, v.Day, got, want)
	}
}

// heroBox makes a box that may be hero: joined at joined, last seen at the clock's now, with one
// call for somebody else that it answered after the time after.
func (e *gwEnv) heroBox(name, display, place string, h proto.Hardware, joined time.Time, after time.Duration) {
	e.t.Helper()
	must := func(err error) {
		e.t.Helper()
		if err != nil {
			e.t.Fatal(err)
		}
	}
	card, err := json.Marshal(proto.Card{Hostname: name + "-host", Hardware: h})
	must(err)
	must(e.st.InsertBox(e.t.Context(), store.Box{Name: name, DisplayName: display, Location: place, OwnerKeyID: "owner-" + name,
		CardJSON: string(card), CreatedAt: joined}))
	id, err := e.st.OpenConnection(e.t.Context(), name, joined)
	must(err)
	must(e.st.CloseConnection(e.t.Context(), id, e.hub.now()))
	e.ledgerRow("first-"+name, name, "k-consumer", joined, int(after.Milliseconds()), 200, false)
}

// ownerKey makes the key that owns box, for a page that the box's owner publishes.
func (e *gwEnv) ownerKey(box string) {
	e.t.Helper()
	k := store.Key{ID: "owner-" + box, Label: box, Hash: "h-owner-" + box, OwnerBox: box, CreatedAt: heroNow}
	if err := e.st.InsertKey(e.t.Context(), k); err != nil {
		e.t.Fatal(err)
	}
}

func (e *gwEnv) made(id, box, kind, unit string, qty float64, at time.Time) {
	e.t.Helper()
	u := store.Usage{ID: id, TS: at, Box: box, KeyID: "k-consumer", Status: 200, MediaKind: kind, MediaUnit: unit, MediaQty: &qty}
	if err := e.st.InsertUsage(e.t.Context(), u); err != nil {
		e.t.Fatal(err)
	}
}

var (
	aMac = proto.Hardware{Chip: "Apple M5", MemoryGB: 32, GPU: "Apple M5", GPUCores: 10, OS: "macOS 26.1"}
	aPC  = proto.Hardware{Chip: "AMD Ryzen 9 5950X", MemoryGB: 64, GPU: "NVIDIA GeForce RTX 3090 (24 GB)", OS: "Ubuntu 24.04",
		GPUVendor: "nvidia", GPUCount: 1, GPUVRAMGB: 24}
	aStation = proto.Hardware{Chip: "AMD EPYC 7302", MemoryGB: 128, GPU: "2 × Tesla V100-PCIE-16GB (16 GB)", OS: "Ubuntu 24.04"}
)

// TestHeroesAnswer holds the shape of GET /api/heroes: the day and its end in Vancouver, the day's hero
// with its words as the owner typed them, and every enrolled computer in the order they joined with its
// kind and its line. A test box, a disabled box and one the steward took off are in neither, and the
// hardware stays out of the answer.
func TestHeroesAnswer(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(heroNow), quietHub)
	joined := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	e.heroBox("krugpalace", "Krug <Palace>", "Vancouver", aPC, joined, 4*time.Minute)
	for i := range 3 {
		e.made(fmt.Sprint("video-", i), "krugpalace", "video", "video", 1, joined.Add(time.Hour))
	}
	e.heroBox("xenonite", "MBP", "Tau Ceti", aMac, time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC), 70*time.Second) // 27 December in Vancouver
	e.heroBox("warden", "warden", "yonder", aStation, joined.Add(-time.Hour), 46*time.Hour)
	e.heroBox("test-box", "Test", "", aPC, joined.Add(-24*time.Hour), time.Minute)
	e.heroBox("gone", "Gone", "", aPC, joined.Add(-24*time.Hour), time.Minute)
	e.mustAdmin("disable-box", "gone")
	e.mustAdmin("feature-off", "warden")
	for _, a := range []store.Award{{Box: "krugpalace", Badge: "compute-provider", AwardedAt: joined.Add(4 * time.Minute), Source: store.SourceRule},
		{Box: "xenonite", Badge: "compute-provider", AwardedAt: time.Date(2026, 12, 28, 5, 1, 10, 0, time.UTC), Source: store.SourceRule}} {
		if _, err := e.st.Award(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}

	const want = `{"day":"2026-12-28","next_at":"2026-12-29T07:00:00Z",` +
		`"hero":{"name":"krugpalace","kind":"pc","line":"Made every video the network has made: 3.","about":"media",` +
		`"display_name":"Krug \u003cPalace\u003e","location":"Vancouver","joined":"2026-12-13"},` +
		`"boxes":[{"name":"krugpalace","kind":"pc","line":"Made every video the network has made: 3.","about":"media"},` +
		`{"name":"xenonite","kind":"mac","line":"Here since 27 December. Its first call came 70 seconds later.","about":"joined"}]}`
	r := e.do("GET", "/api/heroes", nil).want(t, 200)
	if got := strings.TrimSpace(string(r.body)); got != want {
		t.Errorf("GET /api/heroes answers\n%s\nwant\n%s", got, want)
	}
	if got := r.hdr.Get("Content-Type"); got != "application/json" {
		t.Errorf("content type %q", got)
	}
	if m := regexp.MustCompile(`(?i)3090|5950|ryzen|nvidia|geforce|M5|tesla|\d+ ?GB|-host`).FindString(string(r.body)); m != "" {
		t.Errorf("the answer names the hardware: %q", m)
	}
}

// TestHeroesEmpty: a network with no computer answers with an empty list and a day without a hero.
func TestHeroesEmpty(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(heroNow), quietHub)
	const want = `{"day":"2026-12-28","next_at":"2026-12-29T07:00:00Z","hero":null,"boxes":[]}`
	if got := strings.TrimSpace(string(e.do("GET", "/api/heroes", nil).want(t, 200).body)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestHeroNobodyReady: with nobody in the queue every computer still has its window and the day has no
// hero, until one is ready.
func TestHeroNobodyReady(t *testing.T) {
	t.Parallel()
	fc := clockAt(heroNow)
	e := newGatewayEnv(t, fc, quietHub)
	e.seedBox("sev", "Sev", heroNow.Add(-time.Hour))
	if v := e.heroes(); v.Hero != nil || len(v.Boxes) != 1 || v.Boxes[0].Line != "Here since 28 December." {
		t.Fatalf("before its first call: %+v", v)
	}
	if _, err := e.st.OpenConnection(t.Context(), "sev", heroNow); err != nil {
		t.Fatal(err)
	}
	e.ledgerRow("first", "sev", "k-consumer", heroNow, 900, 200, false)
	fc.Advance(3 * time.Second)
	e.wantDayHero("after its first call", "sev")
}

// TestHeroDayOf: a day begins at midnight in Vancouver, on the days that the clocks move there too.
func TestHeroDayOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ now, day, next string }{
		{"2026-12-29T06:59:59Z", "2026-12-28", "2026-12-29T07:00:00Z"},
		{"2026-12-29T07:00:00Z", "2026-12-29", "2026-12-30T07:00:00Z"},
		{"2027-01-01T06:59:59Z", "2026-12-31", "2027-01-01T07:00:00Z"},
		{"2027-07-01T06:59:59Z", "2027-06-30", "2027-07-01T07:00:00Z"},
		// The clocks went forward on 8 March 2026, a day of 23 hours.
		{"2026-03-08T07:59:59Z", "2026-03-07", "2026-03-08T08:00:00Z"},
		{"2026-03-08T08:00:00Z", "2026-03-08", "2026-03-09T07:00:00Z"},
		{"2026-03-09T07:00:00Z", "2026-03-09", "2026-03-10T07:00:00Z"},
		// They went back on 2 November 2025, a day of 25 hours. In 2026 they stay (tzdata 2026f).
		{"2025-11-02T07:00:00Z", "2025-11-02", "2025-11-03T08:00:00Z"},
		{"2025-11-03T07:59:59Z", "2025-11-02", "2025-11-03T08:00:00Z"},
		{"2026-11-01T07:00:00Z", "2026-11-01", "2026-11-02T07:00:00Z"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		if err != nil {
			t.Fatal(err)
		}
		if day, next := heroDayOf(now); day != tc.day || next.Format(time.RFC3339) != tc.next {
			t.Errorf("at %s: day %s until %s, want %s until %s", tc.now, day, next.Format(time.RFC3339), tc.day, tc.next)
		}
	}
}

// TestHeroChangesAtMidnight: every visitor of a day sees one hero, the first look after midnight in
// Vancouver shows the next, and a gateway that starts again, or a second one on the same database, shows
// the same one.
func TestHeroChangesAtMidnight(t *testing.T) {
	t.Parallel()
	fc := clockAt(heroNow)
	e := newGatewayEnv(t, fc, quietHub)
	e.heroBox("apr", "APR", "Vancouver", aPC, heroNow.Add(-90*time.Hour), time.Minute)
	e.heroBox("sev", "Sev", "Vancouver", aMac, heroNow.Add(-80*time.Hour), time.Minute)
	e.wantDayHero("the first look", "apr")
	midnight := time.Date(2026, 12, 29, 7, 0, 0, 0, time.UTC)
	fc.set(midnight.Add(-time.Second))
	e.wantDayHero("a second before midnight", "apr")

	st2, err := store.Open(t.Context(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	h2 := NewHub(t.Context(), st2, fc.Now)
	t.Cleanup(h2.Close)
	again := NewGateway(h2, NewProxy(h2))
	if name, err := again.dayHero(t.Context(), fc.Now()); err != nil || name != "apr" {
		t.Fatalf("after a restart: %q %v, want apr", name, err)
	}

	fc.set(midnight)
	e.wantDayHero("at midnight", "sev")
	if name, err := again.dayHero(t.Context(), fc.Now()); err != nil || name != "sev" {
		t.Fatalf("a second gateway on the same database: %q %v, want sev", name, err)
	}
}

// TestHeroSweepPicks: the sweep that checks the badges picks the day's hero, so a day that nobody looked
// at has one too.
func TestHeroSweepPicks(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(heroNow), quietHub)
	e.heroBox("apr", "APR", "", aPC, heroNow.Add(-90*time.Hour), time.Minute)
	e.hub.sweepBadges(t.Context())
	if name, err := e.st.DayHero(t.Context(), "2026-12-28"); err != nil || name != "apr" {
		t.Fatalf("after the sweep the day's hero is %q %v, want apr", name, err)
	}
}

// TestHeroStepsDown: a hero that the steward takes off, switches off, disables or releases is gone from
// the next answer, with no wait for a cache, and the next in the queue is there.
func TestHeroStepsDown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		off, on string
		window  bool // it keeps its window
	}{{"feature-off", "feature-on", false}, {"box-off", "box-on", true}, {"disable-box", "", false}, {"release-name", "", false}} {
		t.Run(tc.off, func(t *testing.T) {
			t.Parallel()
			e := newGatewayEnv(t, clockAt(heroNow), quietHub)
			e.heroBox("apr", "APR", "", aPC, heroNow.Add(-90*time.Hour), time.Minute)
			e.heroBox("sev", "Sev", "", aMac, heroNow.Add(-80*time.Hour), time.Minute)
			e.wantDayHero("at first", "apr")
			e.mustAdmin(tc.off, "apr")
			e.wantDayHero("after "+tc.off, "sev")
			if has := slices.ContainsFunc(e.heroes().Boxes, func(b heroEntry) bool { return b.Name == "apr" }); has != tc.window {
				t.Errorf("after %s apr has a window: %v, want %v", tc.off, has, tc.window)
			}
			if tc.on != "" {
				e.mustAdmin(tc.on, "apr")
				e.wantDayHero("after "+tc.on, "apr")
				if v := e.heroes(); len(v.Boxes) != 2 {
					t.Errorf("after %s the windows are %+v", tc.on, v.Boxes)
				}
			}
		})
	}
}

// TestHeroRenamed: a new name or place that the owner types shows at the next request.
func TestHeroRenamed(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(heroNow), quietHub)
	e.heroBox("apr", "APR", "Vancouver", aPC, heroNow.Add(-90*time.Hour), time.Minute)
	e.wantDayHero("at first", "apr")
	e.mustAdmin("profile", "apr", "--name", "April's rig", "--location", "Erid")
	if h := e.heroes().Hero; h == nil || h.Name != "apr" || h.DisplayName != "April's rig" || h.Location != "Erid" {
		t.Errorf("after a new name: %+v", h)
	}
}

// TestHeroOfEachGateway: a gateway of another city has its own computers and its own hero, on the same
// day as Vancouver's.
func TestHeroOfEachGateway(t *testing.T) {
	t.Parallel()
	fc := clockAt(heroNow)
	van, fra := newGatewayEnv(t, fc, quietHub), newGatewayEnv(t, fc, quietHub)
	van.heroBox("apr", "APR", "", aPC, heroNow.Add(-90*time.Hour), time.Minute)
	fra.heroBox("main", "Main", "", aPC, heroNow.Add(-90*time.Hour), time.Minute)
	van.wantDayHero("Vancouver", "apr")
	fra.wantDayHero("Frankfurt", "main")
	if a, b := van.heroes(), fra.heroes(); a.Day != b.Day || !a.NextAt.Equal(b.NextAt) {
		t.Errorf("their days differ: %s until %s, %s until %s", a.Day, a.NextAt, b.Day, b.NextAt)
	}
}

// TestKindOfComputer: a Mac is a Mac, a computer with more than one working GPU is a station, and any
// other is a PC.
func TestKindOfComputer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		hw   proto.Hardware
		want string
	}{
		{"a Mac", aMac, "mac"},
		{"a Mac with two GPUs", proto.Hardware{OS: "Darwin 25", GPU: "AMD Radeon Pro, AMD Radeon Pro", GPUCount: 2}, "mac"},
		{"one GPU", aPC, "pc"},
		{"two of one GPU", aStation, "station"},
		{"two GPUs by name", proto.Hardware{OS: "Windows 11", GPU: "RTX 3090 (24 GB), RTX 3060 (12 GB)"}, "station"},
		{"a GPU and an error of nvidia-smi", proto.Hardware{OS: "Linux",
			GPU: "RTX 3090 (24 GB), NVIDIA-SMI has failed because it could not talk to the driver", GPUCount: 2}, "pc"},
		{"no GPU", proto.Hardware{OS: "Windows 11"}, "pc"},
		{"no card yet", proto.Hardware{}, "pc"},
	} {
		if got := kindOfComputer(tc.hw); got != tc.want {
			t.Errorf("%s is %q, want %q", tc.what, got, tc.want)
		}
	}
}

// TestHeroLine: each computer's line is the first of the list that is true for it.
func TestHeroLine(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	created := heroNow.Add(-12 * day) // 16 December
	award := func(badge string, ago time.Duration) store.Award {
		return store.Award{Badge: badge, AwardedAt: heroNow.Add(-ago)}
	}
	held := func(as ...store.Award) cardAgg { return cardAgg{awards: as} }
	made := func(t store.Totals) cardAgg { return cardAgg{totals: t} }
	first := func(after time.Duration) []store.Award {
		return []store.Award{{Badge: "genesis-member", AwardedAt: created}, {Badge: "compute-provider", AwardedAt: created.Add(after)}}
	}
	story := func(title, role string, ago time.Duration) heroFacts {
		return heroFacts{stories: map[string]heroStory{"sev": {title, role, heroNow.Add(-ago)}}}
	}
	rich := cardAgg{awards: []store.Award{award("uptime-hero", 5*day)},
		totals: store.Totals{Videos: 703, Images: 99, AudioSeconds: 11000, TranscribedSeconds: 10900, Requests: 4528}}
	leftOut := held(award("genesis-member", day), award("compute-provider", day), award("gpu-contributor", day),
		award("cuda-runner", day), award("multi-gpu-operator", day), award("memory-contributor", day))
	leftOut.totals.Requests = 100
	weekOld := held(award("uptime-hero", 7*day+time.Minute))
	weekOld.totals.Requests = 2210
	short := cardAgg{awards: first(22 * time.Minute), totals: store.Totals{AudioSeconds: 59, Requests: 99}}
	for _, tc := range []struct {
		what        string
		agg         cardAgg
		facts       heroFacts
		about, line string
		created     time.Time
	}{
		{what: "every video, ahead of a story", agg: rich, facts: heroFacts{videos: 703, stories: story("Echo", "writes", 4*day).stories},
			about: "media", line: "Made every video the network has made: 703."},
		{what: "a story it read aloud", agg: rich, facts: story("Echo", "reads", 4*day), about: "story", line: "Read “Echo” aloud."},
		{what: "a story it wrote for", agg: rich, facts: story("Echo", "writes", 4*day), about: "story", line: "Wrote for “Echo”."},
		{what: "a story it painted", agg: rich, facts: story("Echo", "paints", 4*day), about: "story", line: "Painted pictures for “Echo”."},
		{what: "another part in a story", agg: rich, facts: story("CivicBrief", "427 tasks", 4*day), about: "story", line: "Helped make “CivicBrief”."},
		{what: "a story older than the box", agg: rich, facts: story("Echo", "reads", 13*day), about: "badge", line: "Earned the Uptime Hero badge on 23 December."},
		{what: "a story from over 30 days ago", agg: rich, facts: story("Echo", "reads", 31*day), created: heroNow.Add(-60 * day),
			about: "badge", line: "Earned the Uptime Hero badge on 23 December."},
		{what: "the best of the week's badges", agg: held(award("network-node", 2*day), award("ai-worker", 3*day), award("friend-bringer", day)),
			about: "badge", line: "Earned the AI Worker badge on 25 December."},
		{what: "a badge the Foundation gave", agg: held(award("community-builder", day)), about: "badge", line: "Received the Community Builder badge on 27 December."},
		{what: "badges that tell of the hardware or the joining", agg: leftOut, about: "calls", line: "Answered 100 calls."},
		{what: "a badge from over a week ago", agg: weekOld, about: "calls", line: "Answered 2,210 calls."},
		{what: "every video", agg: made(store.Totals{Videos: 1703, Images: 5}), facts: heroFacts{videos: 1703}, about: "media", line: "Made every video the network has made: 1,703."},
		{what: "some of the videos", agg: made(store.Totals{Videos: 703}), facts: heroFacts{videos: 704}, about: "media", line: "Made 703 videos."},
		{what: "the network's one video", agg: made(store.Totals{Videos: 1}), facts: heroFacts{videos: 1}, about: "media", line: "Made a video."},
		{what: "pictures", agg: made(store.Totals{Images: 99, Requests: 900}), about: "media", line: "Painted 99 pictures."},
		{what: "one picture", agg: made(store.Totals{Images: 1}), about: "media", line: "Painted a picture."},
		{what: "hours of recordings", agg: made(store.Totals{AudioSeconds: 11000, TranscribedSeconds: 10900}), about: "media", line: "Turned 3 hours of recordings into text."},
		{what: "minutes of recordings", agg: made(store.Totals{AudioSeconds: 119, TranscribedSeconds: 119}), about: "media", line: "Turned 1 minute of recordings into text."},
		{what: "speech", agg: made(store.Totals{AudioSeconds: 640, TranscribedSeconds: 30}), about: "media", line: "Read aloud for 10 minutes."},
		{what: "seconds of sound and 99 calls", agg: short, about: "joined", line: "Here since 16 December. Its first call came 22 minutes later."},
		{what: "a call within a second", agg: held(first(900 * time.Millisecond)...), about: "joined", line: "Here since 16 December. Its first call came 1 second later."},
		{what: "a call within two minutes", agg: held(first(119 * time.Second)...), about: "joined", line: "Here since 16 December. Its first call came 119 seconds later."},
		{what: "a call after more than an hour", agg: held(first(61 * time.Minute)...), about: "joined", line: "Here since 16 December."},
		{what: "no call yet", about: "joined", line: "Here since 16 December."},
		{what: "a joining of another year", created: time.Date(2025, 12, 31, 20, 0, 0, 0, time.UTC), about: "joined", line: "Here since 31 December 2025."},
	} {
		b := store.Box{Name: "sev", CreatedAt: created}
		if !tc.created.IsZero() {
			b.CreatedAt = tc.created
		}
		if about, line := heroLine(b, tc.agg, tc.facts, heroNow); about != tc.about || line != tc.line {
			t.Errorf("%s: %s %q, want %s %q", tc.what, about, line, tc.about, tc.line)
		}
	}
	if len(heroBadgesLeftOut) != 6 {
		t.Errorf("%d badges are left out of the lines, want 6", len(heroBadgesLeftOut))
	}
	for id := range heroBadgesLeftOut {
		if _, ok := badges.Get(id); !ok {
			t.Errorf("the manifest has no badge %q", id)
		}
	}
}

// TestHeroEveryVideo: a box made every video of the network only while no other box made one, within
// seconds of another box's first, and with the videos of a box that has left counted.
func TestHeroEveryVideo(t *testing.T) {
	t.Parallel()
	fc := clockAt(heroNow)
	e := newGatewayEnv(t, fc, quietHub)
	for i, box := range []string{"krugpalace", "sev"} {
		e.seedBox(box, box, heroNow.Add(time.Duration(i-48)*time.Hour))
	}
	line := func(when, want string) {
		t.Helper()
		if v := e.heroes(); len(v.Boxes) == 0 || v.Boxes[0].Line != want {
			t.Errorf("%s: %+v, want krugpalace with %q", when, v.Boxes, want)
		}
	}
	for i := range 3 {
		e.made(fmt.Sprint("video-", i), "krugpalace", "video", "video", 1, heroNow.Add(-time.Hour))
	}
	line("alone", "Made every video the network has made: 3.")
	e.made("other", "sev", "video", "video", 1, heroNow)
	fc.Advance(3 * time.Second)
	line("3 seconds after another's first", "Made 3 videos.")
	e.mustAdmin("release-name", "sev")
	fc.Advance(time.Minute)
	line("once the other has left", "Made 3 videos.")
}

// TestHeroStories: a line reads the newest story whose nodes name the box, as the showcase lists them, and
// a new story shows within a minute.
func TestHeroStories(t *testing.T) {
	t.Parallel()
	fc := clockAt(heroNow)
	e := newGatewayEnv(t, fc, quietHub)
	e.seedBox("sev", "Sev", heroNow.Add(-48*time.Hour))
	e.seedBox("apr", "APR", heroNow.Add(-47*time.Hour))
	e.ownerKey("sev")
	publish := func(id, title, nodes, codeBox string, at time.Time) {
		t.Helper()
		sc := store.Showcase{ID: id, OwnerID: "box:sev", Title: title, NodesJSON: nodes, CodeBox: codeBox, UpdatedAt: at, HTML: "<p>"}
		if err := e.st.UpsertShowcase(t.Context(), sc); err != nil {
			t.Fatal(err)
		}
	}
	lines := func(sev, apr string) {
		t.Helper()
		v := e.heroes()
		if len(v.Boxes) != 2 || v.Boxes[0].Line != sev || v.Boxes[1].Line != apr {
			t.Fatalf("lines %+v, want %q and %q", v.Boxes, sev, apr)
		}
	}
	publish("old", "Old", `[{"box":"apr","role":"reads"}]`, "", heroNow.Add(-50*time.Hour))
	publish("one", "One", `[{"box":"sev","role":"paints"},{"box":"apr","role":"vision"}]`, "", heroNow.Add(-20*time.Hour))
	lines("Painted pictures for “One”.", "Helped make “One”.")
	publish("two", "Two", "", "sev", heroNow.Add(-10*time.Hour)) // a page from before pages named their nodes
	fc.Advance(time.Minute)
	lines("Helped make “Two”.", "Helped make “One”.")
}

// TestHeroStoryPublisher: a line tells of a story only while whoever published it may still publish. So the
// steward takes somebody's words off the front page within a minute by disabling their key or their box, or
// by taking back the vouch. The line then tells of an earlier story, or of the box itself.
func TestHeroStoryPublisher(t *testing.T) {
	t.Parallel()
	const own, theirs, none = "Helped make “Own”.", "Helped make “Theirs”.", "Here since 26 December."
	for _, tc := range []struct {
		what, publisher string
		then            []string
	}{
		{"a disabled key", "key:k-friend", []string{"disable-key", "k-friend"}},
		{"a vouch taken back", "key:k-friend", []string{"revoke-vouch", "key", "k-friend"}},
		{"a disabled owner key", "box:apr", []string{"disable-key", "owner-apr"}},
		{"a disabled box", "box:apr", []string{"disable-box", "apr"}},
		{"a page of nobody", "key:nobody", nil},
		{"a page of a box that is gone", "box:nobody", nil},
		{"a page of a released box without a key", "released:old", nil},
	} {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			fc := clockAt(heroNow)
			e := newGatewayEnv(t, fc, quietHub)
			e.seedBox("sev", "Sev", heroNow.Add(-48*time.Hour))
			e.seedBox("apr", "APR", heroNow.Add(-47*time.Hour))
			e.ownerKey("sev")
			e.ownerKey("apr")
			if err := e.st.InsertKey(t.Context(), store.Key{ID: "k-friend", Label: "friend", Hash: "h-friend", CreatedAt: heroNow}); err != nil {
				t.Fatal(err)
			}
			e.mustAdmin("vouch", "key", "k-friend")
			line := func(when, want string) {
				t.Helper()
				fc.Advance(time.Minute)
				if v := e.heroes(); len(v.Boxes) == 0 || v.Boxes[0].Line != want {
					t.Errorf("%s: %+v, want sev with %q", when, v.Boxes, want)
				}
			}
			publish := func(id, owner, title string, ago time.Duration) {
				t.Helper()
				if err := e.st.UpsertShowcase(t.Context(), store.Showcase{ID: id, OwnerID: owner, Title: title,
					NodesJSON: `[{"box":"sev","role":"code"}]`, UpdatedAt: heroNow.Add(-ago), HTML: "<p>"}); err != nil {
					t.Fatal(err)
				}
			}
			publish("theirs", tc.publisher, "Theirs", time.Hour)
			if tc.then != nil {
				line("while they may publish", theirs)
				e.mustAdmin(tc.then...)
			}
			line("with "+tc.what, none)
			publish("own", "box:sev", "Own", 2*time.Hour)
			line("with an earlier story too", own)
		})
	}
}

// TestHeroPlaceBesideChip: the hero's card leaves the place out when the name on it, or the title in its
// line, says what chip or how much memory the computer has. Beside any other name the place stays.
func TestHeroPlaceBesideChip(t *testing.T) {
	t.Parallel()
	for name, tells := range map[string]bool{
		// The names of 28 December 2026.
		"RTX 3090": true, "RTX 3070 Ti": true, "M4 Mac mini": true, "M2": true, "Mac Mini M6": true, "MBP M5 32GB": true,
		"Sev's MacBook": false, "APR": false, "KK’s MacBook": false, "warden": false, "Sev's Mac Mini": false,
		"dread-pirate-roberts": false, "Sev's images": false, "Pandora's Box": false, "Tree Island AI (Colin)": false,
		// Others that somebody could type.
		"my-rtx3090": true, "GTX1080Ti": true, "Dual 5090s": true, "A100 server": true, "V100": true, "Ryzen 9": true,
		"i9-14900K": true, "Core Ultra 9": true, "RX 7900 XTX": true, "Arc B580": true, "DGX Spark": true, "Studio 512 GB": true,
		"m3-max": true, "kk_m2": true, "Quadro": true, "Threadripper": true,
		"Arcade": false, "Studio 54": false, "Room 1984": false, "Box 2": false, "Mr. M": false, "Team 10": false,
		"Emma": false, "Марс": false, "": false,
	} {
		if got := tellsChip(name); got != tells {
			t.Errorf("%q tells of a chip: %v, want %v", name, got, tells)
		}
	}

	for _, tc := range []struct{ what, name, display, title, place string }{
		{"a name that a person chose", "colin", "Tree Island", "", "Denman Island"},
		{"a chip as the name", "colin", "RTX 5090", "", ""},
		{"a chip in the box's own name, which stands where no other was typed", "rtx-5090", "", "", ""},
		{"a chip in the box's own name, which no visitor reads", "rtx-5090", "Tree Island", "", "Denman Island"},
		{"a chip in the title of a story", "colin", "Tree Island", "What my RTX 5090 drew", ""},
	} {
		e := newGatewayEnv(t, clockAt(heroNow), quietHub)
		e.heroBox(tc.name, tc.display, "Denman Island", aPC, heroNow.Add(-90*time.Hour), time.Minute)
		if tc.title != "" {
			e.ownerKey(tc.name)
			if err := e.st.UpsertShowcase(t.Context(), store.Showcase{ID: "page", OwnerID: "box:" + tc.name, Title: tc.title,
				NodesJSON: `[{"box":"` + tc.name + `"}]`, UpdatedAt: heroNow, HTML: "<p>"}); err != nil {
				t.Fatal(err)
			}
		}
		if h := e.heroes().Hero; h == nil || h.DisplayName != tc.display || h.Location != tc.place {
			t.Errorf("%s: %+v, want the place %q", tc.what, h, tc.place)
		}
	}
}

// TestFeatureCommands: the steward's two commands say what they did, name a box they cannot find, and
// leave a disabled box alone. The box's card stays as it is.
func TestFeatureCommands(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(heroNow), quietHub)
	e.heroBox("sev", "Sev", "Vancouver", aMac, heroNow.Add(-90*time.Hour), time.Minute)
	e.seedBox("bad", "Bad", heroNow)
	e.mustAdmin("disable-box", "bad")
	for _, cmd := range []string{"feature-off", "feature-on"} {
		if !strings.Contains(AdminUsage, "\n  "+cmd+" BOX ") {
			t.Errorf("the usage lacks %s", cmd)
		}
		e.wantAdminError("no box nobody", cmd, "nobody")
		e.wantAdminError("needs one argument", cmd)
		e.wantAdminError("box bad is disabled", cmd, "bad")
	}
	before := string(e.do("GET", "/api/boxes/sev", nil).want(t, 200).body)
	for _, tc := range []struct{ cmd, want string }{
		{"feature-on", "box sev is already on the front page\n"},
		{"feature-off", "box sev is off the front page from the next request: the hero of the day, the windows and the lines; its card and its Hero Profile stay\n"},
		{"feature-off", "box sev is already off the front page\n"},
		{"feature-on", "box sev is on the front page again from the next request, and keeps its place in the queue for hero of the day\n"},
	} {
		if out := e.mustAdmin(tc.cmd, "sev"); out != tc.want {
			t.Errorf("%s printed %q, want %q", tc.cmd, out, tc.want)
		}
		if after := string(e.do("GET", "/api/boxes/sev", nil).want(t, 200).body); after != before {
			t.Errorf("after %s the card is\n%s\nwas\n%s", tc.cmd, after, before)
		}
	}
}
