package web

import (
	"regexp"
	"strings"
	"testing"
)

// TestNetworkMapSheet: the map's look is in one sheet that both pages with a map link before their own.
// It stands beside any other sheet: it names its colours itself and loads nothing. All that moves is for
// people who did not ask for less motion, and stops with the page's pause.
func TestNetworkMapSheet(t *testing.T) {
	css := served(t, "/network-map.css")
	for _, page := range []string{"index.html", "dashboard.html"} {
		html := strings.Replace(read(t, page), `<link rel="stylesheet" href="/frame.css">`, "", 1) // the frame's comes first on every page
		ours, first := strings.Index(html, `<link rel="stylesheet" href="/network-map.css">`), strings.Index(html, `<link rel="stylesheet"`)
		if ours < 0 || ours != first {
			t.Errorf("%s does not link network-map.css ahead of its own sheets", page)
		}
	}
	for _, bad := range []string{"@import", "url(", "http://", "https://"} {
		if strings.Contains(css, bad) {
			t.Errorf("network-map.css has %q", bad)
		}
	}
	if again := regexp.MustCompile(`(?m)^\.(net-label|link|node|key-dot|legend-keys)[ .:\[][^{]*\{`).FindString(read(t, "style.css")); again != "" {
		t.Errorf("style.css has a rule of the map too: %s", again)
	}

	vars := map[string]string{}
	for _, m := range regexp.MustCompile(`(--map-[a-z-]+):\s*(#[0-9a-f]{6});`).FindAllStringSubmatch(css, -1) {
		vars[m[1]] = m[2]
	}
	for _, m := range regexp.MustCompile(`var\((--[a-z-]+)\)`).FindAllStringSubmatch(css, -1) {
		if vars[m[1]] == "" && m[1] != "--body" { // every sheet of ours names the font of the text
			t.Errorf("network-map.css uses %s, which it does not name", m[1])
		}
	}

	block := regexp.MustCompile(`(?s)@media \(prefers-reduced-motion: no-preference\) \{(.*?)\n\}\n`)
	moving := block.FindStringSubmatch(css)
	if moving == nil || regexp.MustCompile(`(animation|transition)[a-z-]*\s*:|@keyframes`).MatchString(block.ReplaceAllString(css, "")) {
		t.Error("network-map.css moves outside prefers-reduced-motion: no-preference")
	}
	rules := regexp.MustCompile(`(?s)([^{}]+)\{[^{}]*animation[^{}]*\}`).FindAllStringSubmatch(strings.Join(moving, ""), -1)
	if len(rules) < 3 {
		t.Fatalf("the check on motion finds %d rules", len(rules))
	}
	for _, r := range rules {
		for _, sel := range strings.Split(regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(r[1], ""), ",") {
			if !strings.HasPrefix(strings.TrimSpace(sel), ":root:not(.still) ") {
				t.Errorf("the pause leaves %s moving", strings.TrimSpace(sel))
			}
		}
	}

	// A text reaches 4.5:1 on the ground its note names.
	texts := 0
	for _, m := range regexp.MustCompile(`fill: var\((--map-[a-z-]+)\);\s*/\* on: (--map-[a-z-]+) \*/`).FindAllStringSubmatch(css, -1) {
		texts++
		if r := contrast(vars[m[1]], vars[m[2]]); r < 4.5 {
			t.Errorf("text in %s on %s is %.2f:1, under 4.5:1", m[1], m[2], r)
		}
	}
	if texts < 5 {
		t.Errorf("%d colours of text checked, want each label's", texts)
	}
	// What a face says, and the computer round it, reach 3:1.
	for _, c := range [][2]string{
		{"--map-ink", "--map-lime"}, {"--map-ink", "--map-shine"}, {"--map-ink", "--map-gold"}, {"--map-ink", "--map-lit"},
		{"--map-off-ink", "--map-off-glass"}, {"--map-lime", "--map-night"}, {"--map-case", "--map-night"}, {"--map-low", "--map-night"},
		{"--map-off-case", "--map-night"}, {"--map-off-lit", "--map-night"}, {"--map-gold", "--map-night"},
	} {
		if r := contrast(vars[c[0]], vars[c[1]]); r < 3 {
			t.Errorf("%s on %s is %.2f:1, under 3:1", c[0], c[1], r)
		}
	}
}
