package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// The fixture is 319 rows of the City of Vancouver's council voting records: the six items issue
// #235 names, a heading with four votes of one result, one motion the City files under two
// headings, and one-vote items (testdata/civic-brief/README.md).
const (
	civicRowsFile    = "testdata/civic-brief/city-votes.json"
	civicMinutesFile = "testdata/civic-brief/minutes-map.json"
	civicSeveral     = "Several votes: check the minutes"
)

// civicVote is one roll call as the test counts it from the fixture, apart from the script.
type civicVote struct {
	Number, Decision string
	Favour, Opposed  int
}

// civicItem is the votes of one meeting under one heading. ID is the script's name for it:
// the meeting, a hyphen and the item's lowest vote number. Sibling is the item of the same
// meeting whose heading matches this one apart from the City's mojibake and capitals. Reading,
// when set, is the outcome a reading of the minutes gives the item.
type civicItem struct {
	ID         string
	Votes      []civicVote
	MeetingID  int
	HeadingRaw string
	Sibling    string
	Reading    string
}

// outcome is what the item's outcome cell must read: one vote's decision and tally, or, for
// several votes or a heading the City also files the same motion under, the outcome a reading of
// the minutes gives it, or else the pointer to the minutes and no verdict of its own.
func (it civicItem) outcome() string {
	if it.Reading != "" {
		return it.Reading
	}
	if len(it.Votes) > 1 || it.Sibling != "" {
		return civicSeveral
	}
	v := it.Votes[0]
	return fmt.Sprintf("%s (%d-%d)", v.Decision, v.Favour, v.Opposed)
}

// civicHeadingKey is a heading apart from the City's mojibake for an apostrophe and from capitals.
func civicHeadingKey(h string) string {
	return strings.ToLower(strings.NewReplacer("\u00e2\u20ac\u2122", "'", "\u2019", "'").Replace(h))
}

// civicFixture groups the fixture's rows into votes by (meeting_id, vote_number) and votes into
// items by (meeting_id, agenda_description), counting In Favour and In Opposition per vote.
func civicFixture(t *testing.T) map[string]*civicItem {
	t.Helper()
	b, err := os.ReadFile(civicRowsFile)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		MeetingID  int    `json:"meeting_id"`
		VoteNumber string `json:"vote_number"`
		Agenda     string `json:"agenda_description"`
		Vote       string `json:"vote"`
		Decision   string `json:"decision"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	type voteKey struct {
		meeting int
		number  string
	}
	type itemKey struct {
		meeting int
		heading string
	}
	votes := map[voteKey]*civicVote{}
	numbers := map[itemKey][]string{}
	for _, r := range rows {
		k := voteKey{r.MeetingID, r.VoteNumber}
		v := votes[k]
		if v == nil {
			v = &civicVote{Number: r.VoteNumber, Decision: r.Decision}
			votes[k] = v
			ik := itemKey{r.MeetingID, r.Agenda}
			numbers[ik] = append(numbers[ik], r.VoteNumber)
		}
		switch r.Vote {
		case "In Favour":
			v.Favour++
		case "In Opposition":
			v.Opposed++
		}
	}
	items := map[string]*civicItem{}
	byHeading := map[itemKey][]string{}
	for ik, nums := range numbers {
		slices.SortFunc(nums, func(a, b string) int {
			x, _ := strconv.Atoi(a)
			y, _ := strconv.Atoi(b)
			return x - y
		})
		it := &civicItem{ID: fmt.Sprintf("%d-%s", ik.meeting, nums[0]), MeetingID: ik.meeting, HeadingRaw: ik.heading}
		for _, n := range nums {
			it.Votes = append(it.Votes, *votes[voteKey{ik.meeting, n}])
		}
		items[it.ID] = it
		hk := itemKey{ik.meeting, civicHeadingKey(ik.heading)}
		byHeading[hk] = append(byHeading[hk], it.ID)
	}
	pairs := 0
	for _, ids := range byHeading {
		if len(ids) == 2 {
			items[ids[0]].Sibling, items[ids[1]].Sibling = ids[1], ids[0]
			pairs++
		}
	}
	if len(items) != 15 || len(votes) != 29 || pairs != 1 {
		t.Fatalf("fixture holds %d items, %d votes and %d pairs of headings, want 15, 29 and 1", len(items), len(votes), pairs)
	}
	return items
}

// civicOutput is the part of civic-brief.json the tests read.
type civicOutput struct {
	Summary struct {
		Meetings          int `json:"meetings"`
		Votes             int `json:"votes"`
		IndividualVotes   int `json:"individual_votes"`
		Items             int `json:"items"`
		ItemsSeveralVotes int `json:"items_several_votes"`
		ItemsSameHeading  int `json:"items_same_heading"`
	} `json:"summary"`
	Items []struct {
		ID            string   `json:"id"`
		MeetingID     int      `json:"meeting_id"`
		Heading       string   `json:"heading"`
		HeadingRaw    string   `json:"heading_raw"`
		SeveralVotes  bool     `json:"several_votes"`
		SameHeadingAs []string `json:"same_heading_as"`
		Outcome       string   `json:"outcome"`
		MinutesURL    string   `json:"minutes_url"`
		RecordsURL    string   `json:"records_url"`
		Votes         []struct {
			VoteNumber string         `json:"vote_number"`
			Decision   string         `json:"decision"`
			Tally      string         `json:"tally"`
			Counts     map[string]int `json:"counts"`
			Positions  []struct {
				Member string `json:"member"`
				Vote   string `json:"vote"`
			} `json:"positions"`
		} `json:"votes"`
		Summary *struct {
			Status     string `json:"status"`
			Text       string `json:"text"`
			Draft      string `json:"draft"`
			HeldReason string `json:"held_reason"`
			Category   string `json:"category"`
			Node       string `json:"node"`
			Verify     *struct {
				Verdict  string `json:"verdict"`
				Node     string `json:"node"`
				CrossBox bool   `json:"cross_box"`
			} `json:"verify"`
		} `json:"summary"`
		Reading *struct {
			Resolution   string `json:"resolution"`
			DecidingVote string `json:"deciding_vote"`
			OutcomeText  string `json:"outcome_text"`
			PageURL      string `json:"page_url"`
		} `json:"minutes_reading"`
		Translations map[string]civicTranslation `json:"translations"`
	} `json:"items"`
	Credits []struct {
		Box   string `json:"box"`
		Tasks int    `json:"tasks"`
	} `json:"credits"`
	Script *struct {
		Status       string                      `json:"status"`
		Node         string                      `json:"node"`
		Draft        string                      `json:"draft"`
		HeldReason   string                      `json:"held_reason"`
		Translations map[string]civicTranslation `json:"translations"`
		Speech       []struct {
			File string `json:"file"`
		} `json:"speech"`
	} `json:"script"`
	AI *struct {
		TasksFailed     int      `json:"tasks_failed"`
		SummariesFailed int      `json:"summaries_failed"`
		SummariesHeld   int      `json:"summaries_held"`
		ChecksOtherBox  int      `json:"summaries_checked_other_box"`
		ChecksSameBox   int      `json:"summaries_checked_same_box"`
		ExcludedBoxes   []string `json:"excluded_boxes"`
		StatefulBoxes   []string `json:"stateful_boxes"`
		Stages          []struct {
			Stage     string `json:"stage"`
			Completed int    `json:"completed"`
			Total     int    `json:"total"`
		} `json:"stages"`
	} `json:"ai"`
}

// civicTranslation is one language of a card summary or of the year-in-review script.
type civicTranslation struct {
	Status     string `json:"status"`
	Text       string `json:"text"`
	Node       string `json:"node"`
	HeldReason string `json:"held_reason"`
}

// civicPayload is the part of showcase_payload.json the tests read.
type civicPayload struct {
	Summary string `json:"summary"`
	HTML    string `json:"html"`
	Nodes   []struct {
		Box string `json:"box"`
	} `json:"nodes"`
}

// runCivicBriefCode runs examples/civic-brief.py with args and env and returns what it printed
// and its exit code.
func runCivicBriefCode(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	script := filepath.Join("..", "..", "examples", "civic-brief.py")
	cmd := exec.CommandContext(t.Context(), py, append([]string{script}, args...)...) //nolint:gosec // G204: test runs local repo example script
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	}
	if err != nil {
		t.Fatalf("civic-brief.py did not run: %v\n%s", err, out)
	}
	return string(out), 0
}

// runCivicBrief runs examples/civic-brief.py with args and env and returns what it printed. A
// run that exits non-zero fails the test.
func runCivicBrief(t *testing.T, env []string, args ...string) string {
	t.Helper()
	out, code := runCivicBriefCode(t, env, args...)
	if code != 0 {
		t.Fatalf("civic-brief.py failed: exit status %d\n%s", code, out)
	}
	return out
}

// readCivicPayload reads the run's showcase payload from dir.
func readCivicPayload(t *testing.T, dir string) (civicPayload, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "showcase_payload.json")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	var p civicPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode showcase_payload.json: %v", err)
	}
	return p, string(raw)
}

// civicEnv is the test's environment with key as CT_KEY and no other key variable.
func civicEnv(key string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "CT_KEY=") || strings.HasPrefix(kv, "CT_API_KEY=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "CT_KEY="+key)
}

// readCivic reads the run's JSON and page from dir.
func readCivic(t *testing.T, dir string) (civicOutput, string, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "civic-brief.json")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	var out civicOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode civic-brief.json: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(dir, "civic-brief.html")) //nolint:gosec // G304: path inside t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	return out, string(raw), string(page)
}

var (
	civicOutcomeRE = regexp.MustCompile(`<span class="outcome" data-item="([^"]+)">([^<]*)</span>`)
	civicRollRE    = regexp.MustCompile(`(?s)<tr class="rollcall" data-vote="(\d+)">(.*?)</tr>`)
)

// checkCivicLedger checks what every run must show, AI or not: each vote of the fixture in the
// JSON and on the page with its decision and tally; an item with one vote showing that vote's
// verdict; an item with several votes showing every roll call and the pointer to the minutes in
// place of a verdict of its own; and a page that runs no script.
func checkCivicLedger(t *testing.T, items map[string]*civicItem, out civicOutput, page string) {
	t.Helper()
	if strings.Contains(strings.ToLower(page), "<script") {
		t.Error("the page holds a script tag")
	}
	if len(page) >= 4<<20 {
		t.Errorf("the page is %d bytes, over the showcase's 4 MiB", len(page))
	}
	byID := map[string]int{}
	for i, it := range out.Items {
		byID[it.ID] = i
	}
	if len(out.Items) != len(items) {
		t.Errorf("JSON holds %d items, want %d", len(out.Items), len(items))
	}
	seen := map[string][]string{} // item ID -> the outcome text of each place the page shows it
	for _, m := range civicOutcomeRE.FindAllStringSubmatch(page, -1) {
		seen[m[1]] = append(seen[m[1]], html.UnescapeString(m[2]))
	}
	rolls := map[string][]string{} // vote number -> each roll-call row the page shows for it
	for _, m := range civicRollRE.FindAllStringSubmatch(page, -1) {
		rolls[m[1]] = append(rolls[m[1]], m[2])
	}
	for id, want := range items {
		i, ok := byID[id]
		if !ok {
			t.Errorf("item %s is missing from the JSON", id)
			continue
		}
		got := out.Items[i]
		if got.Outcome != want.outcome() || got.SeveralVotes != (len(want.Votes) > 1) {
			t.Errorf("item %s: JSON outcome %q (several %v), want %q", id, got.Outcome, got.SeveralVotes, want.outcome())
		}
		if len(got.Votes) != len(want.Votes) {
			t.Errorf("item %s: JSON holds %d votes, want %d", id, len(got.Votes), len(want.Votes))
		}
		for _, wv := range want.Votes {
			tally := fmt.Sprintf("%d-%d", wv.Favour, wv.Opposed)
			found := false
			for _, gv := range got.Votes {
				if gv.VoteNumber == wv.Number {
					found = true
					if gv.Decision != wv.Decision || gv.Tally != tally || gv.Counts["In Favour"] != wv.Favour ||
						gv.Counts["In Opposition"] != wv.Opposed || len(gv.Positions) == 0 {
						t.Errorf("item %s vote %s: JSON %s %s %v with %d positions, want %s %s", id, wv.Number,
							gv.Decision, gv.Tally, gv.Counts, len(gv.Positions), wv.Decision, tally)
					}
				}
			}
			if !found {
				t.Errorf("item %s: vote %s is missing from the JSON", id, wv.Number)
			}
			if len(rolls[wv.Number]) == 0 {
				t.Errorf("item %s: the page shows no roll call for vote %s", id, wv.Number)
			}
			for _, row := range rolls[wv.Number] {
				if !strings.Contains(row, `<td class="decision">`+wv.Decision+`</td>`) ||
					!strings.Contains(row, `<td class="tally">`+tally+`</td>`) {
					t.Errorf("item %s: roll call %s on the page reads %q, want %s %s", id, wv.Number, row, wv.Decision, tally)
				}
			}
		}
		if len(seen[id]) == 0 {
			t.Errorf("item %s: the page shows no outcome for it", id)
		}
		for _, s := range seen[id] {
			if s != want.outcome() {
				t.Errorf("item %s: the page's outcome reads %q, want %q", id, s, want.outcome())
			}
		}
		block := regexp.MustCompile(`(?s)<tbody class="item" id="item-` + regexp.QuoteMeta(id) + `">(.*?)</tbody>`).FindStringSubmatch(page)
		if block == nil {
			t.Errorf("item %s: the ledger has no row for it", id)
			continue
		}
		for _, wv := range want.Votes {
			if !strings.Contains(block[1], `data-vote="`+wv.Number+`"`) {
				t.Errorf("item %s: its ledger row lacks vote %s", id, wv.Number)
			}
		}
		link := got.MinutesURL
		if link == "" {
			link = got.RecordsURL
		}
		if link == "" || !strings.Contains(block[1], `href="`+html.EscapeString(link)+`"`) {
			t.Errorf("item %s: its ledger row does not link %q", id, link)
		}
		if want.Sibling != "" {
			if !slices.Contains(got.SameHeadingAs, want.Sibling) {
				t.Errorf("item %s: JSON same_heading_as %q, want it to name %s", id, got.SameHeadingAs, want.Sibling)
			}
			if !strings.Contains(block[1], `href="#item-`+want.Sibling+`"`) {
				t.Errorf("item %s: its ledger row does not link item %s, filed under the same heading", id, want.Sibling)
			}
		} else if len(got.SameHeadingAs) != 0 {
			t.Errorf("item %s: JSON same_heading_as %q, want none", id, got.SameHeadingAs)
		}
	}
}

// TestCivicBriefLedger runs examples/civic-brief.py with --no-ai on the fixture: the ledger alone,
// computed from the City's data, offline. An item with several votes shows every roll call and the
// pointer to the minutes; an item with one vote keeps its decision and tally, unless the City
// files the same motion under a second heading of the meeting; the minutes link is the
// curator's, or else the meeting's records on the open data portal, and the showcase card says
// which; the City's mojibake is cleaned for display and kept raw for grouping.
func TestCivicBriefLedger(t *testing.T) {
	key := "ctk_" + strings.Repeat("civicbrief", 3) // a stand-in: --no-ai sends it nowhere
	items := civicFixture(t)
	outDir := t.TempDir()
	// A base URL nothing listens on: a call to the pool would fail the run.
	printed := runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes-map", civicMinutesFile,
		"--no-ai", "--out", outDir, "--base-url", "http://127.0.0.1:9/v1")
	out, raw, page := readCivic(t, outDir)
	for name, s := range map[string]string{"output": printed, "JSON": raw, "page": page} {
		if strings.Contains(s, key) {
			t.Errorf("the %s holds the key", name)
		}
	}
	checkCivicLedger(t, items, out, page)

	s := out.Summary
	if s.Meetings != 6 || s.Votes != 29 || s.IndividualVotes != 319 || s.Items != 15 || s.ItemsSeveralVotes != 8 || s.ItemsSameHeading != 2 {
		t.Errorf("headline figures %+v, want 6 meetings, 29 votes, 319 individual votes, 15 items, 8 with several votes, 2 under a shared heading", s)
	}
	for figure, n := range map[string]int{"meetings": 6, "votes": 29, "individual_votes": 319, "items": 15, "items_several_votes": 8} {
		if !strings.Contains(page, fmt.Sprintf(`data-figure="%s"><div class="kpi-val">%d</div>`, figure, n)) {
			t.Errorf("the page does not show %d for %s", n, figure)
		}
	}

	// The showcase list prints the card's summary. The curator mapped the minutes of two of the
	// eight items with several votes, so the card says two link the minutes.
	payload, _ := readCivicPayload(t, outDir)
	if strings.Contains(payload.Summary, "roll call and link the minutes") || !strings.Contains(payload.Summary, "2 link the minutes") {
		t.Errorf("card summary %q, want it to say 2 of the 8 link the minutes", payload.Summary)
	}
	bare := t.TempDir()
	runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--no-ai", "--out", bare, "--base-url", "http://127.0.0.1:9/v1")
	if p, _ := readCivicPayload(t, bare); strings.Contains(p.Summary, "link the minutes") || !strings.Contains(p.Summary, "meeting's records") {
		t.Errorf("card summary with no minutes map %q, want it to point to the meeting's records", p.Summary)
	}

	// Issue #235's anchors, read from the minutes it links: the Main and Quebec motion carried
	// 6-2 as 11383 after two amendments lost 2-6, and the Empty Homes referral carried 6-4.
	for _, v := range [][3]string{{"11381", "Lost", "2-6"}, {"11383", "Carried", "6-2"}, {"12050", "Carried", "6-4"}} {
		if !strings.Contains(page, `<tr class="rollcall" data-vote="`+v[0]+`">`) ||
			!regexp.MustCompile(`(?s)data-vote="`+v[0]+`">.*?<td class="decision">`+v[1]+`</td><td class="tally">`+v[2]+`</td>`).MatchString(page) {
			t.Errorf("vote %s does not read %s %s", v[0], v[1], v[2])
		}
	}

	text := html.UnescapeString(page)
	for _, it := range out.Items {
		if it.ID == "18828-11644" {
			if !strings.Contains(it.HeadingRaw, "Fortes\u00e2\u20ac\u2122") ||
				it.Heading != "Motion 1. 1. Carrying on Joe Fortes' Legacy: Universal Access to Basic Swimming Lessons and Expansion of Aquatic Infrastructure as Core Public Safety Policy - Amendment" {
				t.Errorf("Joe Fortes heading %q, raw %q", it.Heading, it.HeadingRaw)
			}
		}
		if it.ID == "18874-11381" && it.MinutesURL != "https://council.vancouver.ca/20260203/documents/phea20260203min.pdf" {
			t.Errorf("Main and Quebec minutes %q, want the curator's", it.MinutesURL)
		}
		if it.ID == "18821-11600" && (it.MinutesURL != "" || !strings.Contains(it.RecordsURL, "opendata.vancouver.ca") ||
			!strings.Contains(it.RecordsURL, "18821")) {
			t.Errorf("Hastings skatepark minutes %q, records %q, want the portal's records of meeting 18821", it.MinutesURL, it.RecordsURL)
		}
		if it.Summary != nil {
			t.Errorf("item %s has a summary with --no-ai", it.ID)
		}
	}
	if strings.Contains(text, "\u00e2\u20ac") || strings.Contains(text, `\t`) {
		t.Error("the page shows the City's mojibake or a literal \\t")
	}
	if !strings.Contains(text, "Joe Fortes' Legacy") {
		t.Error("the page lacks the cleaned Joe Fortes heading")
	}
	for _, m := range regexp.MustCompile(`https?://council\.vancouver\.ca[^"]*`).FindAllString(page, -1) {
		if m != "https://council.vancouver.ca/20260203/documents/phea20260203min.pdf" &&
			m != "https://council.vancouver.ca/20260723/documents/phea20260723min.pdf" && m != "https://council.vancouver.ca/" {
			t.Errorf("the page links minutes the curator did not give: %s", m)
		}
	}
	for _, want := range []string{
		"An item with several votes shows every roll call",
		"Contains information licensed under the Open Government Licence - Vancouver.",
		"Member names and titles are as the City's data gives them",
		// F8: the decision is the City's record, and the notice says where the other minutes are.
		"The decision of each roll call is the City's record",
		"more than a simple majority",
		`The minutes of every meeting are on the City's council site, <a href="https://council.vancouver.ca/">council.vancouver.ca</a>`,
	} {
		if !strings.Contains(text, html.UnescapeString(want)) && !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}

	// F8: each member's row adds up, with the votes outside the four named columns under Other.
	members := regexp.MustCompile(`(?s)<h3>How each member voted, by roll call</h3><table>(.*?)</table>`).FindStringSubmatch(page)
	if members == nil || !strings.Contains(members[1], "<th>Other</th>") {
		t.Fatal("the members table has no Other column")
	}
	other, rows := 0, regexp.MustCompile(`<tr><td>[^<]+</td>((?:<td>[\d,]+</td>){6})</tr>`).FindAllStringSubmatch(members[1], -1)
	for _, row := range rows {
		var n []int
		for _, c := range regexp.MustCompile(`<td>([\d,]+)</td>`).FindAllStringSubmatch(row[1], -1) {
			v, _ := strconv.Atoi(strings.ReplaceAll(c[1], ",", ""))
			n = append(n, v)
		}
		if n[1]+n[2]+n[3]+n[4]+n[5] != n[0] {
			t.Errorf("members table row %q does not add up to its roll calls", row[0])
		}
		other += n[5]
	}
	if len(rows) != 18 || other != 1 {
		t.Errorf("members table: %d rows with %d under Other, want 18 rows and the fixture's one No Vote", len(rows), other)
	}
}

// TestCivicBriefMinutes runs examples/civic-brief.py with --no-ai and --minutes on the fixture
// (edit D4 of 14:02, kept: ledger, Fixes after the rerun), with readings of the minutes for the
// six items of issue #235. Its four
// acceptance checks: a failed amendment followed by a carried motion shows the motion as carried
// with every vote visible; a carried referral leaves the proposal undecided; an item with no
// reading links the meeting's minutes and keeps "Several votes: check the minutes"; a one-vote
// item keeps its tally. A reading whose deciding vote is none of the item's votes stops the run.
func TestCivicBriefMinutes(t *testing.T) {
	const minutesFile = "testdata/civic-brief/minutes.json"
	key := "ctk_" + strings.Repeat("civicminute", 3) // a stand-in: --no-ai sends it nowhere
	items := civicFixture(t)
	readings := map[string]string{
		"18874-11381": "Carried (6-2) in vote 11383",
		"18821-11600": "Carried Unanimously (10-0) in vote 11601",
		"18821-11602": "Carried (7-2) in vote 11604",
		"18828-11644": "Carried Unanimously (8-0) in vote 11647",
		"18922-11878": "Carried (7-3) in vote 11879",
		"18824-12049": "Referred in vote 12050 (Carried 6-4): the proposal is undecided",
	}
	for id, want := range readings {
		items[id].Reading = want
	}
	outDir := t.TempDir()
	runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes", minutesFile,
		"--no-ai", "--out", outDir, "--base-url", "http://127.0.0.1:9/v1")
	out, _, page := readCivic(t, outDir)
	checkCivicLedger(t, items, out, page)

	var raw struct {
		Items map[string]struct {
			Votes map[string]struct{ Role, What string }
		}
	}
	b, err := os.ReadFile(minutesFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	block := func(id string) string {
		m := regexp.MustCompile(`(?s)<tbody class="item" id="item-` + regexp.QuoteMeta(id) + `">(.*?)</tbody>`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("item %s: the ledger has no row for it", id)
		}
		return m[1]
	}
	for _, it := range out.Items {
		want, ok := readings[it.ID]
		if !ok {
			if it.Reading != nil {
				t.Errorf("item %s: JSON reading %+v, want none", it.ID, it.Reading)
			}
			continue
		}
		if it.Reading == nil || it.Reading.DecidingVote == "" || it.Reading.PageURL == "" || it.Reading.OutcomeText == "" {
			t.Errorf("item %s: JSON reading %+v, want the reading from the file", it.ID, it.Reading)
			continue
		}
		row := block(it.ID)
		link := `<a class="reading" href="` + html.EscapeString(it.Reading.PageURL) + `">per the minutes</a>`
		if !strings.Contains(row, link) || !strings.Contains(row, html.EscapeString(it.Reading.OutcomeText)) {
			t.Errorf("item %s: its ledger row lacks the reading %q and the link %s", it.ID, it.Reading.OutcomeText, link)
		}
		for number, v := range raw.Items[it.ID].Votes {
			m := regexp.MustCompile(`(?s)<tr class="rollcall" data-vote="` + number + `">(.*?)</tr>`).FindStringSubmatch(row)
			if m == nil || !strings.Contains(m[1], `<td class="role">`+html.EscapeString(v.Role+": "+v.What)+`</td>`) {
				t.Errorf("item %s: roll call %s does not show its role %q", it.ID, number, v.Role+": "+v.What)
			}
		}
		if !strings.Contains(want, "undecided") && strings.Contains(html.UnescapeString(row), "undecided") {
			t.Errorf("item %s: a decided item reads undecided", it.ID)
		}
	}

	// An item with several votes and no reading links its meeting's minutes from the file.
	lobby := block("18824-12041")
	if !strings.Contains(lobby, `href="https://council.vancouver.ca/20261202/documents/pspc20261202min.pdf"`) ||
		!strings.Contains(lobby, civicSeveral) {
		t.Error("Lobbyist Registry: its ledger row does not link the meeting's minutes and keep the pointer to them")
	}

	// A reading whose deciding vote is none of the item's votes, or a referral whose deciding vote
	// lost, stops the run at load time with an error that names the item and the vote.
	for _, bad := range []struct{ name, edit, want string }{
		{"no such vote", `"deciding_vote": "11383"`, `"deciding_vote": "11999"`},
		{"referral lost", `"deciding_vote": "12050"`, `"deciding_vote": "12049"`},
	} {
		f, err := os.CreateTemp(t.TempDir(), "minutes-*.json")
		if err != nil {
			t.Fatal(err)
		}
		_, werr := f.WriteString(strings.Replace(string(b), bad.edit, bad.want, 1))
		if cerr := f.Close(); werr != nil || cerr != nil {
			t.Fatal(werr, cerr)
		}
		path := f.Name()
		badOut := t.TempDir()
		printed, code := runCivicBriefCode(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes", path,
			"--no-ai", "--out", badOut, "--base-url", "http://127.0.0.1:9/v1")
		vote := strings.Trim(strings.TrimPrefix(bad.want, `"deciding_vote": `), `"`)
		if code == 0 || !strings.Contains(printed, vote) || !strings.Contains(printed, "--minutes") {
			t.Errorf("%s: exit %d, output %q, want a non-zero exit and an error naming --minutes and vote %s", bad.name, code, printed, vote)
		}
		if _, err := os.Stat(filepath.Join(badOut, "civic-brief.html")); err == nil {
			t.Errorf("%s: the run wrote a page", bad.name)
		}
	}
}

// civicMessages is the system prompt and the user message of a chat request body.
func civicMessages(body []byte) (system, user string) {
	var req struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.Messages) < 2 {
		return "", ""
	}
	return req.Messages[0].Content, req.Messages[1].Content
}

// civicTookUp is the summary the stand-in engines write for an item: its heading, word for word.
func civicTookUp(heading string) string {
	return "Council took up " + heading + "."
}

// civicTookUpAnswer is the JSON answer to a summary request with civicTookUp of its heading.
func civicTookUpAnswer(body []byte) string {
	_, user := civicMessages(body)
	var facts struct{ Heading string }
	_ = json.Unmarshal([]byte(user), &facts)
	b, _ := json.Marshal(map[string]string{"summary": civicTookUp(facts.Heading), "category": "Community & Culture"})
	return string(b)
}

// civicSummaryCalls counts the summary requests the engines received per item, by the heading and
// date the script sends among the facts.
func civicSummaryCalls(t *testing.T, engines map[string]*StubEngine) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, eng := range engines {
		for _, r := range eng.Requests() {
			var req struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			if json.Unmarshal(r.Body, &req) != nil || len(req.Messages) < 2 || !strings.Contains(req.Messages[0].Content, "CIVIC-BRIEF SUMMARY") {
				continue
			}
			var facts struct{ Heading, Date string }
			if err := json.Unmarshal([]byte(req.Messages[1].Content), &facts); err != nil {
				t.Errorf("a summary request's facts are no JSON object: %v", err)
				continue
			}
			counts[facts.Heading+" | "+facts.Date]++
		}
	}
	return counts
}

// TestCivicBriefPool runs examples/civic-brief.py through a gateway with three boxes, each an agent
// on a stub engine whose answers the test writes, and --exclude-box warden: warden's engine gets
// no request. Every summary request carries one system prompt and facts with no decision or tally,
// and a summary that states any outcome or tally is held, for one vote or several; held summaries
// go to no translation. Each shown summary is checked against the computed facts on the box that
// did not write it (F5), and the page gives the count. Unless --script is given, the script asks
// for no year-in-review script. The engines are Ollama with a thinking model, so every summary and
// check must reach Ollama's native chat, where the agent turns thinking off, also when the script
// names the box. One engine fails the first request for one summary, and the script asks again;
// every other item is asked for once. The credits count the calls the engines served, and
// --publish puts the page on the showcase. The key stays out of every output and log, and the
// prompts stay out of the gateway's log.
func TestCivicBriefPool(t *testing.T) {
	const model = "qwen4:35b-a3b"
	items := civicFixture(t)
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := startSite(t, time.Now, time.After)
	var failed atomic.Int32
	failFirst := func(body []byte) bool {
		return bytes.Contains(body, []byte("CIVIC-BRIEF SUMMARY")) && bytes.Contains(body, []byte("Active Transportation")) &&
			failed.CompareAndSwap(0, 1)
	}
	answer := func(body []byte) string {
		has := func(s string) bool { return bytes.Contains(body, []byte(s)) }
		switch {
		case has("CIVIC-BRIEF SUMMARY") && has("1405 Main Street"):
			return `{"summary":"The rezoning was defeated 2-6 after a long hearing.","category":"Housing & Zoning"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Small Rapid Shelter"):
			return `{"summary":"Council approved a plan for small rapid shelter systems.","category":"Housing & Zoning"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Villages Planning"):
			return `{"summary":"Council approved clauses A to J of the Villages Plan.","category":"Housing & Zoning"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Hastings Park Skateboard"):
			return `{"summary":"Council voted the skatepark renewal down.","category":"Climate & Parks"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Robotic Food Delivery"):
			return `{"summary":"The pilot won final approval from council.","category":"Transit & Streets"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Community Centres"):
			return `{"summary":"Council looked at preparing community centres for use after a disaster, 7-3.","category":"Safety & Emergency"}`
		case has("CIVIC-BRIEF SUMMARY") && has("Journey Towards"):
			return `{"summary":"Council unanimously endorsed the active transportation network.","category":"Transit & Streets"}`
		case has("CIVIC-BRIEF SUMMARY"):
			return civicTookUpAnswer(body)
		case has("CIVIC-BRIEF CHECK"):
			return `{"verdict":"pass","reason":"The summary describes the item and states nothing the facts lack."}`
		case has("CIVIC-BRIEF TRANSLATE"):
			_, user := civicMessages(body)
			return "Resumen en español. " + user
		case has("CIVIC-BRIEF SCRIPT"):
			return "Council met often this year. Items with several votes point to the minutes."
		}
		return "unexpected prompt"
	}
	tags := engineFixture(t, "ollama-tags.json")
	shows := map[string][]byte{model: engineFixture(t, "ollama-show-qwen4-35b-a3b.json")}
	engines := map[string]*StubEngine{}
	agentOut := map[string]*lockedBuffer{}
	var ownerKey string
	for _, box := range []string{"alpha", "beta", "warden"} {
		eng := NewStubEngine(tags, shows)
		eng.Answer = answer
		eng.Fail = failFirst
		if box == "warden" {
			eng.Answer = func([]byte) string { return civicChatter }
			eng.Fail = nil
		}
		t.Cleanup(eng.Close)
		engines[box] = eng
		out := &lockedBuffer{}
		agentOut[box] = out
		env := agent.Env{
			ConfigPath: filepath.Join(t.TempDir(), "config.json"),
			Out:        out,
			EngineURL:  eng.URL,
			Hardware: func(context.Context) (proto.Hardware, error) {
				return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
			},
			Hostname:  func() string { return box + "-host" },
			PollEvery: 50 * time.Millisecond,
			PingEvery: time.Hour,
			Silence:   time.Hour,
			KeepAlive: agent.DefaultKeepAlive,
		}
		k := enroll(t, s, newLink(t, s.addr).url(), box, model, env, out)
		if box == "alpha" {
			ownerKey = k // a box owner key may publish to the showcase
		}
		runAgent(t, env)
		waitFor(t, box+" online", 10*time.Second, func() bool { return s.hub.Online(box) })
	}

	outDir := t.TempDir()
	printed := runCivicBrief(t, civicEnv(ownerKey), "--city-json", civicRowsFile, "--minutes-map", civicMinutesFile,
		"--out", outDir, "--base-url", s.url+"/v1", "--model", model, "--workers", "4", "--top", "15", "--backoff", "0.05",
		"--languages", "es", "--exclude-box", "warden", "--publish", "--showcase-url", s.url+"/api/showcase")
	out, raw, page := readCivic(t, outDir)
	if n := len(engines["warden"].Requests()); n != 0 || strings.Contains(page, "Queue ready") {
		t.Errorf("warden's engine got %d requests with --exclude-box warden, want none", n)
	}
	delete(engines, "warden")
	for name, txt := range map[string]string{"output": printed, "JSON": raw, "page": page, "gateway log": logs.String(),
		"alpha agent's output": agentOut["alpha"].String(), "beta agent's output": agentOut["beta"].String()} {
		if strings.Contains(txt, ownerKey) {
			t.Errorf("the %s holds the key", name)
		}
	}
	for _, prompt := range []string{"CIVIC-BRIEF", "1405 Main Street", "Council took up"} {
		if strings.Contains(logs.String(), prompt) {
			t.Errorf("the gateway log holds prompt or answer text %q", prompt)
		}
	}
	checkCivicLedger(t, items, out, page)

	text := html.UnescapeString(page)
	for _, draft := range []string{"was defeated", "approved a plan for small rapid shelter", "after a disaster, 7-3",
		"approved clauses A to J", "skatepark renewal down", "won final approval", "unanimously endorsed"} {
		if strings.Contains(text, draft) {
			t.Errorf("the page shows the held draft %q", draft)
		}
	}
	held := map[string]string{
		"18874-11381": "defeated", // several votes, and the draft gives an outcome
		"18821-11599": "approved", // one vote that lost, and the draft says it passed
		"18828-11660": "tally",    // one vote, and the draft gives its tally, right as it is (D1)
		"18824-12057": "endorsed", // one vote that carried, and the draft says so (D1)
		"18793-11892": "approved", // one vote that lost, under a heading that reads "Motion as Approved"
		"18821-11600": "voted",    // several votes, and the draft says council voted it down
		"18821-11602": "approval", // several votes, and the draft says it won approval
	}
	var drafts []string
	checked := 0
	for _, it := range out.Items {
		sum := it.Summary
		if sum == nil {
			t.Errorf("item %s has no summary", it.ID)
			continue
		}
		if why, ok := held[it.ID]; ok {
			if sum.Status != "held" || !strings.Contains(strings.ToLower(sum.HeldReason), why) {
				t.Errorf("item %s: summary %q, held reason %q, want held for %q", it.ID, sum.Status, sum.HeldReason, why)
			}
			if !regexp.MustCompile(`<div class="summary" data-item="` + regexp.QuoteMeta(it.ID) + `" data-status="held">`).MatchString(page) {
				t.Errorf("item %s: the page does not mark its summary held", it.ID)
			}
			drafts = append(drafts, sum.Draft)
		} else if sum.Status != "ok" || sum.Text != civicTookUp(it.Heading) || sum.Category == "" || sum.Node == "" {
			t.Errorf("item %s: summary %+v, want ok, with its text, category and box", it.ID, sum)
		} else if v := sum.Verify; v == nil || v.Verdict != "pass" || !v.CrossBox || v.Node == sum.Node || (v.Node != "alpha" && v.Node != "beta") {
			t.Errorf("item %s: summary by %s, check %+v, want it passed on the other box", it.ID, sum.Node, v)
		} else {
			checked++
		}
		if len(it.Translations) == 0 {
			t.Errorf("item %s has no translation entry", it.ID)
		}
		for lang, tr := range it.Translations {
			if (sum.Status == "held") != (tr.Status == "held") {
				t.Errorf("item %s in %s: translation %q for a summary %q", it.ID, lang, tr.Status, sum.Status)
			}
		}
	}
	if len(drafts) != len(held) {
		t.Fatalf("held drafts %q, want %d", drafts, len(held))
	}

	// Each shown summary was checked on the box that did not write it, and the page says how many
	// were checked where (F5). Without --script the run asks for no year-in-review script.
	if out.AI == nil || out.AI.ChecksOtherBox != checked || out.AI.ChecksSameBox != 0 || checked != len(items)-len(held) {
		t.Errorf("checks on another box and on the same box: JSON %+v, %d shown summaries passed on the other box, want %d and 0",
			out.AI, checked, len(items)-len(held))
	}
	if want := fmt.Sprintf("A second call checked %d summaries against the facts computed from the City's data: %d on a box other than the one "+
		"that wrote them and 0 on the same box.", checked, checked); !strings.Contains(text, want) {
		t.Errorf("the page lacks %q", want)
	}
	if out.Script != nil {
		t.Errorf("year-in-review script %+v without --script, want none", out.Script)
	}

	// One system prompt for every summary, and facts with no decision or tally (D1). The engines
	// are Ollama with a thinking model: every summary reaches Ollama's native chat with thinking
	// off, and no request carries a field that would send it to the OpenAI-compatible API, where
	// Ollama leaves thinking on (D3).
	prompts := map[string]bool{}
	for box, eng := range engines {
		for _, r := range eng.Requests() {
			if bytes.Contains(r.Body, []byte("CIVIC-BRIEF SCRIPT")) {
				t.Errorf("box %s got a script request", box)
			}
			if bytes.Contains(r.Body, []byte("CIVIC-BRIEF CHECK")) && (r.Path != "/api/chat" || bytes.Contains(r.Body, []byte("chat_template_kwargs")) ||
				!bytes.Contains(r.Body, []byte(`"think":false`))) {
				t.Errorf("box %s got a check on %s (%d bytes), want Ollama's native /api/chat with thinking off", box, r.Path, len(r.Body))
			}
			if !bytes.Contains(r.Body, []byte("CIVIC-BRIEF SUMMARY")) {
				continue
			}
			if r.Path != "/api/chat" || bytes.Contains(r.Body, []byte("chat_template_kwargs")) {
				t.Errorf("box %s got a summary on %s (%d bytes), want Ollama's native /api/chat with thinking off", box, r.Path, len(r.Body))
			}
			var req struct {
				Think    *bool `json:"think"`
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			if json.Unmarshal(r.Body, &req) != nil || len(req.Messages) < 2 {
				t.Errorf("box %s got a summary request it cannot read", box)
				continue
			}
			if req.Think == nil || *req.Think {
				t.Errorf("box %s got a summary with think %v, want false", box, req.Think)
			}
			prompts[req.Messages[0].Content] = true
			for _, field := range []string{`"decision"`, `"tally_for_against"`, `"counts"`, `"opposed"`} {
				if strings.Contains(req.Messages[1].Content, field) {
					t.Errorf("box %s got summary facts with %s: %s", box, field, req.Messages[1].Content)
				}
			}
		}
	}
	if len(prompts) != 1 {
		t.Errorf("summary requests carry %d system prompts, want one for every item", len(prompts))
	}

	// The engine failed the first Active Transportation summary once; the script asked again. Every
	// other item was asked for once.
	calls := civicSummaryCalls(t, engines)
	if failed.Load() != 1 || len(calls) != len(items) {
		t.Errorf("summary requests %v for %d items, engine failures %d, want one key per item and one failure", calls, len(items), failed.Load())
	}
	for k, n := range calls {
		want := 1
		if strings.Contains(k, "Active Transportation") {
			want = 2
		}
		if n != want {
			t.Errorf("summary of %q requested %d times, want %d", k, n, want)
		}
	}

	served := -int(failed.Load()) // the engine answered every request but the one it failed
	for box, eng := range engines {
		for _, r := range eng.Requests() {
			served++
			if strings.Contains(string(r.Body), ownerKey) || strings.Contains(fmt.Sprint(r.Header), ownerKey) {
				t.Errorf("box %s's engine got the key", box)
			}
			if bytes.Contains(r.Body, []byte("CIVIC-BRIEF TRANSLATE")) {
				for _, d := range drafts {
					if bytes.Contains(r.Body, []byte(d)) {
						t.Errorf("box %s got a held draft to translate: %q", box, d)
					}
				}
			}
		}
	}
	credited := map[string]int{}
	total := 0
	for _, c := range out.Credits {
		credited[c.Box] = c.Tasks
		total += c.Tasks
	}
	if total != served || credited["alpha"] == 0 || credited["beta"] == 0 {
		t.Errorf("credits %v (%d tasks), engines served %d calls", credited, total, served)
	}
	for _, box := range []string{"alpha", "beta"} {
		if !strings.Contains(page, `data-box="`+box+`"`) {
			t.Errorf("the page does not credit %s", box)
		}
	}

	resp, err := fetch(t, http.MethodGet, s.url+"/api/showcase/civic-brief/preview", nil)
	if err != nil {
		t.Fatal(err)
	}
	published, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(published) != page {
		t.Errorf("showcase preview: %d, %d bytes, want the page's %d bytes", resp.StatusCode, len(published), len(page))
	}
	var list []struct {
		ID        string `json:"id"`
		ItemCount int    `json:"item_count"`
		Nodes     []struct {
			Box string `json:"box"`
		} `json:"nodes"`
	}
	s.api(t, http.MethodGet, "/api/showcase", nil, nil, &list)
	if len(list) != 1 || list[0].ID != "civic-brief" || list[0].ItemCount != 15 || len(list[0].Nodes) != 2 {
		t.Errorf("showcase list %+v, want civic-brief with 15 items and 2 boxes", list)
	}
}

// civicGuardDriver loads examples/civic-brief.py as a module, builds the ledger from the fixture
// and answers each case on stdin with the guard's reason: "" when the guard lets the text
// through, and null when the script has no guard for the case. A case names a fixture item by
// its ID, or gives an item of the City's export outside the fixture (made): its heading, date,
// meeting type and votes, which the driver turns into rows for the script to group.
const civicGuardDriver = `
import importlib.util, json, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location("civic_brief", sys.argv[1])
cb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cb)
ledger = cb.build_ledger(cb.load_rows(Path(sys.argv[2])), {})
items = {it["id"]: it for it in ledger["items"]}

def made(d):
    rows = []
    for number, decision, favour, opposed in d["votes"]:
        for n, vote in ((favour, "In Favour"), (opposed, "In Opposition")):
            for k in range(n):
                rows.append({"meeting_id": d["meeting"], "vote_number": number, "agenda_description": d["heading"],
                             "vote_date": d["date"], "vote_start_date_time": d["date"] + "T18:00:00+00:00", "vote": vote,
                             "decision": decision, "vote_detail_id": f"{number}-{vote}-{k}", "meeting_type": d.get("type", "Council")})
    return cb.build_ledger(rows, {})["items"][0]

def item(case):
    if case.get("made"):
        return made(case["made"])
    return items[case["item"]] if case.get("item") else None

def answer(case):
    kind = case.get("kind") or ("script" if case.get("cards") or case.get("made_cards") else "summary")
    if kind == "summary":
        return cb.guard_summary(item(case), case["text"])
    if kind == "cut":
        guard = getattr(cb, "cut_reason", None)
        return guard(case["text"]) if guard else None
    if kind == "translation":
        guard = getattr(cb, "translation_reason", None)
        return guard(case["source"], case["text"], case["lang"], item(case)) if guard else None
    cards = [items[i] for i in case.get("cards") or []] + [made(d) for d in case.get("made_cards") or []]
    facts_of = getattr(cb, "script_facts", None)
    if facts_of is None:
        return None
    facts = facts_of(ledger, cards)
    facts.update(case.get("facts") or {})
    try:
        return cb.guard_script(case["text"], cards, facts)
    except TypeError:
        return None

json.dump([answer(c) for c in json.load(sys.stdin)], sys.stdout)
`

// civicMade is an item of the City's export outside the fixture, as the guard driver builds it:
// each vote is its number, decision, and counts in favour and in opposition.
type civicMade struct {
	ID      string  `json:"-"`
	Meeting int     `json:"meeting"`
	Heading string  `json:"heading"`
	Date    string  `json:"date"`
	Type    string  `json:"type"`
	Votes   [][]any `json:"votes"`
}

// civicGuardCase is one text for the guard. Kind is summary (the default), script (when Cards or
// MadeCards are set), cut (an answer that may stop mid-sentence) or translation (Text in Lang
// against its English Source). Item or Made is the item a summary or translation is of; Facts
// replaces figures of the script's facts. Held says whether the guard must hold the text, and Why
// names a word its reason must hold.
type civicGuardCase struct {
	Kind      string         `json:"kind,omitempty"`
	Item      string         `json:"item,omitempty"`
	Made      *civicMade     `json:"made,omitempty"`
	Cards     []string       `json:"cards,omitempty"`
	MadeCards []*civicMade   `json:"made_cards,omitempty"`
	Facts     map[string]any `json:"facts,omitempty"`
	Lang      string         `json:"lang,omitempty"`
	Source    string         `json:"source,omitempty"`
	Text      string         `json:"text"`
	Held      bool           `json:"-"`
	Why       string         `json:"-"`
}

// civicMadeItem builds an item of the City's export with one vote, or several when more are given.
func civicMadeItem(id, heading, date, meetingType string, votes ...[]any) *civicMade {
	meeting, _ := strconv.Atoi(strings.Split(id, "-")[0])
	return &civicMade{ID: id, Meeting: meeting, Heading: heading, Date: date, Type: meetingType, Votes: votes}
}

// TestCivicBriefGuard runs the script's guard (A2) on summaries of fixture items and on
// year-in-review scripts. A summary of any item, one vote or several, gets no outcome word,
// paraphrase or tally: the page shows the outcome the code computed beside it (edit D1 of 14:02,
// kept: ledger, Fixes after the rerun).
// Words of the heading the summary copies, address ranges and phrases such as "carried out" or
// "carrying capacity" hold nothing; a number the heading lacks holds the summary (F4). A script
// sentence that names an item with several votes gets no outcome either. civicRerunCases adds the
// texts Sev's 13:58 rerun put on the page (F1 to F4, F6, F7) and those the review of the fixes
// found passing (R1 to R4, N5, N6).
func TestCivicBriefGuard(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	const (
		mainQuebec = "18874-11381" // several votes
		emptyHomes = "18824-12049" // several votes: a referral carried, the tax undecided
		fortes     = "18828-11644" // several votes, and the heading reads "Carrying on Joe Fortes' Legacy"
		villages   = "18793-11892" // Lost 1-10, and the heading reads "Motion as Approved (Clauses A to J)"
		shelter    = "18821-11599" // Lost 3-7
		waste      = "18821-11607" // Lost 4-4, and the City files the same motion under a second heading
		centres    = "18828-11660" // Carried 7-3
		hastings   = "18874-11387" // Carried Unanimously 8-0, at 15-27 West Hastings and 8-36 West Cordova
		transport  = "18824-12057" // Carried Unanimously 8-0
	)
	cases := []civicGuardCase{
		// A one-vote item whose heading holds an outcome word (review D1).
		{Item: villages, Text: "Council approved clauses A to J.", Held: true, Why: "approved"},
		{Item: villages, Text: "Council APPROVED the Villages Plan, 10-1.", Held: true},
		{Item: villages, Text: "Council took up the Motion as Approved (Clauses A to J) of the Villages Plan.", Held: false},
		{Item: shelter, Text: "Council backed the motion 7-3.", Held: true, Why: "tally"},
		// A one-vote item's summary states no outcome and no tally, even the right ones (edit D1 of 14:02).
		{Item: villages, Text: "Council voted on the Motion as Approved (Clauses A to J), and it lost 1-10.", Held: true, Why: "lost"},
		{Item: shelter, Text: "The motion lost 3-7.", Held: true, Why: "lost"},
		{Item: shelter, Text: "Council looked at small rapid shelter systems, 3-7.", Held: true, Why: "tally"},
		{Item: transport, Text: "Council endorsed the network plan.", Held: true, Why: "endorsed"},
		{Item: centres, Text: "Council looked at how community centres could serve after a disaster.", Held: false},
		// Split and noun forms of the outcome words (review D2).
		{Item: mainQuebec, Text: "Council voted it down.", Held: true, Why: "voted ... down"},
		{Item: mainQuebec, Text: "Council voted the rezoning down.", Held: true, Why: "voted ... down"},
		{Item: mainQuebec, Text: "Council gave the rezoning final approval.", Held: true, Why: "approval"},
		{Item: mainQuebec, Text: "The rezoning won passage.", Held: true, Why: "passage"},
		{Item: mainQuebec, Text: "The plan saw its adoption by council.", Held: true, Why: "adoption"},
		{Item: mainQuebec, Text: "The rezoning met rejection.", Held: true, Why: "rejection"},
		{Item: mainQuebec, Text: "The amendment ended in failure.", Held: true, Why: "failure"},
		{Item: shelter, Text: "Council turned the motion down.", Held: true, Why: "turned ... down"},
		{Item: centres, Text: "Council voted the plan down, 7-3.", Held: true, Why: "voted ... down"},
		{Item: centres, Text: "Council looked at a plan to tear down and rebuild one centre.", Held: false},
		// Paraphrased outcomes on items with several votes (review D7).
		{Item: mainQuebec, Text: "The amendment fell.", Held: true, Why: "fell"},
		{Item: mainQuebec, Text: "The proposal fell short of a majority.", Held: true, Why: "fell"},
		{Item: mainQuebec, Text: "Council voted against the rezoning.", Held: true, Why: "voted against"},
		{Item: mainQuebec, Text: "Council supported the rezoning six to two.", Held: true, Why: "six to two"},
		{Item: mainQuebec, Text: "The rezoning succeeded.", Held: true, Why: "succeeded"},
		{Item: mainQuebec, Text: "Council refused the rezoning.", Held: true, Why: "refused"},
		{Item: mainQuebec, Text: "The rezoning went ahead.", Held: true, Why: "went ahead"},
		{Item: mainQuebec, Text: "Council agreed to the rezoning.", Held: true, Why: "agreed"},
		{Item: emptyHomes, Text: "Council referred the tax increase to staff for analysis.", Held: true, Why: "referred"},
		{Item: emptyHomes, Text: "Council looked at tripling the Empty Homes Tax and at stronger protections.", Held: false},
		// The same motion under two headings of one meeting (review D5).
		{Item: waste, Text: "The motion lost 4-4.", Held: true},
		{Item: waste, Text: "Council looked at how waste collection could adapt as the city grows.", Held: false},
		// Look-alikes that state no outcome (review D6).
		{Item: hastings, Text: "Council took up the rezonings of 15-27 West Hastings Street and 8-36 West Cordova Street.", Held: false},
		{Item: hastings, Text: "Council approved the rezonings of 15-27 West Hastings Street and 8-36 West Cordova Street, 8-0.", Held: true, Why: "approved"},
		{Item: mainQuebec, Text: "Staff carried out a study of the Main Street site.", Held: false},
		{Item: mainQuebec, Text: "The Main Street rezoning was carried over from an earlier meeting.", Held: false},
		{Item: mainQuebec, Text: "The Quebec Street site has carrying capacity for more homes.", Held: false},
		{Item: fortes, Text: "Council discussed an amendment on swimming lessons, carrying on Joe Fortes' legacy.", Held: false},
		// An age or a span of years is no tally, and a number the heading lacks holds the summary (F4).
		{Item: mainQuebec, Text: "The Main Street plan covers children aged 6-12.", Held: true, Why: "number"},
		{Item: centres, Text: "The community centres plan would be phased in over 5-10 years.", Held: true, Why: "number"},
		// The guard still holds what it held before.
		{Item: mainQuebec, Text: "The motion carried over the objections of two councillors.", Held: true, Why: "carried"},
		{Item: mainQuebec, Text: "The rezoning was not approved.", Held: true, Why: "approved"},
		{Item: centres, Text: "The plan was not approved.", Held: true, Why: "approved"},
		{Item: centres, Text: "With no debate council approved the plan 7-3.", Held: true, Why: "approved"},
		{Item: fortes, Text: "The motion on Joe Fortes' legacy was carried.", Held: true, Why: "carried"},
		{Item: transport, Text: "Council endorsed the network plan 8-0.", Held: true, Why: "endorsed"},
		// The year-in-review script (review D8).
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council met six times. The Empty Homes Tax increase was defeated.", Held: true, Why: "defeated"},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "The rezoning at Main and Quebec was voted down.", Held: true, Why: "voted down"},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council took up the Empty Homes Tax; the minutes hold the decision.", Held: false},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council approved the active transportation network 8-0.", Held: false},
	}
	cases = append(cases, civicRerunCases(mainQuebec, emptyHomes, waste)...)
	in, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), py, "-I", "-c", civicGuardDriver, //nolint:gosec // G204: test runs local repo example script
		filepath.Join("..", "..", "examples", "civic-brief.py"), civicRowsFile)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("guard driver: %v\n%s", err, stderr.String())
	}
	var reasons []*string
	if err := json.Unmarshal(out, &reasons); err != nil || len(reasons) != len(cases) {
		t.Fatalf("guard driver answered %q (%v), want %d reasons", out, err, len(cases))
	}
	for i, c := range cases {
		on := c.Item
		if c.Made != nil {
			on = c.Made.ID
		}
		switch {
		case c.Kind == "translation":
			on = c.Lang + " translation of " + on
		case c.Kind == "cut":
			on = "an answer"
		case on == "":
			names := slices.Clone(c.Cards)
			for _, m := range c.MadeCards {
				names = append(names, m.ID)
			}
			on = "script over " + strings.Join(names, ", ")
		}
		r := reasons[i]
		switch {
		case r == nil:
			t.Errorf("%s: %q: the script has no guard for it", on, c.Text)
		case (*r != "") != c.Held:
			t.Errorf("%s: %q: held %v (%q), want held %v", on, c.Text, *r != "", *r, c.Held)
		case c.Held && !strings.Contains(strings.ToLower(*r), c.Why):
			t.Errorf("%s: %q: reason %q, want it to name %q", on, c.Text, *r, c.Why)
		}
	}
}

// civicRerunCases are the texts the three checks of Sev's 13:58 rerun found on the page, word for
// word, with the items of the City's export they were written for, and texts that must still pass.
func civicRerunCases(mainQuebec, emptyHomes, waste string) []civicGuardCase {
	var (
		capitalF = civicMadeItem("18912-11842", "2027-2030 Capital Plan - Amendment Add F (different from previous F's)", "2026-07-16", "Council",
			[]any{"11842", "Lost", 4, 6})
		odpLate = civicMadeItem("18805-11463", "1. City of Vancouver Official Development Plan - Extend past 10 pm to complete speakers", "2026-03-10",
			"Public Hearing", []any{"11463", "Lost", 6, 4})
		lateVote = civicMadeItem("18870-11362", "Vote to extend the meeting past 10 pm to complete the remainder of the agenda", "2026-02-03",
			"Public Hearing", []any{"11362", "Lost", 8, 2})
		livingWage = civicMadeItem("18818-11306", "Good Pay for Good People's Work: Recertifying Vancouver as a Living Wage Employer", "2026-01-21",
			"Policy & Strategic Priorities", []any{"11306", "Lost", 4, 7})
		patiosE = civicMadeItem("18908-11756", "Continuing the Success of the Granville Street Pedestrian Zone Pilot and Temporary Patios throughout the City - Amendment to E",
			"2026-07-02", "Special Council", []any{"11756", "Lost", 3, 7})
		patiosRef = civicMadeItem("18908-11757", "Continuing the Success of the Granville Street Pedestrian Zone Pilot and Temporary Patios throughout the City - Referral Motion",
			"2026-07-02", "Special Council", []any{"11757", "Lost", 2, 7})
		prior = civicMadeItem("18873-11403", "Item 4. CD-1 (915) Text Amendment: 450-496 Prior Street, 550 Malkin Avenue and 1002 Station Street", "2026-02-19",
			"Public Hearing", []any{"11403", "Carried Unanimously", 7, 0})
		growth = civicMadeItem("18789-11587", "RR1. 2026 Financing Growth Update: Bill 16 Compliance Update to Density Bonus Provisions & Inclusionary Zoning",
			"2026-05-05", "Council", []any{"11587", "Carried Unanimously", 11, 0})
		seawalk = civicMadeItem("18790-11629", "Lease of a Portion of the Coal Harbour Seawalk, Adjacent to 333 Menchions Mews", "2026-05-19", "Council",
			[]any{"11629", "Carried Unanimously", 11, 0})
		barclay     = civicMadeItem("18890-11476", "5. CD-1 Rezoning: 2028-2038 Barclay Street", "2026-03-12", "Public Hearing", []any{"11476", "Carried", 8, 1})
		capitalAddF = civicMadeItem("18912-11839", "2027-2030 Capital Plan - Amendment Add F", "2026-07-16", "Council", []any{"11839", "Lost", 4, 6})
		west41st    = civicMadeItem("18803-11431", "Item 4. CD-1 (878) Text Amendment: 357-475 West 41st Avenue", "2026-02-26", "Public Hearing",
			[]any{"11431", "Carried Unanimously", 6, 0})
		broadway = civicMadeItem("18912-11820", "CD-1 Rezoning: 365-395 West Broadway", "2026-07-16", "Council", []any{"11820", "Carried Unanimously", 11, 0})
		west3rd  = civicMadeItem("18790-11626", "CD-1 Rezoning: 1500-1580 West 3rd Avenue", "2026-05-19", "Council", []any{"11626", "Lost", 2, 7})
		cleaning = civicMadeItem("18824-12047", "Report 4. 2027-2029 Street Cleaning Grant Program", "2026-12-02", "Policy & Strategic Priorities",
			[]any{"12047", "Carried Unanimously", 9, 0})
		west8th = civicMadeItem("18790-11635", "Vancouver ODP Amendment and CD-1 Rezoning: 1745 West 8th Avenue", "2026-05-19", "Council",
			[]any{"11635", "Carried Unanimously", 11, 0})
		digital = civicMadeItem("18829-11790", "Motion 5. Addressing the Risks of Digital Infrastructure", "2026-07-15", "City Finance & Services",
			[]any{"11790", "Lost", 3, 7})
		burrard = civicMadeItem("18870-11360", "Amendment - 3. CD-1 Rezoning: 1402-1462 Burrard Street, 1401-1451 Hornby Street and 900 Pacific Street",
			"2026-02-03", "Public Hearing", []any{"11360", "Lost", 2, 8})
		pools = civicMadeItem("18824-12045", "Motion 2. Ending the Pools Reservation System", "2026-12-02", "Policy & Strategic Priorities",
			[]any{"12045", "Lost", 4, 6}, []any{"12046", "Lost", 1, 8})
		outstanding = civicMadeItem("18786-11447", "Outstanding Council Motions Update - AMENDMENT", "2026-03-10", "Council", []any{"11447", "Lost", 4, 7})
		villages3   = civicMadeItem("18793-11891", "UB3. Villages Planning Program - Villages Plan, City-initiated Rezoning and Vancouver Official Development Plan Amendments - Amendment 3",
			"2026-07-28", "Council", []any{"11891", "Lost", 3, 7})
		plebiscite = civicMadeItem("18914-11939", "1. Public Safety Plebiscite - Amendment", "2026-08-14", "Special Council", []any{"11939", "Lost", 1, 7})
		villagesA2 = civicMadeItem("18793-11888", "UB3. Villages Planning Program - Villages Plan, City-initiated Rezoning and Vancouver Official Development Plan Amendments - Amendment to Amendment 2",
			"2026-07-28", "Council", []any{"11888", "Lost", 4, 7})
		villagesA1 = civicMadeItem("18793-11887", "UB3. Villages Planning Program - Villages Plan, City-initiated Rezoning and Vancouver Official Development Plan Amendments - Amendment to the Amendment 1",
			"2026-07-28", "Council", []any{"11887", "Lost", 4, 7})
		moreThanZero = civicMadeItem("18822-11713", "Motion 5. More than Zero: Integrity and Accountability for Staff and Department Changes", "2026-06-03",
			"Policy & Strategic Priorities", []any{"11713", "Lost", 3, 7})
		smithe = civicMadeItem("18872-11398", "CD-1 (519) Text Amendment and Gaming Control Act Approval: 39-65 Smithe Street - Amendment", "2026-02-17",
			"Public Hearing", []any{"11398", "Lost", 4, 6})
		capitalF2 = civicMadeItem("18912-11840", "2027-2030 Capital Plan - Amendment - Add F (different from previous amendment)", "2026-07-16", "Council",
			[]any{"11840", "Lost", 4, 7})
		hastingsRef = civicMadeItem("18786-11442", "CD-1 Rezoning: (i) 1030-1070 East Hastings Street, (ii) 1115-1129 East Hastings Street & 360 Glen Drive "+
			"and (iii) 1168-1182 East Hastings Street - FINAL AMENDED REFERRAL MOTION", "2026-03-10", "Council", []any{"11442", "Carried Unanimously", 8, 0})
		hallOfFame = civicMadeItem("18790-11628", "Showcasing British Columbia's Sporting Legacy During FIFA World Cup 2026 by Temporarily Hosting the BC "+
			"Sports Hall of Fame at Vancouver City Hall", "2026-05-19", "Council", []any{"11628", "Carried Unanimously", 10, 0})
		renters = civicMadeItem("18793-11886", "UB2. Renewed Renters' Office for Vancouver Residents - Original Motion", "2026-07-28", "Council",
			[]any{"11886", "Lost", 4, 7})
	)
	const script = "Vancouver City Council held 63 meetings between January 13 and December 2, 2026, reviewing over 500 agenda items. " +
		"Housing and zoning dominated the discussion with 279 items, while community culture and safety each saw 40-48 votes. " +
		"The council recorded 553 roll-call votes and 6,061 individual votes. While many motions were lost or carried unanimously, " +
		"several key decisions remain pending in the official minutes. Specifically, the motion to triple the empty homes tax, proposals to " +
		"end the pools reservation system, and amendments to align building codes with provincial standards all require residents to check " +
		"the minutes for final outcomes. Additionally, discussions on digital infrastructure risks, expanding temporary patios citywide, and " +
		"various rezoning efforts for Burrard Street and West 3rd Avenue await official resolution. For a complete record of these critical " +
		"decisions affecting our city's future, please refer to the council minutes."
	year := map[string]any{
		"period": "2026-01-13 to 2026-12-02", "meetings": 63, "roll_call_votes": 553, "individual_votes": 6061, "agenda_items": 517,
		"items_with_several_votes": 23, "decisions_by_roll_call": map[string]int{"Carried": 101, "Carried Unanimously": 379, "Lost": 73},
		"items_by_category": map[string]int{"Housing & Zoning": 279, "Community & Culture": 48, "Budget & Grants": 44, "Safety & Emergency": 40},
	}
	cards := []*civicMade{digital, patiosE, patiosRef, burrard, west3rd, pools}
	sentence := func(i int) string { return regexp.MustCompile(`(?:[^.]|\.\d)+\.`).FindAllString(script, -1)[i] }
	return []civicGuardCase{
		// F2: past-tense acts and "will" on items that Lost or have several votes.
		{Made: capitalF, Text: "Amended the 2027-2030 Capital Plan to add funding for a new project.", Held: true, Why: "amended"},
		{Made: odpLate, Text: "A public hearing extended the hours of the City of Vancouver Official Development Plan meeting past 10 pm to allow more speakers.",
			Held: true, Why: "extended"},
		{Made: lateVote, Text: "The meeting was extended past 10 pm to complete the remaining agenda items.", Held: true, Why: "extended"},
		{Made: livingWage, Text: "Vancouver will consider recertifying its status as a living wage employer to ensure employees receive fair compensation.",
			Held: true, Why: "will consider"},
		{Item: waste, Text: "Vancouver will evaluate its waste collection system to ensure it can adapt as the city grows.", Held: true, Why: "will evaluate"},
		{Item: "18821-11611", Text: "Vancouver will evaluate its waste collection system to ensure it can adapt as the city grows.", Held: true, Why: "will evaluate"},
		{Item: waste, Text: "Council is going to look at how waste collection adapts as the city grows.", Held: true, Why: "going to"},
		{Made: livingWage, Text: "A motion on recertifying Vancouver as a living wage employer.", Held: false},
		{Made: lateVote, Text: "A vote on extending the meeting past 10 pm to complete the agenda.", Held: false},
		// F2: a heading that names an amendment or a referral wants a summary that names it.
		{Made: patiosE, Text: "A special council meeting to continue the Granville Street Pedestrian Zone Pilot and expand temporary patios citywide.",
			Held: true, Why: "amendment"},
		{Made: patiosRef, Text: "A motion to continue the Granville Street Pedestrian Zone pilot and expand temporary patios citywide.", Held: true, Why: "referral"},
		{Made: patiosE, Text: "An amendment to clause E of the motion on the Granville Street Pedestrian Zone Pilot and Temporary Patios.", Held: false},
		{Made: patiosRef, Text: "A referral of the motion on continuing the Granville Street Pedestrian Zone Pilot and Temporary Patios.", Held: false},
		// F1: a summary of another item, or another program's text, shares no word with its heading.
		{Made: prior, Text: "Council reviewed the 2026 Financing Growth Update, covering how Bill 16 provincial requirements are being implemented " +
			"through compliance with density bonus provisions and inclusionary zoning.", Held: true, Why: "heading"},
		{Made: growth, Text: civicChatter, Held: true, Why: "heading"},
		{Made: prior, Text: "Council considered a text amendment to the CD-1 zoning of 450-496 Prior Street, 550 Malkin Avenue and 1002 Station Street.", Held: false},
		// F4: a number, an address read as a span, or a name the heading and the facts lack.
		{Made: seawalk, Text: "Council considered the lease of a portion of the Coal Harbour Seawalk, which is located adjacent to 33", Held: true, Why: "33"},
		{Made: seawalk, Text: "Council considered the lease of a portion of the Coal Harbour Seawalk, adjacent to 333 Menchions Mews.", Held: false},
		{Made: barclay, Text: "A public hearing was held for a rezoning proposal for Barclay Street from 2028 to 2038.", Held: true, Why: "2028-2038"},
		{Made: barclay, Text: "A public hearing took up a rezoning of 2028-2038 Barclay Street.", Held: false},
		{Made: west41st, Text: "The City Council held a public hearing to consider text amendments for the development permit number 357-475 located at " +
			"357-475 West 41st Avenue.", Held: true, Why: "357-475"},
		{Made: capitalAddF, Text: "Council considered Amendment Add F to the 2027-2030 Five-Year Financial Plan (Capital Plan), which proposes changes to the " +
			"city's capital spending priorities and projects.", Held: true, Why: "five-year"},
		{Made: broadway, Text: "Council considered a rezoning application to redevelop the properties at 365-395 West Broadway under the Cambie Corridor " +
			"(CD-1) zoning regulations.", Held: true, Why: "cambie"},
		{Item: "18922-11878", Text: "The city council held a public hearing to discuss proposed amendments to the Downtown Vancouver Official Community Plan " +
			"affecting specific addresses on Dunsmuir, Richards, West Georgia, and Seymour Streets.", Held: true, Why: "downtown"},
		{Made: west3rd, Text: "The agenda included a rezoning proposal for the area between 1500 and 1580 West 3rd Avenue.", Held: false},
		{Made: cleaning, Text: "The City Council reviewed the proposal for a new street cleaning grant program scheduled to operate from 2027 to 2029.", Held: false},
		{Made: west8th, Text: "Council considered an Official Development Plan amendment and CD-1 rezoning application for the site at 1745 West 8th Avenue.",
			Held: false},
		// F3: an answer that stops mid-sentence.
		{Kind: "cut", Text: "Council considered the lease of a portion of the Coal Harbour Seawalk, which is located adjacent to 33", Held: true, Why: "sentence"},
		{Kind: "cut", Text: "Want me to start it? (yes / hit START)", Held: true, Why: "sentence"},
		{Kind: "cut", Text: "Council considered the lease of a portion of the Coal Harbour Seawalk.", Held: false},
		{Kind: "cut", Text: `Council took up a motion titled "More than Zero."`, Held: false},
		// F6: the year-in-review script, sentence by sentence.
		{MadeCards: cards, Facts: year, Text: sentence(5), Held: true, Why: "await"},
		{MadeCards: cards, Facts: year, Text: sentence(3), Held: true, Why: "pending"},
		{MadeCards: cards, Facts: year, Text: sentence(1), Held: true, Why: "40-48 votes"},
		{MadeCards: cards, Facts: year, Text: script, Held: true},
		{MadeCards: cards, Facts: year, Text: sentence(0), Held: false},
		{MadeCards: cards, Facts: year, Text: sentence(2), Held: false},
		{MadeCards: cards, Facts: year, Text: "Housing and zoning led with 279 items, and council recorded 553 roll-call votes in 63 meetings.", Held: false},
		{MadeCards: cards, Facts: year, Text: "Council met in 64 meetings.", Held: true, Why: "64 meetings"},
		{Cards: []string{emptyHomes, mainQuebec}, MadeCards: cards, Facts: year,
			Text: "The empty homes tax and the pools reservation system had several votes; the minutes hold the decisions.", Held: false},
		// F7: translations, against their English.
		{Kind: "translation", Made: outstanding, Lang: "pa", Source: "The meeting updated on outstanding motions, focusing on amendments.",
			Text: "ਸਭਾ ਨੂੰ ਅੰਤਰਗਤ ਰਹਿਆ ਹਿੰਦਾ ਹੈ ਜਾਂ ਉਨ ਗੱਲਬਾਤਾਂ ਵਿੱਚ ਜਾਣਕਾਰੀ ਅਤੇ ਆਉਣ ਜਾਣਕਾਰੀ ਦਿੱਤੀ ਗਈ ਹੈ, ਜੋ ਸਹੀ ਕਰਨ ਵਾਲੇ ਤਬਾਕਾਲ ਦੇ ਵਿਕਾਰ ਦੇ ਵਿਚ ਮੰਦਰਾਲਾ" +
				strings.Repeat(" ਦੇ ਵਿਚ ਕੁੱਲ ਵਿਤਰਨ", 22) + " ਦ", Held: true, Why: "repeat"},
		{Kind: "translation", Made: villages3, Lang: "pa", Source: "The Council discussed the Villages Planning Program, which includes a Villages Plan, " +
			"city-initiated rezoning, and amendments to the Vancouver Official Development Plan.",
			Text: "ਵਿਲੇਜ਼ ਪਲੈਨਿੰਗ ਪੰਡਿਟ ਦੇ ਬਾਰੇ ਕਾਂਵੇਲ ਨੂੰ ਚਿਤਰਾਂ ਦਾ ਚਿਤਰਾਂ, ਕਿਹਾਗੇ ਜਿਨ੍ਹਾਂ ਨੂੰ ਕਿਤਾਬਚਾਰ ਕੇ ਦੌਰਾਨ ਕੀਤੇ ਗਏ ਸਨ, ਅਤੇ ਵਾਂਕਾਲਿੰਗ ਅਫਿਸਲ ਵਿਕਾਸ ਪੰਡਿਟ ਨੂੰ " +
				"ਮੌਕਿਆਂ ਦੇ ਮੌਕਿਆਂ ਦੇ ਅੰਦਰ ਆਉਣ ਦੀ ਕੇਂਦਰਿਤ ਕਰਨ ਦੀ" + strings.Repeat(" ਕੇਂਦਰਿਤ ਕਰਨ ਦੀ ਵਿੱਚ ਆਉਣ ਦੀ", 13) + " ਕੇਂਦਰਿਤ ਕਰਨ ਦੀ ਵਿ", Held: true, Why: "repeat"},
		{Kind: "translation", Item: "18922-11878", Lang: "pa", Source: "The city council held a public hearing to discuss proposed amendments to the " +
			"Downtown Vancouver Official Community Plan affecting specific addresses on Dunsmuir, Richards, West Georgia, and Seymour Streets.",
			Text: "ਦਿਨਟਾਵਫ਼ਲ ਵਿੱਕਤੀ ਕਾਂਸਿਵਲ ਹੋਈ ਸਾਕਤ ਵਿਤਰਨ ਕੇ ਬਾਰੇ ਪ੍ਰਤ੍ਹਾਵਕਾਂਕਾਂ ਦੇ ਮੌਕੇ上学中文翻译。", Held: true, Why: "script"},
		{Kind: "translation", Made: plebiscite, Lang: "tl", Source: "The agenda included an amendment related to the Public Safety Plebiscite for " +
			"discussion at a Special Council meeting.", Text: "Ang pagsusulat nito ay nagsisilbing isang ammendmента na kilala bilang Public Safety Plebiscite " +
			"na upang ipasa sa pagkakataon ng isang Epektibong Paggalang sa Kapital na Paggalang sa Kaalaman na Pagkakatao ayusin sa isang Special Council meeting.",
			Held: true, Why: "script"},
		{Kind: "translation", Made: villagesA2, Lang: "tl", Source: "Vancouver City Council considered amendments to the Villages Plan, including " +
			"city-initiated rezonings and Vancouver Official Development Plan changes.", Text: "Isinagawa ng Vancouver City Council ang pagpapasa ng " +
			"mga pagbabago sa Villages Plan, kabilang ang mga rezoning na inisyatibo ng lungsod at mga pagbabago sa Vancouver Official Development Plan.",
			Held: true, Why: "pagpapasa"},
		{Kind: "translation", Made: villagesA1, Lang: "zh-Hant", Source: "Vancouver City Council considered an amendment to the City-initiated rezoning " +
			"and Vancouver Official Development Plan related to the Villages Planning Program.",
			Text: "溫哥華市議會考慮了一項關於 Villages 計劃程序的城市主動重新分区及溫哥華官方發展計劃的修正案。", Held: true, Why: "区"},
		{Kind: "translation", Made: moreThanZero, Lang: "zh-Hant", Source: "The agenda included a motion to ensure integrity and accountability in staff " +
			"and department changes under the More than Zero initiative.",
			Text: "議程包括一项動議，確保在「多於零」倡議下的職員和部門變更中維持 Integrity 和 Accountability。", Held: true, Why: "项"},
		{Kind: "translation", Lang: "zh-Hant", Source: sentence(5),
			Text: "另外，關於數碼基建風險、全市範圍內擴充臨時露台，以及布林德街（Burrard Street）和西3街（West 3rd Avenue）多項重劃區議程嘅討論，均有待正式裁決。",
			Held: true, Why: "嘅"},
		{Kind: "translation", Lang: "tl", Source: sentence(0) + sentence(1),
			Text: "Nagdaos ang Vancouver City Council ng 63 pagpupulong sa pagitan ng January 13 at December 2, 2026, kung saan sinuri nila ang mahigit " +
				"500 item sa agenda. Ang pabahay at zonin ang nangingibabaw sa talakayan na may 279 na item, habang ang kultura at kaligtasan ng " +
				"komunidad ay nagkaroon naman ng tig-40 hanggang 48 boto", Held: true, Why: "sentence"},
		{Kind: "translation", Made: plebiscite, Lang: "es", Source: "The agenda included an amendment related to the Public Safety Plebiscite for " +
			"discussion at a Special Council meeting.", Text: "El orden del día incluyó una enmienda relacionada con el Plebiscito de Seguridad Pública " +
			"para su discusión en una reunión especial del Concejo.", Held: false},
		{Kind: "translation", Made: plebiscite, Lang: "es", Source: "The agenda included an amendment related to the Public Safety Plebiscite for " +
			"discussion at a Special Council meeting.", Text: "El Concejo aprobó una enmienda relacionada con el Plebiscito de Seguridad Pública " +
			"en una reunión especial.", Held: true, Why: "aprob"},
		{Kind: "translation", Made: plebiscite, Lang: "fa", Source: "The agenda included an amendment related to the Public Safety Plebiscite for " +
			"discussion at a Special Council meeting.", Text: "دستور کار شامل یک اصلاحیه مربوط به همه\u200cپرسی امنیت عمومی برای بحث و بررسی در یک جلسه ویژه شورا بود.",
			Held: false},
		{Kind: "translation", Made: pools, Lang: "zh-Hant", Source: "The agenda item discussed ending the pools reservation system.",
			Text: "議程項目討論了終止泳池預約系統。", Held: false},
		{Kind: "translation", Made: pools, Lang: "pa", Source: "The agenda item discussed ending the pools reservation system.",
			Text: "ਏਜੰਡਾ ਆਈਟਮ ਵਿੱਚ ਪੂਲਾਂ ਦੀ ਰਿਜ਼ਰਵੇਸ਼ਨ ਪ੍ਰਣਾਲੀ ਨੂੰ ਖਤਮ ਕਰਨ ਬਾਰੇ ਚਰਚਾ ਕੀਤੀ ਗਈ।", Held: false},
		{Kind: "translation", Item: emptyHomes, Lang: "tl", Source: "The council considered a motion to triple the empty homes tax and strengthen " +
			"protections for vacant properties.", Text: "Iniisip ng council ang isang motion na tatakarin nang tatlong ulit ang buwis sa mga bakanteng " +
			"bahay at palalakasin ang mga proteksyon para sa mga bakanteng ari-arian.", Held: false},
		{Kind: "translation", Item: emptyHomes, Lang: "tl", Source: "The council considered a motion to triple the empty homes tax.",
			Text: "Isinaalang-alang ng konseho ang mosyon na gawing tatlong ulit ang buwis sa mga bakanteng bahay mula 2027.", Held: true, Why: "2027"},

		// The review of the fixes (R2, N5): a heading's own title that holds the kind word does not
		// name the vote, and the kind can sit in any segment after the first.
		{Made: smithe, Text: "A public hearing was held for a text amendment and Gaming Control Act approval for 39-65 Smithe Street.", Held: true, Why: "amendment"},
		{Made: smithe, Text: "An amendment to the motion on the text amendment and Gaming Control Act approval for 39-65 Smithe Street.", Held: false},
		{Made: villages3, Text: "The Council discussed the Villages Planning Program, which includes a Villages Plan, city-initiated rezoning, and " +
			"amendments to the Vancouver Official Development Plan.", Held: true, Why: "amendment"},
		{Made: villages3, Text: "Amendment 3 to the motion on the Villages Planning Program, the Villages Plan and its rezoning.", Held: false},
		{Made: civicMadeItem("18906-11734", "R5. Proposed Amendments to the Election By-law - Amendment to the Amendment", "2026-06-24", "Council",
			[]any{"11734", "Carried Unanimously", 9, 0}), Text: "Vancouver City Council considered proposed amendments to the election by-law, " +
			"specifically an amendment to an existing amendment.", Held: false},
		{Made: capitalF2, Text: "Council considered adding item F to the 2027-2030 Capital Plan.", Held: true, Why: "amendment"},
		{Made: capitalF2, Text: "An amendment to add item F to the 2027-2030 Capital Plan.", Held: false},
		{Made: hastingsRef, Text: "Council considered a CD-1 rezoning of sites on East Hastings Street and Glen Drive.", Held: true, Why: "referral"},
		{Made: hastingsRef, Text: "A referral motion on the CD-1 rezonings of sites on East Hastings Street and Glen Drive.", Held: false},
		// R4: outcome paraphrases on every item, and on an item that Lost or had several votes any
		// verb in the past tense outside a short neutral list, a plan or a duty.
		{Made: lateVote, Text: "Council voted to extend the meeting past 10 pm to complete the remainder of the agenda.", Held: true, Why: "voted to"},
		{Made: livingWage, Text: "Council recertified Vancouver as a Living Wage Employer.", Held: true, Why: "recertified"},
		{Made: livingWage, Text: "Council decided to recertify Vancouver as a Living Wage Employer.", Held: true, Why: "decided to"},
		{Made: livingWage, Text: "Council directed staff to recertify Vancouver as a Living Wage Employer.", Held: true, Why: "directed staff"},
		{Made: livingWage, Text: "Vancouver is set to recertify as a Living Wage Employer.", Held: true, Why: "set to"},
		{Made: lateVote, Text: "Council extends the meeting past 10 pm to complete the remainder of the agenda.", Held: true, Why: "extends"},
		{Made: lateVote, Text: "The meeting ran past 10 pm to complete the remainder of the agenda.", Held: true, Why: "ran"},
		{Made: capitalF, Text: "The 2027-2030 Capital Plan now includes Amendment F, which adds a new project.", Held: true, Why: "now"},
		{Item: emptyHomes, Text: "Council tripled the Empty Homes Tax and strengthened protections.", Held: true, Why: "tripled"},
		{Item: waste, Text: "Staff are to evaluate Vancouver's waste collection system as the city grows.", Held: true, Why: "are to"},
		{Item: waste, Text: "Vancouver's waste collection system is being evaluated so it can adapt as our city grows.", Held: true, Why: "evaluated"},
		{Made: hallOfFame, Text: "Vancouver City Council unanimously voted to temporarily host the BC Sports Hall of Fame at Vancouver City Hall during " +
			"the FIFA World Cup 2026.", Held: true, Why: "unanimously"},
		{Item: emptyHomes, Text: "A motion to triple the Empty Homes Tax and strengthen protections.", Held: false},
		{Item: waste, Text: "A motion asking staff to evaluate Vancouver's waste collection system as our city grows.", Held: false},
		{Made: livingWage, Text: "The agenda included a proposed motion, discussed and debated, on recertifying Vancouver as a Living Wage Employer.", Held: false},
		// N6: a name that opens a sentence.
		{Made: broadway, Text: "Burnaby asked council to consider the rezoning of 365-395 West Broadway.", Held: true, Why: "burnaby"},
		{Made: broadway, Text: "The rezoning of 365-395 West Broadway was on the agenda. Its address is 365-395 West Broadway.", Held: false},
		// R3: a script sentence that gives a one-vote card the opposite outcome, calls an item
		// pending in other words, or gives a spelled-out figure the facts do not hold.
		{MadeCards: cards, Facts: year, Text: "Council approved the rezoning of 1500-1580 West 3rd Avenue.", Held: true, Why: "approved"},
		{MadeCards: cards, Facts: year, Text: "Council approved Motion 5 on Addressing the Risks of Digital Infrastructure.", Held: true, Why: "approved"},
		{MadeCards: cards, Facts: year, Text: "The Digital Infrastructure motion passed.", Held: true, Why: "passed"},
		{MadeCards: cards, Facts: year, Text: "Council rejected the rezoning of 1500-1580 West 3rd Avenue.", Held: false},
		{MadeCards: cards, Facts: year, Text: "Council approved the West 3rd Avenue rezoning.", Held: true, Why: "approved"},
		{MadeCards: cards, Facts: year, Text: "The motion on digital infrastructure risks is still under consideration.", Held: true, Why: "under consideration"},
		{MadeCards: cards, Facts: year, Text: "The rezoning efforts for Burrard Street and West 3rd Avenue have yet to be settled.", Held: true, Why: "yet to be"},
		{MadeCards: cards, Facts: year, Text: "Decisions on the temporary patios citywide will come later.", Held: true, Why: "come later"},
		{MadeCards: cards, Facts: year, Text: "The digital infrastructure risks motion remains on hold.", Held: true, Why: "on hold"},
		{MadeCards: cards, Facts: year, Text: "The Burrard Street rezoning amendment was deferred to a later meeting.", Held: true, Why: "deferred"},
		{MadeCards: cards, Facts: year, Text: "Community culture and safety each saw forty to forty-eight votes.", Held: true, Why: "votes"},
		{MadeCards: cards, Facts: year, Text: "Council met in sixty-four meetings.", Held: true, Why: "64 meetings"},
		{MadeCards: cards, Facts: year, Text: "Council met in sixty-three meetings, one of them a public hearing.", Held: false},
		// R1: a word that mixes Latin letters into the language's own script, or a code point no
		// script assigns, as the 13:58 Punjabi and Persian translations held. Chinese writes an item
		// letter beside Han characters, and that passes.
		{Kind: "translation", Made: villagesA2, Lang: "pa", Source: "Vancouver City Council considered amendments to the Villages Plan, including " +
			"city-initiated rezonings and Vancouver Official Development Plan changes.",
			Text: "\u0a35\u0a3e\u0a28\u0a3f\u0a1d\u0a17\u0a30\u0a28 \u0a30\u0a3e\u0a26\u0a15\u0a24\u0a30 \u0a28\u0a47 \u0a35\u0a3f\u0a32\u0a47\u0a1c\u0a3c " +
				"\u0a2a\u0a32\u0a3e\u0a28 \u0a35\u0a3f\u0a71\u0a1a \u0a05\u0a71\u0a2e\u0a70\u0a21\u0a2e\u0a46\u0a02\u0a1fz \u0a28\u0a42\u0a70 " +
				"\u0a2a\u0a71\u0a24\u0a3e \u0a15\u0a30\u0a26\u0a3e \u0a39\u0a48, \u0a1c\u0a3f\u0a38 \u0a35\u0a3f\u0a1a \u0a15\u0a3f\u0a39\u0a5c\u0a47 " +
				"\u0a38\u0a39\u0a40 \u0a35\u0a3f\u0a71\u0a1a \u0a15\u0a47 \u0a30\u0a3f\u0a1c\u0a4b\u0a28\u0a38\u0a3c\u0a28\u0a3e\u0a02 \u0a05\u0a24\u0a47 " +
				"\u0a35\u0a3e\u0a28\u0a3f\u0a1d\u0a17\u0a30\u0a28 \u0a05\u0a2b\u0a3e\u0a08\u0a35\u0a32 \u0a35\u0a3f\u0a15\u0a3e\u0a38 \u0a2a\u0a32\u0a3e\u0a28 " +
				"\u0a26\u0a47 \u0a2a\u0a4d\u0a30\u0a24\u0a40 \u0a35\u0a3f\u0a15\u0a3e\u0a38 \u0a32\u0a3f\u0a16\u0a3f\u0a24 \u0a2e\u0a4c\u0a15\u0a47 " +
				"\u0a38\u0a3e\u0a25\u0a3f\u0a06\u0a02 \u0a39\u0a28\u0964", Held: true, Why: "assigns"},
		{Kind: "translation", Made: renters, Lang: "fa", Source: "Council considered an original motion regarding the renewal of the Renters' Office for " +
			"Vancouver Residents.", Text: "-radه کنوانسیون به یک حرکت اصلی درباره تجدید نظر سازمان حفاظت کارکنان خانه\u200cدار برای ساکنان فانکی\u200cآنتن پرداخت.",
			Held: true, Why: "latin letters"},
		{Kind: "translation", Made: patiosE, Lang: "fa", Source: "A special council meeting to continue the Granville Street Pedestrian Zone Pilot and " +
			"expand temporary patios citywide.", Text: "یک جلسه ویژه شورا برای ادامه طرح آزمایشی منطقه عابر پیاده خیابان Granville و گسترش " +
			"رستوران\u200cهای موقت پاتío در سراسر شهر.", Held: true, Why: "latin letters"},
		{Kind: "translation", Made: capitalF2, Lang: "zh-Hant", Source: "An amendment to add item F to the 2027-2030 Capital Plan.",
			Text: "一項在2027-2030資本計劃中加入項目F的修正案。", Held: false},
		{Kind: "translation", Made: villagesA1, Lang: "tl", Source: "Vancouver City Council considered an amendment to the City-initiated rezoning and " +
			"Vancouver Official Development Plan related to the Villages Planning Program.", Text: "Ang isang pagbabago sa pamahalaan ng kanilang " +
			"proyekto at sa Plan ng Paghahatong ng Opisyal na Development para sa mga Villages ay inihayak ng Council ng Vancouver City.",
			Held: true, Why: "inihayak"},
	}
}

// civicStandIn is a loopback stand-in for the gateway with one box, alpha, that fails on purpose
// as a real pool does. It cuts the first answer to the year-in-review script and to the Lobbyist
// Registry summary short and closes the connection, as proxy.go does when a box drops
// mid-answer; refuses the first two Active Transportation summaries with 429; and answers every
// Small Rapid Shelter summary with 502. It answers the Robotic Food Delivery summary as vLLM
// serves a Qwen3-family model: thinking until the token limit runs out, with no answer, unless
// the request sets "chat_template_kwargs": {"enable_thinking": false}; and every Villages
// Planning summary as a model that thinks whatever the request says. It records each summary
// request and counts the uploads to the showcase.
type civicStandIn struct {
	url       string
	model     string
	mu        sync.Mutex
	seen      map[string]int // stage and request -> calls so far
	summaries []civicStandInCall
	published atomic.Int32
}

// civicStandInCall is one summary request as the stand-in received it.
type civicStandInCall struct {
	Heading      string
	ThinkingOff  bool   // chat_template_kwargs.enable_thinking is false
	Box          string // the X-CT-Box header
	ThinkingLeft bool   // the stand-in answered with thinking alone, up to the token limit
}

var civicStageRE = regexp.MustCompile(`CIVIC-BRIEF (\w+)`)

func newCivicStandIn(t *testing.T, model string) *civicStandIn {
	t.Helper()
	st := &civicStandIn{model: model, seen: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"id": model, "object": "model", "capabilities": []string{"chat"}, "nodes": []string{"alpha"}}},
			"nodes":  []any{map[string]any{"name": "alpha", "node_kind": "dedicated", "models": []string{model}, "capabilities": []string{"chat"}}},
		})
	})
	mux.HandleFunc("POST /v1/chat/completions", st.chat)
	mux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("X-CT-Box", "alpha")
		_, _ = io.WriteString(w, "RIFF stand-in audio")
	})
	mux.HandleFunc("POST /api/showcase", func(w http.ResponseWriter, _ *http.Request) {
		st.published.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"civic-brief","preview_url":"/api/showcase/civic-brief/preview"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	st.url = srv.URL
	return st
}

func (st *civicStandIn) chat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		MaxTokens int `json:"max_tokens"`
		Messages  []struct {
			Content string `json:"content"`
		} `json:"messages"`
		Template struct {
			EnableThinking *bool `json:"enable_thinking"`
		} `json:"chat_template_kwargs"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.Messages) < 2 {
		http.Error(w, `{"error":{"message":"bad request"}}`, http.StatusBadRequest)
		return
	}
	stage := ""
	if m := civicStageRE.FindStringSubmatch(req.Messages[0].Content); m != nil {
		stage = m[1]
	}
	user := req.Messages[1].Content
	thinkingOff := req.Template.EnableThinking != nil && !*req.Template.EnableThinking
	thinks := stage == "SUMMARY" && (strings.Contains(user, "Villages Planning") ||
		(strings.Contains(user, "Robotic Food Delivery") && !thinkingOff))
	st.mu.Lock()
	st.seen[stage+"\x00"+user]++
	n := st.seen[stage+"\x00"+user]
	if stage == "SUMMARY" {
		var facts struct{ Heading string }
		_ = json.Unmarshal([]byte(user), &facts)
		st.summaries = append(st.summaries, civicStandInCall{Heading: facts.Heading, ThinkingOff: thinkingOff,
			Box: r.Header.Get("X-CT-Box"), ThinkingLeft: thinks})
	}
	st.mu.Unlock()
	switch {
	case stage == "SUMMARY" && strings.Contains(user, "Small Rapid Shelter"):
		http.Error(w, `{"error":{"message":"the box went offline"}}`, http.StatusBadGateway)
		return
	case stage == "SUMMARY" && strings.Contains(user, "Active Transportation") && n <= 2:
		http.Error(w, `{"error":{"message":"rate limit"}}`, http.StatusTooManyRequests)
		return
	}
	content, finish, completion := civicTookUpAnswer(body), "stop", 5
	switch {
	case thinks: // vLLM puts the thinking in reasoning_content and leaves content empty
		content, finish, completion = "", "length", req.MaxTokens
	case stage == "SCRIPT":
		content = "Council met often this year. Items with several votes point to the minutes."
	case stage == "CHECK":
		content = `{"verdict":"pass","reason":"The summary describes the item and states nothing the facts lack."}`
	case stage != "SUMMARY":
		content = "unexpected prompt"
	}
	answer, _ := json.Marshal(map[string]any{
		"choices":         []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": content}, "finish_reason": finish}},
		"usage":           map[string]int{"prompt_tokens": len(body) / 4, "completion_tokens": completion},
		"communitytokens": map[string]string{"node": "alpha", "model": st.model, "node_kind": "dedicated"},
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-CT-Box", "alpha")
	if n == 1 && (stage == "SCRIPT" || (stage == "SUMMARY" && strings.Contains(user, "Lobbyist Registry"))) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(answer[:len(answer)/2])
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler) // as proxy.go does: a JSON body cut short must not look complete
	}
	_, _ = w.Write(answer)
}

// TestCivicBriefFaults runs examples/civic-brief.py against the stand-in gateway. An answer cut
// short is asked for again; a summary refused past the retries goes back on the queue once, after
// a wait; a summary that fails every time shows a dash, and the stage table and the failed-task
// count include every call that failed. An answer with no content that used the whole token limit
// is a failed call: the script asks the same box once more with thinking off in the chat
// template, and a box that thinks anyway leaves the summary failed, never held (edit D3 of 14:02,
// kept: ledger, Fixes after the rerun). The pool has one box, so each shown summary is checked on
// the box that wrote it, and the page says so (F5); --script asks for the year-in-review script
// (edit D5 of 14:02). The stages table counts calls answered, and the figure computed from the
// timings is the average number of calls in flight (F8). With no --languages the notice makes no
// claim about translations (review R8). A spoken brief stays in the JSON and out of the page.
// --publish refuses a build where more than one summary in twenty failed, after writing the page
// and the JSON, and the key stays out of every output.
func TestCivicBriefFaults(t *testing.T) {
	const model = "qwen4:35b-a3b"
	const spent = "the model used its whole token limit without answering"
	items := civicFixture(t)
	key := "ctk_" + strings.Repeat("civicfaults", 3)
	st := newCivicStandIn(t, model)
	outDir := t.TempDir()
	printed, code := runCivicBriefCode(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes-map", civicMinutesFile,
		"--out", outDir, "--base-url", st.url+"/v1", "--model", model, "--workers", "4", "--retries", "1",
		"--backoff", "0.05", "--retry-wait", "0.2", "--script", "--speech", "--publish", "--showcase-url", st.url+"/api/showcase")
	if code != 1 || !strings.Contains(printed, "not published") || st.published.Load() != 0 {
		t.Errorf("exit %d, %d uploads, want exit 1, no upload and a note that the page was not published\n%s", code, st.published.Load(), printed)
	}
	out, raw, page := readCivic(t, outDir)
	_, payload := readCivicPayload(t, outDir)
	for name, txt := range map[string]string{"output": printed, "JSON": raw, "page": page, "payload": payload} {
		if strings.Contains(txt, key) {
			t.Errorf("the %s holds the key", name)
		}
	}
	checkCivicLedger(t, items, out, page)

	for _, it := range out.Items {
		sum := it.Summary
		switch {
		case sum == nil:
			t.Errorf("item %s has no summary record", it.ID)
		case it.ID == "18821-11599" || it.ID == "18793-11892":
			if sum.Status != "error" || !strings.Contains(page, `<div class="summary" data-item="`+it.ID+`" data-status="none">-</div>`) {
				t.Errorf("item %s: summary %q, want error and a dash on the page", it.ID, sum.Status)
			}
			if it.ID == "18793-11892" && sum.HeldReason != spent {
				t.Errorf("item %s: reason %q, want %q", it.ID, sum.HeldReason, spent)
			}
		case sum.Status != "ok" || sum.Text != civicTookUp(it.Heading) || sum.Node != "alpha":
			t.Errorf("item %s: summary %+v, want ok from alpha", it.ID, sum)
		case sum.Verify == nil || sum.Verify.Verdict != "pass" || sum.Verify.CrossBox || sum.Verify.Node != "alpha":
			t.Errorf("item %s: check %+v, want passed on the same box, alpha, the pool's one box", it.ID, sum.Verify)
		}
	}
	if out.Script == nil || out.Script.Status != "ok" {
		t.Errorf("year-in-review script %+v, want ok after its cut answer was asked for again", out.Script)
	}
	if out.Script != nil && (len(out.Script.Speech) != 1 || !strings.HasPrefix(out.Script.Speech[0].File, "speech-script.")) {
		t.Errorf("script speech %+v, want one speech-script file", out.Script.Speech)
	} else if out.Script != nil {
		if _, err := os.Stat(filepath.Join(outDir, out.Script.Speech[0].File)); err != nil {
			t.Errorf("spoken brief: %v", err)
		}
		if strings.Contains(page, out.Script.Speech[0].File) {
			t.Error("the page names the spoken brief's file, which the showcase does not serve")
		}
	}

	// Robotic Food Delivery: the first ask leaves the chat template alone, as a request for an
	// Ollama box must, and the box spent the limit thinking; the second ask goes to the same box
	// with thinking off and gets the summary. Villages Planning thinks whatever the request says:
	// two asks in each pass, and the summary fails.
	st.mu.Lock()
	calls := append([]civicStandInCall(nil), st.summaries...)
	st.mu.Unlock()
	asked := map[string][]civicStandInCall{}
	for _, c := range calls {
		switch {
		case strings.Contains(c.Heading, "Robotic Food Delivery"):
			asked["robots"] = append(asked["robots"], c)
		case strings.Contains(c.Heading, "Villages Planning"):
			asked["villages"] = append(asked["villages"], c)
		}
	}
	want := []civicStandInCall{{ThinkingLeft: true}, {ThinkingOff: true, Box: "alpha"}}
	if r := asked["robots"]; len(r) != 2 || r[0].ThinkingOff || r[0].Box != "" || !r[0].ThinkingLeft ||
		!r[1].ThinkingOff || r[1].Box != "alpha" || r[1].ThinkingLeft {
		t.Errorf("Robotic Food Delivery summary requests %+v, want %+v", r, want)
	}
	if v := asked["villages"]; len(v) != 4 || v[0].ThinkingOff || !v[1].ThinkingOff || v[2].ThinkingOff || !v[3].ThinkingOff {
		t.Errorf("Villages Planning summary requests %+v, want four: as is, then thinking off, in each pass", v)
	}

	// Summary calls: 15 items in the first pass, two of them asked twice (Robotic Food Delivery and
	// Villages Planning), 17 calls; Active Transportation, Small Rapid Shelter and Villages Planning
	// again in the second pass, 4 calls. Failed: Small Rapid Shelter twice, Active Transportation
	// once, Villages Planning four times, Robotic Food Delivery once.
	if out.AI == nil {
		t.Fatal("civic-brief.json has no ai record")
	}
	var summaryRow string
	for _, r := range out.AI.Stages {
		if r.Stage == "summary" {
			summaryRow = fmt.Sprintf("%d / %d", r.Completed, r.Total)
		}
	}
	if out.AI.TasksFailed != 8 || summaryRow != "13 / 21" || !strings.Contains(page, "<td>Item summaries and categories</td><td>13 / 21</td>") {
		t.Errorf("tasks failed %d, summary stage %q, want 8 and 13 / 21 on the page", out.AI.TasksFailed, summaryRow)
	}
	if out.AI.SummariesFailed != 2 || out.AI.SummariesHeld != 0 {
		t.Errorf("summaries failed %d and held %d, want 2 and 0", out.AI.SummariesFailed, out.AI.SummariesHeld)
	}

	// F5: the pool has one box, so each shown summary was checked on the box that wrote it, and the
	// page says so with the counts. F8: the stages table counts calls answered, and the figure
	// computed from the timings is the average number of calls in flight, with its formula.
	text := html.UnescapeString(page)
	if out.AI.ChecksOtherBox != 0 || out.AI.ChecksSameBox != 13 {
		t.Errorf("checks %d on another box and %d on the same box, want 0 and 13", out.AI.ChecksOtherBox, out.AI.ChecksSameBox)
	}
	for _, want := range []string{
		"A second call checked 13 summaries against the facts computed from the City's data: 0 on a box other than the one that wrote them and 13 on the same box.",
		"<td>Checks against the computed facts</td><td>13 / 13</td>",
		"<th>Calls answered / made</th>",
		`data-figure="calls_in_flight"`,
		"Average calls in flight (summed call time ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, "speedup") || strings.Contains(raw, `"speedup"`) {
		t.Error("the page or the JSON calls the average calls in flight a speedup")
	}
	for _, claim := range []string{"translations were written", "a translation that fails its check"} {
		if strings.Contains(text, claim) {
			t.Errorf("a run with no --languages: the page says %q", claim)
		}
	}
}

// civicChatter stands in for what the warden box answered to the first summary request of Sev's
// 13:58 run: another program's session text. It has that text's shape and none of its words: no
// word of any fixture heading, agent chatter, and a last sentence with no full stop.
const civicChatter = "Queue ready: twenty open tasks wait for a go-ahead, each with its own sign-off step. Start them? (yes / hit START)"

// civicSmallModel is a second chat model every box of the three-box stand-in lists after the
// test's model. Sorted by name it comes first; the gateway's router picks a box's first chat model
// in the agent's order.
const civicSmallModel = "aaa-tiny:1b"

// civicBoxOptions sets how the three-box stand-in fails. Offline names a box that answers 503 to
// every request, as one gone offline mid-run. FreshWarden starts warden's conversation empty: it
// answers each request as alpha and beta do and reports the prompt tokens of its whole
// conversation, so the script finds it out only after it has taken some of its answers. NoVerdict
// makes every check answer with no verdict, so no check runs.
type civicBoxOptions struct {
	Offline     string
	FreshWarden bool
	NoVerdict   bool
}

// civicBoxes is a loopback stand-in for the gateway with three boxes. Alpha and beta answer as
// plain model servers do. Warden keeps one conversation across requests, as the warden box did on
// 18 December: its prompt_tokens grow with every request, and it answers another program's
// session, then each earlier request, in place of the one it got. A request names its box with
// X-CT-Box; one that names none goes to the next box in turn. Alpha and beta cut the first
// Lobbyist Registry summary at the token limit and every Robotic Food Delivery summary, stop the
// first Small Rapid Shelter summary mid-sentence, fail the check of the Hastings Park Skateboard
// summary, answer the first Punjabi translation of each text with a loop, every Tagalog one with
// Cyrillic letters in it, and the year-in-review script with a sentence that calls decisions
// pending.
type civicBoxes struct {
	url    string
	model  string
	opt    civicBoxOptions
	mu     sync.Mutex
	turn   int
	seen   map[string]int // stage, language and user message -> requests so far
	calls  []civicBoxCall
	warden []string // the user messages warden got, in order
	tokens int      // the prompt tokens of warden's whole conversation, with FreshWarden
}

// civicBoxCall is one chat request as the stand-in received it. Model is the model it asked for.
type civicBoxCall struct {
	Stage, Lang, Header, Box, User, Finish, Model string
}

var civicLangRE = regexp.MustCompile(`language code ([\w-]+)`)

// newCivicBoxes starts the stand-in with the failures opt sets.
func newCivicBoxes(t *testing.T, model string, opt civicBoxOptions) *civicBoxes {
	t.Helper()
	st := &civicBoxes{model: model, opt: opt, seen: map[string]int{}}
	boxes := []string{"alpha", "beta", "warden"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		var nodes []any
		for _, b := range boxes {
			nodes = append(nodes, map[string]any{"name": b, "node_kind": "dedicated", "models": []string{model, civicSmallModel},
				"capabilities": []string{"chat"}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []any{
				map[string]any{"id": civicSmallModel, "object": "model", "capabilities": []string{"chat"}, "nodes": boxes},
				map[string]any{"id": model, "object": "model", "capabilities": []string{"chat"}, "nodes": boxes},
			},
			"nodes": nodes,
		})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { st.chat(w, r, boxes) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	st.url = srv.URL
	return st
}

// civicGurmukhi writes text in Gurmukhi letters, one for each Latin letter, keeping digits, spaces
// and punctuation: a stand-in for a Punjabi translation that the script can check.
func civicGurmukhi(text string) string {
	const letters = "ਅਬਚਦਏਫਗਹਇਜਕਲਮਨਓਪਕਰਸਤਉਵਵਖਯਜ"
	runes := []rune(letters)
	var b strings.Builder
	for _, c := range text {
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteRune(runes[c-'a'])
		case c >= 'A' && c <= 'Z':
			b.WriteRune(runes[c-'A'])
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func (st *civicBoxes) chat(w http.ResponseWriter, r *http.Request, boxes []string) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
	}
	system, user := civicMessages(body)
	if json.Unmarshal(body, &req) != nil || system == "" {
		http.Error(w, `{"error":{"message":"bad request"}}`, http.StatusBadRequest)
		return
	}
	stage, lang := "", ""
	if m := civicStageRE.FindStringSubmatch(system); m != nil {
		stage = m[1]
	}
	if m := civicLangRE.FindStringSubmatch(system); m != nil {
		lang = m[1]
	}
	header := r.Header.Get("X-CT-Box")
	prompt := len(body) / 4
	st.mu.Lock()
	box := header
	if box == "" {
		box = boxes[st.turn%len(boxes)]
		st.turn++
	}
	if !slices.Contains(boxes, box) {
		st.mu.Unlock()
		http.Error(w, `{"error":{"message":"unknown box"}}`, http.StatusNotFound)
		return
	}
	if box == st.opt.Offline {
		st.calls = append(st.calls, civicBoxCall{Stage: stage, Lang: lang, Header: header, Box: box, User: user, Finish: "offline", Model: req.Model})
		st.mu.Unlock()
		http.Error(w, `{"error":{"message":"the box is offline"}}`, http.StatusServiceUnavailable)
		return
	}
	key := stage + "\x00" + lang + "\x00" + user
	st.seen[key]++
	n := st.seen[key]
	earlier := slices.Clone(st.warden)
	if box == "warden" {
		st.warden = append(st.warden, user)
		if st.opt.FreshWarden {
			st.tokens += prompt
			prompt = st.tokens
		}
	}
	st.mu.Unlock()

	var facts struct{ Heading string }
	_ = json.Unmarshal([]byte(user), &facts)
	content, finish, completion := "", "stop", 20
	summary := func(text, category string) string {
		b, _ := json.Marshal(map[string]string{"summary": text, "category": category})
		return string(b)
	}
	switch {
	case box == "warden" && !st.opt.FreshWarden:
		prompt = 19397 + 4321*len(earlier)
		content = civicChatter
		if len(earlier) > 0 {
			var before struct{ Heading string }
			_ = json.Unmarshal([]byte(earlier[len(earlier)-1]), &before)
			content = summary("Council reviewed "+before.Heading+".", "Other")
		}
	case stage == "SUMMARY" && strings.Contains(facts.Heading, "Lobbyist Registry") && n == 1:
		content, finish, completion = summary("Council took up Motion 1. A Lobbyist Registry for", "Governance & Ethics"), "length", req.MaxTokens
	case stage == "SUMMARY" && strings.Contains(facts.Heading, "Robotic Food Delivery"):
		content, finish, completion = summary("Council took up Motion 7. Implementing a Robotic Food Delivery Pilot in the City", "Other"), "length", req.MaxTokens
	case stage == "SUMMARY" && strings.Contains(facts.Heading, "Small Rapid Shelter") && n == 1:
		content = summary("Council took up the Small Rapid Shelter Systems adjacent to 33", "Housing & Zoning")
	case stage == "SUMMARY":
		content = civicTookUpAnswer(body)
	case stage == "CHECK" && st.opt.NoVerdict:
		content = "unexpected prompt"
	case stage == "CHECK" && strings.Contains(user, "Hastings Park Skateboard"):
		content = `{"verdict":"fail","reason":"The summary names a facility the facts do not."}`
	case stage == "CHECK":
		content = `{"verdict":"pass","reason":"The summary describes the item and states nothing the facts lack."}`
	case stage == "TRANSLATE" && lang == "es":
		content = "Resumen en español. " + user
	case stage == "TRANSLATE" && lang == "pa" && n == 1:
		content = strings.Repeat("ਕੌਂਸਲ ਨੇ ਵਿਚਾਰ ਕੀਤਾ ", 12) + "।"
	case stage == "TRANSLATE" && lang == "pa":
		content = civicGurmukhi(user)
	case stage == "TRANSLATE" && lang == "tl":
		content = "Tinalakay ng konseho ang isang ammendmента sa " + user
	case stage == "SCRIPT":
		content = "Council met often this year. Several key decisions remain pending in the official minutes."
	default:
		content = "unexpected prompt"
	}
	st.mu.Lock()
	st.calls = append(st.calls, civicBoxCall{Stage: stage, Lang: lang, Header: header, Box: box, User: user, Finish: finish, Model: req.Model})
	st.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-CT-Box", box)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices":         []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": content}, "finish_reason": finish}},
		"usage":           map[string]int{"prompt_tokens": prompt, "completion_tokens": completion},
		"communitytokens": map[string]string{"node": box, "model": st.model, "node_kind": "dedicated"},
	})
}

func (st *civicBoxes) snapshot() []civicBoxCall {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.calls)
}

// TestCivicBriefBoxes runs examples/civic-brief.py against the three-box stand-in, as Sev's 13:58
// rerun met the pool. F1: the script sees warden keep one conversation across requests (its
// prompt_tokens far above what the request sent), holds everything it wrote, asks another box,
// and names the other boxes from then on; with --exclude-box warden it sends warden nothing. F3: an
// answer cut at the token limit or mid-sentence is asked for once more, then held. F5: each
// summary is checked on the box that did not write it, a failed check holds it, and the page
// gives the counts; the page names a failed check with a fixed line, and the checking model's own
// words stay in the JSON (review R7). F6: a year-in-review script that calls decisions pending is
// held and left off the page. F7: a translation that fails its check is asked for once more on
// another box, then held and left off the page. The later runs cover the review of these fixes: a
// named call asks for a box's first chat model in the agent's order (N4); a warden that starts its
// conversation empty is found out only after some of its answers were taken, and then none of its
// calls counts or shows (N1); a run whose checks give no verdict prints no check sentence or
// figure, and one with no --languages makes no claim about translations (N2, R8); and
// --exclude-box refuses --speech and --audio, which go through the router (N3).
func TestCivicBriefBoxes(t *testing.T) {
	const model = "qwen4:35b-a3b"
	items := civicFixture(t)
	key := "ctk_" + strings.Repeat("civicboxes", 3)
	st := newCivicBoxes(t, model, civicBoxOptions{})
	outDir := t.TempDir()
	printed := runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes-map", civicMinutesFile,
		"--out", outDir, "--base-url", st.url+"/v1", "--model", model, "--workers", "4", "--retries", "1",
		"--backoff", "0.05", "--retry-wait", "0.2", "--top", "15", "--languages", "es,pa,tl", "--script")
	out, raw, page := readCivic(t, outDir)
	_, payload := readCivicPayload(t, outDir)
	checkCivicLedger(t, items, out, page)
	text := html.UnescapeString(page)
	for name, txt := range map[string]string{"output": printed, "JSON": raw, "page": page, "payload": payload} {
		if strings.Contains(txt, key) {
			t.Errorf("the %s holds the key", name)
		}
	}

	// F1: warden is found out and writes nothing.
	if out.AI == nil {
		t.Fatal("civic-brief.json has no ai record")
	}
	if !slices.Equal(out.AI.StatefulBoxes, []string{"warden"}) {
		t.Errorf("stateful boxes %q, want warden", out.AI.StatefulBoxes)
	}
	for name, txt := range map[string]string{"page": page, "payload": payload} {
		for _, leak := range []string{"Queue ready", "Council reviewed"} {
			if strings.Contains(txt, leak) {
				t.Errorf("the %s shows warden's text %q", name, leak)
			}
		}
	}
	for _, c := range out.Credits {
		if c.Box == "warden" {
			t.Errorf("the credits count warden's %d tasks", c.Tasks)
		}
	}
	met := 0
	for _, c := range st.snapshot() {
		if c.Box == "warden" {
			met++
		}
	}
	if met == 0 || met > 4 {
		t.Errorf("warden got %d requests, want at least one and at most one per worker before the script saw its answer", met)
	}

	byID := map[string]int{}
	for i, it := range out.Items {
		byID[it.ID] = i
		if it.Summary == nil {
			t.Errorf("item %s has no summary record", it.ID)
			continue
		}
		if it.Summary.Node == "warden" || (it.Summary.Verify != nil && it.Summary.Verify.Node == "warden") {
			t.Errorf("item %s: summary by %s, check by %+v: warden wrote it", it.ID, it.Summary.Node, it.Summary.Verify)
		}
		for lang, tr := range it.Translations {
			if tr.Node == "warden" {
				t.Errorf("item %s: the %s translation is warden's", it.ID, lang)
			}
		}
	}
	summaryOf := func(id string) (string, string, string) {
		s := out.Items[byID[id]].Summary
		return s.Status, s.Text, s.HeldReason
	}

	// F3: Lobbyist Registry was cut at the token limit and Small Rapid Shelter stopped
	// mid-sentence the first time, and each was asked for again; Robotic Food Delivery was cut
	// twice and is held, off the page and out of every translation.
	for _, id := range []string{"18824-12041", "18821-11599"} {
		if status, got, _ := summaryOf(id); status != "ok" || got != civicTookUp(out.Items[byID[id]].Heading) {
			t.Errorf("item %s: summary %q %q, want the full answer asked for again", id, status, got)
		}
	}
	if status, _, why := summaryOf("18821-11602"); status != "held" || !strings.Contains(why, "token limit") {
		t.Errorf("Robotic Food Delivery: summary %q, held reason %q, want held for the token limit", status, why)
	}
	if strings.Contains(text, "Council took up Motion 7") || strings.Contains(text, "adjacent to 33") {
		t.Error("the page shows an answer cut short")
	}

	// F5: every summary was checked on the other box; the failed check of the Hastings Park
	// Skateboard summary holds it.
	if status, _, why := summaryOf("18821-11600"); status != "held" || !strings.Contains(why, "check") {
		t.Errorf("Hastings Park Skateboard: summary %q, held reason %q, want held by its check", status, why)
	}
	if strings.Contains(text, "names a facility") || !strings.Contains(text, "Held for review: a check against the computed facts failed it, on box ") {
		t.Error("the page prints the checking model's own reason, or lacks the fixed line for a failed check")
	}
	if !strings.Contains(raw, "names a facility") {
		t.Error("the JSON lacks the checking model's reason")
	}
	shown, checked := 0, 0
	for _, it := range out.Items {
		s := it.Summary
		if s.Status == "ok" {
			shown++
		}
		if v := s.Verify; v != nil && (v.Verdict == "pass" || v.Verdict == "fail") {
			checked++
			if !v.CrossBox || v.Node == s.Node {
				t.Errorf("item %s: summary by %s, checked on %s, want another box", it.ID, s.Node, v.Node)
			}
		}
	}
	if shown != 13 || checked != 14 || out.AI.ChecksOtherBox != 14 || out.AI.ChecksSameBox != 0 || out.AI.SummariesHeld != 2 {
		t.Errorf("%d shown, %d checked, JSON %d on another box and %d on the same box, %d held; want 13, 14, 14, 0 and 2",
			shown, checked, out.AI.ChecksOtherBox, out.AI.ChecksSameBox, out.AI.SummariesHeld)
	}
	if want := "A second call checked 14 summaries against the facts computed from the City's data: 14 on a box other than the one " +
		"that wrote them and 0 on the same box. Code or a failed check held 2 summaries for review."; !strings.Contains(text, want) {
		t.Errorf("the page lacks %q", want)
	}

	// F6: the script calls decisions pending: held, off the page, and never translated.
	if out.Script == nil || out.Script.Status != "held" || !strings.Contains(out.Script.HeldReason, "pending") {
		t.Errorf("year-in-review script %+v, want held for calling decisions pending", out.Script)
	}
	if strings.Contains(page, `<div class="titlebar"><span>Year-in-review script</span>`) || strings.Contains(text, "remain pending") {
		t.Error("the page shows a held year-in-review script")
	}

	// F7: each Punjabi translation came back as a loop, then right from the other box; every
	// Tagalog one carried Cyrillic letters twice and is held and left off the page.
	asked := map[string][]civicBoxCall{}
	for _, c := range st.snapshot() {
		if c.Stage == "TRANSLATE" {
			asked[c.Lang+"\x00"+c.User] = append(asked[c.Lang+"\x00"+c.User], c)
		}
		if c.Stage == "TRANSLATE" && strings.Contains(c.User, "Council met often") {
			t.Error("the held script went to translation")
		}
	}
	for _, it := range out.Items {
		if it.Summary.Status != "ok" {
			continue
		}
		es, pa, tl := it.Translations["es"], it.Translations["pa"], it.Translations["tl"]
		if es.Status != "ok" || pa.Status != "ok" || tl.Status != "held" || tl.HeldReason == "" {
			t.Errorf("item %s: translations es %q, pa %q, tl %q (%q), want ok, ok and held", it.ID, es.Status, pa.Status, tl.Status, tl.HeldReason)
		}
		p := asked["pa\x00"+it.Summary.Text]
		if len(p) != 2 || p[0].Box == p[1].Box {
			t.Errorf("item %s: Punjabi asked of %+v, want twice, on two boxes", it.ID, p)
		}
	}
	if strings.Contains(page, `lang="tl"`) || !strings.Contains(page, `lang="pa"`) || !strings.Contains(page, `lang="es"`) {
		t.Error("the page shows a held Tagalog translation, or lacks the Spanish and Punjabi ones")
	}
	if !strings.Contains(text, "a translation that fails its check is left off") {
		t.Error("a run with --languages: the notice does not say a translation that fails its check is left off")
	}

	// F1: --exclude-box warden sends warden nothing: every request names alpha or beta. N4: with
	// --model auto, each request asks for the box's first chat model in the agent's order, as the
	// router would, which sorted by name is the other one.
	st2 := newCivicBoxes(t, model, civicBoxOptions{})
	out2Dir := t.TempDir()
	runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--out", out2Dir, "--base-url", st2.url+"/v1", "--model", "auto",
		"--workers", "4", "--retries", "1", "--backoff", "0.05", "--retry-wait", "0.2", "--top", "3", "--languages", "es",
		"--exclude-box", "warden")
	out2, _, _ := readCivic(t, out2Dir)
	calls := st2.snapshot()
	for _, c := range calls {
		if c.Header != "alpha" && c.Header != "beta" {
			t.Errorf("with --exclude-box warden, a %s request went to %q (named %q)", c.Stage, c.Box, c.Header)
		}
		if c.Model != model {
			t.Errorf("with --model auto, a %s request named %s asked for %q, want %q, the box's first chat model", c.Stage, c.Header, c.Model, model)
			break
		}
	}
	if len(calls) == 0 || out2.AI == nil || !slices.Equal(out2.AI.ExcludedBoxes, []string{"warden"}) || len(out2.AI.StatefulBoxes) != 0 {
		t.Errorf("%d calls, ai %+v, want calls, warden excluded and no box found stateful", len(calls), out2.AI)
	}

	// With every call naming its box, the gateway no longer routes around a box that went offline:
	// the script does. Beta answers 503 to everything; alpha writes and checks every summary, on
	// the same box, and beta stops drawing calls once it has failed one.
	st3 := newCivicBoxes(t, model, civicBoxOptions{Offline: "beta"})
	out3Dir := t.TempDir()
	printed3 := runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--out", out3Dir, "--base-url", st3.url+"/v1", "--model", model,
		"--workers", "4", "--retries", "1", "--backoff", "0.05", "--retry-wait", "0.2", "--top", "3", "--languages", "es",
		"--exclude-box", "warden")
	out3, _, page3 := readCivic(t, out3Dir)
	if strings.Contains(printed3, "asking for them once more") {
		t.Error("beta offline: summaries waited for the second pass, want each asked of alpha at once")
	}
	for _, it := range out3.Items {
		if s := it.Summary; s == nil || s.Status == "error" || s.Node != "alpha" {
			t.Errorf("item %s: summary %+v with beta offline, want one alpha wrote", it.ID, s)
		}
	}
	offline := 0
	for _, c := range st3.snapshot() {
		if c.Box == "beta" {
			offline++
		}
	}
	if out3.AI == nil || out3.AI.SummariesFailed != 0 || out3.AI.ChecksSameBox == 0 || offline > 8 {
		t.Errorf("beta offline: ai %+v, %d requests to beta, want no summary failed, checks on the same box and at most 8 to beta", out3.AI, offline)
	}
	if !strings.Contains(html.UnescapeString(page3), "on the same box.") {
		t.Error("the page does not count the checks on the same box")
	}

	// N1: a warden whose conversation starts empty answers its first requests as the others do, so
	// the script takes some of its answers before its prompt_tokens give it away. Then none of its
	// summaries, checks or translations shows, and none of its calls counts in the credits, the
	// stages, the tasks or the payload's boxes.
	st4 := newCivicBoxes(t, model, civicBoxOptions{FreshWarden: true})
	out4Dir := t.TempDir()
	runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--out", out4Dir, "--base-url", st4.url+"/v1", "--model", model,
		"--workers", "4", "--retries", "1", "--backoff", "0.05", "--retry-wait", "0.2", "--top", "15", "--languages", "es")
	out4, _, page4 := readCivic(t, out4Dir)
	payload4, _ := readCivicPayload(t, out4Dir)
	met4 := 0
	for _, c := range st4.snapshot() {
		if c.Box == "warden" {
			met4++
		}
	}
	if out4.AI == nil || !slices.Equal(out4.AI.StatefulBoxes, []string{"warden"}) || met4 < 3 {
		t.Fatalf("fresh warden: %d requests, ai %+v, want warden found out after at least three requests", met4, out4.AI)
	}
	for _, it := range out4.Items {
		if s := it.Summary; s != nil && (s.Node == "warden" || (s.Verify != nil && s.Verify.Node == "warden")) {
			t.Errorf("fresh warden: item %s: summary by %s, check %+v", it.ID, s.Node, s.Verify)
		}
		for lang, tr := range it.Translations {
			if tr.Node == "warden" {
				t.Errorf("fresh warden: item %s: the %s translation is warden's", it.ID, lang)
			}
		}
	}
	for _, c := range out4.Credits {
		if c.Box == "warden" {
			t.Errorf("fresh warden: the credits count its %d tasks", c.Tasks)
		}
	}
	for _, n := range payload4.Nodes {
		if n.Box == "warden" {
			t.Error("fresh warden: the showcase payload lists it among the boxes")
		}
	}
	for _, leak := range []string{`data-box="warden"`, "Summary by warden", "Checked on warden", "Box: warden"} {
		if strings.Contains(page4, leak) {
			t.Errorf("fresh warden: the page shows %q", leak)
		}
	}

	// N2 and R8: checks that give no verdict leave every summary unchecked. The page prints no
	// sentence and no figure for a check that did not run, and, with no --languages, makes no claim
	// about translations.
	st5 := newCivicBoxes(t, model, civicBoxOptions{NoVerdict: true})
	out5Dir := t.TempDir()
	runCivicBrief(t, civicEnv(key), "--city-json", civicRowsFile, "--out", out5Dir, "--base-url", st5.url+"/v1", "--model", model,
		"--workers", "4", "--retries", "1", "--backoff", "0.05", "--retry-wait", "0.2", "--limit", "3", "--top", "3", "--exclude-box", "warden")
	out5, _, page5 := readCivic(t, out5Dir)
	text5 := html.UnescapeString(page5)
	if out5.AI == nil || out5.AI.ChecksOtherBox+out5.AI.ChecksSameBox != 0 {
		t.Errorf("no verdicts: ai %+v, want no check counted", out5.AI)
	}
	for _, claim := range []string{"A second call checked", `data-figure="checked"`, "Checked on ", "translations were written", "a translation that fails its check"} {
		if strings.Contains(text5, claim) {
			t.Errorf("no check ran and no --languages: the page says %q", claim)
		}
	}

	// N3: --exclude-box covers the chat calls, which name their box. --speech and --audio go through
	// the router, which can pick any box, so the run refuses them before it sends anything.
	st6 := newCivicBoxes(t, model, civicBoxOptions{})
	printed6, code6 := runCivicBriefCode(t, civicEnv(key), "--city-json", civicRowsFile, "--out", t.TempDir(), "--base-url", st6.url+"/v1",
		"--model", model, "--exclude-box", "warden", "--speech")
	if code6 == 0 || !strings.Contains(printed6, "--speech") || len(st6.snapshot()) != 0 {
		t.Errorf("--exclude-box with --speech: exit %d, %d calls, output %q, want a refusal naming --speech before any call", code6, len(st6.snapshot()), printed6)
	}
}
