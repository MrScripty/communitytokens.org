package gateway

import (
	"bufio"
	"database/sql" //nolint:depguard // the timing columns are read through a connection of their own, as the admin command's process does
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/proto"
)

// These tests read the per-hop timing columns with SQL of their own and send the agent's end
// frame as raw JSON, so they build against a tree without the timings and fail there on the
// missing columns.

// hopCols are the usage row's timing columns in the order rowTimings prints them.
var hopCols = []string{"ttft_ms", "duration_ms", "queue_ms", "sent_ms", "first_byte_ms", "first_reasoning_ms",
	"first_content_ms", "last_byte_ms", "streamed", "agent_engine_sent_ms", "agent_engine_first_byte_ms"}

// rowTimings reads the timing columns of the one usage row keyID's call wrote, through a
// connection of its own, as "column=value" pairs with "-" for an empty column.
func rowTimings(t *testing.T, e *gwEnv, keyID string) string {
	t.Helper()
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	vals := make([]sql.NullInt64, len(hopCols))
	ptrs := make([]any, len(hopCols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := db.QueryRowContext(t.Context(), `SELECT `+strings.Join(hopCols, ",")+` FROM usage WHERE key_id=?`, keyID).Scan(ptrs...); err != nil {
		t.Fatalf("reading the timings of %s's row: %v", keyID, err)
	}
	parts := make([]string, len(hopCols))
	for i, v := range vals {
		s := "-"
		if v.Valid {
			s = fmt.Sprint(v.Int64)
		}
		parts[i] = hopCols[i] + "=" + s
	}
	return strings.Join(parts, " ")
}

// waitRows waits until the usage table holds n rows.
func waitRows(t *testing.T, e *gwEnv, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d ledger rows", n), func() bool { return e.rows("usage") == n })
}

// waitSent waits until the hub has stamped sentAt after writing the req frame, so advancing the
// fake clock right after a.nextReq() cannot race ahead of the stamp on a loaded runner.
func waitSent(t *testing.T, e *gwEnv, box string, id uint64) {
	t.Helper()
	waitFor(t, "req frame sentAt recorded", func() bool {
		e.hub.mu.Lock()
		var ac *agentConn
		if b := e.hub.boxes[box]; b != nil {
			ac = b.conn
		}
		e.hub.mu.Unlock()
		if ac == nil {
			return false
		}
		ac.mu.Lock()
		s := ac.streams[id]
		ac.mu.Unlock()
		if s == nil {
			return false
		}
		s.mu.Lock()
		ok := !s.sentAt.IsZero()
		s.mu.Unlock()
		return ok
	})
}

// hopEnv is a gateway on a fake clock with box sev online, sharing m1 with the given slots (0
// takes the gateway's default), and the keys k1 (ctk_one) and k2 (ctk_two). Each tune runs with
// the clock before the servers start, as newGatewayEnv's tune does.
func hopEnv(t *testing.T, slots int, tune ...func(*Gateway, *fakeClock)) (*gwEnv, *fakeClock, *fakeAgent) {
	t.Helper()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, func(g *Gateway) {
		for _, f := range tune {
			f(g, fc)
		}
	})
	e.addBox("sev", "tok")
	e.addKey("k1", "ctk_one", "", false)
	e.addKey("k2", "ctk_two", "", false)
	card := unifiedCard("sev-host", []string{"m1"}, []string{"chat"})
	card.Slots = slots
	a := e.connectCard("sev", "tok", true, &card)
	return e, fc, a
}

// hopStart sends one chat call for m1 and hands back the answer's body once its head has come.
// route "box" calls sev's own host; "pool" calls gateway.communitytokens.org.
func hopStart(t *testing.T, e *gwEnv, route, secret string, stream bool) <-chan io.ReadCloser {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.srv.URL+"/v1/chat/completions",
		strings.NewReader(chatBody("m1", "q", stream)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	if route == "pool" {
		req.Host = "gateway.communitytokens.org"
	} else {
		req.Header.Set("X-CT-Box", "sev")
	}
	ch := make(chan io.ReadCloser, 1)
	go func() {
		//nolint:bodyclose // the body goes through ch, and hopBody closes it when the test ends
		if resp, err := http.DefaultClient.Do(req); err == nil {
			ch <- resp.Body
		}
	}()
	return ch
}

// hopBody waits for the body hopStart hands back and closes it when the test ends.
func hopBody(t *testing.T, ch <-chan io.ReadCloser) io.Reader {
	t.Helper()
	select {
	case body := <-ch:
		t.Cleanup(func() { _ = body.Close() })
		return body
	case <-time.After(5 * time.Second):
		t.Fatal("no response")
	}
	return nil
}

// sseData is one server-sent event with a chunk whose first choice has delta.
func sseData(delta string) []byte {
	return []byte(`data: {"choices":[{"index":0,"delta":` + delta + `}]}` + "\n\n")
}

// TestLedgerFirstAnswerAfterReasoning: a streamed call that sends reasoning, then a tool-call
// delta, then the first answer word records the first reasoning and the first content apart, on
// sev's own host and on the pool. ttft_ms keeps its meaning: the first delta of any kind.
func TestLedgerFirstAnswerAfterReasoning(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"box", "pool"} {
		t.Run(route, func(t *testing.T) {
			e, fc, a := hopEnv(t, 0)
			ch := hopStart(t, e, route, "ctk_one", true)
			f := a.nextReq()
			waitSent(t, e, "sev", f.ID)
			fc.Advance(50 * time.Millisecond)
			a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "text/event-stream"}},
				proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"role":"assistant","content":""}`)})
			br := bufio.NewReader(hopBody(t, ch))
			readTo := func(want string) {
				t.Helper()
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						t.Fatalf("waiting for %q: %v", want, err)
					}
					if strings.Contains(line, want) {
						return
					}
				}
			}
			readTo(`"role"`)
			fc.Advance(200 * time.Millisecond) // 250 ms
			a.send(proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"reasoning":"Let me see."}`)})
			readTo("Let me see.")
			fc.Advance(750 * time.Millisecond) // 1,000 ms
			a.send(proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"lookup","arguments":""}}]}`)})
			readTo("lookup")
			fc.Advance(1250 * time.Millisecond) // 2,250 ms
			a.send(proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"content":"Hi"}`)})
			readTo(`"Hi"`)
			fc.Advance(500 * time.Millisecond) // 2,750 ms
			a.send(proto.Frame{T: "body", ID: f.ID, Body: []byte(`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4}}` + "\n\n")},
				proto.Frame{T: "body", ID: f.ID, Body: []byte("data: [DONE]\n\n")}, proto.Frame{T: "end", ID: f.ID})
			if _, err := io.ReadAll(br); err != nil {
				t.Fatal(err)
			}
			waitRows(t, e, 1)
			want := "ttft_ms=250 duration_ms=2750 queue_ms=0 sent_ms=0 first_byte_ms=50 first_reasoning_ms=250 " +
				"first_content_ms=2250 last_byte_ms=2750 streamed=1 agent_engine_sent_ms=- agent_engine_first_byte_ms=-"
			if got := rowTimings(t, e, "k1"); got != want {
				t.Fatalf("row timings\n got %s\nwant %s", got, want)
			}
		})
	}
}

// TestLedgerFirstByteWhenNotStreamed: a call answered in one JSON body records its first byte,
// which stands in for the first reasoning and the first content, and says it was not streamed.
// ttft_ms stays empty, as before.
func TestLedgerFirstByteWhenNotStreamed(t *testing.T) {
	t.Parallel()
	e, fc, a := hopEnv(t, 0)
	ch := hopStart(t, e, "box", "ctk_one", false)
	f := a.nextReq()
	waitSent(t, e, "sev", f.ID)
	fc.Advance(2 * time.Second)
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
		proto.Frame{T: "body", ID: f.ID, Body: []byte(`{"choices":[{"message":{"role":"assistant","content":"Hi"}}],"usage":{"prompt_tokens":9,"completion_tokens":3}}`)},
		proto.Frame{T: "end", ID: f.ID})
	if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 1)
	want := "ttft_ms=- duration_ms=2000 queue_ms=0 sent_ms=0 first_byte_ms=2000 first_reasoning_ms=2000 " +
		"first_content_ms=2000 last_byte_ms=2000 streamed=0 agent_engine_sent_ms=- agent_engine_first_byte_ms=-"
	if got := rowTimings(t, e, "k1"); got != want {
		t.Fatalf("row timings\n got %s\nwant %s", got, want)
	}
}

// TestLedgerQueueWait: on a box with one slot, a call that waits 3 s behind another records the
// wait as its queue mark, and its frame goes out when the slot comes.
func TestLedgerQueueWait(t *testing.T) {
	t.Parallel()
	e, fc, a := hopEnv(t, 1)
	chA := hopStart(t, e, "box", "ctk_one", true)
	fa := a.nextReq()
	waitSent(t, e, "sev", fa.ID)
	chB := hopStart(t, e, "box", "ctk_two", true)
	waitFor(t, "the second call to queue", func() bool { return e.hub.Queue("sev") == 1 })
	fc.Advance(3 * time.Second)
	a.answer(fa.ID, "a")
	if _, err := io.ReadAll(hopBody(t, chA)); err != nil {
		t.Fatal(err)
	}
	fb := a.nextReq() // the slot and the frame came at 3,000 ms
	waitSent(t, e, "sev", fb.ID)
	fc.Advance(500 * time.Millisecond)
	a.answer(fb.ID, "b")
	if _, err := io.ReadAll(hopBody(t, chB)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 2)
	for key, want := range map[string]string{
		"k1": "ttft_ms=3000 duration_ms=3000 queue_ms=0 sent_ms=0 first_byte_ms=3000 first_reasoning_ms=- " +
			"first_content_ms=3000 last_byte_ms=3000 streamed=1 agent_engine_sent_ms=- agent_engine_first_byte_ms=-",
		"k2": "ttft_ms=3500 duration_ms=3500 queue_ms=3000 sent_ms=3000 first_byte_ms=3500 first_reasoning_ms=- " +
			"first_content_ms=3500 last_byte_ms=3500 streamed=1 agent_engine_sent_ms=- agent_engine_first_byte_ms=-",
	} {
		if got := rowTimings(t, e, key); got != want {
			t.Errorf("%s's row timings\n got %s\nwant %s", key, got, want)
		}
	}
}

// TestLedgerFrameSentAfterSlot: the frame-sent mark is taken once the req frame has gone to the
// agent, apart from the slot mark. The hub starts the call's Total timer between the two, and the
// clock moves on 40 ms there, so the row holds the slot at 0 and the frame at 40.
func TestLedgerFrameSentAfterSlot(t *testing.T) {
	t.Parallel()
	var moved atomic.Bool
	e, fc, a := hopEnv(t, 0, func(g *Gateway, fc *fakeClock) {
		total, after := g.hub.Total, g.hub.AfterFunc
		g.hub.AfterFunc = func(d time.Duration, f func()) func() bool {
			if d == total && moved.CompareAndSwap(false, true) {
				fc.Advance(40 * time.Millisecond)
			}
			return after(d, f)
		}
	})
	ch := hopStart(t, e, "box", "ctk_one", true)
	f := a.nextReq()
	if !moved.Load() {
		t.Fatal("the hub set no Total timer before the req frame")
	}
	waitSent(t, e, "sev", f.ID)
	fc.Advance(460 * time.Millisecond) // 500 ms
	a.answer(f.ID, "a")
	if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 1)
	want := "ttft_ms=500 duration_ms=500 queue_ms=0 sent_ms=40 first_byte_ms=500 first_reasoning_ms=- " +
		"first_content_ms=500 last_byte_ms=500 streamed=1 agent_engine_sent_ms=- agent_engine_first_byte_ms=-"
	if got := rowTimings(t, e, "k1"); got != want {
		t.Fatalf("row timings\n got %s\nwant %s", got, want)
	}
}

// TestLedgerErrorBodyHasNoFirstContent: an error the engine answers in one body records its first
// byte, and it holds no answer word, so the first reasoning and the first content stay empty.
func TestLedgerErrorBodyHasNoFirstContent(t *testing.T) {
	t.Parallel()
	e, fc, a := hopEnv(t, 0)
	ch := hopStart(t, e, "box", "ctk_one", false)
	f := a.nextReq()
	waitSent(t, e, "sev", f.ID)
	fc.Advance(700 * time.Millisecond)
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 502, Header: map[string]string{"Content-Type": "application/json"}},
		proto.Frame{T: "body", ID: f.ID, Body: []byte(`{"error":{"message":"model failed to load"}}`)},
		proto.Frame{T: "end", ID: f.ID})
	if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 1)
	if got := e.rows("usage WHERE status=502"); got != 1 {
		t.Fatalf("%d rows with status 502, want the call's", got)
	}
	want := "ttft_ms=- duration_ms=700 queue_ms=0 sent_ms=0 first_byte_ms=700 first_reasoning_ms=- " +
		"first_content_ms=- last_byte_ms=700 streamed=0 agent_engine_sent_ms=- agent_engine_first_byte_ms=-"
	if got := rowTimings(t, e, "k1"); got != want {
		t.Fatalf("row timings\n got %s\nwant %s", got, want)
	}
}

// sendRaw writes one websocket message as the agent, for a frame field this tree's proto.Frame
// may lack.
func sendRaw(t *testing.T, a *fakeAgent, msg string) {
	t.Helper()
	if err := a.ws.Write(t.Context(), websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

// TestLedgerAgentTiming: the agent's own marks come on its end frame and are stored as it
// measured them; an older agent sends none and the columns stay empty (NULL). A mark below
// 0 or longer than the whole call is no agent's measure, and the row leaves it empty.
func TestLedgerAgentTiming(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, timing, want string
	}{
		{"this agent", `,"timing":{"engine_sent_ms":2,"engine_first_byte_ms":1500}`, "agent_engine_sent_ms=2 agent_engine_first_byte_ms=1500"},
		{"under a millisecond", `,"timing":{"engine_sent_ms":0,"engine_first_byte_ms":0}`, "agent_engine_sent_ms=0 agent_engine_first_byte_ms=0"},
		{"an older agent", ``, "agent_engine_sent_ms=- agent_engine_first_byte_ms=-"},
		{"out of range", `,"timing":{"engine_sent_ms":-1,"engine_first_byte_ms":2001}`, "agent_engine_sent_ms=- agent_engine_first_byte_ms=-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, fc, a := hopEnv(t, 0)
			ch := hopStart(t, e, "box", "ctk_one", false)
			f := a.nextReq()
			waitSent(t, e, "sev", f.ID)
			fc.Advance(2 * time.Second)
			a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
				proto.Frame{T: "body", ID: f.ID, Body: []byte(`{"choices":[{"message":{"role":"assistant","content":"Hi"}}]}`)})
			sendRaw(t, a, fmt.Sprintf(`{"t":"end","id":%d%s}`, f.ID, tc.timing))
			if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
				t.Fatal(err)
			}
			waitRows(t, e, 1)
			want := "ttft_ms=- duration_ms=2000 queue_ms=0 sent_ms=0 first_byte_ms=2000 first_reasoning_ms=2000 " +
				"first_content_ms=2000 last_byte_ms=2000 streamed=0 " + tc.want
			if got := rowTimings(t, e, "k1"); got != want {
				t.Fatalf("row timings\n got %s\nwant %s", got, want)
			}
		})
	}
}

// nestedKeys is every object key in a decoded JSON value, nested ones included.
func nestedKeys(v any, into map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			into[k] = true
			nestedKeys(x, into)
		}
	case []any:
		for _, x := range v {
			nestedKeys(x, into)
		}
	}
}

// TestLedgerTimingsStayOffPublicRoutes: a row that holds every timing mark shows on /api/ledger
// and /api/activity with today's fields alone, and /api/boxes carries none of the marks.
func TestLedgerTimingsStayOffPublicRoutes(t *testing.T) {
	t.Parallel()
	e, fc, a := hopEnv(t, 0)
	ch := hopStart(t, e, "box", "ctk_one", true)
	f := a.nextReq()
	waitSent(t, e, "sev", f.ID)
	fc.Advance(100 * time.Millisecond)
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "text/event-stream"}},
		proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"reasoning":"Hmm."}`)},
		proto.Frame{T: "body", ID: f.ID, Body: sseData(`{"content":"Hi"}`)},
		proto.Frame{T: "body", ID: f.ID, Body: []byte(`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4}}` + "\n\n")},
		proto.Frame{T: "body", ID: f.ID, Body: []byte("data: [DONE]\n\n")})
	sendRaw(t, a, fmt.Sprintf(`{"t":"end","id":%d,"timing":{"engine_sent_ms":1,"engine_first_byte_ms":60}}`, f.ID))
	if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 1)
	want := "ttft_ms=100 duration_ms=100 queue_ms=0 sent_ms=0 first_byte_ms=100 first_reasoning_ms=100 " +
		"first_content_ms=100 last_byte_ms=100 streamed=1 agent_engine_sent_ms=1 agent_engine_first_byte_ms=60"
	if got := rowTimings(t, e, "k1"); got != want {
		t.Fatalf("row timings\n got %s\nwant %s", got, want)
	}

	hidden := append(slices.Clone(hopCols[2:]), "timing", "engine_sent_ms", "engine_first_byte_ms")
	for _, path := range []string{"/api/ledger?include_test=1", "/api/activity", "/api/boxes"} {
		var v any
		e.do("GET", path, nil).want(t, 200).decode(t, &v)
		keys := map[string]bool{}
		nestedKeys(v, keys)
		for _, k := range hidden {
			if keys[k] {
				t.Errorf("%s carries %q", path, k)
			}
		}
	}
	var ledger struct{ Rows []map[string]any }
	e.do("GET", "/api/ledger?include_test=1", nil).want(t, 200).decode(t, &ledger)
	if len(ledger.Rows) != 1 || !slices.Equal(fieldsOf(ledger.Rows[0]), []string{"box", "completion_tokens", "duration_ms", "id",
		"key", "model", "prompt_tokens", "status", "test", "ts", "ttft_ms_including_queue"}) {
		t.Errorf("ledger rows %v", ledger.Rows)
	}
	var activity struct{ Events []map[string]any }
	e.do("GET", "/api/activity", nil).want(t, 200).decode(t, &activity)
	calls := 0
	for _, ev := range activity.Events {
		if ev["kind"] != "call" {
			continue
		}
		calls++
		if got := fieldsOf(ev); !slices.Equal(got, []string{"box", "completion_tokens", "id", "kind", "location", "model",
			"prompt_tokens", "status", "tokens_per_second", "ts"}) {
			t.Errorf("activity call event fields %v", got)
		}
	}
	if calls != 1 {
		t.Errorf("activity events %v, want one call", activity.Events)
	}
}

// TestAdminTimings: admin timings prints, per box and model, each mark's p50 and p90 by nearest
// rank over the 2xx calls of the last HOURS hours (24 by default), test rows left out, and the
// share of calls whose first content came within 3 s.
func TestAdminTimings(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	now := fc.Now()
	insert := func(box, model string, ago time.Duration, status int, test bool, marks ...any) {
		t.Helper()
		if marks == nil {
			marks = make([]any, 9)
		}
		args := append([]any{newID(), now.Add(-ago).Unix(), box, model, status, test}, marks...)
		e.exec(`INSERT INTO usage(id,ts,box,key_id,model,status,test,duration_ms,queue_ms,sent_ms,first_byte_ms,
first_reasoning_ms,first_content_ms,last_byte_ms,streamed,agent_engine_sent_ms,agent_engine_first_byte_ms)
VALUES(?,?,?,'k1',?,?,?,1,?,?,?,?,?,?,?,?,?)`, args...)
	}
	// Ten calls on sev's qwen3.5:4b in the last hour. Call i: queue i, frame sent i+1, first byte
	// 100i, reasoning 50i on even calls, content 400i except the tenth, a tool call, last byte
	// 1000i, streamed but the last two, and the agent's marks on the first five.
	opt := func(ok bool, v int) any {
		if ok {
			return v
		}
		return nil
	}
	for i := 1; i <= 10; i++ {
		streamed := 0
		if i <= 8 {
			streamed = 1
		}
		insert("sev", "qwen3.5:4b", time.Hour, 200, false, i, i+1, 100*i, opt(i%2 == 0, 50*i), opt(i < 10, 400*i), 1000*i,
			streamed, opt(i <= 5, i-1), opt(i <= 5, 90*i))
	}
	insert("sev", "qwen3.5:4b", time.Hour, 502, false, 0, 0, 100, nil, 100, 100, 0, nil, nil)               // an error
	insert("sev", "qwen3.5:4b", 30*time.Hour, 200, false, 0, 0, 50, nil, 50, 50, 1, nil, nil)               // before the window
	insert("test-box", "qwen3.5:4b", time.Hour, 200, true, 0, 0, 50, nil, 50, 50, 1, nil, nil)              // a test row
	insert("sev", "qwen4-64k:latest", 2*time.Hour, 200, false, 0, 1, 13800, 13800, nil, 14300, 1, 2, 13700) // reasoning, then a tool call
	insert("apr", "gemma3:4b", 3*time.Hour, 200, false)                                                     // a row from before the marks

	out := e.mustAdmin("timings")
	for _, line := range []string{
		`apr gemma3:4b: 1 call, 0 streamed; first content within 3 s: -`,
		`  first content\s+0\s+-\s+-`,
		`sev qwen3\.5:4b: 10 calls, 8 streamed; first content within 3 s: 7 of 9 \(78%\)`,
		`  queue \(slot granted\)\s+10\s+5\s+9`,
		`  frame sent\s+10\s+6\s+10`,
		`  first byte\s+10\s+500\s+900`,
		`  first reasoning\s+5\s+300\s+500`,
		`  first content\s+9\s+2000\s+3600`,
		`  last byte\s+10\s+5000\s+9000`,
		`  agent: engine request\s+5\s+2\s+4`,
		`  agent: engine first byte\s+5\s+270\s+450`,
		`sev qwen4-64k:latest: 1 call, 1 streamed; first content within 3 s: -`,
		`  first reasoning\s+1\s+13800\s+13800`,
	} {
		if !regexp.MustCompile(`(?m)^` + line + `$`).MatchString(out) {
			t.Errorf("timings lacks a line matching %q:\n%s", line, out)
		}
	}
	if strings.Contains(out, "test-box") {
		t.Errorf("timings shows a test row:\n%s", out)
	}
	if apr, sev := strings.Index(out, "apr gemma3"), strings.Index(out, "sev qwen3.5"); apr < 0 || sev < apr {
		t.Errorf("timings is not in box order:\n%s", out)
	}
	if out := e.mustAdmin("timings", "48"); !regexp.MustCompile(`(?m)^sev qwen3\.5:4b: 11 calls, 9 streamed; first content within 3 s: 8 of 10 \(80%\)$`).MatchString(out) {
		t.Errorf("timings 48 counts the older call:\n%s", out)
	}
	for _, args := range [][]string{{"timings", "0"}, {"timings", "x"}, {"timings", "8761"}, {"timings", "1", "2"}} {
		if _, err := e.admin(args...); err == nil || !strings.Contains(err.Error(), "timings takes") {
			t.Errorf("admin %v: %v, want a usage error", args, err)
		}
	}
	if !strings.Contains(AdminUsage, "\n  timings [HOURS] ") {
		t.Errorf("the usage lacks timings:\n%s", AdminUsage)
	}
}

// TestAdminTimingsHoldNoText: the timings command reads counts alone; its output names boxes and
// models and holds no key.
func TestAdminTimingsHoldNoText(t *testing.T) {
	t.Parallel()
	e, _, a := hopEnv(t, 0)
	ch := hopStart(t, e, "box", "ctk_one", false)
	f := a.nextReq()
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
		proto.Frame{T: "body", ID: f.ID, Body: []byte(`{"choices":[{"message":{"role":"assistant","content":"secret answer"}}]}`)},
		proto.Frame{T: "end", ID: f.ID})
	if _, err := io.ReadAll(hopBody(t, ch)); err != nil {
		t.Fatal(err)
	}
	waitRows(t, e, 1)
	out := e.mustAdmin("timings")
	if !strings.Contains(out, "sev m1: 1 call, 0 streamed") {
		t.Fatalf("timings:\n%s", out)
	}
	for _, s := range []string{"secret answer", `"q"`, "k1", "ctk_one"} {
		if strings.Contains(out, s) {
			t.Errorf("timings shows %q:\n%s", s, out)
		}
	}
	var dump strings.Builder
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), `SELECT * FROM usage`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(vals)
		dump.Write(b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump.String(), "secret answer") {
		t.Errorf("the usage table holds answer text: %s", dump.String())
	}
}
