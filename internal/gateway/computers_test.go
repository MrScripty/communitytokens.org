package gateway

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// The computer ids of the tests, as ct-agent sends them: 64 lowercase hex digits.
var (
	computerA = strings.Repeat("a1", 32)
	computerB = strings.Repeat("b2", 32)
)

// onComputer enrolls box and connects its agent, whose hello names the computer id.
func (e *gwEnv) onComputer(box string, card proto.Card, id string) (enrolled, *fakeAgent) {
	e.t.Helper()
	en := e.enroll(box, card, "")
	return en, e.connectHello(box, en.token, true, proto.Frame{T: "hello", Card: &card, ComputerID: id})
}

// disconnect ends a's connection and waits until box shows offline.
func (e *gwEnv) disconnect(box string, a *fakeAgent) {
	e.t.Helper()
	_ = a.ws.CloseNow()
	waitFor(e.t, box+" offline", func() bool { return !e.hub.Online(box) })
}

// computerOf is the computer id that box's row holds.
func (e *gwEnv) computerOf(box string) string {
	e.t.Helper()
	b, err := e.st.GetBox(e.t.Context(), box)
	if err != nil {
		e.t.Fatal(err)
	}
	return b.ComputerID
}

// hardwareTotals are the hardware figures of /api/stats, each shared and then total.
type hardwareTotals struct{ memory, gpus, vram, cores [2]int }

// totals reads /api/stats past its cache, and returns its hardware figures with its box counts.
func (e *gwEnv) totals() (hw hardwareTotals, boxes [2]int) {
	e.t.Helper()
	e.clock.Advance(statsTTL)
	var s statsJSON
	e.do("GET", "/api/stats", nil).want(e.t, 200).decode(e.t, &s)
	return hardwareTotals{memory: [2]int{s.MemoryGBShared, s.MemoryGBTotal}, gpus: [2]int{s.GPUsShared, s.GPUsTotal},
		vram: [2]int{s.GPUVRAMGBShared, s.GPUVRAMGBTotal}, cores: [2]int{s.GPUCoresShared, s.GPUCoresTotal}}, [2]int{s.BoxesOnline, s.BoxesTotal}
}

// nvidiaCard is the card of a computer with a discrete GPU of 24 GB.
func nvidiaCard(host string, memGB int, models ...string) proto.Card {
	c := cardWith(host, memGB, 0, models...)
	c.Hardware.Chip, c.Hardware.GPU, c.Hardware.OS = "AMD Ryzen 9 7950X", "NVIDIA GeForce RTX 4090 (24 GB)", "Ubuntu 24.04.5 LTS"
	return c
}

// TestStatsCountEachComputerOnce: boxes whose agents name one computer add its hardware to the
// totals once, for the boxes online and for every enrolled box, while the boxes and their models
// count as before (#269). Two computers of one model count twice, and a box whose agent names no
// computer counts by itself, also beside one with the same hardware.
func TestStatsCountEachComputerOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		card proto.Card
		one  hardwareTotals // what one such computer adds
	}{
		"apple": {cardWith("studio", 48, 40, "m1"), hardwareTotals{memory: [2]int{48, 48}, gpus: [2]int{1, 1}, cores: [2]int{40, 40}}},
		"vram":  {nvidiaCard("tower", 64, "m1"), hardwareTotals{memory: [2]int{64, 64}, gpus: [2]int{1, 1}, vram: [2]int{24, 24}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGatewayEnv(t, clockAt(demoNow), quietHub)
			times := func(shared, total int) hardwareTotals {
				by := func(v [2]int) [2]int { return [2]int{shared * v[0], total * v[1]} }
				return hardwareTotals{by(c.one.memory), by(c.one.gpus), by(c.one.vram), by(c.one.cores)}
			}
			check := func(what string, want hardwareTotals, boxes [2]int) {
				t.Helper()
				if got, n := e.totals(); got != want || n != boxes {
					t.Fatalf("%s: %+v with boxes %v, want %+v with %v", what, got, n, want, boxes)
				}
			}
			_, chat := e.onComputer("chat", c.card, computerA)
			check("one box", times(1, 1), [2]int{1, 1})
			_, speech := e.onComputer("speech", c.card, computerA)
			check("a second box on the computer", times(1, 1), [2]int{2, 2})
			e.onComputer("twin", c.card, computerB)
			check("another computer of the same model", times(2, 2), [2]int{3, 3})
			_, older := e.onComputer("older", c.card, "")
			check("a box that names no computer", times(3, 3), [2]int{4, 4})
			e.onComputer("older-too", c.card, "")
			check("a second box that names none", times(4, 4), [2]int{5, 5})

			e.disconnect("speech", speech)
			check("one of the computer's two boxes offline", times(4, 4), [2]int{4, 5})
			e.disconnect("chat", chat)
			check("both of its boxes offline", times(3, 4), [2]int{3, 5})
			e.disconnect("older", older)
			check("a box that names no computer offline", times(2, 4), [2]int{2, 5})
			e.mustAdmin("disable-box", "speech")
			check("one of its boxes disabled", times(2, 4), [2]int{2, 4})
			e.mustAdmin("disable-box", "chat")
			check("both of its boxes disabled", times(2, 3), [2]int{2, 3})
		})
	}
}

// TestStatsTakeTheLargestFigureOfAComputer: when the boxes of one computer report different
// hardware, each total takes the largest value of each figure, whichever box connected last. The
// shared totals look at the boxes online alone.
func TestStatsTakeTheLargestFigureOfAComputer(t *testing.T) {
	t.Parallel()
	small, large := nvidiaCard("tower", 64, "m1"), nvidiaCard("tower", 32, "m2")
	small.Hardware.GPU, small.Hardware.GPUCores = "", 10 // more memory, and no GPU but 10 cores: one GPU
	large.Hardware.GPU = "2× NVIDIA GeForce RTX 4090 (24 GB)"
	for name, order := range map[string][]string{"small first": {"small", "large"}, "large first": {"large", "small"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGatewayEnv(t, clockAt(demoNow), quietHub)
			agents := map[string]*fakeAgent{}
			for _, box := range order {
				_, agents[box] = e.onComputer(box, map[string]proto.Card{"small": small, "large": large}[box], computerA)
			}
			want := hardwareTotals{memory: [2]int{64, 64}, gpus: [2]int{2, 2}, vram: [2]int{48, 48}, cores: [2]int{10, 10}}
			if got, _ := e.totals(); got != want {
				t.Fatalf("both online: %+v, want %+v", got, want)
			}
			e.disconnect("large", agents["large"])
			want = hardwareTotals{memory: [2]int{64, 64}, gpus: [2]int{1, 2}, vram: [2]int{0, 48}, cores: [2]int{10, 10}}
			if got, _ := e.totals(); got != want {
				t.Fatalf("the larger one offline: %+v, want %+v", got, want)
			}
		})
	}
}

// TestABoxThatNamesAnothersComputer: a dishonest box that sends another computer's id changes what
// its own card adds and no more. The totals stay between what they are without it and what they
// would be if it named no computer, whatever its card says.
func TestABoxThatNamesAnothersComputer(t *testing.T) {
	t.Parallel()
	for name, card := range map[string]proto.Card{
		"nothing": cardWith("liar", 0, 0, "m2"),
		"less":    cardWith("liar", 8, 4, "m2"),
		"more":    cardWith("liar", 512, 80, "m2"),
		"absurd":  cardWith("liar", 1<<40, -5, "m2"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGatewayEnv(t, clockAt(demoNow), quietHub)
			e.onComputer("honest", cardWith("studio", 48, 40, "m1"), computerA)
			without, _ := e.totals()
			en, a := e.onComputer("liar", card, "")
			alone, _ := e.totals()
			e.disconnect("liar", a)
			e.connectHello("liar", en.token, true, proto.Frame{T: "hello", Card: &card, ComputerID: computerA})
			with, _ := e.totals()
			for what, v := range map[string][3][2]int{
				"memory": {without.memory, with.memory, alone.memory}, "GPUs": {without.gpus, with.gpus, alone.gpus},
				"VRAM": {without.vram, with.vram, alone.vram}, "cores": {without.cores, with.cores, alone.cores},
			} {
				for i, which := range []string{"shared", "total"} {
					if v[1][i] < v[0][i] || v[1][i] > v[2][i] {
						t.Errorf("%s %s is %d, want %d to %d", what, which, v[1][i], v[0][i], v[2][i])
					}
				}
			}
		})
	}
}

// TestComputerIDFollowsTheBox: the id a box holds is the one its latest agent sent when it
// connected. An older agent, which sends none, clears it; so does Confirm, since a box enrolled
// again may stand on another computer. A value in any other form than ct-agent's counts as none, so
// a raw machine id sent by mistake is never stored, and a later hello on the connection changes nothing.
func TestComputerIDFollowsTheBox(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, clockAt(demoNow), quietHub)
	card := cardWith("studio", 48, 40, "m1")
	en, a := e.onComputer("sev", card, computerA)
	want := func(what, id string) {
		t.Helper()
		if got := e.computerOf("sev"); got != id {
			t.Fatalf("%s: the box holds computer %q, want %q", what, got, id)
		}
	}
	want("connected", computerA)
	e.clock.Advance(e.hub.CardEvery)
	later := cardWith("studio", 48, 40, "m2")
	a.send(proto.Frame{T: "hello", Card: &later, ComputerID: computerB})
	waitFor(t, "the later card", func() bool { ms := e.hub.models("sev"); return len(ms) == 1 && ms[0].Name == "m2" })
	want("a later hello", computerA)
	e.disconnect("sev", a)
	want("offline", computerA)

	again := func(id string) *fakeAgent {
		t.Helper()
		return e.connectHello("sev", en.token, true, proto.Frame{T: "hello", Card: &card, ComputerID: id})
	}
	e.disconnect("sev", again(computerB))
	want("on another computer", computerB)
	e.disconnect("sev", again(""))
	want("an older agent", "")
	for _, bad := range []string{strings.Repeat("a1", 16), strings.ToUpper(computerA), computerA + "00", strings.Repeat("g", 64),
		"4c4c4544-0038-4d10-8052-b4c04f4a3533", computerA[:63] + "\n"} {
		e.disconnect("sev", again(computerA))
		e.disconnect("sev", again(bad))
		want("the malformed id "+bad, "")
	}

	e.disconnect("sev", again(computerA))
	en = e.enrollWith("sev", cardWith("laptop", 16, 10, "m1"), "", proof{ownerKey: en.ownerKey})
	want("enrolled again", "")
	e.disconnect("sev", again(computerB))
	want("connected after it", computerB)
}

// TestComputerIDStaysPrivate: the id a box's agent sends is in one column of the box's row and
// nowhere else: no public view, no MCP tool, no page for the box's owner or the operator's commands,
// no journal event and no log line carries it, and it goes when the box leaves or is released.
//
// Serial: it reads the log, which the whole process shares.
func TestComputerIDStaysPrivate(t *testing.T) {
	var logged lockedLog
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e := newGatewayEnv(t, clockAt(demoNow), quietHub, func(g *Gateway) { g.Chat = echoChat; g.hub.logf = log.Printf })
	card := unifiedCard("sevs-mbp", nil, []string{proto.CapChat})
	card.Models = []proto.Model{{Name: "m1", Parameters: "4.5B"}}
	sev, a := e.onComputer("sev", card, computerA)
	kk, _ := e.onComputer("kk-mac", card, computerA)
	e.clock.Advance(e.hub.CardEvery)
	a.send(proto.Frame{T: "hello", Card: &card, ComputerID: computerB}) // a later hello, which is read too
	e.clock.Advance(statsTTL)

	serve := func(method, host, path, body, key string) apiResp {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = host
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
		}
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		return e.serve(r)
	}
	consumer := issueConsumerKey(t, e)
	const apex, boxHost = "communitytokens.org", "sev.communitytokens.org"
	mcpCall := func(tool, args string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
	}
	secret := func(what string, b []byte) {
		t.Helper()
		for _, id := range []string{computerA, computerB, "computer_id", "ComputerID"} {
			if bytes.Contains(b, []byte(id)) {
				t.Errorf("%s carries %s: %s", what, id, b)
			}
		}
	}
	for _, v := range []struct{ method, host, path, body, key string }{
		{"GET", apex, "/api/boxes", "", ""},
		{"GET", apex, "/api/boxes?include_test=1", "", ""},
		{"GET", apex, "/api/boxes/sev", "", ""},
		{"GET", apex, "/api/boxes/sev", "", sev.ownerKey},
		{"GET", apex, "/api/boxes/sev/recommendations", "", sev.ownerKey},
		{"GET", apex, "/api/boxes/sev/performance", "", sev.ownerKey},
		{"GET", apex, "/api/stats", "", ""},
		{"GET", apex, "/api/leaderboard", "", ""},
		{"GET", apex, "/api/heroes", "", ""},
		{"GET", apex, "/api/activity", "", ""},
		{"GET", apex, "/api/ledger", "", ""},
		{"GET", apex, "/api/constellation", "", ""},
		{"GET", apex, "/api/pool/order?kind=chat", "", consumer},
		{"GET", boxHost, "/_/status", "", ""},
		{"GET", boxHost, "/v1/models", "", consumer},
		{"GET", "gateway.communitytokens.org", "/v1/models", "", consumer},
		{"POST", apex, "/mcp", mcpCall("ct_list_boxes", `{}`), ""},
		{"POST", apex, "/mcp", mcpCall("ct_get_box", `{"name":"sev"}`), ""},
		{"POST", apex, "/mcp", mcpCall("ct_network_stats", `{}`), ""},
		{"POST", apex, "/mcp", mcpCall("ct_leaderboard", `{}`), ""},
		{"POST", apex, "/mcp", mcpCall("ct_recent_ledger", `{}`), ""},
	} {
		got := serve(v.method, v.host, v.path, v.body, v.key)
		if got.status != http.StatusOK {
			t.Fatalf("%s %s%s: %d %s", v.method, v.host, v.path, got.status, got.body)
		}
		secret(v.method+" "+v.host+v.path, got.body)
	}
	for _, args := range [][]string{{"box-health"}, {"performance"}, {"invite-tree"}} {
		out, err := e.admin(args...)
		if err != nil {
			t.Fatalf("admin %v: %v\n%s", args, err, out)
		}
		secret("admin "+strings.Join(args, " "), []byte(out))
	}

	if n := strings.Count(e.dump(), computerA); n != 2 {
		t.Errorf("the database holds the id %d times, want once in each of the two boxes' rows", n)
	}
	e.leave("sev", sev.ownerKey, sev.token).want(t, 200)
	if n := strings.Count(e.dump(), computerA); n != 1 {
		t.Errorf("after one box left the database holds the id %d times, want once", n)
	}
	secret("the answer to a leave", serve("GET", apex, "/api/activity", "", kk.ownerKey).body)
	e.mustAdmin("release-name", "kk-mac")
	if strings.Contains(e.dump(), computerA) {
		t.Errorf("the database holds the id after both boxes went: %s", e.dump())
	}
	secret("the log", logged.bytes())
	waitFor(t, "a log line", func() bool { return strings.Contains(string(logged.bytes()), "box kk-mac") })
}
