package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/store"
)

// The two texts a plugin tool call can answer besides the node's own: every refusal, whatever
// step refused it, and every failure to reach a node or to get a result from one.
const (
	toolRefused     = "This tool call was refused. Tool calls take a vouched key and follow the community's rules."
	toolUnavailable = "This tool is unavailable at the moment. Try again later."
)

// chainStep names the step of the permission chain that stopped a call, or stepPass. Step 1, a
// valid key, comes before the chain: plugin tools exist on keyed servers alone.
type chainStep int

const (
	stepPass   chainStep = iota
	stepPaused           // 2: tools_paused is on
	stepPlugin           // 3: the plugin is not approved, or disabled
	stepVouch            // 4: the key is neither an owner key nor vouched
	stepRate             // 5: the key's rate limit refused the call
	stepSchema           // 6: the arguments do not match the manifest's schema
	stepRules            // 7: a ToolCheck refused the arguments
	stepNoNode           // 8: no enabled, vouched (and, for outbound, bound) node hosts the plugin
)

// counted is the refusal step the store counts for s, or "" for a step that is not counted.
func (s chainStep) counted() string {
	switch s {
	case stepVouch:
		return store.RefusedVouch
	case stepRate:
		return store.RefusedRate
	case stepSchema:
		return store.RefusedSchema
	case stepRules:
		return store.RefusedNSFC
	case stepPass, stepPaused, stepPlugin, stepNoNode:
	}
	return ""
}

// chainFacts are what the chain decides one call on, one fact per step from 2 to 8, each read at
// call time. The zero value passes every step.
type chainFacts struct {
	paused      bool
	pluginOff   bool
	untrusted   bool
	rateLimited bool
	badArgs     bool
	brokenRule  string
	noNode      bool
}

// decideToolCall is the chain's order: it returns the first step the facts fail, or stepPass.
func decideToolCall(f chainFacts) chainStep {
	switch {
	case f.paused:
		return stepPaused
	case f.pluginOff:
		return stepPlugin
	case f.untrusted:
		return stepVouch
	case f.rateLimited:
		return stepRate
	case f.badArgs:
		return stepSchema
	case f.brokenRule != "":
		return stepRules
	case f.noNode:
		return stepNoNode
	}
	return stepPass
}

// nodeFacts are what step 8 knows of one node that hosts the plugin at its approved hash.
type nodeFacts struct {
	name     string
	disabled bool
	vouched  bool // the node holds a vouch that counts
	bound    bool // the node is bound to the plugin
}

// pickNodes returns the nodes that may take the call, in the order to try them: enabled, vouched
// and, when the plugin is outbound, bound. The order starts at turn, modulo their number, so calls
// take the nodes in turn.
func pickNodes(nodes []nodeFacts, outbound bool, turn uint64) []string {
	ok := []string{}
	for _, n := range nodes {
		if !n.disabled && n.vouched && (n.bound || !outbound) {
			ok = append(ok, n.name)
		}
	}
	if len(ok) == 0 {
		return ok
	}
	k := turn % uint64(len(ok))
	return slices.Concat(ok[k:], ok[:k])
}

// pluginTools returns the approved, enabled plugins by name: the plugin tools a keyed tools/list
// shows. It is empty while tools are paused or when the gateway has no node hub.
func (g *Gateway) pluginTools(ctx context.Context) ([]store.Plugin, error) {
	out := []store.Plugin{}
	if g.nodes == nil {
		return out, nil
	}
	if v, err := g.st.Setting(ctx, settingToolsPaused); err != nil || v == "1" {
		return out, err
	}
	ps, err := g.st.ListPlugins(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range ps {
		if !p.Disabled {
			out = append(out, p)
		}
	}
	return out, nil
}

// addPluginTools adds a tool to srv for each approved plugin whose stored manifest parses, enabled
// or not, so a call to a disabled or paused one reaches the chain and gets its refusal. A manifest
// that fails to parse is logged by name and left out. It returns the names it added.
func (g *Gateway) addPluginTools(ctx context.Context, srv *mcp.Server, caller mcpCaller) map[string]bool {
	added := map[string]bool{}
	ps, err := g.st.ListPlugins(ctx)
	if err != nil {
		log.Printf("mcp plugin tools: %v", err)
		return added
	}
	for _, p := range ps {
		m, err := plugin.Parse([]byte(p.ManifestJSON))
		if err != nil || m.Name != p.Name {
			log.Printf("mcp plugin tools: the stored manifest of plugin %s does not parse; left out", p.Name)
			continue
		}
		srv.AddTool(&mcp.Tool{
			Name:        m.Name,
			Description: m.Description,
			InputSchema: m.InputSchema,
			Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(m.Outbound())},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return g.callPluginTool(ctx, caller, m.Name, req.Params.Arguments), nil
		})
		added[m.Name] = true
	}
	return added
}

// listPluginTools is a receiving middleware that keeps in a tools/list answer the directory tools
// and the plugin tools pluginTools returns, read when the list is asked for.
func (g *Gateway) listPluginTools(plugins map[string]bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if method != "tools/list" || err != nil || !ok {
				return res, err
			}
			shown, err := g.pluginTools(context.WithoutCancel(ctx))
			if err != nil {
				log.Printf("mcp plugin tools: %v", err)
			}
			keep := map[string]bool{}
			for _, p := range shown {
				keep[p.Name] = true
			}
			list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return plugins[t.Name] && !keep[t.Name] })
			return list, nil
		}
	}
}

// callPluginTool runs the permission chain for one call and, when every step passes, forwards it
// to a node. Each step reads the database or the node hub at call time, so a kill switch or a
// revoked vouch applies to the next call. A refused call reaches no node. The answer is always a
// tool result with one text: the node's on ok and tool_error, toolRefused for a refusal and
// toolUnavailable otherwise.
func (g *Gateway) callPluginTool(ctx context.Context, caller mcpCaller, name string, args json.RawMessage) *mcp.CallToolResult {
	start := g.now()
	if !caller.keyed {
		return toolText(toolRefused, true)
	}
	sctx := context.WithoutCancel(ctx) // store calls run to the end
	var (
		f     chainFacts
		m     plugin.Manifest
		nodes []string
	)
	loads := []func() error{
		func() error {
			v, err := g.st.Setting(sctx, settingToolsPaused)
			f.paused = v == "1"
			return err
		},
		func() error {
			p, err := g.st.GetPlugin(sctx, name)
			if errors.Is(err, store.ErrNoRows) {
				f.pluginOff = true
				return nil
			}
			if err != nil {
				return err
			}
			if f.pluginOff = p.Disabled; f.pluginOff {
				return nil
			}
			if m, err = plugin.Parse([]byte(p.ManifestJSON)); err != nil {
				return fmt.Errorf("the stored manifest does not parse: %w", err)
			}
			return nil
		},
		func() error {
			t, err := keyTrustOf(sctx, g.st, caller.key)
			f.untrusted = t == trustNone
			return err
		},
		func() error {
			ok, err := g.proxy.allow(sctx, caller.key.ID, g.now())
			f.rateLimited = !ok
			return err
		},
		func() error {
			f.badArgs = m.CheckArgs(args) != nil
			return nil
		},
		func() error {
			f.brokenRule, _ = runToolChecks(ctx, g.toolChecks, name, args)
			return nil
		},
		func() error {
			var err error
			nodes, err = g.toolNodes(sctx, m)
			f.noNode = len(nodes) == 0
			return err
		},
	}
	// The facts load in step order and stop at the first that fails, so a refused call spends no
	// rate and reaches no node.
	for _, load := range loads {
		if err := load(); err != nil {
			log.Printf("tool %s: the chain could not read its facts: %v", name, err)
			return toolText(toolUnavailable, true)
		}
		if step := decideToolCall(f); step != stepPass {
			return g.refuseToolCall(sctx, caller, name, step, start)
		}
	}
	return g.forwardToolCall(ctx, caller, m, args, nodes, start)
}

// refuseToolCall records a refusal at step: a count for the counted steps, a no_node ledger row
// for step 8, and nothing for steps 2 and 3.
func (g *Gateway) refuseToolCall(ctx context.Context, caller mcpCaller, name string, step chainStep, start time.Time) *mcp.CallToolResult {
	if step == stepNoNode {
		g.recordToolCall(ctx, store.ToolCall{ID: newID(), Tool: name, KeyID: caller.key.ID, Status: store.ToolNoNode}, start)
		return toolText(toolUnavailable, true)
	}
	if c := step.counted(); c != "" {
		if err := g.st.CountToolRefusal(ctx, caller.key.ID, c, g.now()); err != nil {
			log.Printf("tool %s: counting a refusal: %v", name, err)
		}
	}
	return toolText(toolRefused, true)
}

// toolNodes returns the nodes that may run the plugin m describes, in the order to try them.
func (g *Gateway) toolNodes(ctx context.Context, m plugin.Manifest) ([]string, error) {
	hosting := g.nodes.Hosting(m.Name, m.SHA256)
	if len(hosting) == 0 {
		return nil, nil
	}
	bound := map[string]bool{}
	if m.Outbound() {
		names, err := g.st.PluginNodes(ctx, m.Name)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			bound[n] = true
		}
	}
	facts := make([]nodeFacts, 0, len(hosting))
	for _, name := range hosting {
		n, err := g.st.GetExecNode(ctx, name)
		if errors.Is(err, store.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		v, err := g.st.CountActiveVouches(ctx, store.VouchSubjectNode, name)
		if err != nil {
			return nil, err
		}
		facts = append(facts, nodeFacts{name: name, disabled: n.Disabled, vouched: v > 0, bound: bound[name]})
	}
	return pickNodes(facts, m.Outbound(), g.nodeTurn.Add(1)-1), nil
}

// forwardToolCall sends the call to the first node that takes it, trying each remaining node once
// when one is busy or offline before the call frame went out, and writes one ledger row. A node
// whose connection ends after the frame went out (ErrNodeLost) has seen the arguments and may have
// run the call: the call goes to no other node, and the node_error row names that node.
func (g *Gateway) forwardToolCall(ctx context.Context, caller mcpCaller, m plugin.Manifest, args json.RawMessage, nodes []string, start time.Time) *mcp.CallToolResult {
	c := NodeCall{ID: newID(), Tool: m.Name, KeyLabel: caller.key.Label, SHA256: m.SHA256, Args: args,
		Timeout: time.Duration(m.Limits.TimeoutMS) * time.Millisecond, MaxResultBytes: m.Limits.MaxResultBytes}
	var (
		node, text string
		isError    bool
		err        error
	)
	for _, node = range nodes {
		text, isError, err = g.nodes.Call(ctx, node, c)
		if !errors.Is(err, ErrNodeBusy) && !errors.Is(err, ErrNodeOffline) {
			break
		}
	}
	row := store.ToolCall{ID: c.ID, Node: node, Tool: m.Name, KeyID: caller.key.ID}
	switch {
	case err == nil && !isError:
		row.Status = store.ToolOK
	case err == nil:
		row.Status = store.ToolError
	case errors.Is(err, ErrNodeTimeout):
		row.Status = store.ToolTimeout
	default:
		row.Status = store.ToolNodeError
		if !errors.Is(err, ErrNodeBusy) && !errors.Is(err, ErrNodeOffline) && !errors.Is(err, ErrNodeFailed) {
			log.Printf("tool %s on node %s: %v", m.Name, node, err)
		}
	}
	g.recordToolCall(context.WithoutCancel(ctx), row, start)
	if err != nil {
		return toolText(toolUnavailable, true)
	}
	return toolText(text, isError)
}

// recordToolCall writes c as a ledger row dated start, with the time since start as its duration.
func (g *Gateway) recordToolCall(ctx context.Context, c store.ToolCall, start time.Time) {
	c.TS, c.DurationMS = start, int(g.now().Sub(start).Milliseconds())
	if err := g.st.InsertToolCall(ctx, c); err != nil {
		log.Printf("tool %s: writing the ledger row: %v", c.Tool, err)
	}
}

func toolText(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: isError}
}
