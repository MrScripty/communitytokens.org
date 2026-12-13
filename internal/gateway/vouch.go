package gateway

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

type vouchReq struct {
	SubjectType string `json:"subject_type"` // "box" or "key"
	SubjectID   string `json:"subject_id"`   // box name, or key id / unique ledger label
}

type vouchResp struct {
	SubjectType string   `json:"subject_type"`
	SubjectID   string   `json:"subject_id"` // the subject as the caller named it (shownSubject)
	Voucher     string   `json:"voucher,omitempty"`
	Count       int      `json:"count"`
	Vouchers    []string `json:"vouchers"`
}

// shownSubject is the subject_id an answer carries: the box name for a box, and for a key the
// reference the caller sent, trimmed. A caller who named a key by its ledger label gets the label
// back, since a key id goes only to the operator and the key holder.
func shownSubject(subjectType, subjectID, sent string) string {
	if subjectType == store.VouchSubjectKey {
		return strings.TrimSpace(sent)
	}
	return subjectID
}

// givenVouchView is one vouch in GET /api/vouches/mine: the subject as a person names it, the box
// name or the key's label, so a row can go back to POST /api/vouches/revoke as it is.
type givenVouchView struct {
	SubjectType string    `json:"subject_type"`
	SubjectID   string    `json:"subject_id"`
	VouchedAt   time.Time `json:"vouched_at"`
}

type myVouchesResp struct {
	Voucher string           `json:"voucher"`
	Vouches []givenVouchView `json:"vouches"`
}

// authOwnerBox verifies Authorization: Bearer <key> belongs to an active, non-disabled owner key
// whose box is also enabled, returning the owner's key and box name. A consumer key gets 403.
func (g *Gateway) authOwnerBox(ctx context.Context, w http.ResponseWriter, r *http.Request) (store.Key, bool) {
	return g.authOwnerBoxAs(ctx, w, r, http.StatusForbidden)
}

// authOwnerBoxAs is authOwnerBox answering notOwner to a key that holds no box.
func (g *Gateway) authOwnerBoxAs(ctx context.Context, w http.ResponseWriter, r *http.Request, notOwner int) (store.Key, bool) {
	raw, ok := bearer(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid key")
		return store.Key{}, false
	}
	k, err := g.st.KeyByHash(ctx, hashSecret(raw))
	if errors.Is(err, store.ErrNoRows) || (err == nil && k.Disabled) {
		writeError(w, http.StatusUnauthorized, "invalid key")
		return store.Key{}, false
	}
	if err != nil {
		internalError(w, "vouch auth", err)
		return store.Key{}, false
	}
	if k.OwnerBox == "" {
		writeError(w, notOwner, "only an enrolled box owner key can vouch")
		return store.Key{}, false
	}
	if k.OwnerBox == store.VoucherSteward {
		writeError(w, http.StatusForbidden, "reserved voucher name")
		return store.Key{}, false
	}
	b, err := g.st.GetBox(ctx, k.OwnerBox)
	if errors.Is(err, store.ErrNoRows) || (err == nil && b.Disabled) {
		writeError(w, http.StatusForbidden, "box is disabled")
		return store.Key{}, false
	}
	if err != nil {
		internalError(w, "vouch owner box", err)
		return store.Key{}, false
	}
	return k, true
}

// resolveVouchSubject validates (subjectType, rawID) and returns the canonical subjectID
// stored in the vouches table. On failure it writes the HTTP error response and returns ok=false.
// For publicRead (unauthenticated GET /api/vouches), disabled keys answer 404 (matching disabled
// boxes) to avoid acting as a disabled-key oracle.
func (g *Gateway) resolveVouchSubject(ctx context.Context, w http.ResponseWriter, subjectType, rawID string, publicRead bool) (string, bool) {
	id := strings.TrimSpace(rawID)
	switch subjectType {
	case store.VouchSubjectBox:
		if !validBoxName(id) {
			writeError(w, http.StatusBadRequest, "invalid box name")
			return "", false
		}
		b, err := g.st.GetBox(ctx, id)
		if errors.Is(err, store.ErrNoRows) || (err == nil && b.Disabled) {
			writeError(w, http.StatusNotFound, "unknown box")
			return "", false
		}
		if err != nil {
			internalError(w, "resolve vouch box", err)
			return "", false
		}
		return b.Name, true
	case store.VouchSubjectKey:
		if id == "" || len(id) > 64 {
			writeError(w, http.StatusBadRequest, "key id or label is required")
			return "", false
		}
		k, err := g.st.ResolveKeyRef(ctx, id)
		if errors.Is(err, store.ErrNoRows) {
			writeError(w, http.StatusNotFound, "unknown key")
			return "", false
		}
		if errors.Is(err, store.ErrAmbiguousKey) {
			writeError(w, http.StatusBadRequest, err.Error())
			return "", false
		}
		if err != nil {
			internalError(w, "resolve vouch key", err)
			return "", false
		}
		if k.Disabled {
			if publicRead {
				writeError(w, http.StatusNotFound, "unknown key")
			} else {
				writeError(w, http.StatusBadRequest, "key is disabled")
			}
			return "", false
		}
		return k.ID, true
	default:
		writeError(w, http.StatusBadRequest, `subject_type must be "box" or "key"`)
		return "", false
	}
}

// addVouch lets an active box owner vouch for another box or a consumer key (POST /api/vouches).
func (g *Gateway) addVouch(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	owner, ok := g.authOwnerBox(sctx, w, r)
	if !ok {
		return
	}
	var req vouchReq
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	stType := strings.TrimSpace(req.SubjectType)
	subID, ok := g.resolveVouchSubject(sctx, w, stType, req.SubjectID, false)
	if !ok {
		return
	}
	if stType == store.VouchSubjectBox && subID == owner.OwnerBox {
		writeError(w, http.StatusBadRequest, "cannot vouch for your own box")
		return
	}
	if stType == store.VouchSubjectKey && subID == owner.ID {
		writeError(w, http.StatusBadRequest, "cannot vouch for your own key")
		return
	}
	if err := g.st.AddVouch(sctx, stType, subID, owner.OwnerBox, g.now().UTC()); err != nil {
		internalError(w, "add vouch", err)
		return
	}
	if stType == store.VouchSubjectBox {
		g.invalidateCardAgg(subID)
	}
	vouchers, err := g.st.ActiveVouchers(sctx, stType, subID)
	if err != nil {
		internalError(w, "list vouchers", err)
		return
	}
	writeJSON(w, http.StatusOK, vouchResp{
		SubjectType: stType,
		SubjectID:   shownSubject(stType, subID, req.SubjectID),
		Voucher:     owner.OwnerBox,
		Count:       len(vouchers),
		Vouchers:    vouchers,
	})
}

// revokeVouch lets a box owner revoke their active vouch (POST /api/vouches/revoke).
func (g *Gateway) revokeVouch(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	owner, ok := g.authOwnerBox(sctx, w, r)
	if !ok {
		return
	}
	var req vouchReq
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	stType := strings.TrimSpace(req.SubjectType)
	subID, ok := g.resolveVouchSubject(sctx, w, stType, req.SubjectID, false)
	if !ok {
		return
	}
	err := g.st.RevokeVouch(sctx, stType, subID, owner.OwnerBox, g.now().UTC())
	if errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusNotFound, "vouch not found")
		return
	}
	if err != nil {
		internalError(w, "revoke vouch", err)
		return
	}
	if stType == store.VouchSubjectBox {
		g.invalidateCardAgg(subID)
	}
	vouchers, err := g.st.ActiveVouchers(sctx, stType, subID)
	if err != nil {
		internalError(w, "list vouchers", err)
		return
	}
	writeJSON(w, http.StatusOK, vouchResp{
		SubjectType: stType,
		SubjectID:   shownSubject(stType, subID, req.SubjectID),
		Voucher:     owner.OwnerBox,
		Count:       len(vouchers),
		Vouchers:    vouchers,
	})
}

// myVouches answers a box owner with the vouches their box has given that stand (GET
// /api/vouches/mine). A key is named by its label: a key id goes only to the operator and the key
// holder. The list holds only the owner's own vouches, so the caller proves the owner key first; a
// consumer key gets 401, as it is no credential for this list.
func (g *Gateway) myVouches(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	owner, ok := g.authOwnerBoxAs(sctx, w, r, http.StatusUnauthorized)
	if !ok {
		return
	}
	given, err := g.st.VouchesGiven(sctx, owner.OwnerBox)
	if err != nil {
		internalError(w, "list given vouches", err)
		return
	}
	out := myVouchesResp{Voucher: owner.OwnerBox, Vouches: []givenVouchView{}}
	for _, v := range given {
		out.Vouches = append(out.Vouches, givenVouchView{SubjectType: v.SubjectType, SubjectID: v.Shown, VouchedAt: v.VouchedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

// getVouches returns the public active vouchers (box names and steward only) for a box or key.
func (g *Gateway) getVouches(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	stType := strings.TrimSpace(r.URL.Query().Get("subject_type"))
	rawID := strings.TrimSpace(r.URL.Query().Get("subject_id"))
	subID, ok := g.resolveVouchSubject(sctx, w, stType, rawID, true)
	if !ok {
		return
	}
	vouchers, err := g.st.ActiveVouchers(sctx, stType, subID)
	if err != nil {
		internalError(w, "list vouchers", err)
		return
	}
	writeJSON(w, http.StatusOK, vouchResp{
		SubjectType: stType,
		SubjectID:   shownSubject(stType, subID, rawID),
		Count:       len(vouchers),
		Vouchers:    vouchers,
	})
}

// agentRotateOwnerKey lets an enrolled box rotate its own owner key without admin intervention or
// the previous owner key (POST /api/agent/rotate-owner-key). The caller authenticates with its
// active ctb_ box token (Authorization: Bearer) and names its box in the JSON body; the gateway
// disables the previous owner key, preserves the box token, badges, ledger and vouches, and returns
// the new ctk_ owner key once.
func (g *Gateway) agentRotateOwnerKey(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	raw, ok := bearer(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid box token")
		return
	}
	b, err := g.st.BoxByTokenHash(sctx, hashSecret(raw))
	if errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "invalid box token")
		return
	}
	if err != nil {
		internalError(w, "agent rotate owner key auth", err)
		return
	}
	if b.Disabled {
		writeError(w, http.StatusForbidden, "box is disabled")
		return
	}
	var req struct {
		Box string `json:"box"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if strings.TrimSpace(req.Box) != b.Name {
		writeError(w, http.StatusBadRequest, "box name does not match token")
		return
	}
	secret := newKey()
	k := store.Key{ID: newKeyID(), Label: keyLabel(secret), Hash: hashSecret(secret), OwnerBox: b.Name, CreatedAt: g.now().UTC()}
	if _, err := g.st.RotateOwnerKey(sctx, b.Name, k); errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "invalid box token")
		return
	} else if errors.Is(err, store.ErrBoxDisabled) {
		writeError(w, http.StatusForbidden, "box is disabled")
		return
	} else if err != nil {
		internalError(w, "agent rotate owner key", err)
		return
	}
	log.Printf("box %s: owner key rotated by agent (new key %s)", b.Name, k.ID)
	writeJSON(w, http.StatusOK, map[string]string{
		"box":       b.Name,
		"owner_key": secret,
		"label":     k.Label,
	})
}
