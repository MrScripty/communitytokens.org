package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/past5/communitytokens.org/internal/store"
)

const (
	mcpProtocolVersion = "2025-03-26"
	mcpServerName      = "communitytokens-gateway"
	mcpServerVersion   = "0.1.0"

	mcpErrParse          = -32700
	mcpErrInvalidRequest = -32600
	mcpErrMethodNotFound = -32601
	mcpErrInvalidParams  = -32602
	mcpErrInternal       = -32603

	defaultMCPLedgerLimit = 25
	maxMCPLedgerLimit     = 100
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type mcpToolDef struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	InputSchema map[string]any     `json:"inputSchema"`
	Annotations mcpToolAnnotations `json:"annotations"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content           []mcpTextContent `json:"content"`
	StructuredContent any              `json:"structuredContent,omitempty"`
	IsError           bool             `json:"isError,omitempty"`
}

var mcpReadOnlyHints = mcpToolAnnotations{
	ReadOnlyHint:    true,
	DestructiveHint: false,
	IdempotentHint:  true,
	OpenWorldHint:   false,
}

var mcpToolCatalog = []mcpToolDef{
	{
		Name:        "ct_network_stats",
		Description: "Live Community Tokens network statistics: online/total boxes, shared memory and GPU cores, calls, tokens, equivalent media tokens, and recent throughput.",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_list_boxes",
		Description: "List enrolled community compute boxes with status, hardware, engine, shared models, capabilities (chat, images, speech, transcriptions, videos), allow_tools, vouched_only, vouches, and usage totals.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status": map[string]any{
					"type":        "string",
					"enum":        []string{"online", "offline", "all"},
					"description": "Filter boxes by online status (default: all).",
				},
				"capability": map[string]any{
					"type":        "string",
					"enum":        []string{"chat", "images", "speech", "transcriptions", "videos"},
					"description": "Return only boxes advertising this capability.",
				},
				"allow_tools_only": map[string]any{
					"type":        "boolean",
					"description": "When true, return only boxes whose producer opted into client-side tool calls (--allow-tools).",
				},
			},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_get_box",
		Description: "Get the full public card for one enrolled box by name, including models, context lengths, capabilities, queue state, badges, and usage totals.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "The box name (3 to 32 lowercase letters, digits, or hyphens).",
				},
			},
			"required":             []string{"name"},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_recent_ledger",
		Description: "Recent sanitized call rows (timings, status codes, token and media counts; never prompt or answer text) plus per-box and network totals.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     maxMCPLedgerLimit,
					"description": "Maximum number of recent rows to return (1 to 100, default 25).",
				},
				"box": map[string]any{
					"type":        "string",
					"description": "Optional box name filter.",
				},
				"errors_only": map[string]any{
					"type":        "boolean",
					"description": "When true, return only non-2xx call rows.",
				},
			},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_leaderboard",
		Description: "Community Leaderboard: Hall of Fame founding members and Top Contributors ranked by served calls and tokens.",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_check_vouches",
		Description: "Check active peer vouches for a box name or a consumer key's 6-character ledger label.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"subject_type": map[string]any{
					"type":        "string",
					"enum":        []string{"box", "key"},
					"description": "Whether subject_id names a box or a consumer key.",
				},
				"subject_id": map[string]any{
					"type":        "string",
					"description": "Box name or consumer key ledger label.",
				},
			},
			"required":             []string{"subject_type", "subject_id"},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
	{
		Name:        "ct_list_browser_nodes",
		Description: "List currently online vouched WebAssembly/WebGPU browser tabs (node_kind: wasm-tab) with their trust label, voucher boxes, model, engine, GPU, busy state, and opt-in chat endpoint.",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		Annotations: mcpReadOnlyHints,
	},
}

func (g *Gateway) mcpMethodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", "POST")
	writeError(w, http.StatusMethodNotAllowed, "use POST /mcp with JSON-RPC 2.0")
}

// handleMCP serves the read-only Streamable HTTP MCP endpoint at POST /mcp. It exposes only public
// read-only network data (stats, boxes, ledger counts, leaderboard, vouches), stores nothing, and
// logs no tool arguments or results.
func (g *Gateway) handleMCP(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	if err != nil {
		writeMCPError(w, http.StatusBadRequest, json.RawMessage("null"), mcpErrParse, "could not read request body")
		return
	}
	if len(body) > maxJSONBody {
		writeMCPError(w, http.StatusRequestEntityTooLarge, json.RawMessage("null"), mcpErrInvalidRequest, "request too large")
		return
	}
	var req mcpRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeMCPError(w, http.StatusOK, json.RawMessage("null"), mcpErrParse, "invalid JSON")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeMCPError(w, http.StatusOK, mcpID(req.ID), mcpErrInvalidRequest, `request must carry jsonrpc "2.0" and a method`)
		return
	}
	// JSON-RPC notifications omit id and receive 202 Accepted with no body per Streamable HTTP MCP.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	id := mcpID(req.ID)
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		ver := mcpProtocolVersion
		if params.ProtocolVersion == "2024-11-05" || params.ProtocolVersion == "2025-03-26" {
			ver = params.ProtocolVersion
		}
		writeMCPResult(w, id, map[string]any{
			"protocolVersion": ver,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    mcpServerName,
				"version": mcpServerVersion,
			},
			"instructions": "Read-only Community Tokens gateway tools for inspecting live boxes, models, capabilities, network stats, sanitized ledger rows, leaderboard, and peer vouches.",
		})
	case "ping":
		writeMCPResult(w, id, map[string]any{})
	case "tools/list":
		writeMCPResult(w, id, map[string]any{"tools": mcpToolCatalog})
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			writeMCPError(w, http.StatusOK, id, mcpErrInvalidParams, "tools/call requires params.name")
			return
		}
		res, rpcErr := g.callMCPTool(sctx, params.Name, params.Arguments)
		if rpcErr != nil {
			writeMCPError(w, http.StatusOK, id, rpcErr.Code, rpcErr.Message)
			return
		}
		writeMCPResult(w, id, res)
	default:
		writeMCPError(w, http.StatusOK, id, mcpErrMethodNotFound, fmt.Sprintf("unknown method %q", req.Method))
	}
}

func (g *Gateway) callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (mcpToolResult, *mcpError) {
	if len(rawArgs) == 0 || isNullJSON(rawArgs) {
		rawArgs = json.RawMessage("{}")
	}
	switch name {
	case "ct_network_stats":
		b, err := g.statsBody(ctx)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		var stats statsView
		if err := json.Unmarshal(b, &stats); err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		return mcpJSONResult(stats), nil

	case "ct_list_boxes":
		var args struct {
			Status         string `json:"status"`
			Capability     string `json:"capability"`
			AllowToolsOnly bool   `json:"allow_tools_only"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErrorResult("invalid arguments for ct_list_boxes"), nil
		}
		status := strings.ToLower(strings.TrimSpace(args.Status))
		if status != "" && status != "all" && status != "online" && status != "offline" {
			return mcpErrorResult(`status must be "online", "offline", or "all"`), nil
		}
		capFilter := strings.ToLower(strings.TrimSpace(args.Capability))
		if capFilter != "" && !slices.Contains([]string{"chat", "images", "speech", "transcriptions", "videos"}, capFilter) {
			return mcpErrorResult(`capability must be "chat", "images", "speech", "transcriptions", or "videos"`), nil
		}
		cs, err := g.cards(ctx, func(b store.Box) bool { return !isTest(b.Name) })
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		filtered := make([]cardView, 0, len(cs))
		for _, c := range cs {
			if status == "online" && c.Status != "online" {
				continue
			}
			if status == "offline" && c.Status != "offline" {
				continue
			}
			if capFilter != "" && !slices.Contains(c.Capabilities, capFilter) {
				continue
			}
			if args.AllowToolsOnly && (c.AllowTools == nil || !*c.AllowTools) {
				continue
			}
			filtered = append(filtered, c)
		}
		return mcpJSONResult(map[string]any{
			"count": len(filtered),
			"boxes": filtered,
		}), nil

	case "ct_get_box":
		var args struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErrorResult("invalid arguments for ct_get_box"), nil
		}
		boxName := strings.ToLower(strings.TrimSpace(args.Name))
		if !validBoxName(boxName) {
			return mcpErrorResult("invalid box name"), nil
		}
		b, err := g.st.GetBox(ctx, boxName)
		if errors.Is(err, store.ErrNoRows) || (err == nil && (b.Disabled || isTest(b.Name))) {
			return mcpErrorResult("unknown box: " + boxName), nil
		}
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		agg, err := g.cardAgg(ctx, b.Name)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		return mcpJSONResult(g.card(b, agg)), nil

	case "ct_recent_ledger":
		var args struct {
			Limit      int    `json:"limit"`
			Box        string `json:"box"`
			ErrorsOnly bool   `json:"errors_only"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErrorResult("invalid arguments for ct_recent_ledger"), nil
		}
		limit := defaultMCPLedgerLimit
		if args.Limit > 0 {
			limit = min(args.Limit, maxMCPLedgerLimit)
		}
		boxFilter := strings.ToLower(strings.TrimSpace(args.Box))
		if boxFilter != "" && !validBoxName(boxFilter) {
			return mcpErrorResult("invalid box name"), nil
		}
		fetchLimit := limit
		if boxFilter != "" || args.ErrorsOnly {
			fetchLimit = maxLedgerLimit
		}
		rows, err := g.st.LedgerRows(ctx, fetchLimit, false)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		totals, err := g.st.LedgerTotals(ctx, false)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		outRows := make([]ledgerRowView, 0, limit)
		for _, u := range rows {
			if boxFilter != "" && u.Box != boxFilter {
				continue
			}
			if args.ErrorsOnly && u.Status >= 200 && u.Status <= 299 {
				continue
			}
			outRows = append(outRows, ledgerRowView{
				ID: u.ID, TS: u.TS, Box: u.Box, Model: u.Model, Key: u.KeyLabel,
				PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TTFTMS: u.TTFTMS,
				DurationMS: u.DurationMS, Status: u.Status, Test: u.Test,
				MediaKind: u.MediaKind, MediaUnit: u.MediaUnit, MediaQty: u.MediaQty, EquivalentTokens: u.EquivalentTokens,
			})
			if len(outRows) >= limit {
				break
			}
		}
		boxTotals := make([]totalsView, 0, len(totals))
		var all store.Totals
		for _, t := range totals {
			boxTotals = append(boxTotals, totalsOf(t))
			all.Requests += t.Requests
			all.PromptTokens += t.PromptTokens
			all.CompletionTokens += t.CompletionTokens
			all.Images += t.Images
			all.AudioSeconds += t.AudioSeconds
			all.SpeechCharacters += t.SpeechCharacters
			all.EquivalentTokens += t.EquivalentTokens
		}
		return mcpJSONResult(map[string]any{
			"count": len(outRows),
			"rows":  outRows,
			"totals": map[string]any{
				"all":   totalsOf(all),
				"boxes": boxTotals,
			},
		}), nil

	case "ct_leaderboard":
		b, err := g.leaderboardBody(ctx)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		var board leaderboardView
		if err := json.Unmarshal(b, &board); err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		return mcpJSONResult(board), nil

	case "ct_check_vouches":
		var args struct {
			SubjectType string `json:"subject_type"`
			SubjectID   string `json:"subject_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErrorResult("invalid arguments for ct_check_vouches"), nil
		}
		stType := strings.ToLower(strings.TrimSpace(args.SubjectType))
		rawID := strings.TrimSpace(args.SubjectID)
		var canonicalID string
		switch stType {
		case store.VouchSubjectBox:
			if !validBoxName(rawID) {
				return mcpErrorResult("invalid box name"), nil
			}
			b, err := g.st.GetBox(ctx, rawID)
			if errors.Is(err, store.ErrNoRows) || (err == nil && (b.Disabled || isTest(b.Name))) {
				return mcpErrorResult("unknown box"), nil
			}
			if err != nil {
				return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
			}
			canonicalID = b.Name
		case store.VouchSubjectKey:
			if rawID == "" || len(rawID) > 64 {
				return mcpErrorResult("key label is required"), nil
			}
			k, err := g.st.ResolveKeyRef(ctx, rawID)
			if errors.Is(err, store.ErrNoRows) || (err == nil && k.Disabled) {
				return mcpErrorResult("unknown key"), nil
			}
			if errors.Is(err, store.ErrAmbiguousKey) {
				return mcpErrorResult("ambiguous key label"), nil
			}
			if err != nil {
				return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
			}
			canonicalID = k.ID
		default:
			return mcpErrorResult(`subject_type must be "box" or "key"`), nil
		}
		vouchers, err := g.st.ActiveVouchers(ctx, stType, canonicalID)
		if err != nil {
			return mcpToolResult{}, &mcpError{Code: mcpErrInternal, Message: "internal error"}
		}
		if vouchers == nil {
			vouchers = []string{}
		}
		return mcpJSONResult(vouchResp{
			SubjectType: stType,
			SubjectID:   shownSubject(stType, canonicalID, rawID),
			Count:       len(vouchers),
			Vouchers:    vouchers,
		}), nil

	case "ct_list_browser_nodes":
		nodes := g.listBrowserNodeViews()
		return mcpJSONResult(map[string]any{
			"count": len(nodes),
			"nodes": nodes,
		}), nil

	default:
		return mcpToolResult{}, &mcpError{Code: mcpErrInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
	}
}

func mcpJSONResult(v any) mcpToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return mcpToolResult{
		Content:           []mcpTextContent{{Type: "text", Text: string(b)}},
		StructuredContent: v,
	}
}

func mcpErrorResult(msg string) mcpToolResult {
	return mcpToolResult{
		Content: []mcpTextContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func mcpID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func isNullJSON(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

func writeMCPResult(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, mcpResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func writeMCPError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	writeJSON(w, status, mcpResponse{JSONRPC: "2.0", ID: id, Error: &mcpError{Code: code, Message: msg}})
}
