package gateway

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/past5/communitytokens.org/internal/plugin"
)

// ToolCheck inspects one tool call before it is forwarded and reports whether to refuse it. A check
// that cannot decide, such as a classifier that cannot be reached, returns an error: the chain then
// answers toolUnavailable and counts no refusal, so a failed check forwards nothing.
type ToolCheck func(ctx context.Context, tool string, args json.RawMessage) (refuse bool, err error)

// The base rules' limits. Step 6 refuses arguments past maxToolArgsBytes, so every ToolCheck reads
// at most that many bytes of valid JSON.
const (
	maxToolArgsBytes = 16384
	maxToolArgsDepth = 8
)

// baseToolChecks returns the rules that hold for every tool, in the order they run: args-depth and
// args-control. They are deterministic and hold no content list. A rule that names content, or a
// classifier, is one more ToolCheck appended to the list.
func baseToolChecks() []ToolCheck {
	return []ToolCheck{checkArgsDepth, checkArgsControl}
}

// runToolChecks runs checks in order and stops at the first that refuses or fails, so a later
// check never sees a call an earlier one refused.
func runToolChecks(ctx context.Context, checks []ToolCheck, tool string, args json.RawMessage) (bool, error) {
	for _, c := range checks {
		if refuse, err := c(ctx, tool, args); err != nil || refuse {
			return refuse && err == nil, err
		}
	}
	return false, nil
}

// checkArgsDepth is args-depth: objects and arrays nest at most maxToolArgsDepth deep.
func checkArgsDepth(_ context.Context, _ string, args json.RawMessage) (bool, error) {
	a, _ := plugin.ScanArgs(args)
	return a.Depth > maxToolArgsDepth, nil
}

// checkArgsControl is args-control: the arguments are one JSON value in valid UTF-8, and every key
// and string keeps plugin.TextScan's rule.
func checkArgsControl(_ context.Context, _ string, args json.RawMessage) (bool, error) {
	a, err := plugin.ScanArgs(args)
	return err != nil || a.BadText || !utf8.Valid(args), nil //nolint:nilerr // a scan error is the verdict: the arguments are no JSON value
}
