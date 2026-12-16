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
// and whether b breaks plugin.TextScan's rule, raw or through a \u escape inside a string. An
// escaped surrogate pair counts as the one code point it encodes. Each key and each string value
// is a text of its own, so a tag sequence that a string leaves open is refused.
func scanToolArgs(b []byte) (depth int, control bool) {
	cur := 0
	inString := false
	var text plugin.TextScan
	feed := func(r rune) {
		if text.Refuses(r) {
			control = true
		}
	}
	for i := 0; i < len(b); {
		c := b[i]
		if inString && c == '\\' {
			switch {
			case i+1 < len(b) && b[i+1] == 'u':
				r, n := escapedRune(b[i:])
				feed(r)
				i += n
			case i+1 < len(b) && b[i+1] < utf8.RuneSelf:
				feed(rune(b[i+1])) // a one-letter escape such as \n is one ASCII character; its letter is read in its place
				i += 2
			default:
				i++
			}
			continue
		}
		r, n := rune(c), 1
		if c >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(b[i:])
		}
		i += n
		if r == '"' {
			if text.Unfinished() {
				control = true
			}
			text = plugin.TextScan{}
			inString = !inString
			continue
		}
		feed(r)
		switch {
		case inString:
		case r == '{' || r == '[':
			if cur++; cur > depth {
				depth = cur
			}
		case r == '}' || r == ']':
			cur = max(cur-1, 0)
		}
	}
	if text.Unfinished() {
		control = true
	}
	return depth, control
}

// escapedRune reads the \u escape at the front of b and returns its code point and its length in
// bytes. A high surrogate followed by an escaped low surrogate reads as the pair's code point, 12
// bytes long. An escape without four hex digits reads as the letter u, 2 bytes long.
func escapedRune(b []byte) (rune, int) {
	r, ok := hex4(b[2:])
	if !ok {
		return 'u', 2
	}
	if !utf16.IsSurrogate(r) || len(b) < 12 || b[6] != '\\' || b[7] != 'u' {
		return r, 6
	}
	lo, ok := hex4(b[8:])
	if !ok {
		return r, 6
	}
	if pair := utf16.DecodeRune(r, lo); pair != utf8.RuneError {
		return pair, 12
	}
	return r, 6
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
