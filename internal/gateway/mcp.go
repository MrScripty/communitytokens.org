package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpServerName    = "communitytokens-gateway"
	mcpServerVersion = "0.2.0"

	mcpInstructions = "Read-only Community Tokens gateway tools for inspecting live boxes, models, capabilities, network stats, sanitized ledger rows, leaderboard, and peer vouches."

	mcpAcceptBoth = "application/json, text/event-stream"
)

// mcpServer builds the server that answers one request. It holds the seven read-only directory
// tools, which expose only public network data (stats, boxes, ledger counts, leaderboard, vouches),
// store nothing and log no arguments or results.
func (g *Gateway) mcpServer(r *http.Request) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: mcpServerName, Version: mcpServerVersion}, &mcp.ServerOptions{
		Instructions: mcpInstructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	srv.AddReceivingMiddleware(g.countMCP(mcpCallerOf(r.Context()).keyed))
	for _, t := range g.directoryTools() {
		srv.AddTool(t.def, g.directoryHandler(t))
	}
	return srv
}

// directoryHandler adapts a directory tool to the SDK's handler. The store calls run to the end
// when the client leaves, so each gets the request's context without its cancellation.
func (g *Gateway) directoryHandler(t directoryTool) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.Params.Arguments
		if len(args) == 0 || isNullJSON(args) {
			args = json.RawMessage("{}")
		}
		return t.call(context.WithoutCancel(ctx), args)
	}
}

// newMCPHandler is the SDK's stateless handler for POST /mcp. The gateway sits behind Caddy on a
// loopback listener and sees Host: communitytokens.org, so the SDK's localhost protection is off.
// Callers that send Accept: application/json alone, or none, get the answer they always got: the
// request the SDK sees carries both media types. The guard checks every POST first.
func (g *Gateway) newMCPHandler() http.Handler {
	h := mcp.NewStreamableHTTPHandler(g.mcpServer, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        maxJSONBody,
	})
	return g.guardMCP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.Header.Set("Accept", mcpAcceptBoth)
		h.ServeHTTP(&noStoreWriter{ResponseWriter: w}, r2)
	}))
}

// noStoreWriter keeps every /mcp answer at Cache-Control: no-store, which the SDK would replace
// with its own value.
type noStoreWriter struct{ http.ResponseWriter }

func (w *noStoreWriter) WriteHeader(code int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(code)
}

func (w *noStoreWriter) Write(b []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store")
	return w.ResponseWriter.Write(b)
}

func (w *noStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isNullJSON(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}
