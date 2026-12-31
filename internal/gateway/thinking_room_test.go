package gateway

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestThinkingOnGetsRoom: a call that thinks, by the caller's choice or because its model always
// does, gets the thinking limit, so the reasoning leaves room for the answer. Every other call
// keeps its own limit.
func TestThinkingOnGetsRoom(t *testing.T) {
	t.Parallel()
	const room = 16384
	long := strings.Repeat("a", 24000)
	for _, tc := range []struct {
		name, model, extra string
		thinking           int
		key                string
		want               any // nil: absent
	}{
		{"think true", "ollama", `,"think":true,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a think level", "ollama", `,"think":"high","max_tokens":700`, room, "max_tokens", 16384.0},
		{"an effort", "enable", `,"reasoning_effort":"high","max_tokens":700`, room, "max_tokens", 16384.0},
		{"reasoning", "enable", `,"reasoning":{"enabled":true},"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a template variable", "enable", `,"chat_template_kwargs":{"enable_thinking":true},"max_tokens":700`, room, "max_tokens", 16384.0},
		{"no limit of the caller's", "enable", `,"think":true`, room, "max_tokens", 16384.0},
		{"asked of a model nobody knows", "unknown", `,"think":true,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a model that always thinks", "deepseek-r1:7b", `,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a model that always thinks, asked not to", "deepseek-r1:7b", `,"think":false,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a model that thinks through Ollama's off", "gpt-oss:20b", `,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a model that thinks through Ollama's off, asked not to", "gpt-oss:20b", `,"think":false,"max_tokens":700`, room, "max_tokens", 16384.0},
		{"a switch the engine showed outweighs the name", "openai/gpt-oss-20b", `,"max_tokens":700`, room, "max_tokens", 700.0},
		{"a name that says thinking", "moonshotai/Kimi-K2-Thinking", `,"reasoning_effort":"high","max_tokens":700`, room, "max_tokens", 16384.0},
		{"a reasoning budget", "enable", `,"reasoning":{"max_tokens":2000},"max_tokens":700`, room, "max_tokens", 16384.0},
		{"max_completion_tokens", "enable", `,"think":true,"max_completion_tokens":900`, room, "max_completion_tokens", 16384.0},
		{"max_tokens beside max_completion_tokens", "enable", `,"think":true,"max_completion_tokens":900`, room, "max_tokens", 16384.0},
		{"max_completion_tokens the caller left out", "enable", `,"think":true,"max_tokens":700`, room, "max_completion_tokens", nil},
		{"a small context bounds it", "small", `,"think":true,"messages":[]`, room, "max_tokens", 8192.0 - 2 - 512},
		{"a prompt that fills the context", "small", `,"think":true,"max_tokens":700,"messages":["` + long + `"]`, room, "max_tokens", 700.0},
		{"tools count against the context", "small", `,"think":true,"max_tokens":700,"messages":[],"tools":["` + long + `"]`, room, "max_tokens", 700.0},
		{"a room below the caller's limit", "enable", `,"think":true,"max_tokens":3000`, 2000, "max_tokens", 3000.0},
		{"off", "enable", `,"think":false,"max_tokens":700`, room, "max_tokens", 700.0},
		{"nothing said", "enable", `,"max_tokens":700`, room, "max_tokens", 700.0},
		{"a model with no switch", "plain", `,"reasoning_effort":"high","max_tokens":700`, room, "max_tokens", 700.0},
		{"room turned off", "enable", `,"think":true,"max_tokens":700`, 0, "max_tokens", 700.0},
	} {
		m := shapeOn(t, `{"model":"`+tc.model+`"`+tc.extra+`}`, proto.EngineVLLM, ChatLimits{Answer: DefaultMaxTokens, Thinking: tc.thinking})
		if got := m[tc.key]; got != tc.want {
			t.Errorf("%s: %s %v, want %v", tc.name, tc.key, got, tc.want)
		}
	}
}

// TestRoomByEngine: a switch guessed from the name is no proof that it works, so a model that always
// thinks gets room beside it. On Ollama a card without ThinkOff is a model that cannot think, so
// an effort its client sends unasked leaves the caller's limit alone.
func TestRoomByEngine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		engine, model, extra string
		want                 float64
	}{
		{proto.EngineVLLM, "deepseek-ai/DeepSeek-R1-0528-Qwen3-8B", ``, 16384},
		{proto.EngineLMStudio, "deepseek/deepseek-r1-0528-qwen3-8b", ``, 16384},
		{proto.EngineVLLM, "Qwen/Qwen4-35B-A3B", ``, 300},
		{proto.EngineOllama, "llama3.1:8b", `,"reasoning_effort":"medium"`, 300},
		{proto.EngineOllama, "llama3.1:8b", `,"think":true`, 300},
		{proto.EngineOllama, "deepseek-r1:7b", ``, 16384},
		{proto.EngineVLLM, "llama3.1:8b", `,"reasoning_effort":"medium"`, 16384},
	} {
		m := shapeOn(t, `{"model":"`+tc.model+`","max_tokens":300`+tc.extra+`}`, tc.engine, ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384})
		if m["max_tokens"] != tc.want {
			t.Errorf("%s on %s with %q: max_tokens %v, want %v", tc.model, tc.engine, tc.extra, m["max_tokens"], tc.want)
		}
	}
}

// TestRoomFitsTheContext: an engine refuses a call whose prompt and limit together pass the
// context, and Qwen's tokenizer reads each digit as a token of its own.
func TestRoomFitsTheContext(t *testing.T) {
	t.Parallel()
	const context, digits = 32768, 20000
	shared := []proto.Model{{Name: "m", ContextLength: context, ThinkSwitch: proto.SwitchEnableThinking}}
	body := `{"model":"m","think":true,"messages":[{"role":"user","content":"` + strings.Repeat("3,", digits/2) + `"}]}`
	out, _, _, err := ShapeRequest([]byte(body), shared, proto.EngineVLLM, ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		MaxTokens int `json:"max_tokens"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.MaxTokens <= DefaultMaxTokens || digits+got.MaxTokens > context {
		t.Errorf("max_tokens %d beside a prompt of %d tokens in a context of %d", got.MaxTokens, digits, context)
	}
}

// TestWorkedOutRoomFitsTheContext: a tokenizer can read random letters as more tokens than
// promptTokens counts. The part of a limit above the usual one leaves room for that, and the limit
// is never under the usual one for it.
func TestWorkedOutRoomFitsTheContext(t *testing.T) {
	t.Parallel()
	var random []byte // the same on every run
	for len(random) < 7500 {
		sum := sha256.Sum256(random)
		random = append(random, sum[:]...)
	}
	text := base64.StdEncoding.EncodeToString(random[:7500])
	const tokens = 7417 // what Qwen3-8B's tokenizer gave for 7,500 random bytes in base64
	lim := ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384, Worked: true, facts: func(proto.Model) modelFacts { return modelFacts{speed: 77} }}
	for _, tc := range []struct{ context, least, most int }{
		{32768, 16385, 32768 - tokens - contextSpare},
		{131072, 32768, 32768},
		{24000, 16384, 16384},
	} {
		shared := []proto.Model{{Name: "m", ContextLength: tc.context, ContextLabel: "served", ThinkSwitch: proto.SwitchEnableThinking}}
		out, _, _, err := ShapeRequest([]byte(`{"model":"m","think":true,"messages":["`+text+`"]}`), shared, proto.EngineVLLM, lim)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if got.MaxTokens < tc.least || got.MaxTokens > tc.most {
			t.Errorf("context %d: max_tokens %d, want %d to %d", tc.context, got.MaxTokens, tc.least, tc.most)
		}
	}
}

// TestPictureLeavesRoom: a picture in a message is base64 text many times longer than the tokens
// the model reads it as, so it counts as pictureTokens at most.
func TestPictureLeavesRoom(t *testing.T) {
	t.Parallel()
	picture := func(kind string, n int) string {
		return `{"type":"image_url","image_url":{"url":"data:` + kind + `;base64,` + strings.Repeat("A", n) + `"}}`
	}
	for _, tc := range []struct {
		name, parts string
		context     int
		want        float64
	}{
		{"a photo", picture("image/jpeg", 400_000), 131072, 16384},
		{"two photos", picture("image/jpeg", 400_000) + "," + picture("image/png", 400_000), 131072, 16384},
		{"slashes escaped", strings.ReplaceAll(picture("image/jpeg", 400_000), "/", `\/`), 131072, 16384},
		{"more photos than the context holds", strings.Repeat(picture("image/jpeg", 40_000)+",", 8) + picture("image/jpeg", 40_000), 131072, 300},
		{"a context one photo can fill", picture("image/jpeg", 400_000), 16384, 300},
		{"a picture the engine fetches", `{"type":"image_url","image_url":{"url":"https://example.org/a.png"}}`, 20000, 20000 - 16384 - 512},
		{"text as long as a photo", `{"type":"text","text":"` + strings.Repeat("A", 400_000) + `"}`, 131072, 300},
	} {
		shared := []proto.Model{{Name: "seer", ContextLength: tc.context, ThinkSwitch: proto.SwitchEnableThinking}}
		body := `{"model":"seer","think":true,"max_tokens":300,"messages":[{"role":"user","content":[` + tc.parts + `]}]}`
		out, _, _, err := ShapeRequest([]byte(body), shared, proto.EngineVLLM, ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		// The rest of the message counts for a few tokens.
		const slack = 200
		if n, ok := got["max_tokens"].(float64); !ok || n > tc.want || n < tc.want-slack {
			t.Errorf("%s: max_tokens %v, want %v or up to %d less", tc.name, n, tc.want, slack)
		}
	}
}

// TestAlwaysThinks: a model whose card says it reasons on every call gets room, asked to think or
// not, and its engine gets the body as sent, since there is no switch to set.
func TestAlwaysThinks(t *testing.T) {
	t.Parallel()
	shared := []proto.Model{{Name: "muse", ThinkSwitch: proto.SwitchAlways}}
	for _, name := range []string{proto.EngineLMStudio, proto.EngineVLLM, proto.EngineOllama} {
		for _, extra := range offForms {
			body := `{"max_tokens":300,"model":"muse"` + extra + `}`
			var sent, want map[string]any
			out, _, _, err := ShapeRequest([]byte(body), shared, name, ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384})
			if err != nil || json.Unmarshal(out, &sent) != nil || json.Unmarshal([]byte(body), &want) != nil {
				t.Fatalf("%s: %v %s", body, err, out)
			}
			if want["max_tokens"] = 16384.0; !reflect.DeepEqual(sent, want) {
				t.Errorf("%s on %s: sent %v, want %v", body, name, sent, want)
			}
		}
	}
}

// TestRoomFollowsTheBox: while admin thinking-tokens is unset, the limit of a call that thinks is
// the smaller of what the prompt leaves of the context and what the box writes in 8 minutes, by its
// calls in the ledger. It passes four times the answer cap only on a context the engine serves.
func TestRoomFollowsTheBox(t *testing.T) {
	t.Parallel()
	const asked = `,"think":true`
	for name, tc := range map[string]struct {
		context int
		label   string
		speed   int // answer tokens a second
		calls   int
		setting string
		want    float64
	}{
		"a fast box with a long context":       {131072, "served", 79, 6, "", 32768},
		"a box in between":                     {131072, "served", 43, 6, "", 20640},
		"a slow box":                           {65536, "served", 19, 6, "", 9120},
		"a box too slow for the answer cap":    {65536, "served", 5, 6, "", 4096},
		"a context smaller than its speed":     {16384, "served", 43, 6, "", 16384 - 2 - 512},
		"a context smaller than the ceiling":   {32768, "served", 98, 6, "", 32768 - 2 - 512},
		"the model's maximum, a fast box":      {1048576, "model maximum", 79, 6, "", 16384},
		"the model's maximum, a slower box":    {1048576, "model maximum", 33, 6, "", 15840},
		"a context with no label":              {131072, "", 79, 6, "", 16384},
		"an unknown context, a fast box":       {0, "", 79, 6, "", 16384},
		"an unknown context, a slow box":       {0, "", 19, 6, "", 16384},
		"too few calls to measure":             {131072, "served", 79, 5, "", 16384},
		"too few calls to measure, a slow box": {131072, "served", 19, 5, "", 16384},
		"a number set, a slow box":             {131072, "served", 19, 6, "20000", 20000},
		"a number set, a fast box":             {131072, "served", 79, 6, "8192", 8192},
		"off":                                  {131072, "served", 79, 6, "off", 700},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPerfEnv(t)
			card := seenCard(proto.Model{Name: "muse", ContextLength: tc.context, ContextLabel: tc.label, ThinkSwitch: proto.SwitchEnableThinking})
			card.Capabilities = []string{proto.CapChat}
			en := e.enroll(seenBox, *card, "")
			e.addKey("k1", "ctk_one", "", false)
			a := e.connectCard(seenBox, en.token, true, card)
			if tc.setting != "" {
				e.mustAdmin("thinking-tokens", tc.setting)
			}
			call, tokens, ms := chat(0), 100*tc.speed, 100_000
			call.Model, call.CompletionTokens, call.Hops.LastByteMS = "muse", &tokens, &ms
			e.rows(seenBox, tc.calls, call)
			e.readScores()
			if got := e.limitSent(a, "muse", asked, reasonJSON); got != tc.want {
				t.Errorf("max_tokens %v, want %v", got, tc.want)
			}
			if got := e.limitSent(a, "muse", "", plainJSON); got != 700 {
				t.Errorf("a call that does not think: max_tokens %v, want the caller's 700", got)
			}
		})
	}
}

// TestRoomFitsTheCutoff: a call that writes to its limit at the measured speed ends before the hub
// cuts it off.
func TestRoomFitsTheCutoff(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	if writeTime >= e.hub.Total {
		t.Errorf("a call that thinks may write for %v, and the hub cuts it off at %v", writeTime, e.hub.Total)
	}
}

// TestSpeedIsTheWriting: the speed leaves out the time before the first word, so a fast box keeps
// its room when its answers are short or come after a long prompt. Answers too short to time, and
// short ones whose writing nobody saw, leave it unmeasured.
func TestSpeedIsTheWriting(t *testing.T) {
	t.Parallel()
	at := func(ms int) *int { return &ms }
	for name, tc := range map[string]struct {
		tokens               int
		reason, content, end *int // ms from the slot
		oneBody              bool
		want                 float64
	}{
		"one letter":                         {2, nil, at(300), at(325), false, 16384},
		"twenty tokens":                      {20, nil, at(1000), at(1253), false, 16384},
		"a long prompt":                      {158, nil, at(8000), at(10_000), false, 32768},
		"a long prompt, a slow box":          {152, nil, at(8000), at(16_000), false, 9120},
		"twenty tokens that stalled":         {20, nil, at(300), at(2553), false, 16384},
		"reasoning first, a slow box":        {1520, at(1000), at(61_000), at(81_000), false, 9120},
		"a short stream that came at once":   {300, nil, at(15_000), at(15_010), false, 16384},
		"a tool call alone":                  {158, nil, nil, at(10_000), false, 16384},
		"a short answer in one body":         {158, at(10_000), at(10_000), at(10_000), true, 16384},
		"a long answer in one body":          {4740, at(60_000), at(60_000), at(60_000), true, 32768},
		"a long answer in one body, slowly":  {2280, at(120_000), at(120_000), at(120_000), true, 9120},
		"a long tool call alone, a slow box": {2280, nil, nil, at(120_000), false, 9120},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPerfEnv(t)
			card := seenCard(proto.Model{Name: "muse", ContextLength: 131072, ContextLabel: "served", ThinkSwitch: proto.SwitchEnableThinking})
			card.Capabilities = []string{proto.CapChat}
			en := e.enroll(seenBox, *card, "")
			e.addKey("k1", "ctk_one", "", false)
			a := e.connectCard(seenBox, en.token, true, card)
			call, streamed := chat(0), !tc.oneBody
			call.Model, call.CompletionTokens, call.Hops.Streamed = "muse", &tc.tokens, &streamed
			call.Hops.FirstReasoningMS, call.Hops.FirstContentMS, call.Hops.LastByteMS = tc.reason, tc.content, tc.end
			e.rows(seenBox, 50, call)
			e.readScores()
			// The fade's arithmetic can take the limit one under.
			if got := e.limitSent(a, "muse", `,"think":true`, reasonJSON); got != tc.want && got != tc.want-1 {
				t.Errorf("max_tokens %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSpeedFollowsTheBox: the speed is tokens over the seconds of writing in the calls the score
// weighs, so it moves with the box, and a served call with no token count leaves it alone.
func TestSpeedFollowsTheBox(t *testing.T) {
	t.Parallel()
	var r scoreRecord
	speed := func() float64 { return r.scoreOf(proto.CapChat, time.UnixMilli(scoreT0)).speed }
	served := func(secs float64, tokens int) store.PerfCall {
		c := served(secs+5, tokens)
		c.WriteMS = int(secs * 1000)
		return c
	}
	for range 5 {
		r.add(served(10, 200))
	}
	if got := speed(); got != 0 {
		t.Errorf("after 5 calls: %v, want none", got)
	}
	r.add(served(10, 200))
	r.add(served(500, -1))
	if got := speed(); math.Abs(got-20) > 1e-9 {
		t.Errorf("at 20 tokens a second: %v", got)
	}
	for range 300 {
		r.add(served(10, 800))
	}
	if got := speed(); got < 79 || got > 80 {
		t.Errorf("after 300 calls at 80 tokens a second: %v", got)
	}
	for range 40_000 {
		r.add(served(0.02, 2))
	}
	r.add(served(2.25, 20)) // one of them stalled
	if got := speed(); got < 79 || got > 80 {
		t.Errorf("40000 short answers later: %v, want the speed of the long ones", got)
	}
	r.add(served(20, 400))
	if got := speed(); got < 70 || got > 79 {
		t.Errorf("after one slower long answer: %v, want one call's part of it", got)
	}
	r = scoreRecord{}
	for range 6 {
		r.add(served(0, 200))
	}
	if got := speed(); got != 0 {
		t.Errorf("calls that took no time: %v, want none", got)
	}
}

// TestThinkingBudgetOnLlamaServer: llama-server takes a limit on the reasoning alone, so the
// answer keeps the length the caller asked for.
func TestThinkingBudgetOnLlamaServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		engine, extra string
		want          any // nil: absent
	}{
		{proto.EngineLlama, `,"think":true,"max_tokens":700`, 15684.0},
		{proto.EngineLlama, `,"think":true,"max_tokens":700,"reasoning_budget_tokens":50`, 50.0},
		{proto.EngineLlama, `,"think":true,"max_tokens":700,"thinking_budget_tokens":50`, nil},
		{proto.EngineLlama, `,"max_tokens":700`, nil},
		{proto.EngineVLLM, `,"think":true,"max_tokens":700`, nil},
	} {
		m := shapeOn(t, `{"model":"enable"`+tc.extra+`}`, tc.engine, ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384})
		if got := m["reasoning_budget_tokens"]; got != tc.want {
			t.Errorf("%s with %s: reasoning_budget_tokens %v, want %v", tc.engine, tc.extra, got, tc.want)
		}
	}
	// A limit worked out for the call splits the same way: 40 tokens a second for 8 minutes is 19200.
	shared := []proto.Model{{Name: "m", ContextLength: 131072, ContextLabel: "served", ThinkSwitch: proto.SwitchEnableThinking}}
	lim := ChatLimits{Answer: DefaultMaxTokens, Thinking: 16384, Worked: true, facts: func(proto.Model) modelFacts { return modelFacts{speed: 40} }}
	out, _, _, err := ShapeRequest([]byte(`{"model":"m","think":true,"max_tokens":700}`), shared, proto.EngineLlama, lim)
	if err != nil || !strings.Contains(string(out), `"max_tokens":19200,`) || !strings.Contains(string(out), `"reasoning_budget_tokens":18500`) {
		t.Errorf("a limit worked out: %v %s", err, out)
	}
}

// TestThinkingTokensOf: unset, or a value admin thinking-tokens would refuse, is four times the
// answer cap, up to the ceiling.
func TestThinkingTokensOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		setting      string
		answer, want int
		set          bool
	}{
		{"", 4096, 16384, false}, {"", 100, 400, false}, {"", 8192, 32768, false}, {"", 20000, 32768, false},
		{"off", 4096, 0, true}, {"1", 4096, 1, true}, {"32768", 4096, 32768, true},
		{"0", 4096, 16384, false}, {"32769", 4096, 16384, false}, {"-1", 4096, 16384, false}, {"lots", 4096, 16384, false},
	} {
		if got, set := thinkingTokensOf(tc.setting, tc.answer); got != tc.want || set != tc.set {
			t.Errorf("setting %q under a cap of %d: %d, set %v; want %d, %v", tc.setting, tc.answer, got, set, tc.want, tc.set)
		}
	}
}

// TestThinkingTokensSetting: admin thinking-tokens changes the limit of a relayed call that
// thinks within 2 s, and leaves the answer cap the pages show alone.
func TestThinkingTokensSetting(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, func(g *Gateway) { g.Chat = chat404 })
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	e.addKey("key_consumer", "ctk_consumer", "", false)
	a := e.connectCard("sevslaptop", en.token, true, &card)
	sent := func() any {
		t.Helper()
		ch := e.postAsync("sevslaptop", "ctk_consumer", `{"model":"qwen4:35b-a3b","messages":[],"think":true,"max_tokens":700}`)
		f := a.nextReq()
		a.answer(f.ID, "ok")
		if r := recv(t, ch); r.status != 200 {
			t.Fatalf("call: %d %s", r.status, r.body)
		}
		var got map[string]any
		if err := json.Unmarshal(f.Body, &got); err != nil {
			t.Fatal(err)
		}
		return got["max_tokens"]
	}
	if got := sent(); got != 16384.0 {
		t.Errorf("before any admin thinking-tokens: max_tokens %v, want 16384", got)
	}
	for _, tc := range []struct {
		arg  string
		want float64
	}{{"8192", 8192}, {"off", 700}} {
		e.mustAdmin("thinking-tokens", tc.arg)
		fc.Advance(2 * time.Second)
		if got := sent(); got != tc.want {
			t.Errorf("2 s after thinking-tokens %s: max_tokens %v, want %v", tc.arg, got, tc.want)
		}
	}
	var site map[string]any
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/site", nil)
	r.Host = "communitytokens.org"
	e.serve(r).want(t, 200).decode(t, &site)
	if site["max_tokens"] != 4096.0 {
		t.Errorf("/api/site max_tokens %v, want the answer cap", site["max_tokens"])
	}
}

func TestAdminThinkingTokens(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	if line := "\n  thinking-tokens N|off    allow N tokens to a call that thinks, 1 to 32768 (default: by each box's speed and context); off raises no limit\n"; !strings.Contains(AdminUsage, line) {
		t.Errorf("the usage lacks %q:\n%s", line, AdminUsage)
	}
	// A limit no higher than the answer cap leaves a call that asks for the whole cap as it was.
	const belowCap = "the answer cap is 4096 tokens, so only a call that asks for fewer than this limit gets more room\n"
	for arg, want := range map[string]string{
		"1":     "1 token for a call that thinks\n" + belowCap,
		"4096":  "4096 tokens for a call that thinks\n" + belowCap,
		"4097":  "4097 tokens for a call that thinks\n",
		"8192":  "8192 tokens for a call that thinks\n",
		"32768": "32768 tokens for a call that thinks\n",
		"off":   "calls that think keep the answer cap\n",
	} {
		if out := e.mustAdmin("thinking-tokens", arg); out != want {
			t.Errorf("thinking-tokens %s printed %q, want %q", arg, out, want)
		}
		if v, _ := e.st.Setting(t.Context(), "thinking_tokens"); v != arg {
			t.Errorf("thinking-tokens %s stored %q", arg, v)
		}
	}
	e.mustAdmin("max-tokens", "1000")
	if out, want := e.mustAdmin("thinking-tokens", "2048"), "2048 tokens for a call that thinks\n"; out != want {
		t.Errorf("thinking-tokens 2048 under a cap of 1000 printed %q, want %q", out, want)
	}
	for _, bad := range []string{"0", "32769", "-1", "1.5", "lots"} {
		out, err := e.admin("thinking-tokens", bad)
		if err == nil || !strings.Contains(err.Error(), "1 to 32768, or off") || out != "" {
			t.Errorf("thinking-tokens %q: %v, printed %q; want a refusal naming 1 to 32768, or off", bad, err, out)
		}
	}
	for _, bad := range [][]string{{""}, {}, {"10", "20"}} {
		out, err := e.admin(append([]string{"thinking-tokens"}, bad...)...)
		if err == nil || !strings.Contains(err.Error(), "needs one argument") || out != "" {
			t.Errorf("thinking-tokens %q: %v, printed %q; want a refusal", bad, err, out)
		}
	}
	if v, _ := e.st.Setting(t.Context(), "thinking_tokens"); v != "2048" {
		t.Errorf("a refused thinking-tokens changed the setting to %q", v)
	}
}
