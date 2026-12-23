package gateway

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/proto"
)

// The gateway holds the rules for turning a model's thinking off and on. ct-agent reports which
// switch a model has (proto.Model.ThinkSwitch, or ThinkOff on Ollama); shapeThinking turns the
// caller's choice into that switch's form, and giveRoom raises the limit of a call that thinks.

// ChatLimits is what ShapeRequest holds a chat call to.
type ChatLimits struct {
	Engine   string // the serving engine's name, from the box's card
	Answer   int    // the answer cap: the most tokens a call that does not think gets
	Thinking int    // the limit for a call that thinks; 0 raises nothing
}

// Request fields that speak of thinking.
const (
	keyThink    = "think"
	keyEffort   = "reasoning_effort"
	keyReason   = "reasoning"
	keyTemplate = "chat_template_kwargs"
)

// engineOllama is the engine name on an Ollama box's card.
const engineOllama = "Ollama"

var (
	// switchedNameRE matches the lower-cased names of model families whose thinking turns off, and
	// unswitchedNameRE the releases of those families that have no switch.
	switchedNameRE   = regexp.MustCompile(`qwen-?[34]|gemma-?4`)
	unswitchedNameRE = regexp.MustCompile(`coder|instruct|thinking|embed|rerank`)
	// alwaysThinksRE matches the lower-cased names of models that think on every call.
	alwaysThinksRE = regexp.MustCompile(`deepseek-?r1|qwq|gpt-?oss|glm-?5\.3|minimax-?m2|qwen3.*thinking`)
)

// thinkSwitch is how one model's thinking is set. At most one of its fields is set; the zero
// value is a model whose switch nobody knows.
type thinkSwitch struct {
	off      map[string]json.RawMessage // the fields that turn thinking off
	variable string                     // or the chat template variable that sets it
	none     bool                       // or the model has no switch
}

// switchOf is m's switch: what its card reports, else a guess from the engine and the model's
// name. Agents on Ollama have always reported ThinkOff for a model that thinks, so there is
// nothing to guess there.
func switchOf(m proto.Model, engineName string) thinkSwitch {
	var off map[string]json.RawMessage
	if json.Unmarshal(m.ThinkOff, &off) == nil && len(off) > 0 {
		return thinkSwitch{off: off}
	}
	kind := m.ThinkSwitch
	switch kind {
	case proto.SwitchEnableThinking, proto.SwitchThinking, proto.SwitchEffort, proto.SwitchNone:
	default:
		kind = ""
		name := strings.ToLower(m.Name)
		if engineName != engineOllama && switchedNameRE.MatchString(name) && !unswitchedNameRE.MatchString(name) {
			kind = proto.SwitchEnableThinking
			if engineName == engine.NameLMStudio {
				kind = proto.SwitchEffort
			}
		}
	}
	switch kind {
	case proto.SwitchEnableThinking, proto.SwitchThinking:
		return thinkSwitch{variable: kind}
	case proto.SwitchEffort:
		return thinkSwitch{off: map[string]json.RawMessage{keyEffort: json.RawMessage(`"none"`)}}
	}
	return thinkSwitch{none: kind == proto.SwitchNone}
}

// choice is what one field says about thinking.
type choice int

const (
	choiceUnset choice = iota
	choiceOff
	choiceOn
)

// choiceOf reads one field: false, "none" and "off" turn thinking off, null and "" say nothing,
// and any other value asks for it.
func choiceOf(raw json.RawMessage) choice {
	var v any
	if raw == nil || json.Unmarshal(raw, &v) != nil {
		return choiceUnset
	}
	switch v {
	case nil, "":
		return choiceUnset
	case false, "none", "off":
		return choiceOff
	}
	return choiceOn
}

// reasonChoice reads the reasoning field, which holds enabled, effort or both.
func reasonChoice(raw json.RawMessage) choice {
	var r map[string]json.RawMessage
	if json.Unmarshal(raw, &r) != nil {
		return choiceOf(raw)
	}
	return max(choiceOf(r["enabled"]), choiceOf(r["effort"]))
}

// shapeThinking puts the caller's choice on thinking in the form of m's switch. A caller who says
// nothing gets thinking off, and one "on" outweighs any "off". A body for a model with no known
// switch stays as sent, and so does one whose chat_template_kwargs is no object, which the engine
// answers for. thinks reports whether the model will think on this call.
func shapeThinking(req map[string]json.RawMessage, m proto.Model, engineName string) (thinks bool) {
	sw := switchOf(m, engineName)
	var tmpl map[string]json.RawMessage
	object := req[keyTemplate] == nil || json.Unmarshal(req[keyTemplate], &tmpl) == nil
	said := map[string]choice{keyThink: choiceOf(req[keyThink]), keyEffort: choiceOf(req[keyEffort]), keyReason: reasonChoice(req[keyReason])}
	inTmpl := map[string]choice{}
	for _, v := range []string{proto.SwitchEnableThinking, proto.SwitchThinking} {
		inTmpl[v] = choiceOf(tmpl[v])
	}
	asked := false
	for _, c := range []choice{said[keyThink], said[keyEffort], said[keyReason], inTmpl[proto.SwitchEnableThinking], inTmpl[proto.SwitchThinking]} {
		asked = asked || c == choiceOn
	}
	known := sw.off != nil || sw.variable != ""
	thinks = asked && !sw.none || !known && alwaysThinksRE.MatchString(strings.ToLower(m.Name))
	if !known || !object {
		return thinks
	}

	// The caller's own "on" stays for a switch that is a request field, with its level.
	stays := func(c choice) bool { return asked && sw.variable == "" && c == choiceOn }
	for k, c := range said {
		if !stays(c) {
			delete(req, k)
		}
	}
	for v, c := range inTmpl {
		if !stays(c) {
			delete(tmpl, v)
		}
	}
	if sw.variable != "" {
		if tmpl == nil {
			tmpl = map[string]json.RawMessage{}
		}
		tmpl[sw.variable], _ = json.Marshal(asked)
	}
	delete(req, keyTemplate)
	if len(tmpl) > 0 {
		req[keyTemplate], _ = json.Marshal(tmpl)
	}
	if !asked {
		for k, v := range sw.off {
			if _, set := req[k]; !set {
				req[k] = v
			}
		}
	}
	return thinks
}

// contextSpare is the context left free beside the prompt and the answer, for the chat template's
// own tokens.
const contextSpare = 512

// giveRoom raises the limit of a call that thinks to lim.Thinking, so the reasoning leaves room for
// the answer. A model whose context is known gets what the prompt leaves of it, counting a token for
// every two bytes. A call whose own limit is higher keeps it. llama-server also takes a limit on the
// reasoning alone, which keeps the answer at the length the caller asked for.
func giveRoom(req map[string]json.RawMessage, m proto.Model, lim ChatLimits) {
	own := tokenCount(req["max_tokens"])
	if n := tokenCount(req["max_completion_tokens"]); n > 0 {
		own = min(own, n)
	}
	room := lim.Thinking
	if m.ContextLength > 0 {
		room = min(room, m.ContextLength-(encodedLen(req["messages"])+encodedLen(req["tools"]))/2-contextSpare)
	}
	if room <= own {
		return
	}
	req["max_tokens"] = json.RawMessage(strconv.Itoa(room))
	if _, sent := req["max_completion_tokens"]; sent {
		req["max_completion_tokens"] = req["max_tokens"]
	}
	if lim.Engine != engine.NameLlama {
		return
	}
	_, reasoning := req["reasoning_budget_tokens"]
	_, thinking := req["thinking_budget_tokens"]
	if !reasoning && !thinking {
		req["reasoning_budget_tokens"] = json.RawMessage(strconv.Itoa(room - own))
	}
}

// tokenCount is a limit capTokens has passed, or 0 when raw is none.
func tokenCount(raw json.RawMessage) int {
	var n float64
	_ = json.Unmarshal(raw, &n)
	return int(n)
}

// encodedLen is raw's length as ShapeRequest writes it out, so shaping a body twice counts the
// same prompt.
func encodedLen(raw json.RawMessage) int {
	if raw == nil {
		return 0
	}
	b, _ := json.Marshal(raw)
	return len(b)
}

// thinkingTokensOf reads a thinking_tokens setting under an answer cap: "off" is 0, which raises
// no limit, a whole number from 1 to maxTokensCeiling is itself, and anything else, unset
// included, is four times the answer cap, at most maxTokensCeiling.
func thinkingTokensOf(v string, answer int) int {
	if v == "off" {
		return 0
	}
	if n := boundedSetting(v, 1, maxTokensCeiling); n > 0 {
		return n
	}
	return min(4*answer, maxTokensCeiling)
}
