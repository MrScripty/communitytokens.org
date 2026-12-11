package main

import (
	"regexp"
	"strings"
	"testing"
)

var reasonRE = regexp.MustCompile(`^([WCEGH][0-9]): [^ ]`)

// checkReason applies R0: the rule ID first, the allowed form if any, the
// R0 sentence last and only once.
func checkReason(t *testing.T, cmd string, d *denial) {
	t.Helper()
	m := reasonRE.FindStringSubmatch(d.reason)
	switch {
	case m == nil:
		t.Errorf("%q: the reason does not start with a rule ID: %s", cmd, d.reason)
	case m[1] != d.rule:
		t.Errorf("%q: the reason starts with %s, the denial is %s", cmd, m[1], d.rule)
	case !strings.HasSuffix(d.reason, " "+r0):
		t.Errorf("%q: the reason does not end with the R0 sentence: %s", cmd, d.reason)
	case strings.Count(d.reason, r0) != 1:
		t.Errorf("%q: the R0 sentence appears more than once: %s", cmd, d.reason)
	case strings.Contains(d.reason, "Allowed form: ") && strings.Index(d.reason, "Allowed form: ") > strings.Index(d.reason, r0):
		t.Errorf("%q: the allowed form comes after the R0 sentence: %s", cmd, d.reason)
	default:
	}
}

func TestReasonsShape(t *testing.T) {
	n := 0
	for _, r := range loadCorpus(t) {
		if d := decide(r.Cmd, r.Cwd, corpusWorld().env()); d != nil {
			checkReason(t, r.Cmd, d)
			n++
		}
	}
	for _, cases := range rules {
		for _, c := range cases {
			cwd := c.cwd
			if cwd == "" {
				cwd = "/fx/feat"
			}
			if d := decide(c.cmd, cwd, corpusWorld().env()); d != nil {
				checkReason(t, c.cmd, d)
				n++
			}
		}
	}
	for _, list := range [][]tc{denied, deniedRound2} {
		for _, c := range list {
			cwd := c.cwd
			if cwd == "" {
				cwd = "/feat"
			}
			if d := decide(c.cmd, cwd, guardWorld().env()); d != nil {
				checkReason(t, c.cmd, d)
				n++
			}
		}
	}
	if n < 400 {
		t.Errorf("only %d denials checked; the tables shrank", n)
	}
}

// TestReasonsNameTheAllowedForm checks the forms the contract names.
func TestReasonsNameTheAllowedForm(t *testing.T) {
	for cmd, form := range map[string]string{
		`git push -u origin "$(git branch --show-current)"`: "`git push -u origin HEAD`",
		"git push origin main":                              "`git push -u origin HEAD`",
		`trap "rm -f $tmp" EXIT`:                            "`trap '...'`",
		`sh -c "echo $(date)"`:                              "`sh -c '...'`",
		"git config core.hooksPath /dev/null":               "`git config core.hooksPath .githooks`",
		"gh pr merge 5":                                     "gh pr view",
		// "$@" and "${a[@]}" split inside double quotes too: the form is one variable.
		`git commit -m "$@"`:      `"$msg"`,
		`git commit -m "${m[@]}"`: `"$msg"`,
		`git commit -m $msg`:      "the value in double quotes",
		// An unquoted ? makes the endpoint a glob; in single quotes it is written out.
		"gh api repos/o/r/issues?state=open":                                   "`gh api 'repos/o/r/issues?state=open'`",
		"gh api https://api.github.com/repos/o/r/issues/5/comments?x=1 -f b=x": "'https://api.github.com/repos/o/r/issues/5/comments?x=1'",
	} {
		d := decide(cmd, "/fx/feat", corpusWorld().env())
		if d == nil || !strings.Contains(d.reason, "Allowed form: ") || !strings.Contains(d.reason[strings.Index(d.reason, "Allowed form: "):], form) {
			t.Errorf("%q: the reason should name %s: %v", cmd, form, d)
		}
	}
}
