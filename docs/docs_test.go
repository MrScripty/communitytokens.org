// Package docs holds tests of the repository's documents: the demo handout and script, the
// ADRs and the designs, read as files. They check what a reader would take as fact.
package docs

import (
	"os"
	"regexp"
	"testing"
)

func readDoc(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestExplainerKeyAndLedger: the handout says where a key link stays and what the ledger counts.
// The browser records a keyed address (#k=) in its history before the page strips it (ledger
// ruling 7e keeps the hand-off), and calls the gateway refuses before a box have no ledger row
// (ruling (a)).
func TestExplainerKeyAndLedger(t *testing.T) {
	for _, name := range []string{"demo/explainer.md", "demo/diagram.py"} {
		s := readDoc(t, name)
		for _, bad := range []string{`(?i)\bevery call\b`, `(?i)\bper call\b`, `(?i)\beach call is one row\b`, `(?i)memory only`} {
			if m := regexp.MustCompile(bad).FindString(s); m != "" {
				t.Errorf("%s says %q", name, m)
			}
		}
	}
	if want := "On a shared computer, use a private window or a fresh browser profile."; !regexp.MustCompile(regexp.QuoteMeta(want)).
		MatchString(readDoc(t, "demo/explainer.md")) {
		t.Errorf("demo/explainer.md lacks %q", want)
	}
}
