package gateway

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// The gateway holds the rules for turning a model's thinking off and on. ct-agent reports which
// switch a model has (proto.Model.ThinkSwitch, or ThinkOff on Ollama); shapeThinking turns the
// caller's choice into that switch's form, and giveRoom raises the limit of a call that thinks.

// ChatLimits is what ShapeRequest holds a chat call to.
type ChatLimits struct {
	Answer   int // the answer cap: the most tokens a call that does not think gets
	Thinking int // the limit for a call that thinks; 0 raises nothing

	Worked bool                         // nobody set Thinking, so each call's limit is worked out (room)
	facts  func(proto.Model) modelFacts // what the gateway knows of a model on the box; nil is nothing
}

// modelFacts is what the gateway has found out about one model on one box, beside its card.
type modelFacts struct {
	reasons bool    // it has reasoned on a call judged not to think
	quiet   bool    // but not on the latest calls that did not ask for it
	speed   float64 // the answer tokens a second it writes; 0 while unmeasured
}

// judged is what the gateway made of one call: whether its caller asked for thinking, and whether
// the model will think.
type judged struct{ asked, thinks bool }

// Request fields that speak of thinking.
const (
	keyThink    = "think"
	keyEffort   = "reasoning_effort"
	keyReason   = "reasoning"
	keyTemplate = "chat_template_kwargs"
)

var (
	// switchedNameRE matches the lower-cased names of model families whose thinking turns off, and
	// unswitchedNameRE the releases of those families that have no switch.
	switchedNameRE   = regexp.MustCompile(`qwen-?[34]|gemma-?4`)
	unswitchedNameRE = regexp.MustCompile(`coder|instruct|thinking|embed|rerank`)
	// alwaysThinksRE matches the lower-cased names of models that think on every call. On Ollama
	// gpt-oss and DeepSeek-R1 do so with "think": false too.
	alwaysThinksRE = regexp.MustCompile(`deepseek-?r1|qwq|gpt-?oss|glm-?5\.3|minimax-?m2|glimmer|thinking|reasoning`)
	// lowEffortOffRE matches always-thinking models that ignore enable_thinking=false and "none"
	// across LM Studio/MLX/Ollama, but accept reasoning_effort="low" to keep thinking brief.
	lowEffortOffRE = regexp.MustCompile(`glimmer`)
)

// thinkSwitch is how one model's thinking is set. At most one of off, variable, none and always is set; the zero
// value is a model whose switch nobody knows.
type thinkSwitch struct {
	off      map[string]json.RawMessage // the fields that turn thinking off
	variable string                     // or the chat template variable that sets it
	none     bool                       // or the model has no switch
	always   bool                       // or it has none and thinks on every call
	proven   bool                       // ct-agent saw the switch work; ThinkOff is no proof, since some Ollama models think through it
}

// switchOf is m's switch: what its card reports, else a guess from the engine and the model's
// name. Agents on Ollama have always reported ThinkOff for a model that thinks, so its absence
// there says the model does not.
func switchOf(m proto.Model, engineName string) thinkSwitch {
	var off map[string]json.RawMessage
	if json.Unmarshal(m.ThinkOff, &off) == nil && len(off) > 0 {
		return thinkSwitch{off: off}
	}
	if m.ThinkSwitch == proto.SwitchAlways {
		return thinkSwitch{always: true}
	}
	if m.ThinkSwitch == "" && lowEffortOffRE.MatchString(strings.ToLower(m.Name)) {
		return thinkSwitch{off: map[string]json.RawMessage{keyEffort: json.RawMessage(`"low"`)}, always: true}
	}
	if engineName == proto.EngineOllama {
		return thinkSwitch{none: true}
	}
	kind, proven := m.ThinkSwitch, true
	switch kind {
	case proto.SwitchEnableThinking, proto.SwitchThinking, proto.SwitchEffort, proto.SwitchNone:
	default:
		kind, proven = "", false
		name := strings.ToLower(m.Name)
		if switchedNameRE.MatchString(name) && !unswitchedNameRE.MatchString(name) {
			kind = proto.SwitchEnableThinking
			if engineName == proto.EngineLMStudio {
				kind = proto.SwitchEffort
			}
		}
	}
	switch kind {
	case proto.SwitchEnableThinking, proto.SwitchThinking:
		return thinkSwitch{variable: kind, proven: proven}
	case proto.SwitchEffort:
		return thinkSwitch{off: map[string]json.RawMessage{keyEffort: json.RawMessage(`"none"`)}, proven: proven}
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

// choiceOf reads one field: false, 0, "none" and "off" turn thinking off, null and "" say nothing,
// and any other value asks for it.
func choiceOf(raw json.RawMessage) choice {
	var v any
	if raw == nil || json.Unmarshal(raw, &v) != nil {
		return choiceUnset
	}
	switch v {
	case nil, "":
		return choiceUnset
	case false, 0.0, "none", "off":
		return choiceOff
	}
	return choiceOn
}

// reasonChoice reads the reasoning field, which holds enabled, effort or a budget in max_tokens.
func reasonChoice(raw json.RawMessage) choice {
	var r map[string]json.RawMessage
	if json.Unmarshal(raw, &r) != nil {
		return choiceOf(raw)
	}
	c := max(choiceOf(r["enabled"]), choiceOf(r["effort"]))
	if tokenCount(r["max_tokens"]) > 0 {
		c = choiceOn
	}
	return c
}

// field is raw's value under name, or nil when raw is no object or lacks it.
func field(raw json.RawMessage, name string) json.RawMessage {
	var o map[string]json.RawMessage
	_ = json.Unmarshal(raw, &o)
	return o[name]
}

// saysNone reports whether raw is the effort "none".
func saysNone(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s == "none"
}

// choicesOf reads what each field of a request, and each variable of its chat template, says about
// thinking. asked reports whether the caller asks for it: one "on" outweighs any "off".
func choicesOf(req, tmpl map[string]json.RawMessage) (fields, vars map[string]choice, asked bool) {
	fields = map[string]choice{keyThink: choiceOf(req[keyThink]), keyEffort: choiceOf(req[keyEffort]), keyReason: reasonChoice(req[keyReason])}
	vars = map[string]choice{}
	for _, v := range []string{proto.SwitchEnableThinking, proto.SwitchThinking} {
		vars[v] = choiceOf(tmpl[v])
	}
	for _, said := range []map[string]choice{fields, vars} {
		for _, c := range said {
			asked = asked || c == choiceOn
		}
	}
	return fields, vars, asked
}

// thinks reports whether the model called name will think on a call, given whether its caller asked
// for that.
func (sw thinkSwitch) thinks(name string, asked bool) bool {
	return sw.always || asked && !sw.none || !sw.proven && alwaysThinksRE.MatchString(strings.ToLower(name))
}

// shapeThinking puts the caller's choice on thinking in the form of m's switch. A caller who says
// nothing gets thinking off. A body for a model with no known switch stays as sent, and so does one
// whose chat_template_kwargs is no object, which the engine answers for.
func shapeThinking(req map[string]json.RawMessage, m proto.Model, engineName string) judged {
	sw := switchOf(m, engineName)
	var tmpl map[string]json.RawMessage
	object := req[keyTemplate] == nil || json.Unmarshal(req[keyTemplate], &tmpl) == nil
	fields, vars, asked := choicesOf(req, tmpl)
	none := saysNone(req[keyEffort]) || saysNone(field(req[keyReason], "effort"))
	how := judged{asked: asked, thinks: sw.thinks(m.Name, asked)}
	if sw.off == nil && sw.variable == "" || !object {
		return how
	}

	// The caller's own "on" stays for a switch that is a request field, with its level.
	stays := func(c choice) bool { return asked && sw.variable == "" && c == choiceOn }
	for k, c := range fields {
		if !stays(c) {
			delete(req, k)
		}
	}
	for v, c := range vars {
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
		// Ollama's /v1 ignores think and reads the effort. ct-agent sends a call there when the native
		// chat cannot carry it, and before 0.1.17 leaves the body as it comes.
		if none && len(m.ThinkOff) > 0 {
			req[keyEffort] = json.RawMessage(`"none"`)
		}
	}
	return how
}

// maxSights bounds sights, whose keys come from the cards agents send. A model dropped for another
// is seen again at its next answer.
const maxSights = 1024

// quietAfter is how many plain answers in a row end the room of calls that did not ask to think.
const quietAfter = 3

// sights are the models that reasoned on a call judged not to think, by box: their card says "none",
// or names a switch that did not work. It holds that fact alone, and none of the reasoning.
type sights struct {
	mu   sync.Mutex
	seen map[boxModel]sight
}

type sight struct {
	stamp cardStamp // when it was seen; another one ends the sight
	quiet int       // plain answers since, in a row, to calls that did not ask to think
}

// cardStamp is a hash of what a card says of a model and the engine that serves it. It leaves out the
// context, which can change each time the engine loads the model.
type cardStamp [sha256.Size]byte

func stampOf(m proto.Model, e proto.EngineInfo) cardStamp {
	m.ContextLength, m.ContextLabel = 0, ""
	b, _ := json.Marshal([]any{m, e.Name, e.Version})
	return sha256.Sum256(b)
}

// look is what was seen of a model whose card now gives stamp.
func (s *sights) look(k boxModel, stamp cardStamp) modelFacts {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.seen[k]
	if !ok || v.stamp != stamp {
		delete(s.seen, k)
		return modelFacts{}
	}
	return modelFacts{reasons: true, quiet: v.quiet >= quietAfter}
}

// note takes in what m saw of one chat's answer.
func (s *sights) note(k boxModel, m *meter) {
	reasoned, known := m.sawReasoning()
	if !known {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.seen[k]
	ok = ok && v.stamp == m.req.stamp
	switch {
	case reasoned && !ok && !m.req.judged.thinks:
		v = sight{stamp: m.req.stamp}
	case !ok || m.req.judged.asked:
		return
	case reasoned:
		v.quiet = 0
	default:
		v.quiet = min(v.quiet+1, quietAfter)
	}
	if s.seen == nil {
		s.seen = map[boxModel]sight{}
	}
	if _, held := s.seen[k]; !held && len(s.seen) >= maxSights {
		for old := range s.seen {
			delete(s.seen, old)
			break
		}
	}
	s.seen[k] = v
}

// writeTime is how long a call that thinks may write for. The hub cuts a call off at 10 minutes and
// its answer is lost, so 2 are left for reading the prompt and for a slower stretch.
const writeTime = 8 * time.Minute

// room is the limit for a call that thinks on m, which writes speed tokens a second, before the
// prompt is counted (giveRoom). A limit worked out is what m writes in writeTime, and at least the
// answer cap. It passes Thinking, four times that cap, only when m's context is one the engine
// serves: a model's maximum can be more than the engine holds. Without a speed or a context it is
// Thinking.
func (lim ChatLimits) room(m proto.Model, speed float64) int {
	if !lim.Worked || m.ContextLength <= 0 || speed <= 0 {
		return lim.Thinking
	}
	most := lim.Thinking
	if m.ContextLabel == "served" {
		most = maxTokensCeiling
	}
	return max(int(min(speed*writeTime.Seconds(), float64(most))), lim.Answer)
}

// contextSpare is the context left free beside the prompt and the answer, for the chat template's
// own tokens.
const contextSpare = 512

// pictureTokens is the most a picture counts for: Qwen's vision models read their largest one as
// 16384 tokens.
const pictureTokens = 16384

var (
	// pictureRE matches a picture written into a message as a data URI. JSON may escape its slashes.
	pictureRE = regexp.MustCompile(`data:image\\?/[A-Za-z0-9.+-]+;base64,[A-Za-z0-9+/=\\]+`)
	// pictureLinkRE matches the address of a picture the engine fetches.
	pictureLinkRE = regexp.MustCompile(`"(?:image_)?url":"https?:`)
)

// giveRoom raises the limit of a call that thinks to limit, so the reasoning leaves room for the
// answer. A model whose context is known gets what the prompt leaves of it (promptTokens). Above
// usual, the limit of a box nobody measured, the prompt counts for a third more, since some
// tokenizers read random letters, as in base64, as up to a quarter more tokens than promptTokens
// does. A call whose own limit is higher keeps it. llama-server also takes a limit on the reasoning
// alone, which keeps the answer at the length the caller asked for.
func giveRoom(req map[string]json.RawMessage, m proto.Model, engineName string, limit, usual int) {
	own := tokenCount(req["max_tokens"])
	if n := tokenCount(req["max_completion_tokens"]); n > 0 {
		own = min(own, n)
	}
	room := limit
	if m.ContextLength > 0 {
		prompt := promptTokens(req)
		left := m.ContextLength - prompt - contextSpare
		room = min(room, max(min(left, usual), left-prompt/3))
	}
	if room <= own {
		return
	}
	req["max_tokens"] = json.RawMessage(strconv.Itoa(room))
	if _, sent := req["max_completion_tokens"]; sent {
		req["max_completion_tokens"] = req["max_tokens"]
	}
	if engineName != proto.EngineLlama {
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

// promptTokens is a high guess at the tokens of req's messages and tools, since an engine refuses a
// call whose prompt and limit together pass the context: one for every two ASCII letters, one for
// every other byte, as some tokenizers split each digit, and pictureTokens at most for a picture.
// It measures them as ShapeRequest writes them out, so shaping a body twice counts the same prompt.
func promptTokens(req map[string]json.RawMessage) int {
	halves := 0
	for _, k := range []string{"messages", "tools"} {
		if req[k] == nil {
			continue
		}
		b, _ := json.Marshal(req[k])
		halves += 2 * pictureTokens * len(pictureLinkRE.FindAllIndex(b, -1))
		text := 0
		for _, at := range pictureRE.FindAllIndex(b, -1) {
			halves += halfTokens(b[text:at[0]]) + min(at[1]-at[0], 2*pictureTokens)
			text = at[1]
		}
		halves += halfTokens(b[text:])
	}
	return halves / 2
}

// halfTokens counts text in half tokens: one for an ASCII letter, two for any other byte.
func halfTokens(text []byte) int {
	n := 2 * len(text)
	for _, c := range text {
		if c|0x20 >= 'a' && c|0x20 <= 'z' {
			n--
		}
	}
	return n
}

// thinkingTokensOf reads a thinking_tokens setting under an answer cap: "off" is 0, which raises
// no limit, and a whole number from 1 to maxTokensCeiling is itself. Anything else counts as unset
// and is four times the answer cap, at most maxTokensCeiling, from which room works a limit out.
func thinkingTokensOf(v string, answer int) (limit int, set bool) {
	if v == "off" {
		return 0, true
	}
	if n := boundedSetting(v, 1, maxTokensCeiling); n > 0 {
		return n, true
	}
	return min(4*answer, maxTokensCeiling), false
}
