package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	unifiedModelAuto = "auto"
	videoJobTTL      = 2 * time.Hour
	maxTrackedVideos = 1024
	browserPrefix    = "browser:"
	wasmPrefix       = "wasm:"
	headerNodeKind   = "X-CT-Node-Kind"
	headerExposeList = "X-CT-Box, X-CT-Model, X-CT-Node-Kind"
	unifiedOwnedBy   = "communitytokens"
	nodeKindAny      = "any"
)

var toolCallKeys = []string{"tools", "tool_choice", "functions", "function_call"}

var capModelRE = map[string]*regexp.Regexp{
	"transcriptions": regexp.MustCompile(`(?i)whisper|transcrib|stt|asr|parakeet|moonshine|sensevoice`),
	"speech":         regexp.MustCompile(`(?i)kokoro|tts|speech|piper|bark|chatterbox|orpheus|f5[-_]?tts|cosyvoice|marvis`),
	"images":         regexp.MustCompile(`(?i)flux|sdxl|sd3|stable[-_ ]?diffusion|z[-_]?image|kolors|imagen|dall|pixart|hidream|qwen[-_]?image`),
	"videos":         regexp.MustCompile(`(?i)\bwan\b|wan2|ltx|mochi|hunyuan[-_]?video|cogvideo|veo|sora|video|t2v|i2v`),
}

func looksNonChatModel(name string) bool {
	for _, re := range capModelRE {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// pickAutoModel selects the matching concrete model on a box for model="auto" so dual-model boxes
// (for example kokoro + whisper) route each endpoint to its matching model, and legacy agents with
// empty capabilities serving an image/audio/video model are not selected for chat.
func pickAutoModel(models []proto.Model, reqCap string, declaredCaps []string) string {
	if len(models) == 0 {
		return ""
	}
	if reqCap == "chat" {
		for _, m := range models {
			if m.Name != "" && !looksNonChatModel(m.Name) {
				return m.Name
			}
		}
		if len(proto.NormalizeCapabilities(declaredCaps)) == 0 {
			return ""
		}
		return models[0].Name
	}
	if re, ok := capModelRE[reqCap]; ok {
		for _, m := range models {
			if m.Name != "" && re.MatchString(m.Name) {
				return m.Name
			}
		}
		for _, m := range models {
			if m.Name == "" {
				continue
			}
			matchesOther := false
			for otherCap, otherRE := range capModelRE {
				if otherCap != reqCap && otherRE.MatchString(m.Name) {
					matchesOther = true
					break
				}
			}
			if !matchesOther {
				return m.Name
			}
		}
	}
	return models[0].Name
}

// serveUnified handles the pool-level OpenAI-compatible /v1 API on gateway.<Domain> and <Domain>.
// It keeps per-box endpoints untouched while routing across online dedicated boxes (and opt-in
// vouched BrowserNode.exe tabs when requested explicitly).
func (g *Gateway) serveUnified(w http.ResponseWriter, r *http.Request) {
	p := g.proxy
	sctx := context.WithoutCancel(r.Context())
	start := p.now()

	hd := w.Header()
	hd.Set("Access-Control-Allow-Origin", p.AllowOrigin)
	hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CT-Node-Kind")
	hd.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	hd.Set("Access-Control-Expose-Headers", headerExposeList)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	videoJobID, videoContent, videoJob := proto.ValidVideoJobPath(r.URL.Path)
	isVideoGet := r.Method == http.MethodGet && videoJob
	relayed := (r.Method == http.MethodPost && isRelayedPath(r.URL.Path)) || isVideoGet
	if !relayed && (r.Method != http.MethodGet || r.URL.Path != pathModels) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	key, err := p.key(r)
	if err != nil {
		if !errors.Is(err, store.ErrNoRows) {
			log.Printf("unified key lookup: %v", err)
		}
		writeError(w, http.StatusUnauthorized, "invalid key")
		return
	}

	if !relayed {
		g.writeUnifiedModels(sctx, w, r, key)
		return
	}

	if isVideoGet {
		g.serveUnifiedVideoGet(sctx, w, r, key, videoJobID, videoContent, start)
		return
	}

	// One rate-limit hit per unified call, regardless of how many boxes failover tries.
	if !p.allow(key.ID, start) {
		writeError(w, http.StatusTooManyRequests, "rate limit")
		return
	}

	limit := int64(MaxBody)
	if r.URL.Path == pathAudioTranscriptions {
		limit = MaxAudioBody
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the request body")
		return
	}
	if int64(len(body)) > limit {
		writeError(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}

	reqModel, hasTools, err := extractRequestedModel(r.URL.Path, r.Header.Get("Content-Type"), body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	nodeKind := strings.ToLower(strings.TrimSpace(r.Header.Get(headerNodeKind)))
	wantBrowserOnly := nodeKind == nodeKindWasmTab
	allowBrowserFallback := nodeKind == nodeKindAny
	browserModel := reqModel
	if m, ok := strings.CutPrefix(reqModel, browserPrefix); ok {
		wantBrowserOnly = true
		browserModel = m
	} else if m, ok := strings.CutPrefix(reqModel, wasmPrefix); ok {
		wantBrowserOnly = true
		browserModel = m
	}

	if wantBrowserOnly {
		if r.URL.Path != pathChatCompletions {
			writeError(w, http.StatusBadRequest, "browser nodes serve /v1/chat/completions only")
			return
		}
		g.serveUnifiedBrowserChat(sctx, w, r, key, browserModel, body)
		return
	}

	reqCap := capabilityForPath(r.URL.Path)
	cands, skippedVouched, skippedTools, err := g.unifiedCandidates(sctx, key, reqCap, reqModel, hasTools)
	if err != nil {
		internalError(w, "unified candidates", err)
		return
	}
	if len(cands) == 0 {
		if allowBrowserFallback && r.URL.Path == pathChatCompletions {
			g.serveUnifiedBrowserChat(sctx, w, r, key, reqModel, body)
			return
		}
		switch {
		case skippedVouched > 0:
			writeError(w, http.StatusForbidden, notVouched(key.Label))
		case skippedTools > 0:
			writeError(w, http.StatusBadRequest, "tool calls are disabled on boxes serving this model")
		case reqModel == unifiedModelAuto:
			writeError(w, http.StatusServiceUnavailable, "no online box available for "+reqCap)
		default:
			writeError(w, http.StatusServiceUnavailable, "no online box serving model: "+reqModel)
		}
		return
	}

	g.dispatchUnified(w, r, key, reqModel, body, cands, start)
}

type unifiedCandidate struct {
	box   string
	model string
	snap  boxSnapshot
}

type callerAccess struct {
	key          store.Key
	anyOwner     bool
	hasVouch     bool
	checkedOwner bool
	checkedVouch bool
}

func (g *Gateway) canCallVouchedBox(ctx context.Context, ca *callerAccess, box string) (bool, error) {
	if ca.key.OwnerBox == box {
		return true, nil
	}
	if ca.key.OwnerBox != "" {
		if !ca.checkedOwner {
			ca.checkedOwner = true
			owner, err := g.st.GetBox(ctx, ca.key.OwnerBox)
			if err == nil && !owner.Disabled {
				ca.anyOwner = true
			} else if err != nil && !errors.Is(err, store.ErrNoRows) {
				return false, err
			}
		}
		if ca.anyOwner {
			return true, nil
		}
	}
	if !ca.checkedVouch {
		ca.checkedVouch = true
		n, err := g.st.CountActiveVouches(ctx, store.VouchSubjectKey, ca.key.ID)
		if err != nil {
			return false, err
		}
		ca.hasVouch = n > 0
	}
	return ca.hasVouch, nil
}

func (g *Gateway) disabledBoxSet(ctx context.Context) (map[string]bool, error) {
	boxes, err := g.st.ListBoxes(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(boxes))
	for _, b := range boxes {
		if b.Disabled {
			out[b.Name] = true
		}
	}
	return out, nil
}

func (g *Gateway) writeUnifiedModels(sctx context.Context, w http.ResponseWriter, r *http.Request, key store.Key) {
	disabled, err := g.disabledBoxSet(sctx)
	if err != nil {
		internalError(w, "unified models", err)
		return
	}
	snaps := g.hub.onlineSnapshots()
	ca := &callerAccess{key: key}

	type agg struct {
		replicas int
		caps     map[string]bool
	}
	byModel := map[string]*agg{}
	fleetCaps := map[string]bool{}
	eligibleBoxes := 0

	nodeKind := strings.ToLower(strings.TrimSpace(r.Header.Get(headerNodeKind)))
	if nodeKind != nodeKindWasmTab {
		for _, snap := range snaps {
			if disabled[snap.name] || isTest(snap.name) || len(snap.models) == 0 {
				continue
			}
			if snap.vouchedOnly {
				ok, err := g.canCallVouchedBox(sctx, ca, snap.name)
				if err != nil {
					internalError(w, "unified models vouch", err)
					return
				}
				if !ok {
					continue
				}
			}
			eligibleBoxes++
			caps := effectiveCapabilities(snap.capabilities)
			for _, capName := range caps {
				fleetCaps[capName] = true
			}
			seen := map[string]bool{}
			for _, m := range snap.models {
				if m.Name == "" || seen[m.Name] {
					continue
				}
				seen[m.Name] = true
				entry := byModel[m.Name]
				if entry == nil {
					entry = &agg{caps: map[string]bool{}}
					byModel[m.Name] = entry
				}
				entry.replicas++
				for _, capName := range caps {
					entry.caps[capName] = true
				}
			}
		}
	}

	if nodeKind == nodeKindWasmTab || nodeKind == nodeKindAny {
		for _, bn := range g.listOnlineBrowserNodes() {
			if bn.model == "" {
				continue
			}
			eligibleBoxes++
			fleetCaps["chat"] = true
			entry := byModel[bn.model]
			if entry == nil {
				entry = &agg{caps: map[string]bool{}}
				byModel[bn.model] = entry
			}
			entry.replicas++
			entry.caps["chat"] = true
		}
	}

	type unifiedModelItem struct {
		ID           string   `json:"id"`
		Object       string   `json:"object"`
		OwnedBy      string   `json:"owned_by"`
		Replicas     int      `json:"replicas"`
		Capabilities []string `json:"capabilities"`
	}
	out := struct {
		Object string             `json:"object"`
		Data   []unifiedModelItem `json:"data"`
	}{Object: "list", Data: []unifiedModelItem{}}

	if eligibleBoxes > 0 {
		out.Data = append(out.Data, unifiedModelItem{
			ID:           unifiedModelAuto,
			Object:       "model",
			OwnedBy:      unifiedOwnedBy,
			Replicas:     eligibleBoxes,
			Capabilities: sortedCapKeys(fleetCaps),
		})
	}
	for _, id := range slices.Sorted(maps.Keys(byModel)) {
		entry := byModel[id]
		out.Data = append(out.Data, unifiedModelItem{
			ID:           id,
			Object:       "model",
			OwnedBy:      unifiedOwnedBy,
			Replicas:     entry.replicas,
			Capabilities: sortedCapKeys(entry.caps),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func sortedCapKeys(m map[string]bool) []string {
	return proto.NormalizeCapabilities(slices.Collect(maps.Keys(m)))
}

func effectiveCapabilities(caps []string) []string {
	norm := proto.NormalizeCapabilities(caps)
	if len(norm) == 0 {
		return []string{"chat"}
	}
	return norm
}

func capabilityForPath(path string) string {
	switch path {
	case pathChatCompletions:
		return "chat"
	case pathImagesGenerations:
		return "images"
	case pathAudioSpeech:
		return "speech"
	case pathAudioTranscriptions:
		return "transcriptions"
	case pathVideos:
		return "videos"
	default:
		return ""
	}
}

func (g *Gateway) unifiedCandidates(sctx context.Context, key store.Key, reqCap, reqModel string, hasTools bool) ([]unifiedCandidate, int, int, error) {
	disabled, err := g.disabledBoxSet(sctx)
	if err != nil {
		return nil, 0, 0, err
	}
	snaps := g.hub.onlineSnapshots()
	ca := &callerAccess{key: key}

	var cands []unifiedCandidate
	skippedVouched := 0
	skippedTools := 0

	for _, snap := range snaps {
		if disabled[snap.name] || isTest(snap.name) || len(snap.models) == 0 {
			continue
		}
		caps := effectiveCapabilities(snap.capabilities)
		if reqCap != "" && !slices.Contains(caps, reqCap) {
			continue
		}
		concrete := ""
		if reqModel == unifiedModelAuto {
			concrete = pickAutoModel(snap.models, reqCap, snap.capabilities)
		} else {
			for _, m := range snap.models {
				if m.Name == reqModel {
					concrete = m.Name
					break
				}
			}
		}
		if concrete == "" {
			continue
		}
		if hasTools && snap.allowTools != nil && !*snap.allowTools {
			skippedTools++
			continue
		}
		if snap.vouchedOnly {
			ok, err := g.canCallVouchedBox(sctx, ca, snap.name)
			if err != nil {
				return nil, 0, 0, err
			}
			if !ok {
				skippedVouched++
				continue
			}
		}
		cands = append(cands, unifiedCandidate{box: snap.name, model: concrete, snap: snap})
	}

	if len(cands) <= 1 {
		return cands, skippedVouched, skippedTools, nil
	}

	// Sort deterministically by box name first, then rotate tie-break order by an atomic counter
	// so equally loaded replicas distribute traffic evenly across GPUs.
	slices.SortFunc(cands, func(a, b unifiedCandidate) int {
		return strings.Compare(a.box, b.box)
	})
	offset := int((g.proxy.rr.Add(1) - 1) % int64(len(cands)))
	if offset > 0 {
		cands = append(cands[offset:], cands[:offset]...)
	}

	slices.SortStableFunc(cands, func(a, b unifiedCandidate) int {
		aFree := a.snap.running < max(a.snap.slots, 1)
		bFree := b.snap.running < max(b.snap.slots, 1)
		if aFree != bFree {
			if aFree {
				return -1
			}
			return 1
		}
		aLoad := a.snap.running + a.snap.queue
		bLoad := b.snap.running + b.snap.queue
		if aLoad != bLoad {
			return aLoad - bLoad
		}
		aAvail := max(a.snap.slots, 1) - a.snap.running
		bAvail := max(b.snap.slots, 1) - b.snap.running
		if aAvail != bAvail {
			return bAvail - aAvail
		}
		return 0
	})
	return cands, skippedVouched, skippedTools, nil
}

func (g *Gateway) dispatchUnified(w http.ResponseWriter, r *http.Request, key store.Key, reqModel string, body []byte, cands []unifiedCandidate, start time.Time) {
	p := g.proxy
	ctx := r.Context()
	sctx := context.WithoutCancel(ctx)

	type prepared struct {
		cand   unifiedCandidate
		frame  proto.Frame
		model  string
		stream bool
		rm     requestMedia
	}

	prepareFor := func(cand unifiedCandidate) (prepared, error) {
		candBody := body
		candReq := r
		if reqModel == unifiedModelAuto {
			var err error
			if r.URL.Path == pathAudioTranscriptions {
				newCT, newBody, rerr := rewriteMultipartModel(r.Header.Get("Content-Type"), body, cand.model)
				if rerr != nil {
					return prepared{}, rerr
				}
				candBody = newBody
				clone := r.Clone(ctx)
				clone.Header = r.Header.Clone()
				clone.Header.Set("Content-Type", newCT)
				candReq = clone
			} else {
				candBody, err = rewriteJSONModel(body, cand.model)
				if err != nil {
					return prepared{}, err
				}
			}
		}
		frame, model, stream, rm, err := p.prepareRelay(sctx, candReq, cand.box, candBody)
		if err != nil {
			return prepared{}, err
		}
		return prepared{cand: cand, frame: frame, model: model, stream: stream, rm: rm}, nil
	}

	var busy []prepared
	var lastErr error
	var lastBox, lastModel string

	// Pass 1: try every candidate non-blockingly so saturated or disconnecting boxes fail over immediately.
	for _, cand := range cands {
		if ctx.Err() != nil {
			break
		}
		prep, err := prepareFor(cand)
		if err != nil {
			if errors.Is(err, errInternal) {
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			lastErr, lastBox, lastModel = err, cand.box, cand.model
			continue
		}
		s, err := p.hub.TryDo(ctx, cand.box, key.OwnerBox == cand.box, prep.stream, prep.frame)
		if err == nil {
			g.finishUnifiedStream(sctx, w, r, key, prep.cand.box, prep.model, s, prep.frame, prep.rm, start)
			return
		}
		lastErr, lastBox, lastModel = err, cand.box, prep.model
		if errors.Is(err, ErrBusy) {
			busy = append(busy, prep)
			continue
		}
		if ctx.Err() != nil {
			break
		}
	}

	// Pass 2: every live candidate was busy; queue on the least-loaded candidate (and fail over if it drops).
	for _, prep := range busy {
		if ctx.Err() != nil {
			break
		}
		s, err := p.hub.Do(ctx, prep.cand.box, key.OwnerBox == prep.cand.box, prep.stream, prep.frame)
		if err == nil {
			g.finishUnifiedStream(sctx, w, r, key, prep.cand.box, prep.model, s, prep.frame, prep.rm, start)
			return
		}
		lastErr, lastBox, lastModel = err, prep.cand.box, prep.model
		if ctx.Err() != nil {
			break
		}
	}

	status := http.StatusServiceUnavailable
	msg := "no online box available"
	if lastErr != nil {
		status = statusOf(lastErr)
		msg = lastErr.Error()
		if !isHubRelayErr(lastErr) {
			status = http.StatusBadRequest
		}
	}
	if ctx.Err() == nil {
		writeError(w, status, msg)
	}
	if lastBox != "" && (lastErr == nil || isHubRelayErr(lastErr)) {
		p.ledger(sctx, lastBox, key.ID, lastModel, start, status, nil)
	}
}

func isHubRelayErr(err error) bool {
	var ae *AgentError
	return errors.Is(err, ErrBusy) || errors.Is(err, ErrOffline) || errors.Is(err, ErrWentOffline) ||
		errors.Is(err, ErrTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &ae) || errors.Is(err, errTooSlow)
}

func (g *Gateway) finishUnifiedStream(sctx context.Context, w http.ResponseWriter, r *http.Request, key store.Key, box, model string, s *Stream, req proto.Frame, rm requestMedia, start time.Time) {
	status, m, abort := g.proxy.relayStream(w, r, box, model, s, req, rm, start)
	if r.URL.Path == pathVideos && status >= 200 && status <= 299 && m != nil && m.jsonBody && len(m.body) > 0 {
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(m.body, &v) == nil && v.ID != "" {
			g.proxy.rememberVideoJob(v.ID, box, model, key.ID)
		}
	}
	g.proxy.ledger(sctx, box, key.ID, model, start, status, m)
	if abort {
		panic(http.ErrAbortHandler)
	}
}

func (p *Proxy) rememberVideoJob(jobID, box, model, keyID string) {
	now := p.now()
	p.videoJobsMu.Lock()
	defer p.videoJobsMu.Unlock()
	if p.videoJobs == nil {
		p.videoJobs = map[string]videoJobRoute{}
	}
	for id, entry := range p.videoJobs {
		if now.Sub(entry.createdAt) > videoJobTTL {
			delete(p.videoJobs, id)
		}
	}
	if len(p.videoJobs) >= maxTrackedVideos {
		var oldestID string
		var oldestAt time.Time
		for id, entry := range p.videoJobs {
			if oldestID == "" || entry.createdAt.Before(oldestAt) {
				oldestID, oldestAt = id, entry.createdAt
			}
		}
		if oldestID != "" {
			delete(p.videoJobs, oldestID)
		}
	}
	p.videoJobs[jobID] = videoJobRoute{box: box, model: model, keyID: keyID, createdAt: now}
}

func (p *Proxy) lookupVideoJob(jobID string) (videoJobRoute, bool) {
	now := p.now()
	p.videoJobsMu.Lock()
	defer p.videoJobsMu.Unlock()
	entry, ok := p.videoJobs[jobID]
	if !ok {
		return videoJobRoute{}, false
	}
	if now.Sub(entry.createdAt) > videoJobTTL {
		delete(p.videoJobs, jobID)
		return videoJobRoute{}, false
	}
	return entry, true
}

func (g *Gateway) serveUnifiedVideoGet(sctx context.Context, w http.ResponseWriter, r *http.Request, key store.Key, jobID string, isContent bool, start time.Time) {
	p := g.proxy
	route, ok := p.lookupVideoJob(jobID)
	if !ok || (route.keyID != "" && route.keyID != key.ID && key.OwnerBox != route.box) {
		writeError(w, http.StatusNotFound, "unknown video job")
		return
	}
	b, err := p.st.GetBox(sctx, route.box)
	if errors.Is(err, store.ErrNoRows) || (err == nil && b.Disabled) {
		writeError(w, http.StatusServiceUnavailable, ErrOffline.Error())
		return
	}
	if err != nil {
		internalError(w, "unified video box", err)
		return
	}
	if p.hub.vouchedOnly(route.box) {
		allowed, verr := p.callerVouched(sctx, route.box, key)
		if verr != nil {
			internalError(w, "unified video vouch", verr)
			return
		}
		if !allowed {
			writeError(w, http.StatusForbidden, notVouched(key.Label))
			return
		}
	}
	if !p.hub.Online(route.box) {
		writeError(w, http.StatusServiceUnavailable, ErrOffline.Error())
		if isContent {
			p.ledger(sctx, route.box, key.ID, route.model, start, http.StatusServiceUnavailable, nil)
		}
		return
	}
	frame := proto.Frame{Method: r.Method, Path: r.URL.Path}
	status, m, abort := p.relay(w, r, route.box, route.model, key.OwnerBox == route.box, false, frame, requestMedia{path: r.URL.Path}, start)
	if isContent {
		p.ledger(sctx, route.box, key.ID, route.model, start, status, m)
	}
	if abort {
		panic(http.ErrAbortHandler)
	}
}

func (g *Gateway) serveUnifiedBrowserChat(sctx context.Context, w http.ResponseWriter, r *http.Request, callerKey store.Key, wantModel string, body []byte) {
	nodes := g.listOnlineBrowserNodes()
	var chosen *browserNode
	var vouchers []string
	for _, node := range nodes {
		if wantModel != "" && wantModel != unifiedModelAuto && node.model != wantModel {
			continue
		}
		_, vs, _, vStatus, _ := g.verifyBrowserWorkerKeyHash(sctx, node.keyHash)
		if vStatus != http.StatusOK {
			node.failActive("vouch or key revoked")
			node.cancel()
			_ = node.ws.Close(websocket.StatusPolicyViolation, "vouch or key revoked")
			continue
		}
		node.callMu.Lock()
		busy := node.busy
		node.callMu.Unlock()
		if busy {
			continue
		}
		chosen = node
		vouchers = vs
		break
	}
	if chosen == nil {
		writeError(w, http.StatusServiceUnavailable, "no online browser node available")
		return
	}
	rewritten, err := rewriteJSONModel(body, chosen.model)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	g.serveBrowserNodeChat(w, r, chosen, callerKey, vouchers, rewritten)
}

func extractRequestedModel(path, contentType string, body []byte) (string, bool, error) {
	if path == pathAudioTranscriptions {
		model, err := proto.MultipartModel(contentType, body)
		return model, false, err
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return "", false, errors.New("request body must be a JSON object")
	}
	if !proto.ModelKeyOnce(body) {
		return "", false, errors.New(`request must name the model once, as "model"`)
	}
	hasTools := false
	for _, k := range slices.Sorted(maps.Keys(req)) {
		if path == pathChatCompletions {
			for _, b := range blockedIntegrationKeys {
				if strings.EqualFold(k, b) {
					return "", false, fmt.Errorf("key %q is not permitted: server-side tool integrations are disabled", k)
				}
			}
			for _, tk := range toolCallKeys {
				if strings.EqualFold(k, tk) && !bytes.Equal(bytes.TrimSpace(req[k]), []byte("null")) {
					hasTools = true
				}
			}
		}
	}
	var model string
	if json.Unmarshal(req["model"], &model) != nil || model == "" {
		return "", false, errors.New("model is required")
	}
	return model, hasTools, nil
}

func rewriteJSONModel(body []byte, model string) ([]byte, error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return nil, errors.New("request body must be a JSON object")
	}
	encoded, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	req["model"] = encoded
	return json.Marshal(req)
}

func rewriteMultipartModel(contentType string, body []byte, model string) (string, []byte, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return "", nil, errors.New("content type must be multipart/form-data")
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var out bytes.Buffer
	mw := multipart.NewWriter(&out)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, errors.New("invalid multipart form data")
		}
		name := part.FormName()
		data, rerr := io.ReadAll(part)
		_ = part.Close()
		if rerr != nil {
			return "", nil, errors.New("invalid multipart form data")
		}
		if name == "model" {
			if err := mw.WriteField("model", model); err != nil {
				return "", nil, err
			}
			continue
		}
		hdr := make(textproto.MIMEHeader, len(part.Header))
		maps.Copy(hdr, part.Header)
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(data); err != nil {
			return "", nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return "", nil, err
	}
	return mw.FormDataContentType(), out.Bytes(), nil
}
