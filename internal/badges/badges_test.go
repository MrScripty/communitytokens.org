package badges

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// design is the v1 set from docs/design/2026-12-11-badges-design.md, in its order, with the
// parameters the rules read.
var design = []struct {
	id, label, kind, howEarned string
	params                     map[string]int
}{
	{"compute-provider", "Compute Provider", KindRule, "The box answered its first call (a 2xx ledger row).", map[string]int{"calls": 1}},
	{"genesis-member", "Genesis Member", KindRule, "The box was enrolled by the end of 31 December 2026, Vancouver time.", map[string]int{"year": 2026, "month": 12, "day": 31}},
	{"gpu-contributor", "GPU Contributor", KindRule, "The box's card reports a GPU.", map[string]int{}},
	{"network-node", "Network Node", KindRule, "The box has been online for 24 hours in total.", map[string]int{"hours": 24}},
	{"public-ai-supporter", "Public AI Supporter", KindRule, "The box has answered 100 calls.", map[string]int{"calls": 100}},
	{"eow-founder", "EoW Founder", KindAdmin, "Granted by the Foundation.", map[string]int{}},
	{"community-builder", "Community Builder", KindAdmin, "Granted by the Foundation.", map[string]int{}},
}

// themes are the badge frames' colours from the mock-ups; each is a --<theme> colour in
// web/style.css.
var themes = []string{"cobalt", "purple", "teal", "gold", "black"}

// TestManifest: the manifest holds the design's seven badges in its order, with their labels,
// kinds, how-earned sentences and rule parameters; each draws an icon from the icon library, takes
// a theme from the mock-ups, and sets its label in one or two lines.
func TestManifest(t *testing.T) {
	all := All()
	if len(all) != len(design) {
		t.Fatalf("All() has %d badges, want %d", len(all), len(design))
	}
	icons := iconIDs(t)
	for i, w := range design {
		b := all[i]
		if b.ID != w.id || b.Label != w.label || b.Kind != w.kind || b.HowEarned != w.howEarned {
			t.Errorf("badge %d: %q %q %q %q, want %q %q %q %q", i, b.ID, b.Label, b.Kind, b.HowEarned, w.id, w.label, w.kind, w.howEarned)
		}
		if !maps.Equal(b.Params, w.params) {
			t.Errorf("%s: params %v, want %v", w.id, b.Params, w.params)
		}
		if !icons[b.Icon] {
			t.Errorf("%s: icon %q is not in web/img/icons/icons.json", w.id, b.Icon)
		}
		if !slices.Contains(themes, b.Theme) {
			t.Errorf("%s: theme %q, want one of %v", w.id, b.Theme, themes)
		}
		if n := len(b.Lines); n < 1 || n > 2 || strings.Join(b.Lines, " ") != b.Label || slices.Contains(b.Lines, "") {
			t.Errorf("%s: lines %q do not set the label %q in one or two lines", w.id, b.Lines, b.Label)
		}
		got, ok := Get(w.id)
		if !ok || got.ID != w.id || got.Label != w.label {
			t.Errorf("Get(%q) = %q, %v", w.id, got.ID, ok)
		}
	}
	for _, id := range []string{"", "nope", "Compute-Provider", "compute-provider "} {
		if _, ok := Get(id); ok {
			t.Errorf("Get(%q) found a badge", id)
		}
	}
}

// TestAllIsACopy: a caller that changes what All or Get returned leaves the manifest as it was.
func TestAllIsACopy(t *testing.T) {
	a := All()
	a[0].Label = "changed"
	a[0].Lines[0] = "changed"
	a[1].Params["year"] = 1999
	b, _ := Get("network-node")
	b.Params["hours"] = 1
	b.Lines[0] = "changed"
	c := All()
	if c[0].Label != "Compute Provider" || c[0].Lines[0] != "Compute" || c[1].Params["year"] != 2026 {
		t.Errorf("All() after a caller's change: %q %q %v", c[0].Label, c[0].Lines, c[1].Params)
	}
	if d, _ := Get("network-node"); d.Params["hours"] != 24 || d.Lines[0] != "Network" {
		t.Errorf("Get after a caller's change: %v %q", d.Params, d.Lines)
	}
}

// TestParseRejects: a manifest the gateway cannot trust fails to load: unknown fields, repeated or
// malformed ids, a kind outside rule and admin, lines that do not set the label, a missing icon,
// theme or sentence, and an empty list.
func TestParseRejects(t *testing.T) {
	good := `{"id":"a-b","label":"A B","lines":["A","B"],"icon":"globe","theme":"teal","kind":"rule","how_earned":"The box did it.","params":{"calls":1}}`
	if _, err := parse([]byte("[" + good + "]")); err != nil {
		t.Fatalf("a good manifest: %v", err)
	}
	for name, body := range map[string]string{
		"not a list":        `{}`,
		"empty":             `[]`,
		"unknown field":     `[{"id":"a-b","label":"A B","lines":["A","B"],"icon":"globe","theme":"teal","kind":"rule","how_earned":"x.","extra":1}]`,
		"repeated id":       "[" + good + "," + good + "]",
		"malformed id":      strings.Replace("["+good+"]", `"a-b"`, `"A B"`, 1),
		"kind":              strings.Replace("["+good+"]", `"rule"`, `"auto"`, 1),
		"lines":             strings.Replace("["+good+"]", `["A","B"]`, `["A","C"]`, 1),
		"three lines":       strings.Replace(strings.Replace("["+good+"]", `["A","B"]`, `["A","B","C"]`, 1), `"A B"`, `"A B C"`, 1),
		"empty line":        strings.Replace(strings.Replace("["+good+"]", `["A","B"]`, `["A",""]`, 1), `"A B"`, `"A "`, 1),
		"no icon":           strings.Replace("["+good+"]", `"globe"`, `""`, 1),
		"no theme":          strings.Replace("["+good+"]", `"teal"`, `""`, 1),
		"no sentence":       strings.Replace("["+good+"]", `"The box did it."`, `""`, 1),
		"trailing data":     "[" + good + "] []",
		"admin with params": strings.Replace("["+good+"]", `"rule"`, `"admin"`, 1),
	} {
		if _, err := parse([]byte(body)); err == nil {
			t.Errorf("%s: parse accepted %s", name, body)
		}
	}
}

// iconIDs are the ids in the icon library's manifest.
func iconIDs(t *testing.T) map[string]bool {
	t.Helper()
	body, err := os.ReadFile("../../web/img/icons/icons.json")
	if err != nil {
		t.Fatal(err)
	}
	var icons []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &icons); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, ic := range icons {
		ids[ic.ID] = true
	}
	return ids
}
