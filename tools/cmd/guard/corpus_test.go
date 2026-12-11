package main

import (
	"encoding/json"
	"os"
	"testing"
)

// corpusRow is one probe from the round-2 and round-3 reviews, the threat
// corpus, or the contract's JUDGE_SPELLINGS and MUST_ALLOW_EXTRA tables
// (testdata/corpus.json). rule is the ID the denial must start with; via is
// the spelling rule a judge row exercises.
type corpusRow struct {
	File   string `json:"file"`
	Label  string `json:"label"`
	Cwd    string `json:"cwd"`
	Branch string `json:"branch"`
	Want   string `json:"want"`
	Rule   string `json:"rule"`
	Via    string `json:"via"`
	Note   string `json:"note"`
	Cmd    string `json:"cmd"`
}

func loadCorpus(t *testing.T) []corpusRow {
	t.Helper()
	raw, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []corpusRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCorpus(t *testing.T) {
	rows := loadCorpus(t)
	w := corpusWorld()
	counts := map[string][2]int{}
	for _, r := range rows {
		if r.Branch != "" {
			if b, err := w.Branch(r.Cwd); err != nil || b != r.Branch {
				t.Errorf("%s %s: fixture at %s is on %q, row says %q", r.File, r.Label, r.Cwd, b, r.Branch)
			}
		}
		d := decide(r.Cmd, r.Cwd, w.env())
		got, rule := "allow", ""
		if d != nil {
			got, rule = "deny", d.rule
		}
		n := counts[r.File]
		if r.Want == "deny" {
			n[0]++
		} else {
			n[1]++
		}
		counts[r.File] = n
		if got != r.Want || rule != r.Rule {
			reason := ""
			if d != nil {
				reason = d.reason
			}
			t.Errorf("%s %s: want %s %s, got %s %s\n  cmd: %q\n  reason: %s", r.File, r.Label, r.Want, r.Rule, got, rule, r.Cmd, reason)
		}
	}
	for f, n := range counts {
		t.Logf("%-28s deny %3d allow %3d", f, n[0], n[1])
	}
}
