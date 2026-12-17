package web

import (
	"regexp"
	"strings"
	"testing"
)

// TestKeyRateLine: the key form's rate line carries no figure of its own. It starts hidden, and
// common.js fills its two numbers from /api/site's rate_per_minute and rate_per_day, the limits the
// gateway enforces, and shows it only when both are whole numbers above zero. A gateway that sends
// neither leaves the line hidden.
func TestKeyRateLine(t *testing.T) {
	index, common := squash(read(t, "index.html")), read(t, "common.js")
	line := `<p class="hint" data-rate-line hidden>Each key allows <span data-rate-minute></span> calls a minute and ` +
		`<span data-rate-day></span> a day.</p>`
	if !strings.Contains(index, line) {
		t.Errorf("index.html lacks %q", line)
	}
	if figure := regexp.MustCompile(`\d[\d,]* calls a minute|\d[\d,]* a day`).FindString(visible(index)); figure != "" {
		t.Errorf("index.html states a rate of its own: %q", figure)
	}
	for _, want := range []string{`r.data.rate_per_minute`, `r.data.rate_per_day`, `"[data-rate-line]"`, `"[data-rate-minute]"`,
		`"[data-rate-day]"`, `Number.isInteger(`} {
		if !strings.Contains(common, want) {
			t.Errorf("common.js lacks %q", want)
		}
	}
}
