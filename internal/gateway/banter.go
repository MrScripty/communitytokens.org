package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	banterTTL        = 5 * time.Minute
	banterMinGap     = 2 * time.Second
	maxBanterRunes   = 140
	maxBanterModel   = 64
	defaultBanterWho = "bunny"
)

var validBanterSpeakers = map[string]bool{
	"bunny":   true,
	"bear":    true,
	"critter": true,
	"wizard":  true,
}

// banterEntry is one ephemeral live mascot utterance kept strictly in gateway memory. Nothing is
// written to SQLite or logged, preserving the no-prompt/no-answer storage guarantee.
type banterEntry struct {
	Speaker string    `json:"speaker"`
	Text    string    `json:"text"`
	Box     string    `json:"box,omitempty"`
	Model   string    `json:"model,omitempty"`
	TS      time.Time `json:"ts,omitempty"`
	Turn    int64     `json:"turn,omitempty"`
}

type banterState struct {
	mu      sync.Mutex
	current banterEntry
	turn    int64
	lastBy  map[string]time.Time // owner box -> last post time
}

// cleanBanterText collapses whitespace/newlines, strips control and bidi formatting characters,
// and caps the string at limit runes so a public speech bubble stays single-line and safe.
func cleanBanterText(s string, limit int) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			if r == '\n' || r == '\r' || r == '\t' {
				space = b.Len() > 0
			}
			continue
		}
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	out := b.String()
	runes := []rune(out)
	if len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit]))
	}
	return out
}

// getBanter serves the current live mascot utterance (GET /api/banter). Public, read-only, and
// served from memory so any number of dashboard viewers share one state without calling an LLM.
func (g *Gateway) getBanter(w http.ResponseWriter, _ *http.Request) {
	now := g.now().UTC()
	g.banter.mu.Lock()
	cur := g.banter.current
	g.banter.mu.Unlock()
	if cur.Text == "" || now.Sub(cur.TS) > banterTTL {
		writeJSON(w, http.StatusOK, banterEntry{Speaker: defaultBanterWho})
		return
	}
	writeJSON(w, http.StatusOK, cur)
}

// postBanter updates the ephemeral live mascot utterance (POST /api/banter). Requires an active
// enrolled box owner key (Authorization: Bearer <owner-key>) so only trusted community compute
// providers can update the public speech bubble.
func (g *Gateway) postBanter(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	owner, ok := g.authOwnerBox(sctx, w, r)
	if !ok {
		return
	}
	var req struct {
		Speaker string `json:"speaker"`
		Text    string `json:"text"`
		Box     string `json:"box"`
		Model   string `json:"model"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	speaker := strings.ToLower(strings.TrimSpace(req.Speaker))
	if !validBanterSpeakers[speaker] {
		writeError(w, http.StatusBadRequest, `speaker must be "bunny", "bear", "critter" or "wizard"`)
		return
	}
	text := cleanBanterText(req.Text, maxBanterRunes)
	if text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	box := owner.OwnerBox
	if wantBox := strings.TrimSpace(req.Box); wantBox != "" {
		if !validBoxName(wantBox) {
			writeError(w, http.StatusBadRequest, "invalid box name")
			return
		}
		if b, err := g.st.GetBox(sctx, wantBox); err == nil && !b.Disabled {
			box = b.Name
		} else {
			writeError(w, http.StatusBadRequest, "unknown box")
			return
		}
	}
	model := cleanBanterText(req.Model, maxBanterModel)
	now := g.now().UTC()

	g.banter.mu.Lock()
	if g.banter.lastBy == nil {
		g.banter.lastBy = map[string]time.Time{}
	}
	if prev, seen := g.banter.lastBy[owner.OwnerBox]; seen && now.Sub(prev) < banterMinGap {
		g.banter.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "slow down: wait 2 seconds between banter lines")
		return
	}
	g.banter.lastBy[owner.OwnerBox] = now
	g.banter.turn++
	entry := banterEntry{
		Speaker: speaker,
		Text:    text,
		Box:     box,
		Model:   model,
		TS:      now,
		Turn:    g.banter.turn,
	}
	g.banter.current = entry
	g.banter.mu.Unlock()

	writeJSON(w, http.StatusOK, entry)
}
