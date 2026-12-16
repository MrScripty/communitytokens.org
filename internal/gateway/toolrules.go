package gateway

import (
	"context"
	"encoding/json"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/past5/communitytokens.org/internal/plugin"
)

// ToolCheck inspects one tool call before it is forwarded. refuse decides; rule names the rule the
// call breaks, for the reader. A check that cannot decide, such as a classifier that cannot be
// reached, returns an error: the chain then answers toolUnavailable and counts no refusal, so a
// failed check forwards nothing.
type ToolCheck func(ctx context.Context, tool string, args json.RawMessage) (rule string, refuse bool, err error)

// The base rules' limits.
const (
	maxToolArgsBytes = 16384
	maxToolArgsDepth = 8
)

// baseToolChecks returns the rules that hold for every tool, in the order they run: args-size,
// args-depth, args-control. They are deterministic and hold no content list. A rule that names
// content, or a classifier, is one more ToolCheck appended to the list.
func baseToolChecks() []ToolCheck {
	return []ToolCheck{checkArgsSize, checkArgsDepth, checkArgsControl}
}

// runToolChecks runs checks in order and stops at the first that refuses or fails, so a later
// check never sees a call an earlier one refused. It returns that check's rule, its refuse flag and
// its error.
func runToolChecks(ctx context.Context, checks []ToolCheck, tool string, args json.RawMessage) (string, bool, error) {
	for _, c := range checks {
		rule, refuse, err := c(ctx, tool, args)
		if err != nil {
			return rule, false, err
		}
		if refuse {
			return rule, true, nil
		}
	}
	return "", false, nil
}

func checkArgsSize(_ context.Context, _ string, args json.RawMessage) (string, bool, error) {
	return "args-size", len(args) > maxToolArgsBytes, nil
}

func checkArgsDepth(_ context.Context, _ string, args json.RawMessage) (string, bool, error) {
	depth, _ := scanToolArgs(args)
	return "args-depth", depth > maxToolArgsDepth, nil
}

func checkArgsControl(_ context.Context, _ string, args json.RawMessage) (string, bool, error) {
	_, control := scanToolArgs(args)
	return "args-control", control || !utf8.Valid(args), nil
}

// scanToolArgs reads b as JSON text without decoding it, so malformed input is scanned as far as
// it goes. It returns the deepest nesting of objects and arrays (the top-level object is depth 1)
// and whether b holds a code point plugin.ForbiddenRune names, raw or as a \u escape inside a
// string. An escaped surrogate pair counts as the one code point it encodes.
func scanToolArgs(b []byte) (depth int, control bool) {
	cur := 0
	inString := false
	for i := 0; i < len(b); {
		c := b[i]
		if inString && c == '\\' {
			if i+1 < len(b) && b[i+1] == 'u' {
				if r, ok := escapedRune(b[i+2:]); ok && plugin.ForbiddenRune(r) {
					control = true
				}
			}
			i++
			if i < len(b) && b[i] < utf8.RuneSelf {
				i++
			}
			continue
		}
		r, n := rune(c), 1
		if c >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(b[i:])
		}
		i += n
		if plugin.ForbiddenRune(r) {
			control = true
		}
		switch {
		case r == '"':
			inString = !inString
		case inString:
		case r == '{' || r == '[':
			if cur++; cur > depth {
				depth = cur
			}
		case r == '}' || r == ']':
			cur = max(cur-1, 0)
		}
	}
	return depth, control
}

// escapedRune reads the code point of the \u escape whose four hex digits start b. A high surrogate
// followed by an escaped low surrogate reads as the pair's code point.
func escapedRune(b []byte) (rune, bool) {
	r, ok := hex4(b)
	if !ok || !utf16.IsSurrogate(r) || len(b) < 10 || b[4] != '\\' || b[5] != 'u' {
		return r, ok
	}
	lo, ok := hex4(b[6:])
	if !ok {
		return r, true
	}
	if pair := utf16.DecodeRune(r, lo); pair != utf8.RuneError {
		return pair, true
	}
	return r, true
}

// hex4 reads four hex digits from the front of b.
func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			c = c - 'A' + 10
		default:
			return 0, false
		}
		r = r<<4 | rune(c)
	}
	return r, true
}
