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
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	unifiedModelAuto       = "auto"
	videoJobTTL            = 2 * time.Hour
	maxTrackedVideos       = 1024
	browserPrefix          = "browser:"
	wasmPrefix             = "wasm:"
	headerNodeKind         = "X-CT-Node-Kind"
	headerExposeList       = "X-CT-Box, X-CT-Model, X-CT-Node-Kind"
	unifiedOwnedBy         = "communitytokens"
	nodeKindAny            = "any"
	visionFailCooldown     = 2 * time.Minute // cooldown when a replica rejects an image_url chat call with 400/422
	unsupportedCapCooldown = 5 * time.Minute // cooldown when a replica rejects a capability endpoint with 404/405/415
	replicaFailCooldown    = 30 * time.Second
	failoverErrBodyLimit   = 8 << 10 // max error body bytes buffered from a failed replica during failover
	maxCooldownEntries     = 512
)

type replicaCooldownKey struct {
	box    string
	model  string
	cap    string
	vision bool
}

type replicaHealthState struct {
	mu        sync.Mutex
	cooldowns map[replicaCooldownKey]time.Time
}

func (rh *replicaHealthState) recordFailure(box, model, reqCap string, visionOnly, capUnsupported bool, now time.Time) {
	ttl := replicaFailCooldown
	key := replicaCooldownKey{box: box, model: model}
	switch {
	case capUnsupported && reqCap != "":
		ttl = unsupportedCapCooldown
		key.cap = reqCap
	case visionOnly:
		ttl = visionFailCooldown
		key.vision = true
	}
	rh.mu.Lock()
	defer rh.mu.Unlock()
	if rh.cooldowns == nil {
		rh.cooldowns = map[replicaCooldownKey]time.Time{}
	}
	if len(rh.cooldowns) >= maxCooldownEntries {
		for k, exp := range rh.cooldowns {
			if !now.Before(exp) {
				delete(rh.cooldowns, k)
			}
		}
	}
	rh.cooldowns[key] = now.Add(ttl)
}

func (rh *replicaHealthState) clear(box, model, reqCap string, hasImages bool) {
	rh.mu.Lock()
	defer rh.mu.Unlock()
	if rh.cooldowns == nil {
		return
	}
	delete(rh.cooldowns, replicaCooldownKey{box: box, model: model})
	if reqCap != "" {
		delete(rh.cooldowns, replicaCooldownKey{box: box, model: model, cap: reqCap})
	}
	if hasImages {
		delete(rh.cooldowns, replicaCooldownKey{box: box, model: model, vision: true})
	}
}

func (rh *replicaHealthState) inCooldown(box, model, reqCap string, hasImages bool, now time.Time) bool {
	rh.mu.Lock()
	defer rh.mu.Unlock()
	if rh.cooldowns == nil {
		return false
	}
	if exp, ok := rh.cooldowns[replicaCooldownKey{box: box, model: model}]; ok && now.Before(exp) {
		return true
	}
	if reqCap != "" {
		if exp, ok := rh.cooldowns[replicaCooldownKey{box: box, model: model, cap: reqCap}]; ok && now.Before(exp) {
			return true
		}
	}
	if hasImages {
		if exp, ok := rh.cooldowns[replicaCooldownKey{box: box, model: model, vision: true}]; ok && now.Before(exp) {
			return true
		}
	}
	return false
}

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
// empty capabilities serving an image/audio/video model are not selected for chat. A model whose
// card names its own capabilities (ADR 0025) is picked by them: the first that serves reqCap wins,
// and one that does not serve it is never picked. The name patterns guess for the other models.
func pickAutoModel(models []proto.Model, reqCap string, declaredCaps []string) string {
	var guessed []proto.Model
	for _, m := range models {
		own := proto.NormalizeCapabilities(m.Capabilities)
		switch {
		case len(own) == 0:
			guessed = append(guessed, m)
		case m.Name != "" && slices.Contains(own, reqCap):
			return m.Name
		}
	}
	models = guessed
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
	ok, err := p.allow(sctx, key.ID, start)
	if err != nil {
		log.Printf("unified rate limit: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ok {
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

	reqModel, hasTools, hasImages, err := extractRequestedModel(r.URL.Path, r.Header.Get("Content-Type"), body)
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
	cands, skippedVouched, skippedTools, serves, err := g.unifiedCandidates(sctx, key, reqCap, reqModel, hasTools)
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
		case len(serves) > 0:
			writeError(w, http.StatusBadRequest, "model "+reqModel+" does not serve "+reqCap+"; it serves "+strings.Join(serves, ", "))
		case reqModel == unifiedModelAuto:
			writeError(w, http.StatusServiceUnavailable, "no online box available for "+reqCap)
		default:
			writeError(w, http.StatusServiceUnavailable, "no online box serving model: "+reqModel)
		}
		return
	}

	g.dispatchUnified(w, r, key, reqCap, reqModel, body, cands, hasImages, start)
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

type unifiedAttribution struct {
	Node     string `json:"node"`
	Model    string `json:"model"`
	NodeKind string `json:"node_kind"`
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
		nodes    []string
		caps     map[string]bool
	}
	type unifiedNodeItem struct {
		Name         string   `json:"name"`
		NodeKind     string   `json:"node_kind"`
		Models       []string `json:"models"`
		Capabilities []string `json:"capabilities"`
	}
	byModel := map[string]*agg{}
	fleetCaps := map[string]bool{}
	var fleetNodes []string
	var nodeItems []unifiedNodeItem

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
			caps := effectiveCapabilities(snap.capabilities)
			for _, capName := range caps {
				fleetCaps[capName] = true
			}
			seen := map[string]bool{}
			var nodeModels []string
			for _, m := range snap.models {
				if m.Name == "" || seen[m.Name] {
					continue
				}
				seen[m.Name] = true
				nodeModels = append(nodeModels, m.Name)
				entry := byModel[m.Name]
				if entry == nil {
					entry = &agg{caps: map[string]bool{}}
					byModel[m.Name] = entry
				}
				entry.replicas++
				entry.nodes = append(entry.nodes, snap.name)
				for _, capName := range modelCapabilities(m, snap.capabilities) {
					entry.caps[capName] = true
					fleetCaps[capName] = true
				}
			}
			if len(nodeModels) > 0 {
				fleetNodes = append(fleetNodes, snap.name)
				nodeItems = append(nodeItems, unifiedNodeItem{
					Name:         snap.name,
					NodeKind:     nodeKindDedicated,
					Models:       nodeModels,
					Capabilities: caps,
				})
			}
		}
	}

	if nodeKind == nodeKindWasmTab || nodeKind == nodeKindAny {
		for _, bn := range g.listOnlineBrowserNodes() {
			if bn.model == "" {
				continue
			}
			fleetCaps["chat"] = true
			fleetNodes = append(fleetNodes, bn.id)
			nodeItems = append(nodeItems, unifiedNodeItem{
				Name:         bn.id,
				NodeKind:     nodeKindWasmTab,
				Models:       []string{bn.model},
				Capabilities: []string{"chat"},
			})
			entry := byModel[bn.model]
			if entry == nil {
				entry = &agg{caps: map[string]bool{}}
				byModel[bn.model] = entry
			}
			entry.replicas++
			entry.nodes = append(entry.nodes, bn.id)
			entry.caps["chat"] = true
		}
	}

	slices.Sort(fleetNodes)
	slices.SortFunc(nodeItems, func(a, b unifiedNodeItem) int {
		return strings.Compare(a.Name, b.Name)
	})

	type unifiedModelItem struct {
		ID           string   `json:"id"`
		Object       string   `json:"object"`
		OwnedBy      string   `json:"owned_by"`
		Replicas     int      `json:"replicas"`
		Nodes        []string `json:"nodes"`
		Capabilities []string `json:"capabilities"`
	}
	out := struct {
		Object string             `json:"object"`
		Data   []unifiedModelItem `json:"data"`
		Nodes  []unifiedNodeItem  `json:"nodes"`
	}{Object: "list", Data: []unifiedModelItem{}, Nodes: nodeItems}
	if out.Nodes == nil {
		out.Nodes = []unifiedNodeItem{}
	}

	if len(fleetNodes) > 0 {
		out.Data = append(out.Data, unifiedModelItem{
			ID:           unifiedModelAuto,
			Object:       "model",
			OwnedBy:      unifiedOwnedBy,
			Replicas:     len(fleetNodes),
			Nodes:        fleetNodes,
			Capabilities: sortedCapKeys(fleetCaps),
		})
	}
	for _, id := range slices.Sorted(maps.Keys(byModel)) {
		entry := byModel[id]
		slices.Sort(entry.nodes)
		out.Data = append(out.Data, unifiedModelItem{
			ID:           id,
			Object:       "model",
			OwnedBy:      unifiedOwnedBy,
			Replicas:     entry.replicas,
			Nodes:        entry.nodes,
			Capabilities: sortedCapKeys(entry.caps),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func sortedCapKeys(m map[string]bool) []string {
	return proto.NormalizeCapabilities(slices.Collect(maps.Keys(m)))
}

// modelCapabilities is the endpoints model m serves on a box whose card reports boxCaps: the
// model's own when its card names them (ADR 0025), and the box's otherwise.
func modelCapabilities(m proto.Model, boxCaps []string) []string {
	if own := proto.NormalizeCapabilities(m.Capabilities); len(own) > 0 {
		return own
	}
	return effectiveCapabilities(boxCaps)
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

// unifiedCandidates lists the online boxes that can take a call for reqCap with reqModel, and
// counts those left out for the caller's vouch or for tool calls. serves gathers what reqModel
// serves on the boxes left out because the model's own capabilities (ADR 0025) lack reqCap, so
// the refusal can say so.
func (g *Gateway) unifiedCandidates(sctx context.Context, key store.Key, reqCap, reqModel string,
	hasTools bool) (cands []unifiedCandidate, skippedVouched, skippedTools int, serves []string, err error) {
	disabled, err := g.disabledBoxSet(sctx)
	if err != nil {
		return nil, 0, 0, nil, err
	}
	snaps := g.hub.onlineSnapshots()
	ca := &callerAccess{key: key}
	servedCaps := map[string]bool{}

	for _, snap := range snaps {
		if disabled[snap.name] || isTest(snap.name) || len(snap.models) == 0 {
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
		m := snap.models[slices.IndexFunc(snap.models, func(m proto.Model) bool { return m.Name == concrete })]
		if caps := modelCapabilities(m, snap.capabilities); reqCap != "" && !slices.Contains(caps, reqCap) {
			if len(proto.NormalizeCapabilities(m.Capabilities)) > 0 {
				for _, c := range caps {
					servedCaps[c] = true
				}
			}
			continue
		}
		if hasTools && snap.allowTools != nil && !*snap.allowTools {
			skippedTools++
			continue
		}
		if snap.vouchedOnly {
			ok, err := g.canCallVouchedBox(sctx, ca, snap.name)
			if err != nil {
				return nil, 0, 0, nil, err
			}
			if !ok {
				skippedVouched++
				continue
			}
		}
		cands = append(cands, unifiedCandidate{box: snap.name, model: concrete, snap: snap})
	}
	serves = sortedCapKeys(servedCaps)

	if len(cands) <= 1 {
		return cands, skippedVouched, skippedTools, serves, nil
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

	capRE := capModelRE[reqCap]
	slices.SortStableFunc(cands, func(a, b unifiedCandidate) int {
		if reqModel == unifiedModelAuto && capRE != nil {
			aMatch := knownToServe(a, reqCap, capRE)
			bMatch := knownToServe(b, reqCap, capRE)
			if aMatch != bMatch {
				if aMatch {
					return -1
				}
				return 1
			}
		}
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
	return cands, skippedVouched, skippedTools, serves, nil
}

// knownToServe reports whether an auto candidate's model is known to serve reqCap: its own
// capabilities (ADR 0025) name it, or, for a model without its own, its name reads as reqCap's.
// pickAutoModel picks a model with its own capabilities only when they hold reqCap.
func knownToServe(c unifiedCandidate, reqCap string, capRE *regexp.Regexp) bool {
	if i := slices.IndexFunc(c.snap.models, func(m proto.Model) bool { return m.Name == c.model }); i >= 0 &&
		slices.Contains(proto.NormalizeCapabilities(c.snap.models[i].Capabilities), reqCap) {
		return true
	}
	return capRE.MatchString(c.model)
}

type failedUnifiedAttempt struct {
	status      int
	contentType string
	box         string
	model       string
	body        []byte
}

func normalizedStreamStatus(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	if status < 200 || status > 599 {
		return http.StatusBadGateway
	}
	return status
}

func isUnsupportedCapStatus(status int) bool {
	return status == http.StatusNotFound ||
		status == http.StatusMethodNotAllowed ||
		status == http.StatusUnsupportedMediaType
}

func shouldFailoverStatus(status int, hasImages bool) bool {
	if status >= 500 && status <= 599 {
		return true
	}
	if status == http.StatusTooManyRequests || isUnsupportedCapStatus(status) {
		return true
	}
	return hasImages && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity)
}

func captureFailedStream(ctx context.Context, path, box, model string, s *Stream) *failedUnifiedAttempt {
	defer s.Close()
	status := normalizedStreamStatus(s.Head.Status)
	ct := "application/json"
	for k, v := range s.Head.Header {
		if http.CanonicalHeaderKey(k) == "Content-Type" && allowedResponseType(path, mediaType(v)) {
			ct = v
		}
	}
	var buf bytes.Buffer
	for buf.Len() < failoverErrBodyLimit {
		chunk, err := s.Next(ctx)
		if err != nil {
			break
		}
		remain := failoverErrBodyLimit - buf.Len()
		if len(chunk) > remain {
			chunk = chunk[:remain]
		}
		_, _ = buf.Write(chunk)
	}
	return &failedUnifiedAttempt{
		status:      status,
		contentType: ct,
		box:         box,
		model:       model,
		body:        buf.Bytes(),
	}
}

func writeFailedAttempt(w http.ResponseWriter, f *failedUnifiedAttempt) {
	w.Header().Set("Content-Type", f.contentType)
	w.Header().Set("X-CT-Box", f.box)
	if f.model != "" {
		w.Header().Set("X-CT-Model", f.model)
	}
	w.Header().Set(headerNodeKind, nodeKindDedicated)
	w.WriteHeader(f.status)
	if len(f.body) > 0 {
		_, _ = w.Write(f.body)
	}
}

func (g *Gateway) dispatchUnified(w http.ResponseWriter, r *http.Request, key store.Key, reqCap, reqModel string, body []byte, cands []unifiedCandidate, hasImages bool, start time.Time) {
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

	// Partition candidates into healthy and recently cooled replicas so healthy boxes are tried
	// (including Pass 2 queueing when busy) before any fast-failing cooled replica is retried.
	now := p.now()
	var healthy, cooled []unifiedCandidate
	for _, cand := range cands {
		if g.replicaHealth.inCooldown(cand.box, cand.model, reqCap, hasImages, now) {
			cooled = append(cooled, cand)
		} else {
			healthy = append(healthy, cand)
		}
	}

	var lastErr error
	var lastBox, lastModel string
	var lastFailed *failedUnifiedAttempt
	anyNonUnsupported := false

	handleStream := func(prep prepared, s *Stream, hasMore bool) bool {
		status := normalizedStreamStatus(s.Head.Status)
		if shouldFailoverStatus(status, hasImages) {
			capUnsupported := isUnsupportedCapStatus(status)
			visionOnly := !capUnsupported && hasImages && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity)
			g.replicaHealth.recordFailure(prep.cand.box, prep.model, reqCap, visionOnly, capUnsupported, p.now())
			if !capUnsupported {
				anyNonUnsupported = true
			}
			if hasMore || (capUnsupported && reqCap != proto.CapChat && !anyNonUnsupported) {
				lastFailed = captureFailedStream(ctx, r.URL.Path, prep.cand.box, prep.model, s)
				p.ledger(sctx, prep.cand.box, key.ID, prep.model, start, status, nil)
				return false
			}
		} else if status >= 200 && status <= 299 {
			g.replicaHealth.clear(prep.cand.box, prep.model, reqCap, hasImages)
		}
		g.finishUnifiedStream(sctx, w, r, key, prep.cand.box, prep.model, s, prep.frame, prep.rm, start)
		return true
	}

	tryGroup := func(group []unifiedCandidate, moreAfter bool) (handled, internalErr bool) {
		var busy []prepared
		// Pass 1: try every candidate in this group non-blockingly so saturated or disconnecting
		// boxes fail over immediately.
		for i, cand := range group {
			if ctx.Err() != nil {
				return false, false
			}
			prep, err := prepareFor(cand)
			if err != nil {
				if errors.Is(err, errInternal) {
					return false, true
				}
				lastErr, lastBox, lastModel = err, cand.box, cand.model
				continue
			}
			s, err := p.hub.TryDo(ctx, cand.box, key.OwnerBox == cand.box, prep.stream, prep.frame)
			if err == nil {
				hasMore := i+1 < len(group) || len(busy) > 0 || moreAfter
				if handleStream(prep, s, hasMore) {
					return true, false
				}
				continue
			}
			lastErr, lastBox, lastModel = err, cand.box, prep.model
			if errors.Is(err, ErrBusy) {
				busy = append(busy, prep)
				continue
			}
			if ctx.Err() != nil {
				return false, false
			}
			g.replicaHealth.recordFailure(cand.box, prep.model, reqCap, false, false, p.now())
		}

		// Pass 2: every live candidate in this group was busy; queue on the least-loaded one
		// (and fail over if it drops or rejects the request).
		for i, prep := range busy {
			if ctx.Err() != nil {
				return false, false
			}
			s, err := p.hub.Do(ctx, prep.cand.box, key.OwnerBox == prep.cand.box, prep.stream, prep.frame)
			if err == nil {
				hasMore := i+1 < len(busy) || moreAfter
				if handleStream(prep, s, hasMore) {
					return true, false
				}
				continue
			}
			lastErr, lastBox, lastModel = err, prep.cand.box, prep.model
			if ctx.Err() != nil {
				return false, false
			}
			g.replicaHealth.recordFailure(prep.cand.box, prep.model, reqCap, false, false, p.now())
		}
		return false, false
	}

	if handled, intErr := tryGroup(healthy, len(cooled) > 0); handled {
		return
	} else if intErr {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if handled, intErr := tryGroup(cooled, false); handled {
		return
	} else if intErr {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if ctx.Err() == nil && lastFailed != nil {
		if !anyNonUnsupported && reqCap != proto.CapChat && isUnsupportedCapStatus(lastFailed.status) {
			writeError(w, http.StatusServiceUnavailable, "no online box currently supports "+reqCap)
			return
		}
		writeFailedAttempt(w, lastFailed)
		return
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
	uw := newUnifiedResponseWriter(w, box, model, nodeKindDedicated)
	status, m, abort := g.proxy.relayStream(uw, r, box, model, s, req, rm, start)
	uw.flushTail()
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

type attrMode int

const (
	attrModePass attrMode = iota
	attrModeJSON
	attrModeSSE
)

// unifiedResponseWriter wraps an http.ResponseWriter for unified /v1 responses to attach
// X-CT-Node-Kind and inject top-level "communitytokens":{node,model,node_kind} attribution into
// 2xx JSON objects and SSE JSON data chunks without buffering full response bodies.
type unifiedResponseWriter struct {
	w         http.ResponseWriter
	nodeKind  string
	attrField []byte // `"communitytokens":{"node":...,"model":...,"node_kind":...}`
	mode      attrMode
	wroteHead bool
	seenBrace bool
	prefixBuf []byte
	sseBuf    []byte
}

func newUnifiedResponseWriter(w http.ResponseWriter, box, model, nodeKind string) *unifiedResponseWriter {
	enc, _ := json.Marshal(unifiedAttribution{Node: box, Model: model, NodeKind: nodeKind})
	return &unifiedResponseWriter{
		w:         w,
		nodeKind:  nodeKind,
		attrField: append([]byte(`"communitytokens":`), enc...),
	}
}

func (u *unifiedResponseWriter) Header() http.Header         { return u.w.Header() }
func (u *unifiedResponseWriter) Unwrap() http.ResponseWriter { return u.w }

func (u *unifiedResponseWriter) WriteHeader(status int) {
	if u.wroteHead {
		return
	}
	u.wroteHead = true
	if u.nodeKind != "" {
		u.w.Header().Set(headerNodeKind, u.nodeKind)
	}
	if status >= 200 && status <= 299 {
		switch mediaType(u.w.Header().Get("Content-Type")) {
		case "application/json":
			u.mode = attrModeJSON
		case "text/event-stream":
			u.mode = attrModeSSE
		}
	}
	u.w.WriteHeader(status)
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func (u *unifiedResponseWriter) writeRaw(b []byte) (int, error) {
	return u.w.Write(b) //nolint:gosec // G705: Content-Type is restricted by allowedResponseType to non-executable types with X-Content-Type-Options: nosniff
}

func (u *unifiedResponseWriter) Write(p []byte) (int, error) {
	if !u.wroteHead {
		u.WriteHeader(http.StatusOK)
	}
	if len(p) == 0 {
		return 0, nil
	}
	switch u.mode {
	case attrModeJSON:
		return u.writeJSON(p)
	case attrModeSSE:
		return u.writeSSE(p)
	case attrModePass:
		return u.writeRaw(p)
	}
	return u.writeRaw(p)
}

func (u *unifiedResponseWriter) writeJSON(p []byte) (int, error) {
	origLen := len(p)
	i := 0
	if !u.seenBrace {
		for i < len(p) && isJSONSpace(p[i]) {
			u.prefixBuf = append(u.prefixBuf, p[i])
			i++
		}
		if i == len(p) {
			return origLen, nil
		}
		if p[i] != '{' {
			u.mode = attrModePass
			if len(u.prefixBuf) > 0 {
				if _, err := u.writeRaw(u.prefixBuf); err != nil {
					return 0, err
				}
				u.prefixBuf = nil
			}
			if _, err := u.writeRaw(p[i:]); err != nil {
				return 0, err
			}
			return origLen, nil
		}
		u.seenBrace = true
		u.prefixBuf = append(u.prefixBuf, '{')
		i++
	}
	for i < len(p) && isJSONSpace(p[i]) {
		u.prefixBuf = append(u.prefixBuf, p[i])
		i++
	}
	if i == len(p) {
		return origLen, nil
	}
	u.mode = attrModePass
	var out bytes.Buffer
	out.Grow(len(u.prefixBuf) + len(u.attrField) + 1 + len(p) - i)
	out.Write(u.prefixBuf)
	out.Write(u.attrField)
	if p[i] != '}' {
		out.WriteByte(',')
	}
	out.Write(p[i:])
	u.prefixBuf = nil
	if _, err := u.writeRaw(out.Bytes()); err != nil {
		return 0, err
	}
	return origLen, nil
}

func (u *unifiedResponseWriter) injectSSELine(line []byte) []byte {
	trimmed := bytes.TrimSuffix(line, []byte("\r"))
	rest, ok := bytes.CutPrefix(trimmed, []byte("data:"))
	if !ok {
		return line
	}
	payload := bytes.TrimSpace(rest)
	if len(payload) < 2 || payload[0] != '{' {
		return line
	}
	// Find first non-whitespace byte after '{'.
	j := 1
	for j < len(payload) && isJSONSpace(payload[j]) {
		j++
	}
	if j >= len(payload) {
		return line
	}
	var out bytes.Buffer
	out.Grow(len(line) + len(u.attrField) + 2)
	out.WriteString("data: {")
	out.Write(u.attrField)
	if payload[j] != '}' {
		out.WriteByte(',')
	}
	out.Write(payload[j:])
	if bytes.HasSuffix(line, []byte("\r")) {
		out.WriteByte('\r')
	}
	return out.Bytes()
}

func (u *unifiedResponseWriter) writeSSE(p []byte) (int, error) {
	u.sseBuf = append(u.sseBuf, p...)
	var out bytes.Buffer
	for {
		nl := bytes.IndexByte(u.sseBuf, '\n')
		if nl < 0 {
			break
		}
		line := u.sseBuf[:nl]
		out.Write(u.injectSSELine(line))
		out.WriteByte('\n')
		u.sseBuf = u.sseBuf[nl+1:]
	}
	if out.Len() > 0 {
		if _, err := u.writeRaw(out.Bytes()); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (u *unifiedResponseWriter) flushTail() {
	if len(u.prefixBuf) > 0 {
		_, _ = u.writeRaw(u.prefixBuf)
		u.prefixBuf = nil
	}
	if len(u.sseBuf) > 0 {
		_, _ = u.writeRaw(u.injectSSELine(u.sseBuf))
		u.sseBuf = nil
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
	uw := newUnifiedResponseWriter(w, route.box, route.model, nodeKindDedicated)
	status, m, abort := p.relay(uw, r, route.box, route.model, key.OwnerBox == route.box, false, frame, requestMedia{path: r.URL.Path}, start)
	uw.flushTail()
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

func chatMessagesHaveImages(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var msgs []struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msgs) != nil {
		return false
	}
	for _, m := range msgs {
		var parts []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(m.Content, &parts) != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "image_url" || p.Type == "input_image" {
				return true
			}
		}
	}
	return false
}

func extractRequestedModel(path, contentType string, body []byte) (string, bool, bool, error) {
	if path == pathAudioTranscriptions {
		model, err := proto.MultipartModel(contentType, body)
		return model, false, false, err
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return "", false, false, errors.New("request body must be a JSON object")
	}
	if !proto.ModelKeyOnce(body) {
		return "", false, false, errors.New(`request must name the model once, as "model"`)
	}
	hasTools := false
	hasImages := false
	for _, k := range slices.Sorted(maps.Keys(req)) {
		if path == pathChatCompletions {
			for _, b := range blockedIntegrationKeys {
				if strings.EqualFold(k, b) {
					return "", false, false, fmt.Errorf("key %q is not permitted: server-side tool integrations are disabled", k)
				}
			}
			for _, tk := range toolCallKeys {
				if strings.EqualFold(k, tk) && !bytes.Equal(bytes.TrimSpace(req[k]), []byte("null")) {
					hasTools = true
				}
			}
		}
	}
	if path == pathChatCompletions {
		hasImages = chatMessagesHaveImages(req["messages"])
	}
	var model string
	if json.Unmarshal(req["model"], &model) != nil || model == "" {
		return "", false, false, errors.New("model is required")
	}
	return model, hasTools, hasImages, nil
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
