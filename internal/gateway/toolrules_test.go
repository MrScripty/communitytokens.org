package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// objectOfSize returns a JSON object that is exactly n bytes long.
func objectOfSize(t *testing.T, n int) json.RawMessage {
	t.Helper()
	const wrap = `{"a":""}`
	if n < len(wrap) {
		t.Fatalf("size %d is below the smallest object", n)
	}
	return json.RawMessage(`{"a":"` + strings.Repeat("x", n-len(wrap)) + `"}`)
}

// nested returns JSON nested to depth: the top-level object is depth 1, and each further level is
// an array inside the one before.
func nested(depth int) json.RawMessage {
	return json.RawMessage(`{"a":` + strings.Repeat("[", depth-1) + strings.Repeat("]", depth-1) + `}`)
}

// baseRules names the base rules in the order baseToolChecks runs them.
var baseRules = []struct {
	name  string
	check ToolCheck
}{{"args-depth", checkArgsDepth}, {"args-control", checkArgsControl}}

// TestBaseToolChecks: each base rule at its edge, and which rule refuses first.
func TestBaseToolChecks(t *testing.T) {
	t.Parallel()
	checks := baseToolChecks()
	if len(checks) != len(baseRules) {
		t.Fatalf("baseToolChecks holds %d rules, the test names %d", len(checks), len(baseRules))
	}
	cases := []struct {
		name string
		args json.RawMessage
		rule string // "" means the call passes
	}{
		{"empty object", json.RawMessage(`{}`), ""},
		{"no arguments", nil, ""},
		{"size at the limit", objectOfSize(t, 16384), ""},
		{"depth 8", nested(8), ""},
		{"depth 9", nested(9), "args-depth"},
		{"depth 9 in objects", json.RawMessage(`{"a":{"a":{"a":{"a":{"a":{"a":{"a":{"a":{"a":1}}}}}}}}}`), "args-depth"},
		{"brackets in a string do not nest", json.RawMessage(`{"a":"[[[[[[[[[[[[[[[["}`), ""},
		{"escaped quote does not end a string", json.RawMessage(`{"a":"\"[[[[[[[[[[[[[["}`), ""},
		{"line feed, tab and carriage return pass", json.RawMessage("{\"a\":\t\"x\\n\\t\\ry\"}"), ""},
		{"a raw tab in a string is no JSON", json.RawMessage("{\"a\":\"x\ty\"}"), "args-control"},
		{"escaped line feed passes", json.RawMessage(`{"a":"\u000a\u0009\u000d"}`), ""},
		{"backspace escape", json.RawMessage(`{"a":"a\bb"}`), "args-control"},
		{"form feed escape", json.RawMessage(`{"a":"\f"}`), "args-control"},
		{"backspace escape in a key", json.RawMessage(`{"\b":1}`), "args-control"},
		{"solidus and quote escapes pass", json.RawMessage(`{"a":"\/\"\\"}`), ""},
		{"null in a value", json.RawMessage(`{"a":"x\u0000y"}`), "args-control"},
		{"raw control in a value", json.RawMessage("{\"a\":\"x\x01y\"}"), "args-control"},
		{"bell escaped", json.RawMessage(`{"a":"\u0007"}`), "args-control"},
		{"delete", json.RawMessage("{\"a\":\"x\x7fy\"}"), "args-control"},
		{"delete escaped", json.RawMessage(`{"a":"\u007f"}`), "args-control"},
		{"right-to-left override in a value", json.RawMessage("{\"a\":\"\u202e\"}"), "args-control"},
		{"right-to-left override escaped", json.RawMessage(`{"a":"\u202e"}`), "args-control"},
		{"right-to-left override in a key", json.RawMessage("{\"\u202e\":1}"), "args-control"},
		{"embedding start", json.RawMessage("{\"a\":\"\u202a\"}"), "args-control"},
		{"embedding end of the range", json.RawMessage("{\"a\":\"\u202e\"}"), "args-control"},
		{"just above the embedding range", json.RawMessage("{\"a\":\"\u202f\"}"), ""},
		{"isolate start", json.RawMessage("{\"a\":\"\u2066\"}"), "args-control"},
		{"isolate end of the range", json.RawMessage("{\"a\":\"\u2069\"}"), "args-control"},
		{"just below the line separator", json.RawMessage("{\"a\":\"\u2027\"}"), ""},
		{"Arabic letter mark", json.RawMessage("{\"a\":\"\u061c\"}"), "args-control"},
		{"Arabic letter mark escaped", json.RawMessage(`{"a":"\u061C"}`), "args-control"},
		{"left-to-right mark", json.RawMessage("{\"a\":\"\u200e\"}"), "args-control"},
		{"right-to-left mark", json.RawMessage("{\"a\":\"\u200f\"}"), "args-control"},
		{"right-to-left mark escaped", json.RawMessage(`{"a":"\u200f"}`), "args-control"},
		{"just below the zero-width characters", json.RawMessage("{\"a\":\"\u200a\"}"), ""},
		{"zero-width space", json.RawMessage("{\"a\":\"\u200b\"}"), "args-control"},
		{"zero-width space escaped", json.RawMessage(`{"a":"\u200b"}`), "args-control"},
		{"zero-width non-joiner passes", json.RawMessage("{\"a\":\"\u200c\"}"), ""},
		{"zero-width joiner passes", json.RawMessage("{\"a\":\"\u200d\"}"), ""},
		{"word joiner", json.RawMessage("{\"a\":\"\u2060\"}"), "args-control"},
		{"byte order mark", json.RawMessage("{\"a\":\"\ufeff\"}"), "args-control"},
		{"byte order mark escaped", json.RawMessage(`{"a":"\ufeff"}`), "args-control"},
		{"tag block start", json.RawMessage("{\"a\":\"\U000e0000\"}"), "args-control"},
		{"tag latin small a in a key", json.RawMessage("{\"\U000e0061\":1}"), "args-control"},
		{"tag block end", json.RawMessage("{\"a\":\"\U000e007f\"}"), "args-control"},
		{"tag escaped as a surrogate pair", json.RawMessage(`{"a":"\udb40\udc61"}`), "args-control"},
		{"tag escaped in upper case", json.RawMessage(`{"a":"x\udb40\udc7fy"}`), "args-control"},
		{"reserved default-ignorable above the tag block", json.RawMessage("{\"a\":\"\U000e0080\"}"), "args-control"},
		{"reserved default-ignorable above the tag block escaped", json.RawMessage(`{"a":"\udb40\udc80"}`), "args-control"},
		{"an emoji pair passes", json.RawMessage(`{"a":"\ud83d\ude00"}`), ""},
		{"flag of England", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f\"}"), ""},
		{"flag of England escaped", json.RawMessage(`{"a":"\ud83c\udff4\udb40\udc67\udb40\udc62\udb40\udc65\udb40\udc6e\udb40\udc67\udb40\udc7f"}`), ""},
		{"flag of England in a key", json.RawMessage("{\"\U0001f3f4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f\":1}"), ""},
		{"flag with an escaped base and raw tags", json.RawMessage("{\"a\":\"\\ud83c\\udff4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\\udb40\\udc7f\"}"), ""},
		{"tag sequence with no cancel tag", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0067\U000e0062\"}"), "args-control"},
		{"tag sequence across two strings", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0067\",\"b\":\"\U000e0062\U000e007f\"}"), "args-control"},
		{"tag sequence cut by an escape", json.RawMessage(`{"a":"\ud83c\udff4\udb40\udc67\n\udb40\udc7f"}`), "args-control"},
		{"tag letters with no flag, escaped", json.RawMessage(`{"a":"x\udb40\udc67\udb40\udc7f"}`), "args-control"},
		{"tag sequence of eight tags", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0061\U000e0062\U000e0063\U000e0064\U000e0065\U000e0066\U000e0067\U000e0068\U000e007f\"}"), "args-control"},
		{"line separator", json.RawMessage("{\"a\":\"\u2028\"}"), "args-control"},
		{"paragraph separator", json.RawMessage("{\"a\":\"\u2029\"}"), "args-control"},
		{"paragraph separator escaped", json.RawMessage(`{"a":"\u2029"}`), "args-control"},
		{"invalid UTF-8 in a value", json.RawMessage("{\"a\":\"x\xffy\"}"), "args-control"},
		{"invalid UTF-8 in a key", json.RawMessage("{\"\xc3\":1}"), "args-control"},
		{"a cut multibyte sequence", json.RawMessage("{\"a\":\"\xe2\x80\"}"), "args-control"},
		{"just above the invisible operators", json.RawMessage("{\"a\":\"\u2070\"}"), ""},
		{"invisible operator", json.RawMessage("{\"a\":\"\u2062\"}"), "args-control"},
		{"inhibit symmetric swapping", json.RawMessage("{\"a\":\"\u206a\"}"), "args-control"},
		{"soft hyphen", json.RawMessage("{\"a\":\"\u00ad\"}"), "args-control"},
		{"variation selector supplement escaped", json.RawMessage(`{"a":"x\udb40\udd00"}`), "args-control"},
		{"emoji variation selector passes", json.RawMessage("{\"a\":\"\u2764\ufe0f\"}"), ""},
		{"a letter and 256 variation selectors", json.RawMessage("{\"a\":\"x" + strings.Repeat("\ufe0f", 256) + "\"}"), "args-control"},
		{"a letter and 256 escaped variation selectors", json.RawMessage(`{"a":"x` + strings.Repeat(`\ufe0e`, 256) + `"}`), "args-control"},
		{"a variation selector after a joiner", json.RawMessage("{\"a\":\"x\u200d\ufe0f\"}"), "args-control"},
		{"joiners alternating with variation selectors", json.RawMessage("{\"a\":\"x" + strings.Repeat("\u200d\ufe0f", 128) + "\"}"), "args-control"},
		{"two joiners in a row", json.RawMessage("{\"a\":\"x\u200d\u200dy\"}"), "args-control"},
		{"two joiners in a row, one escaped", json.RawMessage(`{"a":"x\u200d\u200cy"}`), "args-control"},
		{"joiners in two strings pass", json.RawMessage("{\"a\":\"x\u200d\",\"b\":\"\u200dy\"}"), ""},
		{"a fourth tag sequence", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0075\U000e0073\U000e0063\U000e0061\U000e007f\"}"), "args-control"},
		{"flag of Wales", json.RawMessage("{\"a\":\"\U0001f3f4\U000e0067\U000e0062\U000e0077\U000e006c\U000e0073\U000e007f\"}"), ""},
		{"escaped backslash is text", json.RawMessage(`{"a":"\\u202e"}`), ""},
		{"lone high surrogate escaped passes", json.RawMessage(`{"a":"\ud800"}`), ""},
		{"lone low surrogate escaped passes", json.RawMessage(`{"a":"\udc00x"}`), ""},
		{"high surrogate then an escaped line separator", json.RawMessage(`{"a":"\ud800\u2028"}`), "args-control"},
		{"high surrogate then a backspace escape", json.RawMessage(`{"a":"\ud800\b"}`), "args-control"},
		{"escaped control in a key", json.RawMessage(`{"\u0001":1}`), "args-control"},
		{"escaped override in a key", json.RawMessage(`{"\u202E":1}`), "args-control"},
		{"depth 8 twice side by side", json.RawMessage(`{"a":[[[[[[[]]]]]]],"b":[[[[[[[]]]]]]]}`), ""},
		{"depth 100", json.RawMessage(strings.Repeat("[", 100) + strings.Repeat("]", 100)), "args-depth"},
		{"ordinary unicode", json.RawMessage(`{"a":"héllo 世界"}`), ""},
		{"invalid JSON is refused", json.RawMessage(`{"a":`), "args-control"},
		{"two JSON values are refused", json.RawMessage(`{} {}`), "args-control"},
		{"depth is checked before text", json.RawMessage(`{"a":[[[[[[[[["\u202e"]]]]]]]]]}`), "args-depth"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refuse, err := runToolChecks(t.Context(), checks, "tool", c.args)
			rule := ""
			for _, r := range baseRules {
				if hit, _ := r.check(t.Context(), "tool", c.args); hit {
					rule = r.name
					break
				}
			}
			if err != nil || refuse != (c.rule != "") || rule != c.rule {
				t.Fatalf("got rule %q refuse %v err %v, want rule %q", rule, refuse, err, c.rule)
			}
		})
	}
}

// TestToolChecksStopAtFirst: with two checks that both refuse, the second never runs, a passing
// first check leaves the second to decide, and a check that fails stops the run with its error.
func TestToolChecksStopAtFirst(t *testing.T) {
	t.Parallel()
	var ran []string
	boom := errors.New("classifier unreachable")
	mk := func(name string, refuse bool, err error) ToolCheck {
		return func(context.Context, string, json.RawMessage) (bool, error) {
			ran = append(ran, name)
			return refuse, err
		}
	}
	refuse, err := runToolChecks(t.Context(), []ToolCheck{mk("first", true, nil), mk("second", true, nil)}, "tool", nil)
	if err != nil || !refuse || !slices.Equal(ran, []string{"first"}) {
		t.Fatalf("two refusing checks: refuse %v err %v ran %v", refuse, err, ran)
	}
	ran = nil
	refuse, err = runToolChecks(t.Context(), []ToolCheck{mk("first", false, nil), mk("second", true, nil)}, "tool", nil)
	if err != nil || !refuse || !slices.Equal(ran, []string{"first", "second"}) {
		t.Fatalf("pass then refuse: refuse %v err %v ran %v", refuse, err, ran)
	}
	ran = nil
	refuse, err = runToolChecks(t.Context(), []ToolCheck{mk("first", true, boom), mk("second", true, nil)}, "tool", nil)
	if !errors.Is(err, boom) || refuse || !slices.Equal(ran, []string{"first"}) {
		t.Fatalf("a failing check: refuse %v err %v ran %v, want its error, no refusal and no second check", refuse, err, ran)
	}
	if refuse, err = runToolChecks(t.Context(), nil, "tool", nil); err != nil || refuse {
		t.Fatalf("no checks: refuse %v err %v", refuse, err)
	}
}
