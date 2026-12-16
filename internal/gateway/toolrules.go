package gateway

import (
	"context"
	"encoding/json"
	"unicode/utf8"
)

// ToolCheck inspects one tool call before it is forwarded. It names the rule the call breaks.
type ToolCheck func(ctx context.Context, tool string, args json.RawMessage) (rule string, refuse bool)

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

// runToolChecks runs checks in order and stops at the first that refuses, so a later check never
// sees a call an earlier one refused. It returns that check's rule.
func runToolChecks(ctx context.Context, checks []ToolCheck, tool string, args json.RawMessage) (string, bool) {
	for _, c := range checks {
		if rule, refuse := c(ctx, tool, args); refuse {
			return rule, true
		}
	}
	return "", false
}

func checkArgsSize(_ context.Context, _ string, args json.RawMessage) (string, bool) {
	return "args-size", len(args) > maxToolArgsBytes
}

func checkArgsDepth(_ context.Context, _ string, args json.RawMessage) (string, bool) {
	depth, _ := scanToolArgs(args)
	return "args-depth", depth > maxToolArgsDepth
}

func checkArgsControl(_ context.Context, _ string, args json.RawMessage) (string, bool) {
	_, control := scanToolArgs(args)
	return "args-control", control || !utf8.Valid(args)
}

// scanToolArgs reads b as JSON text without decoding it, so malformed input is scanned as far as
// it goes. It returns the deepest nesting of objects and arrays (the top-level object is depth 1)
// and whether b holds a forbidden code point, raw or as a \u escape inside a string.
func scanToolArgs(b []byte) (depth int, control bool) {
	cur := 0
	inString := false
	for i := 0; i < len(b); {
		c := b[i]
		if inString && c == '\\' {
			if i+1 < len(b) && b[i+1] == 'u' {
				if r, ok := hex4(b[i+2:]); ok && forbiddenRune(r) {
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
		if forbiddenRune(r) {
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

// forbiddenRune reports the code points args-control refuses: U+0000 to U+001F other than tab, line
// feed and carriage return, U+007F, the direction marks U+061C, U+200E and U+200F, the separators
// U+2028 and U+2029, the bidirectional overrides U+202A to U+202E and the isolates U+2066 to
// U+2069. args-control also refuses arguments that are not valid UTF-8.
func forbiddenRune(r rune) bool {
	switch {
	case r < 0x20:
		return r != '\t' && r != '\n' && r != '\r'
	case r == 0x7f, r == 0x061c, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
