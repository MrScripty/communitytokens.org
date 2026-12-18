package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// The two texts a plugin tool call can answer besides the node's own: every refusal, whatever
// step refused it, and every failure to reach a node or to get a result from one.
const (
	toolRefused     = "This tool call was refused. Tool calls take a vouched key and follow the community's rules."
	toolUnavailable = "This tool is unavailable at the moment. Try again later."
)

// The NSFC cool-down (ADR 0019): nsfcPauseRefusals NSFC refusals on one key within nsfcPauseWindow
// pause that key's plugin tool calls for nsfcPauseFor. It is part of step 2.
const (
	nsfcPauseRefusals = 3
	nsfcPauseWindow   = time.Hour
	nsfcPauseFor      = 24 * time.Hour
)

// chainStep names the step of the permission chain that stopped a call, numbered as ADR 0019 and
// the security page number them, or stepPass. Step 1, a valid key, comes before the chain: plugin
// tools exist on keyed servers alone.
type chainStep int

const stepPass chainStep = 0

const (
	stepPaused chainStep = iota + 2 // 2: tools_paused is on, or the key's NSFC cool-down runs
	stepPlugin                      // 3: the plugin is not approved, or disabled
	stepVouch                       // 4: the key is neither an owner key nor vouched
	stepRate                        // 5: the key's rate limit refused the call
	stepSchema                      // 6: the arguments pass maxToolArgsBytes or do not match the manifest's schema
	stepRules                       // 7: a ToolCheck refused the arguments
	stepNoNode                      // 8: no enabled, vouched (and, for outbound, bound) node hosts the plugin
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

// chainCheck is one step of the permission chain with the load that decides it: load reports
// whether the call fails the step, or an error when its facts could not be read.
type chainCheck struct {
	step chainStep
	load func() (failed bool, err error)
}

// decideToolCall is the chain's order: it walks checks in order and returns the first step whose
// load fails, with that load's error when it had one, or stepPass. It runs no load after the first
// that fails, so a refused call spends no rate and reaches no node.
func decideToolCall(checks []chainCheck) (chainStep, error) {
	for _, c := range checks {
		failed, err := c.load()
		if err != nil {
			return c.step, err
		}
		if failed {
			return c.step, nil
		}
	}
	return stepPass, nil
}

// nodeFacts are what step 8 knows of one node that hosts the plugin at its approved hash.
type nodeFacts struct {
	name     string
	disabled bool
	vouched  bool // the node holds a vouch that counts (nodeVouched)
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

// pluginState is what one keyed /mcp request knows of the plugins: the pause switch and every
// approved plugin row, each read once when the request's server is built. The server is built for
// each request, so a kill switch applies to the next call. The added set, the listed set and
// steps 2 and 3 of the chain all read it.
type pluginState struct {
	paused  bool
	plugins map[string]store.Plugin
}

// readPluginState reads the pause switch and the approved plugins.
func (g *Gateway) readPluginState(ctx context.Context) (pluginState, error) {
	v, err := g.st.Setting(ctx, settingToolsPaused)
	if err != nil {
		return pluginState{}, err
	}
	ps, err := g.st.ListPlugins(ctx)
	if err != nil {
		return pluginState{}, err
	}
	st := pluginState{paused: v == "1", plugins: make(map[string]store.Plugin, len(ps))}
	for _, p := range ps {
		st.plugins[p.Name] = p
	}
	return st, nil
}

// shown reports whether a keyed tools/list shows the plugin name: tools are not paused, and the
// plugin is approved and enabled.
func (s pluginState) shown(name string) bool {
	p, ok := s.plugins[name]
	return !s.paused && ok && !p.Disabled
}

// manifestCache holds parsed manifests by the SHA-256 of their stored text. A stored text parses to
// one manifest, so an entry never goes stale; a re-approved plugin has new text and a new entry.
type manifestCache struct {
	mu sync.Mutex
	m  map[[32]byte]plugin.Manifest
}

// maxCachedManifests bounds the cache; past it the cache starts again empty.
const maxCachedManifests = 256

// manifestOf returns the parsed manifest of the stored plugin p, parsing its text once. It fails
// when the text does not parse or fails plugin.Validate (a row approved before the schema rules
// included, ADR 0025), or when the manifest's name or hash differs from the row's, so
// every reader of a stored plugin gets the same checks.
func (g *Gateway) manifestOf(p store.Plugin) (plugin.Manifest, error) {
	key := sha256.Sum256([]byte(p.ManifestJSON))
	c := &g.manifests
	c.mu.Lock()
	m, ok := c.m[key]
	c.mu.Unlock()
	if !ok {
		var err error
		if m, err = plugin.Parse([]byte(p.ManifestJSON)); err != nil {
			return plugin.Manifest{}, fmt.Errorf("the stored manifest does not parse: %w", err)
		}
		c.mu.Lock()
		if c.m == nil || len(c.m) >= maxCachedManifests {
			c.m = map[[32]byte]plugin.Manifest{}
		}
		c.m[key] = m
		c.mu.Unlock()
	}
	if m.Name != p.Name || m.SHA256 != p.SHA256 {
		return plugin.Manifest{}, errors.New("the stored manifest's name or hash differs from its row")
	}
	return m, nil
}

// addPluginTools adds a tool to srv for each approved plugin whose stored manifest passes
// manifestOf, enabled or not, so a call to a disabled or paused one reaches the chain and gets its
// refusal. A manifest that fails is logged by name and left out. It returns the names it added.
func (g *Gateway) addPluginTools(srv *mcp.Server, caller mcpCaller, ps pluginState) map[string]bool {
	added := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(ps.plugins)) {
		p := ps.plugins[name]
		m, err := g.manifestOf(p)
		if err != nil {
			log.Printf("mcp plugin tools: plugin %s: %v; left out", p.Name, err)
			continue
		}
		srv.AddTool(&mcp.Tool{
			Name:        m.Name,
			Description: m.Description,
			InputSchema: m.InputSchema,
			Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(m.Outbound())},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return g.callPluginTool(ctx, caller, m.Name, req.Params.Arguments, ps), nil
		})
		added[m.Name] = true
	}
	return added
}

// listPluginTools is a receiving middleware that keeps in a tools/list answer the directory tools
// and the added plugin tools that ps shows.
func listPluginTools(added map[string]bool, ps pluginState) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if method != "tools/list" || err != nil || !ok {
				return res, err
			}
			list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return added[t.Name] && !ps.shown(t.Name) })
			return list, nil
		}
	}
}

// chainCall is what the chain's loads find for the forward: the manifest and the nodes to try.
type chainCall struct {
	m     plugin.Manifest
	nodes []string
}

// toolChain is the permission chain for one call to name, steps 2 to 8 in order. Steps 2 and 3
// read ps; steps 4 to 8 read the database or the node hub when they run. The loads fill out.
func (g *Gateway) toolChain(ctx context.Context, caller mcpCaller, name string, args json.RawMessage, ps pluginState, out *chainCall) []chainCheck {
	sctx := context.WithoutCancel(ctx) // store calls run to the end
	return []chainCheck{
		{stepPaused, func() (bool, error) {
			if ps.paused {
				return true, nil
			}
			until, _, err := g.st.NSFCPauseUntil(sctx, caller.key.ID, g.now(), nsfcPauseRefusals, nsfcPauseWindow, nsfcPauseFor)
			return g.now().Before(until), err
		}},
		{stepPlugin, func() (bool, error) {
			p, ok := ps.plugins[name]
			if !ok || p.Disabled {
				return true, nil
			}
			var err error
			out.m, err = g.manifestOf(p)
			return false, err
		}},
		{stepVouch, func() (bool, error) {
			t, err := keyTrustOf(sctx, g.st, caller.key)
			return t == trustNone, err
		}},
		{stepRate, func() (bool, error) {
			ok, err := g.proxy.allow(sctx, caller.key.ID, g.now())
			return !ok, err
		}},
		// Arguments past maxToolArgsBytes are refused before CheckArgs decodes them, so the cost of
		// step 6 and of every ToolCheck at step 7 stays bounded by that limit.
		{stepSchema, func() (bool, error) { return len(args) > maxToolArgsBytes || out.m.CheckArgs(args) != nil, nil }},
		{stepRules, func() (bool, error) {
			refuse, err := runToolChecks(ctx, g.toolChecks, name, args)
			return refuse, err
		}},
		{stepNoNode, func() (bool, error) {
			var err error
			out.nodes, err = g.toolNodes(sctx, out.m)
			return len(out.nodes) == 0, err
		}},
	}
}

// callPluginTool runs the permission chain for one call and, when every step passes, forwards it
// to a node. A refused call reaches no node. A step that cannot read its facts, a rule check that
// fails included, answers toolUnavailable and counts no refusal. The answer is always a tool
// result with one text: the node's on ok and tool_error, toolRefused for a refusal and
// toolUnavailable otherwise.
func (g *Gateway) callPluginTool(ctx context.Context, caller mcpCaller, name string, args json.RawMessage, ps pluginState) *mcp.CallToolResult {
	start := g.now()
	var call chainCall
	step, err := decideToolCall(g.toolChain(ctx, caller, name, args, ps, &call))
	if err != nil {
		log.Printf("tool %s: step %d could not decide: %v", name, step, err)
		return mcpText(toolUnavailable, true)
	}
	if step != stepPass {
		return g.refuseToolCall(context.WithoutCancel(ctx), caller, name, step, start)
	}
	return g.forwardToolCall(ctx, caller, call.m, args, call.nodes, start)
}

// refuseToolCall records a refusal at step: a count for the counted steps, a no_node ledger row
// for step 8, and nothing for steps 2 and 3.
func (g *Gateway) refuseToolCall(ctx context.Context, caller mcpCaller, name string, step chainStep, start time.Time) *mcp.CallToolResult {
	if step == stepNoNode {
		g.recordToolCall(ctx, store.ToolCall{ID: newID(), Tool: name, KeyID: caller.key.ID, Status: store.ToolNoNode}, start)
		return mcpText(toolUnavailable, true)
	}
	if c := step.counted(); c != "" {
		if err := g.st.CountToolRefusal(ctx, caller.key.ID, c, g.now()); err != nil {
			log.Printf("tool %s: counting a refusal: %v", name, err)
		} else if c == store.RefusedNSFC {
			g.noteNSFCPause(ctx, caller.key)
		}
	}
	return mcpText(toolRefused, true)
}

// noteNSFCPause logs one steward line when the refusal just counted started a cool-down on key: its
// label and the refusal count, with no arguments, results or content.
func (g *Gateway) noteNSFCPause(ctx context.Context, key store.Key) {
	until, recent, err := g.st.NSFCPauseUntil(ctx, key.ID, g.now(), nsfcPauseRefusals, nsfcPauseWindow, nsfcPauseFor)
	if err != nil {
		log.Printf("tool cool-down: reading the pause of key %s: %v", key.Label, err)
		return
	}
	if until.IsZero() || recent != nsfcPauseRefusals { // the pause began with this refusal
		return
	}
	log.Printf("steward: key %s paused from plugin tools for %s after %d NSFC refusals within %s", key.Label, nsfcPauseFor, recent, nsfcPauseWindow)
}

// toolNodes returns the nodes that may run the plugin m describes, in the order to try them.
func (g *Gateway) toolNodes(ctx context.Context, m plugin.Manifest) ([]string, error) {
	hosting := g.nodes.Hosting(proto.NodePlugin{Name: m.Name, SHA256: m.SHA256, ManifestSHA256: m.ManifestSHA256})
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
		v, err := nodeVouched(ctx, g.st, name)
		if err != nil {
			return nil, err
		}
		facts = append(facts, nodeFacts{name: name, disabled: n.Disabled, vouched: v, bound: bound[name]})
	}
	return pickNodes(facts, m.Outbound(), g.nodeTurn.Add(1)-1), nil
}

// nodeVouched reports whether the Execution Node name holds a vouch that counts: the node trust
// that step 8 reads.
func nodeVouched(ctx context.Context, st *store.Store, name string) (bool, error) {
	n, err := st.CountActiveVouches(ctx, store.VouchSubjectNode, name)
	return n > 0, err
}

// forwardToolCall sends the call to each node in turn, moving on only for the errors nodeRanNothing
// names, and writes one ledger row that names the node that answered last. ErrNodeOffline and the
// errors beside it state what each answer means for the arguments (ADR 0023).
func (g *Gateway) forwardToolCall(ctx context.Context, caller mcpCaller, m plugin.Manifest, args json.RawMessage, nodes []string, start time.Time) *mcp.CallToolResult {
	c := NodeCall{ID: newID(), Tool: m.Name, SHA256: m.SHA256, ManifestSHA256: m.ManifestSHA256, Args: args,
		Timeout: time.Duration(m.Limits.TimeoutMS) * time.Millisecond, MaxResultBytes: m.Limits.MaxResultBytes}
	var (
		node, text string
		isError    bool
		err        error
	)
	for _, node = range nodes {
		text, isError, err = g.nodes.Call(ctx, node, c)
		if !nodeRanNothing(err) {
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
		if !nodeRanNothing(err) && !errors.Is(err, ErrNodeFailed) {
			log.Printf("tool %s on node %s: %v", m.Name, node, err)
		}
	}
	g.recordToolCall(context.WithoutCancel(ctx), row, start)
	if err != nil {
		return mcpText(toolUnavailable, true)
	}
	return mcpText(text, isError)
}

// nodeRanNothing reports whether err from NodeHub.Call means the node ran no part of the call, so
// the next node may take it: the node was busy, or offline before the write began.
func nodeRanNothing(err error) bool {
	return errors.Is(err, ErrNodeBusy) || errors.Is(err, ErrNodeOffline)
}

// recordToolCall writes c as a ledger row dated start, with the time since start as its duration.
func (g *Gateway) recordToolCall(ctx context.Context, c store.ToolCall, start time.Time) {
	c.TS, c.DurationMS = start, int(g.now().Sub(start).Milliseconds())
	if err := g.st.InsertToolCall(ctx, c); err != nil {
		log.Printf("tool %s: writing the ledger row: %v", c.Tool, err)
	}
}
