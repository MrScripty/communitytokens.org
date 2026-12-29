package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

const seenBox = "seer"

// seenEnv is a gateway with one LM Studio box online that shares models.
func seenEnv(t *testing.T, models ...proto.Model) (*env, *fakeAgent) {
	t.Helper()
	e := newEnv(t, nil)
	e.addBox(seenBox, "tok")
	e.addKey("k1", "ctk_one", "", false)
	return e, e.connectCard(seenBox, "tok", true, seenCard(models...))
}

func seenCard(models ...proto.Model) *proto.Card {
	return &proto.Card{Hostname: "h", Engine: proto.EngineInfo{Name: proto.EngineLMStudio, Version: "0.4.1"}, Models: models}
}

// The engine's answers: words alone, and words after reasoning, streamed and in one body.
const (
	plainStream  = `data: {"choices":[{"delta":{"content":"ok"}}]}` + "\n\n"
	reasonStream = `data: {"choices":[{"delta":{"reasoning_content":"hm"}}]}` + "\n\n" + plainStream
	plainJSON    = `{"choices":[{"message":{"content":"ok"}}]}`
	reasonJSON   = `{"choices":[{"message":{"content":"ok","reasoning_content":"hm"}}]}`
)

// limitSent relays a call for 700 tokens with extra in its body, has the engine give answer, and
// returns the limit the engine got.
func (e *env) limitSent(a *fakeAgent, model, extra, answer string) float64 {
	e.t.Helper()
	ch := e.postAsync(seenBox, "ctk_one", `{"model":"`+model+`","messages":[],"max_tokens":700`+extra+`}`)
	f := a.nextReq()
	kind := "application/json"
	if strings.HasPrefix(answer, "data:") {
		kind = "text/event-stream"
	}
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": kind}},
		proto.Frame{T: "body", ID: f.ID, Body: []byte(answer)}, proto.Frame{T: "end", ID: f.ID})
	if r := recv(e.t, ch); r.status != 200 {
		e.t.Fatalf("call: %d %s", r.status, r.body)
	}
	var got struct {
		MaxTokens float64 `json:"max_tokens"`
	}
	if err := json.Unmarshal(f.Body, &got); err != nil {
		e.t.Fatal(err)
	}
	return got.MaxTokens
}

// TestSeenReasoningGivesRoom: a card says "none" of a model that reasons on every call. The first
// answer that carries reasoning, in any form an engine sends it, gives the calls after it room,
// asked for thinking or not. Another model on the box keeps its limit.
func TestSeenReasoningGivesRoom(t *testing.T) {
	t.Parallel()
	const asked = `,"reasoning_effort":"high"`
	for name, tc := range map[string]struct {
		extra, answer string
		want          float64
	}{
		"streamed reasoning_content":    {"", reasonStream, 16384},
		"streamed reasoning":            {"", `data: {"choices":[{"delta":{"reasoning":"hm"}}]}` + "\n\n", 16384},
		"reasoning_content in one body": {"", reasonJSON, 16384},
		"reasoning in one body":         {"", `{"choices":[{"message":{"content":"","reasoning":"hm"}}]}`, 16384},
		"reasoning tokens in one body":  {"", `{"choices":[{"message":{"content":"ok"}}],"usage":{"completion_tokens":9,"completion_tokens_details":{"reasoning_tokens":7}}}`, 16384},
		"streamed reasoning tokens":     {"", plainStream + `data: {"choices":[],"usage":{"completion_tokens":9,"completion_tokens_details":{"reasoning_tokens":7}}}` + "\n\n", 16384},
		"a caller who asked":            {asked, reasonJSON, 16384},
		"a plain stream":                {"", plainStream, 700},
		"a plain body":                  {"", plainJSON, 700},
		"white space for reasoning":     {"", `{"choices":[{"message":{"content":"ok","reasoning_content":"\n\n"}}],"usage":{"completion_tokens_details":{"reasoning_tokens":0}}}`, 700},
		"white space streamed":          {"", `data: {"choices":[{"delta":{"reasoning_content":"\n"}}]}` + "\n\n" + plainStream, 700},
		"reasoning that is no text":     {"", `{"choices":[{"message":{"content":"ok","reasoning":{"a":1}}}],"usage":{"completion_tokens_details":"none"}}`, 700},
	} {
		t.Run(name, func(t *testing.T) {
			e, a := seenEnv(t, proto.Model{Name: "muse", ThinkSwitch: proto.SwitchNone}, proto.Model{Name: "other", ThinkSwitch: proto.SwitchNone})
			if got := e.limitSent(a, "muse", tc.extra, tc.answer); got != 700 {
				t.Errorf("the first call: max_tokens %v, want the caller's 700", got)
			}
			for _, extra := range []string{asked, ""} {
				if got := e.limitSent(a, "muse", extra, reasonJSON); got != tc.want {
					t.Errorf("a later call with %q: max_tokens %v, want %v", extra, got, tc.want)
				}
				if tc.want == 700 {
					break // that call's answer was the first to reason
				}
			}
			if got := e.limitSent(a, "other", asked, plainJSON); got != 700 {
				t.Errorf("the other model: max_tokens %v, want 700", got)
			}
		})
	}
}

// TestSwitchThatWorksIsNoSight: reasoning a caller asked for, from a model with a switch, says
// nothing of the calls that leave thinking off. Reasoning on a call sent with it off does.
func TestSwitchThatWorksIsNoSight(t *testing.T) {
	t.Parallel()
	e, a := seenEnv(t, proto.Model{Name: "muse", ThinkSwitch: proto.SwitchEffort})
	if got := e.limitSent(a, "muse", `,"reasoning_effort":"high"`, reasonJSON); got != 16384 {
		t.Errorf("asked: max_tokens %v, want 16384", got)
	}
	if got := e.limitSent(a, "muse", "", reasonJSON); got != 700 {
		t.Errorf("after reasoning a caller asked for: max_tokens %v, want 700", got)
	}
	if got := e.limitSent(a, "muse", "", reasonJSON); got != 16384 {
		t.Errorf("after reasoning with the switch off: max_tokens %v, want 16384", got)
	}
}

// TestSightEndsWithTheCard: a new card with the same model and engine keeps what the gateway saw,
// and so does one with another context, which LM Studio changes at each load. One that says anything
// else of them starts it afresh.
func TestSightEndsWithTheCard(t *testing.T) {
	t.Parallel()
	muse := proto.Model{Name: "muse", ThinkSwitch: proto.SwitchNone}
	loaded, unsaid := muse, muse
	loaded.ContextLength, loaded.ContextLabel = 131072, "served"
	unsaid.ThinkSwitch = ""
	newer := seenCard(muse)
	newer.Engine.Version = "0.4.2"
	for name, tc := range map[string]struct {
		card *proto.Card
		want float64
	}{
		"the same card":     {seenCard(muse), 16384},
		"one more model":    {seenCard(proto.Model{Name: "other"}, muse), 16384},
		"another switch":    {seenCard(unsaid), 700},
		"another context":   {seenCard(loaded), 16384},
		"an updated engine": {newer, 700},
	} {
		t.Run(name, func(t *testing.T) {
			e, a := seenEnv(t, muse)
			e.limitSent(a, "muse", "", reasonJSON)
			if got := e.limitSent(a, "muse", "", reasonJSON); got != 16384 {
				t.Fatalf("before the new card: max_tokens %v, want 16384", got)
			}
			_ = a.ws.CloseNow()
			waitFor(t, "box offline", func() bool { return !e.hub.Online(seenBox) })
			b := e.connectCard(seenBox, "tok", true, tc.card)
			if got := e.limitSent(b, "muse", "", plainJSON); got != tc.want {
				t.Errorf("max_tokens %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSightFades: after three plain answers in a row to calls that did not ask, such calls keep
// their own limit again. A caller who asks still gets room, and plain answers to those who asked
// count for nothing. New reasoning brings the room back.
func TestSightFades(t *testing.T) {
	t.Parallel()
	const asked = `,"think":true`
	e, a := seenEnv(t, proto.Model{Name: "muse", ThinkSwitch: proto.SwitchNone})
	for i, step := range []struct {
		extra, answer string
		want          float64
	}{
		{asked, reasonJSON, 700},
		{"", plainJSON, 16384}, {"", plainStream, 16384}, {"", reasonJSON, 16384},
		{asked, plainJSON, 16384}, {asked, plainJSON, 16384}, {asked, plainJSON, 16384},
		{"", plainJSON, 16384}, {"", `{"choices":[]}`, 16384}, {"", plainStream, 16384}, {"", plainJSON, 16384},
		{"", plainJSON, 700}, {asked, reasonJSON, 16384}, {"", reasonJSON, 700}, {"", plainJSON, 16384},
	} {
		if got := e.limitSent(a, "muse", step.extra, step.answer); got != step.want {
			t.Fatalf("call %d with %q: max_tokens %v, want %v", i+1, step.extra, got, step.want)
		}
	}
}

// TestPoolSharesTheSight: what a call to the box's own host showed counts for the pool's calls, and
// the other way round.
func TestPoolSharesTheSight(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	e.addBox(seenBox, "tok")
	e.addKey("k1", "ctk_one", "", false)
	card := seenCard(proto.Model{Name: "muse", ThinkSwitch: proto.SwitchNone}, proto.Model{Name: "nova", ThinkSwitch: proto.SwitchNone})
	card.Capabilities = []string{proto.CapChat}
	a := e.connectCard(seenBox, "tok", true, card)
	limits := make(chan string, 1)
	pool := func(model string) string {
		t.Helper()
		go func() {
			f := <-a.reqs
			var got struct {
				MaxTokens json.Number `json:"max_tokens"`
			}
			_ = json.Unmarshal(f.Body, &got)
			a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
				proto.Frame{T: "body", ID: f.ID, Body: []byte(reasonJSON)}, proto.Frame{T: "end", ID: f.ID})
			limits <- got.MaxTokens.String()
		}()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, pathChatCompletions, strings.NewReader(`{"model":"`+model+`","messages":[],"max_tokens":700}`))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer ctk_one")
		e.serve(r).want(t, 200)
		return <-limits
	}
	e.limitSent(a, "muse", "", reasonJSON)
	if got := pool("muse"); got != "16384" {
		t.Errorf("the pool, after the box's own host: max_tokens %s, want 16384", got)
	}
	if got := pool("nova"); got != "700" {
		t.Errorf("the pool's first call: max_tokens %s, want 700", got)
	}
	if got := e.limitSent(a, "nova", "", reasonJSON); got != 16384 {
		t.Errorf("the box's own host, after the pool: max_tokens %v, want 16384", got)
	}
}

// TestSightsAreBounded: an agent can name any number of models, and the gateway keeps maxSights.
func TestSightsAreBounded(t *testing.T) {
	t.Parallel()
	var s sights
	key := func(i int) boxModel { return boxModel{seenBox, strconv.Itoa(i)} }
	for i := range maxSights + 50 {
		s.note(key(i), &meter{sse: true, reasoned: true})
	}
	if len(s.seen) != maxSights {
		t.Errorf("%d sights kept, want %d", len(s.seen), maxSights)
	}
	if !s.look(key(maxSights+49), cardStamp{}).reasons {
		t.Error("the latest sight is gone")
	}
}
