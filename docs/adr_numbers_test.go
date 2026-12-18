package docs

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestADRNumbersUnique: each ADR file holds a number no other ADR holds, and its title starts with
// that number, so "ADR 0025" in a comment or a doc names one record. Two pull requests merged on
// 17 December 2026 each added an ADR 0025.
func TestADRNumbersUnique(t *testing.T) {
	files, err := filepath.Glob("adr/*.md")
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`^(\d{4})-[a-z0-9-]+\.md$`)
	owner := map[string]string{}
	for _, f := range files {
		base := filepath.Base(f)
		if base == "README.md" {
			continue
		}
		m := named.FindStringSubmatch(base)
		if m == nil {
			t.Errorf("%s: the name does not start with a four-digit number", f)
			continue
		}
		if other, ok := owner[m[1]]; ok {
			t.Errorf("ADR %s is both %s and %s", m[1], other, base)
		}
		owner[m[1]] = base
		title, _, _ := strings.Cut(readDoc(t, f), "\n")
		if !strings.HasPrefix(title, "# "+m[1]+". ") {
			t.Errorf("%s: the title %q does not start with %q", f, title, "# "+m[1]+". ")
		}
	}
	if len(owner) == 0 {
		t.Fatal("no ADRs found under adr/")
	}
}
