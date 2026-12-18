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
// meeting whose heading matches this one apart from the City's mojibake and capitals.
type civicItem struct {
	ID         string
	Votes      []civicVote
	MeetingID  int
	HeadingRaw string
	Sibling    string
}

// outcome is what the item's outcome cell must read: one vote's decision and tally, or, for
// several votes or a heading the City also files the same motion under, the pointer to the
// minutes and no verdict of its own.
func (it civicItem) outcome() string {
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
		Translations map[string]struct {
			Status string `json:"status"`
			Text   string `json:"text"`
		} `json:"translations"`
	} `json:"items"`
	Credits []struct {
		Box   string `json:"box"`
		Tasks int    `json:"tasks"`
	} `json:"credits"`
	Script *struct {
		Status     string `json:"status"`
		HeldReason string `json:"held_reason"`
		Speech     []struct {
			File string `json:"file"`
		} `json:"speech"`
	} `json:"script"`
	AI *struct {
		TasksFailed             int `json:"tasks_failed"`
		SummariesChecked        int `json:"summaries_checked"`
		SummariesCheckedSameBox int `json:"summaries_checked_same_box"`
		Stages                  []struct {
			Stage     string `json:"stage"`
			Completed int    `json:"completed"`
			Total     int    `json:"total"`
		} `json:"stages"`
	} `json:"ai"`
}

// civicPayload is the part of showcase_payload.json the tests read.
type civicPayload struct {
	Summary string `json:"summary"`
	HTML    string `json:"html"`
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
			m != "https://council.vancouver.ca/20260723/documents/phea20260723min.pdf" {
			t.Errorf("the page links minutes the curator did not give: %s", m)
		}
	}
	for _, want := range []string{
		"An item with several votes shows every roll call",
		"Contains information licensed under the Open Government Licence - Vancouver.",
		"Member names and titles are as the City's data gives them",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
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

// TestCivicBriefPool runs examples/civic-brief.py through a gateway with two boxes, each an agent
// on a stub engine whose answers the test writes. A summary that gives an item with several votes
// an outcome is held, as is a one-vote summary that contradicts its decision, and a summary the
// second box fails; held summaries go to no check and no translation. One engine fails the first
// request for one summary, and the script asks again; every other item is asked for once. The
// credits count the calls the engines served, the page counts the checks that ran on a second
// box, and --publish puts the page on the showcase. The key stays out of every output and log, and
// the prompts stay out of the gateway's log.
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
		case has("CIVIC-BRIEF SUMMARY") && has("Lobbyist Registry"):
			return `{"summary":"Council looked at a lobbyist registry with a registry fee of 500 dollars.","category":"Governance & Ethics"}`
		case has("CIVIC-BRIEF SUMMARY"):
			return `{"summary":"Council took up this item.","category":"Community & Culture"}`
		case has("CIVIC-BRIEF CHECK") && has("registry fee"):
			return `{"verdict":"fail","reason":"The facts name no fee."}`
		case has("CIVIC-BRIEF CHECK"):
			return `{"verdict":"pass","reason":"The summary matches the facts."}`
		case has("CIVIC-BRIEF TRANSLATE"):
			return "Texto en español."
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
	for _, box := range []string{"alpha", "beta"} {
		eng := NewStubEngine(tags, shows)
		eng.Answer = answer
		eng.Fail = failFirst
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
		"--out", outDir, "--base-url", s.url+"/v1", "--model", model, "--workers", "4", "--top", "15",
		"--languages", "es", "--publish", "--showcase-url", s.url+"/api/showcase")
	out, raw, page := readCivic(t, outDir)
	for name, txt := range map[string]string{"output": printed, "JSON": raw, "page": page, "gateway log": logs.String(),
		"alpha agent's output": agentOut["alpha"].String(), "beta agent's output": agentOut["beta"].String()} {
		if strings.Contains(txt, ownerKey) {
			t.Errorf("the %s holds the key", name)
		}
	}
	for _, prompt := range []string{"CIVIC-BRIEF", "1405 Main Street", "Council took up this item"} {
		if strings.Contains(logs.String(), prompt) {
			t.Errorf("the gateway log holds prompt or answer text %q", prompt)
		}
	}
	checkCivicLedger(t, items, out, page)

	text := html.UnescapeString(page)
	for _, draft := range []string{"was defeated", "approved a plan for small rapid shelter", "registry fee",
		"approved clauses A to J", "skatepark renewal down", "won final approval"} {
		if strings.Contains(text, draft) {
			t.Errorf("the page shows the held draft %q", draft)
		}
	}
	held := map[string]string{
		"18874-11381": "defeated", // several votes, and the draft gives an outcome
		"18821-11599": "approved", // one vote that lost, and the draft says it passed
		"18824-12041": "check",    // the second box failed the summary
		"18793-11892": "approved", // one vote that lost, under a heading that reads "Motion as Approved"
		"18821-11600": "voted",    // several votes, and the draft says council voted it down
		"18821-11602": "approval", // several votes, and the draft says it won approval
	}
	var drafts []string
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
		} else if sum.Status != "ok" || sum.Verify == nil || sum.Verify.Verdict != "pass" || !sum.Verify.CrossBox ||
			sum.Verify.Node == sum.Node || sum.Category == "" {
			t.Errorf("item %s: summary %+v, verify %+v, want ok and passed on the other box", it.ID, sum, sum.Verify)
		}
		if sum.Status == "held" && it.ID != "18824-12041" && sum.Verify != nil {
			t.Errorf("item %s: a summary the guard held went to the check", it.ID)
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

	// Every check ran on the other box, so the page counts each passed check as a second-box check.
	checked := 0
	for _, it := range out.Items {
		if sum := it.Summary; sum != nil && sum.Verify != nil && sum.Verify.Verdict == "pass" && sum.Verify.CrossBox {
			checked++
		}
	}
	if checked != len(items)-len(held) || out.AI == nil || out.AI.SummariesChecked != checked || out.AI.SummariesCheckedSameBox != 0 {
		t.Errorf("checks passed on the other box %d, AI figures %+v, want %d and none on the same box", checked, out.AI, len(items)-len(held))
	}
	if !strings.Contains(page, fmt.Sprintf(`data-figure="checked"><div class="kpi-val">%d</div>`, checked)) || strings.Contains(text, "same box") {
		t.Errorf("the page does not show %d second-box checks, or names a same-box check", checked)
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
			if bytes.Contains(r.Body, []byte("CIVIC-BRIEF TRANSLATE")) || bytes.Contains(r.Body, []byte("CIVIC-BRIEF CHECK")) {
				for _, d := range drafts {
					if bytes.Contains(r.Body, []byte(d)) && !bytes.Contains(r.Body, []byte("registry fee")) {
						t.Errorf("box %s got a held draft to check or translate: %q", box, d)
					}
				}
			}
			if bytes.Contains(r.Body, []byte("CIVIC-BRIEF TRANSLATE")) && bytes.Contains(r.Body, []byte("registry fee")) {
				t.Errorf("box %s got the failed summary to translate", box)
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
// through, and null when the script has no guard for the case.
const civicGuardDriver = `
import importlib.util, json, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location("civic_brief", sys.argv[1])
cb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cb)
items = {it["id"]: it for it in cb.build_ledger(cb.load_rows(Path(sys.argv[2])), {})["items"]}
out = []
for case in json.load(sys.stdin):
    if case.get("cards"):
        guard = getattr(cb, "guard_script", None)
        out.append(guard(case["text"], [items[i] for i in case["cards"]]) if guard else None)
    else:
        out.append(cb.guard_summary(items[case["item"]], case["text"]))
json.dump(out, sys.stdout)
`

// civicGuardCase is one text for the guard: a summary of Item, or a year-in-review script over
// Cards. Held says whether the guard must hold it, and Why names a word its reason must hold.
type civicGuardCase struct {
	Item  string   `json:"item,omitempty"`
	Cards []string `json:"cards,omitempty"`
	Text  string   `json:"text"`
	Held  bool     `json:"-"`
	Why   string   `json:"-"`
}

// TestCivicBriefGuard runs the script's guard (A2) on summaries of fixture items and on
// year-in-review scripts. An item with several votes, or whose motion the City also files under a
// second heading, gets no outcome word, paraphrase or tally; a one-vote item's summary may not
// contradict its decision or reverse its tally, even where the heading holds an outcome word.
// Words of the heading the summary copies, address ranges, ages, spans of years and phrases such
// as "carried out" or "carrying capacity" hold nothing. A script sentence that names an item with
// several votes gets no outcome either.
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
		{Item: villages, Text: "Council voted on the Motion as Approved (Clauses A to J), and it lost 1-10.", Held: false},
		{Item: shelter, Text: "Council backed the motion 7-3.", Held: true, Why: "tally"},
		{Item: shelter, Text: "The motion lost 3-7.", Held: false},
		// Split and noun forms of the outcome words (review D2).
		{Item: mainQuebec, Text: "Council voted it down.", Held: true, Why: "voted ... down"},
		{Item: mainQuebec, Text: "Council voted the rezoning down.", Held: true, Why: "voted ... down"},
		{Item: mainQuebec, Text: "Council gave the rezoning final approval.", Held: true, Why: "approval"},
		{Item: mainQuebec, Text: "The rezoning won passage.", Held: true, Why: "passage"},
		{Item: mainQuebec, Text: "The plan saw its adoption by council.", Held: true, Why: "adoption"},
		{Item: mainQuebec, Text: "The rezoning met rejection.", Held: true, Why: "rejection"},
		{Item: mainQuebec, Text: "The amendment ended in failure.", Held: true, Why: "failure"},
		{Item: shelter, Text: "Council turned the motion down 3-7.", Held: false},
		{Item: centres, Text: "Council voted the plan down, 7-3.", Held: true, Why: "voted ... down"},
		{Item: centres, Text: "Council voted to tear down and rebuild one centre, 7-3.", Held: false},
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
		{Item: hastings, Text: "Council approved the rezonings of 15-27 West Hastings Street and 8-36 West Cordova Street, 8-0.", Held: false},
		{Item: mainQuebec, Text: "Staff carried out a study of the site.", Held: false},
		{Item: mainQuebec, Text: "The item was carried over from an earlier meeting.", Held: false},
		{Item: mainQuebec, Text: "The site has carrying capacity for 300 homes.", Held: false},
		{Item: mainQuebec, Text: "The plan covers children aged 6-12.", Held: false},
		{Item: centres, Text: "Council not only approved the plan but funded it, 7-3.", Held: false},
		{Item: centres, Text: "With no debate council approved the plan 7-3.", Held: false},
		{Item: centres, Text: "Council addressed failing infrastructure, 7-3.", Held: false},
		{Item: centres, Text: "The plan will be phased in over 5-10 years; the motion carried 7-3.", Held: false},
		{Item: fortes, Text: "Council discussed swimming lessons, carrying on Joe Fortes' legacy.", Held: false},
		// The guard still holds what it held before.
		{Item: mainQuebec, Text: "The motion carried over the objections of two councillors.", Held: true, Why: "carried"},
		{Item: mainQuebec, Text: "The rezoning was not approved.", Held: true, Why: "approved"},
		{Item: centres, Text: "The plan was not approved.", Held: true, Why: "approved"},
		{Item: fortes, Text: "The motion on Joe Fortes' legacy was carried.", Held: true, Why: "carried"},
		{Item: transport, Text: "Council endorsed the network plan 8-0.", Held: false},
		// The year-in-review script (review D8).
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council met six times. The Empty Homes Tax increase was defeated.", Held: true, Why: "defeated"},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "The rezoning at Main and Quebec was voted down.", Held: true, Why: "voted down"},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council took up the Empty Homes Tax; the minutes hold the decision.", Held: false},
		{Cards: []string{emptyHomes, transport, mainQuebec}, Text: "Council approved the active transportation network 8-0.", Held: false},
	}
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
		if on == "" {
			on = "script over " + strings.Join(c.Cards, ", ")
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

// civicStandIn is a loopback stand-in for the gateway with one box, alpha, that fails on purpose
// as a real pool does. It cuts the first answer to the year-in-review script and to the Lobbyist
// Registry summary short and closes the connection, as proxy.go does when a box drops
// mid-answer; refuses the first two Active Transportation summaries with 429; and answers every
// Small Rapid Shelter summary with 502. It counts the uploads to the showcase.
type civicStandIn struct {
	url       string
	model     string
	mu        sync.Mutex
	seen      map[string]int // stage and request -> calls so far
	published atomic.Int32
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
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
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
	st.mu.Lock()
	st.seen[stage+"\x00"+user]++
	n := st.seen[stage+"\x00"+user]
	st.mu.Unlock()
	switch {
	case stage == "SUMMARY" && strings.Contains(user, "Small Rapid Shelter"):
		http.Error(w, `{"error":{"message":"the box went offline"}}`, http.StatusBadGateway)
		return
	case stage == "SUMMARY" && strings.Contains(user, "Active Transportation") && n <= 2:
		http.Error(w, `{"error":{"message":"rate limit"}}`, http.StatusTooManyRequests)
		return
	}
	content := `{"summary":"Council took up this item.","category":"Other"}`
	switch stage {
	case "CHECK":
		content = `{"verdict":"pass","reason":"The summary matches the facts."}`
	case "SCRIPT":
		content = "Council met often this year. Items with several votes point to the minutes."
	}
	answer, _ := json.Marshal(map[string]any{
		"choices":         []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": content}, "finish_reason": "stop"}},
		"usage":           map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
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
// count include every call that failed. With one box, every check runs on the box that wrote the
// summary, and the page counts none as a second-box check. A spoken brief stays in the JSON and
// out of the page. --publish refuses a build where more than one summary in twenty failed, after
// writing the page and the JSON, and the key stays out of every output.
func TestCivicBriefFaults(t *testing.T) {
	const model = "qwen4:35b-a3b"
	items := civicFixture(t)
	key := "ctk_" + strings.Repeat("civicfaults", 3)
	st := newCivicStandIn(t, model)
	outDir := t.TempDir()
	printed, code := runCivicBriefCode(t, civicEnv(key), "--city-json", civicRowsFile, "--minutes-map", civicMinutesFile,
		"--out", outDir, "--base-url", st.url+"/v1", "--model", model, "--workers", "4", "--retries", "1",
		"--backoff", "0.05", "--retry-wait", "0.2", "--speech", "--publish", "--showcase-url", st.url+"/api/showcase")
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
		case it.ID == "18821-11599":
			if sum.Status != "error" || !strings.Contains(page, `<div class="summary" data-item="18821-11599" data-status="none">-</div>`) {
				t.Errorf("item %s: summary %q, want error and a dash on the page", it.ID, sum.Status)
			}
		case sum.Status != "ok" || sum.Verify == nil || sum.Verify.Verdict != "pass" || sum.Verify.CrossBox:
			t.Errorf("item %s: summary %+v, verify %+v, want ok and passed on the same box", it.ID, sum, sum.Verify)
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

	// Summaries: 15 asked in the first pass, Active Transportation and Small Rapid Shelter again in
	// the second; Small Rapid Shelter failed twice and Active Transportation once.
	if out.AI == nil {
		t.Fatal("civic-brief.json has no ai record")
	}
	var summaryRow string
	for _, r := range out.AI.Stages {
		if r.Stage == "summary" {
			summaryRow = fmt.Sprintf("%d / %d", r.Completed, r.Total)
		}
	}
	if out.AI.TasksFailed != 3 || summaryRow != "14 / 17" || !strings.Contains(page, "<td>Item summaries and categories</td><td>14 / 17</td>") {
		t.Errorf("tasks failed %d, summary stage %q, want 3 and 14 / 17 on the page", out.AI.TasksFailed, summaryRow)
	}
	if out.AI.SummariesChecked != 0 || out.AI.SummariesCheckedSameBox != 14 ||
		!strings.Contains(page, `data-figure="checked"><div class="kpi-val">0</div>`) || !strings.Contains(page, "Checked on the same box") {
		t.Errorf("checks %d on a second box and %d on the same box, want 0 and 14, each shown on the page",
			out.AI.SummariesChecked, out.AI.SummariesCheckedSameBox)
	}
}
