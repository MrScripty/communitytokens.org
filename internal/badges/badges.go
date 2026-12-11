// Package badges is the badge library. Its manifest, badges.json, is compiled in: for each badge
// the id, the label and the one or two lines it is set in, the icon and theme its 88×31 image
// draws, whether a rule or an admin awards it, the sentence that says how it is earned, and the
// parameters of its rule. tools/cmd/badges composes the images in web/img/badges from the same
// file.
package badges

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The kinds of badge. The gateway awards a rule badge when the records show its rule was met; the
// Foundation grants an admin badge over SSH.
const (
	KindRule  = "rule"
	KindAdmin = "admin"
)

// Badge is one entry of the manifest.
type Badge struct {
	ID        string         `json:"id"`
	Label     string         `json:"label"`
	Lines     []string       `json:"lines"`
	Icon      string         `json:"icon"`
	Theme     string         `json:"theme"`
	Kind      string         `json:"kind"`
	HowEarned string         `json:"how_earned"`
	Params    map[string]int `json:"params"`
}

//go:embed badges.json
var manifestJSON []byte

// manifest is the parsed manifest, in its order. Callers get copies.
var manifest = mustParse(manifestJSON)

var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// All returns every badge in manifest order.
func All() []Badge {
	out := make([]Badge, len(manifest))
	for i, b := range manifest {
		out[i] = b.clone()
	}
	return out
}

// Get returns the badge with the id, and whether there is one.
func Get(id string) (Badge, bool) {
	for _, b := range manifest {
		if b.ID == id {
			return b.clone(), true
		}
	}
	return Badge{}, false
}

func (b Badge) clone() Badge {
	b.Lines = slices.Clone(b.Lines)
	b.Params = maps.Clone(b.Params)
	return b
}

func mustParse(data []byte) []Badge {
	all, err := parse(data)
	if err != nil {
		panic("badges.json: " + err.Error()) // compiled in, so TestManifest fails before any build ships
	}
	return all
}

// parse reads a manifest and refuses one the gateway cannot trust: unknown fields, a repeated or
// malformed id, a kind other than rule or admin, lines that do not set the label in one or two,
// a missing icon, theme or sentence, or parameters on an admin badge, which has no rule.
func parse(data []byte) ([]Badge, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var all []Badge
	if err := dec.Decode(&all); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data follows the list")
	}
	if len(all) == 0 {
		return nil, errors.New("the list is empty")
	}
	seen := map[string]bool{}
	for _, b := range all {
		switch {
		case !idPattern.MatchString(b.ID) || seen[b.ID]:
			return nil, fmt.Errorf("id %q is malformed or repeated", b.ID)
		case b.Kind != KindRule && b.Kind != KindAdmin:
			return nil, fmt.Errorf("%s: kind %q, want %q or %q", b.ID, b.Kind, KindRule, KindAdmin)
		case len(b.Lines) < 1 || len(b.Lines) > 2 || slices.Contains(b.Lines, "") || strings.Join(b.Lines, " ") != b.Label:
			return nil, fmt.Errorf("%s: lines %q do not set the label %q in one or two lines", b.ID, b.Lines, b.Label)
		case b.Icon == "" || b.Theme == "" || b.HowEarned == "":
			return nil, fmt.Errorf("%s: an icon, a theme and a how-earned sentence are required", b.ID)
		case b.Kind == KindAdmin && len(b.Params) > 0:
			return nil, fmt.Errorf("%s: an admin badge has no rule to take parameters", b.ID)
		}
		seen[b.ID] = true
	}
	return all, nil
}
