package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// The heroes on the front page (ADR 0083): the hero of the day, and for every enrolled computer its kind
// and one true line. The store holds whose day it is. A line is made here from what the gateway counted
// and what a showcase page says of its makers.

// The kinds of computer that a page draws.
const (
	kindMac     = "mac"
	kindPC      = "pc"
	kindStation = "station" // more than one GPU
)

// What a computer's line tells of.
const (
	aboutStory  = "story"
	aboutBadge  = "badge"
	aboutMedia  = "media"
	aboutCalls  = "calls"
	aboutJoined = "joined"
)

const (
	heroStoryFor   = 30 * 24 * time.Hour // how long a line tells of a story
	heroBadgeFor   = 7 * 24 * time.Hour  // and of a new badge
	heroCallsFrom  = 100                 // the calls from which a line counts them
	heroFirstCall  = time.Hour           // a first call that came later than this goes without its time
	heroFactsTTL   = time.Minute         // the stories and the network's videos are read at most once in this time
	heroRetryAfter = statsTTL            // how long a day with nobody in the queue waits for its next try
)

// heroBadgesLeftOut are the badges no line tells of: four say what hardware a computer has, which stays
// off the front page beside a place, and one that it answered, as the last line does. That line says when it joined
// too, so the badges for that day (tellsOfJoining) are left out as well.
var heroBadgesLeftOut = map[string]bool{"gpu-contributor": true, "cuda-runner": true, "multi-gpu-operator": true, "memory-contributor": true,
	computeBadge: true}

const computeBadge = "compute-provider" // its date is when the box's first counted call ended

// heroesView is /api/heroes. Day is the date in Vancouver and NextAt the midnight that ends it. Hero is
// null while nobody is in the queue. Boxes is every enrolled computer in the order they joined, without
// test boxes, disabled ones and those the steward took off the front page: a page shows a window for each
// box of this list and no other.
type heroesView struct {
	Day    string      `json:"day"`
	NextAt time.Time   `json:"next_at"`
	Hero   *heroView   `json:"hero"`
	Boxes  []heroEntry `json:"boxes"`
}

// heroEntry is one computer: its kind, its line and what the line tells of.
type heroEntry struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Line  string `json:"line"`
	About string `json:"about"`
}

// heroView is the day's hero: its entry, the name and the place as its owner typed them, "" when none,
// and the date it joined, in Vancouver. The hardware stays out: a costly card in a small place beside a
// first name says where to find it. When the name or the line tells of a chip, the place stays out
// (tellsChip).
type heroView struct {
	heroEntry
	DisplayName string `json:"display_name"`
	Location    string `json:"location"`
	Joined      string `json:"joined"`
}

// tellsChip reports whether what somebody typed says what chip or how much memory a computer has. The hero's
// place is left out beside such words. A word that only looks like a chip costs the card its place, which
// is the cheaper mistake.
func tellsChip(words string) bool { return chipRE.MatchString(words) }

// chipRE knows makers' names for chips, the numbers of NVIDIA's gaming cards, Apple's M chips, the letter
// and number of a data centre card, and an amount of memory.
var chipRE = regexp.MustCompile(`(?i)[rg]tx|tesla|quadro|radeon|geforce|ryzen|threadripper|epyc|xeon|\bdgx\b|\brx\W?\d|\barc\W?[ab]\d|` +
	`\bcore\W(i|ultra)|(^|[^a-z0-9])(i[3579]\W?\d{4,5}|m\d{1,2}([^a-z0-9]|$)|[ahlpv]\d{2,3}([^a-z0-9]|$))|` +
	`(^|[^0-9,])[1-5]0[5-9]0([^0-9]|$)|\d ?[gt]b\b`)

// heroFacts is what the lines need beyond a box's own card: the newest story that names each box, and the
// videos of the whole network.
type heroFacts struct {
	stories map[string]heroStory
	videos  int64
}

type heroStory struct {
	title, role string
	at          time.Time
}

// heroState is what the heroes keep in memory.
type heroState struct {
	mu      sync.Mutex
	tried   time.Time // when a pick last found nobody
	facts   heroFacts
	factsAt time.Time // when facts was read; zero before the first read
}

// heroDayOf is the date in Vancouver at now, and the midnight that ends it.
func heroDayOf(now time.Time) (string, time.Time) {
	l := now.In(vancouver)
	return l.Format(time.DateOnly), time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, vancouver).UTC()
}

// dayHero is the box that is hero at now, "" when nobody is in the queue. The first ask of a day picks it,
// and so does the first ask after the day's hero stepped down.
func (g *Gateway) dayHero(ctx context.Context, now time.Time) (string, error) {
	day, _ := heroDayOf(now)
	name, err := g.st.DayHero(ctx, day)
	if err != nil || name != "" {
		return name, err
	}
	s := &g.heroes
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tried.IsZero() && !now.Before(s.tried) && now.Sub(s.tried) < heroRetryAfter {
		return "", nil
	}
	picked, err := g.st.PickDayHero(ctx, day, now)
	if err != nil {
		return "", err
	}
	name, err = g.st.DayHero(ctx, day)
	switch {
	case picked && name != "":
		log.Printf("hero of %s: %s", day, name)
	case name == "":
		s.tried = now
	}
	return name, err
}

// pickHero has the day's hero picked, for a day that no page asks about.
func (g *Gateway) pickHero(ctx context.Context) {
	if _, err := g.dayHero(ctx, g.now()); err != nil {
		log.Printf("hero of the day: %v", err)
	}
}

// serveHeroes reads the boxes' rows and the day's hero on each request, so what the steward or an owner
// changed shows at once. The totals and the badges come through cardAggs, as on /api/boxes.
func (g *Gateway) serveHeroes(w http.ResponseWriter, r *http.Request) {
	v, err := g.heroesNow(context.WithoutCancel(r.Context())) // store calls run to the end (Gateway.st)
	if err != nil {
		internalError(w, "heroes", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (g *Gateway) heroesNow(ctx context.Context) (heroesView, error) {
	now := g.now()
	day, next := heroDayOf(now)
	v := heroesView{Day: day, NextAt: next, Boxes: []heroEntry{}}
	hero, err := g.dayHero(ctx, now)
	if err != nil {
		return v, err
	}
	boxes, err := g.st.ListBoxes(ctx)
	if err != nil {
		return v, err
	}
	aggs, err := g.cardAggsAll(ctx)
	if err != nil {
		return v, err
	}
	facts, err := g.heroFacts(ctx, now)
	if err != nil {
		return v, err
	}
	boxes = slices.DeleteFunc(boxes, func(b store.Box) bool { return b.Disabled || isTest(b.Name) })
	var videos int64
	for _, b := range boxes {
		videos += aggs[b.Name].totals.Videos
	}
	facts.videos = max(facts.videos, videos) // facts can be a minute old, and a box may have made its first since
	slices.SortFunc(boxes, func(a, b store.Box) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	for _, b := range boxes {
		if b.FeatureOff {
			continue
		}
		var c proto.Card
		if b.CardJSON != "" {
			if err := json.Unmarshal([]byte(b.CardJSON), &c); err != nil {
				log.Printf("box %s: card: %v", b.Name, err)
			}
		}
		e := heroEntry{Name: b.Name, Kind: kindOfComputer(c.Hardware)}
		e.About, e.Line = heroLine(b, aggs[b.Name], facts, now)
		v.Boxes = append(v.Boxes, e)
		if b.Name == hero {
			v.Hero = &heroView{heroEntry: e, DisplayName: b.DisplayName, Location: b.Location, Joined: b.CreatedAt.In(vancouver).Format(time.DateOnly)}
			if tellsChip(cmp.Or(b.DisplayName, b.Name) + "\n" + e.Line) {
				v.Hero.Location = ""
			}
		}
	}
	return v, nil
}

// heroFacts reads the facts when they are older than heroFactsTTL. The map in them is never changed
// afterwards.
func (g *Gateway) heroFacts(ctx context.Context, now time.Time) (heroFacts, error) {
	s := &g.heroes
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.factsAt.IsZero() && !now.Before(s.factsAt) && now.Sub(s.factsAt) < heroFactsTTL {
		return s.facts, nil
	}
	f := heroFacts{stories: map[string]heroStory{}}
	pages, err := g.st.ListShowcases(ctx) // newest first
	if err != nil {
		return f, err
	}
	stands := map[string]bool{} // by publisher
	for _, sc := range pages {
		if now.Sub(sc.UpdatedAt) >= heroStoryFor {
			break
		}
		ok, asked := stands[sc.OwnerID]
		if !asked {
			if ok, err = g.publisherStands(ctx, sc.OwnerID); err != nil {
				return f, err
			}
			stands[sc.OwnerID] = ok
		}
		if !ok {
			continue
		}
		for _, n := range showcaseNodesOf(sc) {
			if _, ok := f.stories[n.Box]; !ok {
				f.stories[n.Box] = heroStory{title: sc.Title, role: n.Role, at: sc.UpdatedAt}
			}
		}
	}
	totals, err := g.st.LedgerTotals(ctx, false)
	if err != nil {
		return f, err
	}
	for _, t := range totals {
		f.videos += t.Videos
	}
	s.facts, s.factsAt = f, now
	return f, nil
}

// publisherStands reports whether owner, a showcase page's OwnerID, may still publish: the owner key of an
// enabled box, or a key that is not disabled and has a vouch that counts. A title stands on the front page
// in the words of its publisher, so what stops them from publishing takes their titles off it.
func (g *Gateway) publisherStands(ctx context.Context, owner string) (bool, error) {
	id, ok := strings.CutPrefix(owner, store.ShowcaseOwnerKey)
	if box, of := strings.CutPrefix(owner, store.ShowcaseOwnerBox); of {
		b, err := g.st.GetBox(ctx, box)
		if err != nil && !errors.Is(err, store.ErrNoRows) {
			return false, err
		}
		id, ok = b.OwnerKeyID, err == nil && !b.Disabled
	}
	if !ok {
		return false, nil // also the page of a released box that had no key
	}
	k, err := g.st.GetKey(ctx, id)
	if errors.Is(err, store.ErrNoRows) || err == nil && k.Disabled {
		return false, nil
	} else if err != nil {
		return false, err
	}
	trust, err := keyTrustOf(ctx, g.st, k)
	return trust != trustNone, err
}

// featureBox runs feature-off (off true) and feature-on for the box name, and writes what happened with
// done. The page's answer reads the record on each request. A disabled box shows nowhere already.
func featureBox(ctx context.Context, st *store.Store, name string, off bool, done func(string, ...any) error) error {
	b, err := st.GetBox(ctx, name)
	if err == nil && b.Disabled {
		return fmt.Errorf("box %s is disabled, and no page shows it", name)
	}
	if err == nil && b.FeatureOff == off {
		return done("box %s is already %s the front page\n", name, map[bool]string{true: "off", false: "on"}[off])
	}
	if err == nil {
		err = st.SetBoxFeatureOff(ctx, name, off)
	}
	if errors.Is(err, store.ErrNoRows) {
		return fmt.Errorf("no box %s", name)
	} else if err != nil {
		return err
	}
	if off {
		return done("box %s is off the front page from the next request: the hero of the day, the windows and the lines; "+
			"its card and its Hero Profile stay\n", name)
	}
	return done("box %s is on the front page again from the next request, and keeps its place in the queue for hero of the day\n", name)
}

// kindOfComputer is what a page draws for a computer with the hardware h.
func kindOfComputer(h proto.Hardware) string {
	if osFamily(h.OS) == "macOS" {
		return kindMac
	}
	if n, _ := countHardwareGPUs(workingGPUs(h)); n > 1 {
		return kindStation
	}
	return kindPC
}

// heroLine is b's line and what it tells of: the first of these that is true. A story of the last 30 days
// that b helped with, a badge earned in the last 7, what it made, its calls from 100 on, and the day it
// joined. Each one praises, and none holds a rank, a failure or a share.
func heroLine(b store.Box, a cardAgg, f heroFacts, now time.Time) (about, line string) {
	// That one computer made every video says more of it than a story that seven of them share.
	if f.videos > 1 && a.totals.Videos >= f.videos {
		return aboutMedia, heroMediaLine(a.totals, f.videos)
	}
	// A story older than the box names an earlier holder of its name.
	if s, ok := f.stories[b.Name]; ok && !s.at.Before(b.CreatedAt) && now.Sub(s.at) < heroStoryFor {
		return aboutStory, s.line()
	}
	if line := heroBadgeLine(a.awards, now); line != "" {
		return aboutBadge, line
	}
	if line := heroMediaLine(a.totals, f.videos); line != "" {
		return aboutMedia, line
	}
	if n := a.totals.Requests; n >= heroCallsFrom {
		return aboutCalls, "Answered " + grouped(int64(n)) + " calls."
	}
	return aboutJoined, heroJoinedLine(b.CreatedAt, a.awards, now)
}

// line says what the box did in the story. The page's publisher wrote the role, so only a plain verb is
// taken at its word.
func (s heroStory) line() string {
	title := "“" + s.title + "”"
	switch s.role {
	case "reads":
		return "Read " + title + " aloud."
	case "writes":
		return "Wrote for " + title + "."
	case "paints":
		return "Painted pictures for " + title + "."
	}
	return "Helped make " + title + "."
}

// heroBadgeLine tells of the badge of the last 7 days that the site ranks highest, "" when there is none.
func heroBadgeLine(as []store.Award, now time.Time) string {
	var best badges.Badge
	var at time.Time
	for _, a := range as {
		b, ok := badges.Get(a.Badge)
		if !ok || heroBadgesLeftOut[b.ID] || tellsOfJoining(b) || now.Sub(a.AwardedAt) >= heroBadgeFor {
			continue
		}
		if best.ID == "" || badges.ShowOrder(b.ID) < badges.ShowOrder(best.ID) {
			best, at = b, a.AwardedAt
		}
	}
	switch {
	case best.ID == "":
		return ""
	case best.Kind == badges.KindAdmin:
		return "Received the " + best.Label + " badge on " + heroDate(at, now) + "."
	}
	return "Earned the " + best.Label + " badge on " + heroDate(at, now) + "."
}

// heroMediaLine tells of the videos a box made, else its pictures, else the sound it turned into text or
// read aloud, from a minute on and in whole hours or minutes. network is how many videos all boxes made.
func heroMediaLine(t store.Totals, network int64) string {
	switch heard, spoken := heroTime(t.TranscribedSeconds), heroTime(t.AudioSeconds-t.TranscribedSeconds); {
	case t.Videos > 1 && t.Videos >= network:
		return "Made every video the network has made: " + grouped(t.Videos) + "."
	case t.Videos > 1:
		return "Made " + grouped(t.Videos) + " videos."
	case t.Videos == 1:
		return "Made a video."
	case t.Images > 1:
		return "Painted " + grouped(t.Images) + " pictures."
	case t.Images == 1:
		return "Painted a picture."
	case heard != "":
		return "Turned " + heard + " of recordings into text."
	case spoken != "":
		return "Read aloud for " + spoken + "."
	}
	return ""
}

func heroTime(seconds float64) string {
	switch {
	case seconds >= 3600:
		return counted(int64(seconds/3600), "hour")
	case seconds >= 60:
		return counted(int64(seconds/60), "minute")
	}
	return ""
}

// heroJoinedLine is true for every box: the day it joined, and how soon its first call for somebody else
// came when that was within the hour.
func heroJoinedLine(joined time.Time, as []store.Award, now time.Time) string {
	line := "Here since " + heroDate(joined, now) + "."
	i := slices.IndexFunc(as, func(a store.Award) bool { return a.Badge == computeBadge })
	if i < 0 {
		return line
	}
	switch after := as[i].AwardedAt.Sub(joined); {
	case after < 0 || after > heroFirstCall:
		return line
	case after < 2*time.Minute:
		return line + " Its first call came " + counted(max(1, int64(math.Round(after.Seconds()))), "second") + " later."
	default:
		return line + " Its first call came " + counted(int64(math.Round(after.Minutes())), "minute") + " later."
	}
}

// heroDate is t's date in Vancouver, with its year when that is another than now's.
func heroDate(t, now time.Time) string {
	t, now = t.In(vancouver), now.In(vancouver)
	if t.Year() == now.Year() {
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}

func counted(n int64, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return grouped(n) + " " + unit
}

// grouped is n with a comma at each thousand.
func grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
