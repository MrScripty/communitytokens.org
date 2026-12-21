package docs

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/gateway"
)

// TestKeyLimitFigures: each line under design/, architecture/ and demo/ that gives a key's chat
// calls a minute and a day gives the gateway's defaults, gateway.DefaultPerMinute and
// gateway.DefaultPerDay (#243). A line that keeps an older figure as history passes when it also
// gives the defaults, as a dated note does. The /mcp limit has its own window and wording.
func TestKeyLimitFigures(t *testing.T) {
	limit := regexp.MustCompile(`(?i)\b(\d[\d,]*) (?:chat )?(?:calls|requests) (?:a|per|in any) (?:rolling )?minute and (\d[\d,]*) (?:a|per|in any) (?:rolling )?(?:day|24 hours)`)
	number := func(s string) int {
		n, err := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		if err != nil {
			t.Fatalf("figure %q: %v", s, err)
		}
		return n
	}
	found := 0
	for _, pattern := range []string{"design/*.md", "architecture/*.md", "demo/*.md"} {
		names, err := filepath.Glob(pattern)
		if err != nil || len(names) == 0 {
			t.Fatalf("no files match %s: %v", pattern, err)
		}
		for _, name := range names {
			for i, line := range strings.Split(readDoc(t, name), "\n") {
				ms := limit.FindAllStringSubmatch(line, -1)
				if len(ms) == 0 {
					continue
				}
				found++
				ok := false
				var given []string
				for _, m := range ms {
					given = append(given, m[1]+" and "+m[2])
					if number(m[1]) == gateway.DefaultPerMinute && number(m[2]) == gateway.DefaultPerDay {
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s:%d gives %s a minute and a day, want %d and %d",
						name, i+1, strings.Join(given, "; "), gateway.DefaultPerMinute, gateway.DefaultPerDay)
				}
			}
		}
	}
	// The docs give the limit in at least these places: the demo design, the explainer and four
	// architecture lines. Fewer means the pattern no longer reads the docs' wording.
	if found < 6 {
		t.Fatalf("found %d lines that give a key's limit, want at least 6", found)
	}
}
