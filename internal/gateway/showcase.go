package gateway

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

const (
	maxShowcaseItems   = 6
	maxShowcaseHTML    = 4 << 20 // 4 MiB self-contained HTML bundle (with embedded images)
	maxShowcaseBody    = 5 << 20 // JSON envelope around HTML
	showcaseMinGap     = 5 * time.Second
	maxShowcaseTitle   = 80
	maxShowcaseSummary = 200
	maxShowcaseModel   = 64

	// showcasePreviewCSP locks every published HTML portfolio inside a full browser sandbox with
	// zero JavaScript execution, zero external network access, and an opaque origin so untrusted
	// model-generated HTML can never run code on or read cookies/storage from the gateway domain.
	showcasePreviewCSP = "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'; " +
		"font-src 'none'; script-src 'none'; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
)

var showcaseSlugRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func validShowcaseSlug(s string) bool {
	return len(s) >= 3 && len(s) <= 40 && showcaseSlugRE.MatchString(s)
}

// showcaseMeta is the public metadata for one published community portfolio on GET /api/showcase.
type showcaseMeta struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Summary     string    `json:"summary,omitempty"`
	OwnerBox    string    `json:"owner_box,omitempty"`
	Publisher   string    `json:"publisher,omitempty"`
	CodeBox     string    `json:"code_box,omitempty"`
	CodeModel   string    `json:"code_model,omitempty"`
	ImageBox    string    `json:"image_box,omitempty"`
	ImageModel  string    `json:"image_model,omitempty"`
	ItemCount   int       `json:"item_count"`
	UpdatedAt   time.Time `json:"updated_at"`
	PreviewURL  string    `json:"preview_url"`
	DownloadURL string    `json:"download_url"`
}

type showcaseEntry struct {
	meta    showcaseMeta
	ownerID string // canonical publisher key: "box:<name>" or "key:<id>"
	html    string
}

// authShowcasePublisher accepts any active box owner key (whose box is enabled) OR any active
// peer-vouched consumer API key, so actual Community Tokens API users can publish portfolios
// using the same single CT_API_KEY they use for /v1/chat/completions and /v1/images/generations.
func (g *Gateway) authShowcasePublisher(ctx context.Context, w http.ResponseWriter, r *http.Request) (ownerID, ownerBox, publisher string, ok bool) {
	raw, hasBearer := bearer(r)
	if !hasBearer {
		writeError(w, http.StatusUnauthorized, "invalid key")
		return "", "", "", false
	}
	k, err := g.st.KeyByHash(ctx, hashSecret(raw))
	if errors.Is(err, store.ErrNoRows) || (err == nil && k.Disabled) {
		writeError(w, http.StatusUnauthorized, "invalid key")
		return "", "", "", false
	}
	if err != nil {
		internalError(w, "showcase auth", err)
		return "", "", "", false
	}
	if k.OwnerBox != "" {
		b, berr := g.st.GetBox(ctx, k.OwnerBox)
		if errors.Is(berr, store.ErrNoRows) || (berr == nil && b.Disabled) {
			writeError(w, http.StatusForbidden, "box is disabled")
			return "", "", "", false
		}
		if berr != nil {
			internalError(w, "showcase owner box", berr)
			return "", "", "", false
		}
		return "box:" + k.OwnerBox, k.OwnerBox, k.OwnerBox, true
	}
	n, verr := g.st.CountActiveVouches(ctx, store.VouchSubjectKey, k.ID)
	if verr != nil {
		internalError(w, "showcase vouch check", verr)
		return "", "", "", false
	}
	if n == 0 {
		writeError(w, http.StatusForbidden, "Publishing to /showcase requires a box owner key or a community-vouched API key. "+notVouched(k.Label))
		return "", "", "", false
	}
	pub := k.Label
	if pub == "" {
		pub = "vouched-key"
	}
	return "key:" + k.ID, "", pub, true
}

// showcaseState holds ephemeral published community portfolios strictly in gateway memory.
// Nothing is written to SQLite or logged.
type showcaseState struct {
	mu      sync.Mutex
	entries []showcaseEntry      // newest first, capped at maxShowcaseItems
	lastBy  map[string]time.Time // owner box -> last publish time
}

func (g *Gateway) listShowcase(w http.ResponseWriter, _ *http.Request) {
	g.showcase.mu.Lock()
	out := make([]showcaseMeta, len(g.showcase.entries))
	for i, e := range g.showcase.entries {
		out[i] = e.meta
	}
	g.showcase.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// postShowcase publishes or updates an ephemeral multi-node community portfolio (POST /api/showcase).
// Requires an active enrolled box owner key or a peer-vouched consumer API key.
func (g *Gateway) postShowcase(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	ownerID, ownerBox, publisher, ok := g.authShowcasePublisher(sctx, w, r)
	if !ok {
		return
	}
	var req struct {
		Slug       string `json:"slug"`
		Title      string `json:"title"`
		Summary    string `json:"summary"`
		CodeBox    string `json:"code_box"`
		CodeModel  string `json:"code_model"`
		ImageBox   string `json:"image_box"`
		ImageModel string `json:"image_model"`
		ItemCount  int    `json:"item_count"`
		HTML       string `json:"html"`
	}
	if !decodeJSON(w, r, maxShowcaseBody, &req) {
		return
	}
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if slug == "" {
		base := ownerBox
		if base == "" {
			base = "community"
		}
		slug = base + "-portfolio"
	}
	if !validShowcaseSlug(slug) {
		writeError(w, http.StatusBadRequest, "slug must be 3 to 40 lowercase letters, digits or hyphens")
		return
	}
	title := cleanBanterText(req.Title, maxShowcaseTitle)
	if title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	summary := cleanBanterText(req.Summary, maxShowcaseSummary)
	html := strings.TrimSpace(req.HTML)
	if html == "" {
		writeError(w, http.StatusBadRequest, "html is required")
		return
	}
	if len(html) > maxShowcaseHTML {
		writeError(w, http.StatusRequestEntityTooLarge, "html exceeds 4 MiB limit")
		return
	}
	codeBox := strings.ToLower(strings.TrimSpace(req.CodeBox))
	if codeBox != "" && !validBoxName(codeBox) {
		writeError(w, http.StatusBadRequest, "invalid code_box name")
		return
	}
	imageBox := strings.ToLower(strings.TrimSpace(req.ImageBox))
	if imageBox != "" && !validBoxName(imageBox) {
		writeError(w, http.StatusBadRequest, "invalid image_box name")
		return
	}
	itemCount := req.ItemCount
	if itemCount < 0 {
		itemCount = 0
	}
	now := g.now().UTC()

	g.showcase.mu.Lock()
	if g.showcase.lastBy == nil {
		g.showcase.lastBy = map[string]time.Time{}
	}
	if prev, seen := g.showcase.lastBy[ownerID]; seen && now.Sub(prev) < showcaseMinGap {
		g.showcase.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "slow down: wait 5 seconds between showcase updates")
		return
	}
	existingIdx := -1
	for i, e := range g.showcase.entries {
		if e.meta.ID == slug {
			if e.ownerID != ownerID {
				g.showcase.mu.Unlock()
				writeError(w, http.StatusForbidden, "that showcase slug belongs to another publisher")
				return
			}
			existingIdx = i
			break
		}
	}
	g.showcase.lastBy[ownerID] = now
	entry := showcaseEntry{
		ownerID: ownerID,
		meta: showcaseMeta{
			ID:          slug,
			Title:       title,
			Summary:     summary,
			OwnerBox:    ownerBox,
			Publisher:   publisher,
			CodeBox:     codeBox,
			CodeModel:   cleanBanterText(req.CodeModel, maxShowcaseModel),
			ImageBox:    imageBox,
			ImageModel:  cleanBanterText(req.ImageModel, maxShowcaseModel),
			ItemCount:   itemCount,
			UpdatedAt:   now,
			PreviewURL:  "/api/showcase/" + slug + "/preview",
			DownloadURL: "/api/showcase/" + slug + "/download",
		},
		html: html,
	}
	if existingIdx >= 0 {
		// Move updated portfolio to the front.
		g.showcase.entries = append(g.showcase.entries[:existingIdx], g.showcase.entries[existingIdx+1:]...)
	}
	g.showcase.entries = append([]showcaseEntry{entry}, g.showcase.entries...)
	if len(g.showcase.entries) > maxShowcaseItems {
		g.showcase.entries = g.showcase.entries[:maxShowcaseItems]
	}
	g.showcase.mu.Unlock()

	writeJSON(w, http.StatusOK, entry.meta)
}

func (g *Gateway) findShowcase(id string) (showcaseEntry, bool) {
	if !validShowcaseSlug(id) {
		return showcaseEntry{}, false
	}
	g.showcase.mu.Lock()
	defer g.showcase.mu.Unlock()
	for _, e := range g.showcase.entries {
		if e.meta.ID == id {
			return e, true
		}
	}
	return showcaseEntry{}, false
}

// previewShowcase serves a published portfolio's HTML inside a strict non-script browser sandbox.
func (g *Gateway) previewShowcase(w http.ResponseWriter, r *http.Request) {
	entry, ok := g.findShowcase(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown showcase")
		return
	}
	hd := w.Header()
	hd.Set("Content-Security-Policy", showcasePreviewCSP)
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(entry.html))
}

// downloadShowcase serves a published portfolio's self-contained HTML file as a download attachment.
func (g *Gateway) downloadShowcase(w http.ResponseWriter, r *http.Request) {
	entry, ok := g.findShowcase(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown showcase")
		return
	}
	hd := w.Header()
	hd.Set("Content-Security-Policy", showcasePreviewCSP)
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Disposition", `attachment; filename="`+entry.meta.ID+`.html"`)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(entry.html))
}
