package gateway

import (
	"database/sql" //nolint:depguard // badgeEvents reads the journal through a connection of its own, as a second process does
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// held is box's live awards, their badge ids in award order.
func (e *gwEnv) held(box string) []string {
	e.t.Helper()
	as, err := e.st.Awards(e.t.Context(), box)
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, a := range as {
		out = append(out, a.Badge)
	}
	return out
}

// awardedAt is when box was awarded badge; the zero time when it holds none.
func (e *gwEnv) awardedAt(box, badge string) time.Time {
	e.t.Helper()
	as, err := e.st.Awards(e.t.Context(), box)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range as {
		if a.Badge == badge {
			return a.AwardedAt
		}
	}
	return time.Time{}
}

// ledgerRow writes one usage row as the proxy would, with every field chosen.
func (e *gwEnv) ledgerRow(id, box, keyID string, ts time.Time, durMS, status int, test bool) {
	e.t.Helper()
	u := store.Usage{ID: id, TS: ts, Box: box, KeyID: keyID, Model: "qwen4:35b-a3b", DurationMS: durMS, Status: status, Test: test}
	if err := e.st.InsertUsage(e.t.Context(), u); err != nil {
		e.t.Fatal(err)
	}
}

// badgeEvents is the journal's badge_awarded rows in id order, as "box badge ts".
func (e *gwEnv) badgeEvents() []string {
	e.t.Helper()
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(e.t.Context(), `SELECT box, ref, ts FROM events WHERE kind='badge_awarded' ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var box, ref string
		var ms int64
		if err := rows.Scan(&box, &ref, &ms); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, box+" "+ref+" "+time.UnixMilli(ms).UTC().Format(time.RFC3339Nano))
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// enrollAt writes an enrollment from start to Confirm as the gateway did at now, straight into the
// store, as a database with history holds it before the gateway starts. The owner key's id is
// owner-<box>.
func (e *gwEnv) enrollAt(box string, card proto.Card, now time.Time) {
	e.t.Helper()
	ctx := e.t.Context()
	must := func(err error) {
		e.t.Helper()
		if err != nil {
			e.t.Fatal(err)
		}
	}
	machine, err := json.Marshal(card)
	must(err)
	code := "code-" + box
	must(e.st.InsertInvite(ctx, "inv-"+box, ""))
	must(e.st.InsertEnrollment(ctx, store.Enrollment{Code: code, Box: box, State: "waiting", ExpiresAt: now.Add(enrollTTL), Invite: "inv-" + box}))
	must(e.st.RedeemEnrollment(ctx, code, "rs", "ch", string(machine), "", now))
	_, _, err = e.st.ConfirmEnrollment(ctx, store.Confirm{Code: code, OwnerKey: store.Key{ID: "owner-" + box, Hash: "h-" + box, CreatedAt: now},
		TokenUntil: now.Add(enrollTTL), Now: now})
	must(err)
}

func (e *gwEnv) ownerKeyID(box string) string {
	e.t.Helper()
	b, err := e.st.GetBox(e.t.Context(), box)
	if err != nil {
		e.t.Fatal(err)
	}
	return b.OwnerKeyID
}

// noGPU is testCard without a GPU: no name and no cores.
func noGPU(host string) proto.Card {
	c := testCard(host)
	c.Hardware.GPU, c.Hardware.GPUCores = "", 0
	return c
}

func wantHeld(t *testing.T, e *gwEnv, box string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if got := e.held(box); !slices.Equal(got, want) {
		t.Fatalf("%s holds %q, want %q", box, got, want)
	}
}

func wantAt(t *testing.T, e *gwEnv, box, badge string, at time.Time) {
	t.Helper()
	if got := e.awardedAt(box, badge); !got.Equal(at) {
		t.Fatalf("%s %s awarded at %v, want %v", box, badge, got, at)
	}
}

// TestRulesCoverManifest: every rule badge in the manifest has a rule, every rule has a rule badge,
// and the parameters the rules read are whole numbers of 1 or more.
func TestRulesCoverManifest(t *testing.T) {
	t.Parallel()
	for _, b := range badges.All() {
		_, ok := rules[b.ID]
		if ok != (b.Kind == badges.KindRule) {
			t.Errorf("%s (%s): has a rule %v", b.ID, b.Kind, ok)
		}
		for k, v := range b.Params {
			if v < 1 {
				t.Errorf("%s: parameter %s is %d", b.ID, k, v)
			}
		}
	}
	for id := range rules {
		if b, ok := badges.Get(id); !ok || b.Kind != badges.KindRule {
			t.Errorf("rule %s has no rule badge", id)
		}
	}
}

// TestRulesIgnoreOwnerAndTestCalls: a producer who calls its own box with the owner key 100 times,
// through the proxy, earns neither Compute Provider nor Public AI Supporter from those calls; test
// rows and refused calls count no more. One consumer's served call earns Compute Provider.
func TestRulesIgnoreOwnerAndTestCalls(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub, func(g *Gateway) { g.proxy.PerMinute, g.proxy.PerDay = 1000, 1000 })
	card := noGPU("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	a := e.connectCard("sevslaptop", en.token, true, &card)
	for i := range 100 {
		if got := e.chat("sevslaptop", en.ownerKey, a); got != 200 {
			t.Fatalf("owner call %d: %d", i, got)
		}
	}
	if n, _ := e.st.BoxTotal(t.Context(), "sevslaptop"); n.Requests != 100 {
		t.Fatalf("served %d owner calls, want 100", n.Requests)
	}
	wantHeld(t, e, "sevslaptop")

	t0 := fc.Now()
	for i := range 100 {
		e.ledgerRow(fmt.Sprintf("t%d", i), "sevslaptop", "k-consumer", t0, 100, 200, true)
		e.ledgerRow(fmt.Sprintf("r%d", i), "sevslaptop", "k-consumer", t0, 100, 503, false)
	}
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop")

	var k keyResp
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, 200).decode(t, &k)
	if got := e.chat("sevslaptop", k.Key, a); got != 200 {
		t.Fatalf("consumer call: %d", got)
	}
	wantHeld(t, e, "sevslaptop", "compute-provider")
}

// TestComputeProviderTime: Compute Provider is awarded through the proxy when a consumer's call is
// served, at the moment the first counted call finished (its start plus its duration), which is
// also the journal's time for that call. The call starts 900 ms into a second, which the ledger's
// whole-second start leaves out, and finishes in the next second. The owner's earlier call does
// not count.
func TestComputeProviderTime(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	card := noGPU("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	a := e.connectCard("sevslaptop", en.token, true, &card)
	var k keyResp
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, 200).decode(t, &k)

	fc.Advance(time.Minute)
	if got := e.chat("sevslaptop", en.ownerKey, a); got != 200 {
		t.Fatalf("owner call: %d", got)
	}
	wantHeld(t, e, "sevslaptop")

	fc.Advance(time.Minute + 900*time.Millisecond)
	start := fc.Now()
	res := e.postAsync("sevslaptop", k.Key, chatBody("qwen4:35b-a3b", "q", true))
	req := a.nextReq()
	fc.Advance(200 * time.Millisecond)
	a.answer(req.ID, "ok")
	if r := recv(t, res); r.status != 200 {
		t.Fatalf("consumer call: %d %s", r.status, r.body)
	}
	finished := start.Add(200 * time.Millisecond)
	waitFor(t, "Compute Provider", func() bool { return !e.awardedAt("sevslaptop", "compute-provider").IsZero() })
	wantAt(t, e, "sevslaptop", "compute-provider", finished)
	served, err := e.st.ServedSince(t.Context(), start)
	if err != nil || len(served) != 1 || !served[0].Finished.Equal(finished) {
		t.Fatalf("the journal's calls since %v: %+v %v, want the consumer's at %v", start, served, err, finished)
	}
}

// TestPublicAISupporterTime: Public AI Supporter comes with the 100th counted call, at the moment
// it finished: calls are counted in the order they finished, so a long call that started first
// and finished last is the 100th. Compute Provider dates from the first call to finish.
func TestPublicAISupporterTime(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	e.enroll("sevslaptop", noGPU("sevs-mbp"), "")
	owner := e.ownerKeyID("sevslaptop")
	t0 := fc.Now().Add(time.Hour)
	sec := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }
	e.ledgerRow("long", "sevslaptop", "k-consumer", t0, 150_000, 200, false) // finishes at t0+150 s
	for i := 1; i <= 98; i++ {
		e.ledgerRow(fmt.Sprintf("u%d", i), "sevslaptop", "k-consumer", sec(i), 500, 200, false)
	}
	e.ledgerRow("own", "sevslaptop", owner, sec(5), 100, 200, false)
	e.ledgerRow("test", "sevslaptop", "k-consumer", sec(6), 100, 200, true)
	e.ledgerRow("busy", "sevslaptop", "k-consumer", sec(7), 100, 429, false)
	e.ledgerRow("teapot", "sevslaptop", "k-consumer", sec(8), 100, 300, false)
	fc.Advance(2 * time.Hour)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop", "compute-provider") // 99 counted
	wantAt(t, e, "sevslaptop", "compute-provider", sec(1).Add(500*time.Millisecond))

	e.ledgerRow("u99", "sevslaptop", "k-consumer", sec(99), 500, 200, false)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop", "compute-provider", "public-ai-supporter")
	wantAt(t, e, "sevslaptop", "public-ai-supporter", sec(150))
}

// TestGenesisDeadline: a box enrolled at 23:59:59 on 31 December 2026, Vancouver time, is a
// Genesis Member from its enrollment; one enrolled a second later has the next badge alone. The instant comes from
// the gateway's embedded zone (tzdata 2026f, UTC-7 all year).
func TestGenesisDeadline(t *testing.T) {
	t.Parallel()
	last := time.Date(2026, 12, 31, 23, 59, 59, 0, vancouver)
	if want := time.Date(2027, 1, 1, 6, 59, 59, 0, time.UTC); !last.Equal(want) {
		t.Fatalf("the embedded zone puts 23:59:59 on 31 December at %v, want %v", last.UTC(), want)
	}
	fc := clockAt(last)
	e := newGatewayEnv(t, fc, quietHub)
	e.enroll("early", noGPU("early-host"), "")
	fc.Advance(time.Second)
	e.enroll("late", noGPU("late-host"), "")
	wantHeld(t, e, "early", "genesis-member") // at Confirm, before any sweep
	wantAt(t, e, "early", "genesis-member", last)
	wantHeld(t, e, "late", firstLight)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "early", "genesis-member")
	wantHeld(t, e, "late", firstLight)
}

// TestGPUContributor: a card that names a GPU, or counts GPU cores, earns GPU Contributor. When the
// card the box enrolled with reported it, the badge dates from that Confirm; a box whose agent
// reports a GPU later earns it when that card arrives. A later card without the GPU leaves it.
func TestGPUContributor(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	named := testCard("named-host")
	named.Hardware.GPUCores = 0
	cores := noGPU("cores-host")
	cores.Hardware.GPUCores = 16
	enrolled := fc.Now()
	e.enroll("gpu-name", named, "")
	e.enroll("gpu-cores", cores, "")
	en := e.enroll("no-gpu", noGPU("plain-host"), "")
	wantHeld(t, e, "gpu-name", "gpu-contributor")
	wantAt(t, e, "gpu-name", "gpu-contributor", enrolled)
	wantHeld(t, e, "gpu-cores", "gpu-contributor")
	wantHeld(t, e, "no-gpu")

	fc.Advance(time.Hour)
	later := noGPU("plain-host")
	later.Hardware.GPU = "NVIDIA GeForce RTX 5090"
	a := e.connectCard("no-gpu", en.token, true, &later)
	wantHeld(t, e, "no-gpu", "gpu-contributor")
	wantAt(t, e, "no-gpu", "gpu-contributor", enrolled.Add(time.Hour))

	_ = a.ws.CloseNow()
	waitFor(t, "no-gpu offline", func() bool { return !e.hub.Online("no-gpu") })
	plain := noGPU("plain-host")
	e.connectCard("no-gpu", en.token, true, &plain)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "no-gpu", "gpu-contributor")
}

// TestNetworkNode: 24 hours online in total, across several connections and with an open one
// counted up to now, earns Network Node at the moment the total reached 24 hours. The sweep finds
// it for a box still connected; the disconnect that takes a box past 24 hours awards it at once.
func TestNetworkNode(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	t0 := fc.Now()
	hr := func(n float64) time.Time { return t0.Add(time.Duration(n * float64(time.Hour))) }
	e.enroll("steady", noGPU("steady-host"), "")
	conn := func(on, off time.Time) {
		t.Helper()
		id, err := e.st.OpenConnection(t.Context(), "steady", on)
		if err != nil {
			t.Fatal(err)
		}
		if !off.IsZero() {
			if err := e.st.CloseConnection(t.Context(), id, off); err != nil {
				t.Fatal(err)
			}
		}
	}
	conn(hr(0), hr(10))       // 10 h
	conn(hr(11), hr(24))      // 13 h
	conn(hr(25), time.Time{}) // still open
	fc.Advance(25*time.Hour + 59*time.Minute)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "steady") // 23 h 59 min
	fc.Advance(2 * time.Minute)
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "steady", "network-node")
	wantAt(t, e, "steady", "network-node", hr(26))

	card := noGPU("closer-host")
	en := e.enroll("closer", card, "")
	on := fc.Now()
	a := e.connectCard("closer", en.token, true, &card)
	fc.Advance(24 * time.Hour)
	_ = a.ws.CloseNow()
	waitFor(t, "Network Node at the disconnect", func() bool { return !e.awardedAt("closer", "network-node").IsZero() })
	wantAt(t, e, "closer", "network-node", on.Add(24*time.Hour))
}

// TestBackfillTimes: on its first start over a database with history, the gateway's sweep awards
// every badge the records show was earned, each at the time its rule was first met: the
// enrollment for Genesis Member and the badge after it, the Confirm of the card that reported the GPU, the moment the
// online total passed 24 hours, the first and the 100th counted calls. Each award's event in the
// journal carries the same time.
func TestBackfillTimes(t *testing.T) {
	t.Parallel()
	fc := clockAt(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	e := newGatewayEnv(t, fc, quietHub)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	conn := func(box string, on, off time.Time) {
		t.Helper()
		id, err := e.st.OpenConnection(ctx, box, on)
		must(err)
		must(e.st.CloseConnection(ctx, id, off))
	}
	t0 := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC) // 10:00 on 12 December in Vancouver
	e.enrollAt("sevslaptop", testCard("sevs-mbp"), t0)
	conn("sevslaptop", t0.Add(time.Minute), t0.Add(13*time.Hour))  // 12 h 59 min
	conn("sevslaptop", t0.Add(14*time.Hour), t0.Add(26*time.Hour)) // 12 h; the total reaches 24 h 11 h 1 min in
	for i := range 3 {
		e.ledgerRow(fmt.Sprintf("own%d", i), "sevslaptop", "owner-sevslaptop", t0.Add(time.Hour), 400, 200, false)
	}
	t1 := t0.Add(48 * time.Hour)
	for i := range 100 {
		e.ledgerRow(fmt.Sprintf("c%d", i), "sevslaptop", "k-consumer", t1.Add(time.Duration(i)*10*time.Second), 2000, 200, false)
	}
	t2 := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC) // 00:00 on 1 January in Vancouver
	e.enrollAt("studio", noGPU("studio-host"), t2)
	e.ledgerRow("s1", "studio", "k-consumer", t2.Add(time.Hour), 500, 200, false)
	if got := e.badgeEvents(); len(got) != 0 {
		t.Fatalf("badge events before the gateway started: %q", got)
	}

	e.hub.StartBadgeSweep(ctx)
	waitFor(t, "the start sweep", func() bool { return len(e.held("sevslaptop")) == 5 && len(e.held("studio")) == 2 })
	want := map[string][]struct {
		badge string
		at    time.Time
	}{
		"sevslaptop": {
			{"genesis-member", t0},
			{"gpu-contributor", t0},
			{"network-node", t0.Add(25*time.Hour + time.Minute)},
			{"compute-provider", t1.Add(2 * time.Second)},
			{"public-ai-supporter", t1.Add(990*time.Second + 2*time.Second)},
		},
		"studio": {{firstLight, t2}, {"compute-provider", t2.Add(time.Hour + 500*time.Millisecond)}},
	}
	var events []string
	for _, box := range []string{"sevslaptop", "studio"} {
		var ids []string
		for _, w := range want[box] {
			ids = append(ids, w.badge)
			wantAt(t, e, box, w.badge, w.at)
			events = append(events, box+" "+w.badge+" "+w.at.UTC().Format(time.RFC3339Nano))
		}
		wantHeld(t, e, box, ids...)
	}
	got := e.badgeEvents()
	slices.Sort(got)
	slices.Sort(events)
	if !slices.Equal(got, events) {
		t.Fatalf("badge events %q, want %q", got, events)
	}
}

// TestRevokeSticks: an admin's revoke holds against the rules: the next sweep, the agent's next card
// and a gateway restart leave a revoked rule badge revoked, and award refuses it. An admin badge
// revoked stays revoked through a sweep until award restores it.
func TestRevokeSticks(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	wantHeld(t, e, "sevslaptop", "gpu-contributor")
	e.mustAdmin("revoke", "sevslaptop", "gpu-contributor")
	wantHeld(t, e, "sevslaptop")
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop")

	// A restart: the database opened again, a new hub and gateway, and their start sweep.
	st2, err := store.Open(t.Context(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h2 := NewHub(t.Context(), st2, fc.Now)
	h2.After = fc.After
	NewGateway(h2, NewProxy(h2))
	h2.sweepBadges(t.Context())
	h2.Close()
	_ = st2.Close()
	wantHeld(t, e, "sevslaptop")

	e.connectCard("sevslaptop", en.token, true, &card)
	wantHeld(t, e, "sevslaptop")
	rows, err := e.st.AwardRows(t.Context(), "sevslaptop")
	if err != nil || len(rows) != 1 || rows[0].Badge != "gpu-contributor" || rows[0].RevokedAt == nil {
		t.Fatalf("award rows %+v %v, want the revoked GPU Contributor", rows, err)
	}
	if _, err := e.admin("award", "sevslaptop", "gpu-contributor"); err == nil {
		t.Fatal("award granted a rule badge")
	}

	e.mustAdmin("award", "sevslaptop", "eow-founder", "first producer")
	wantHeld(t, e, "sevslaptop", "eow-founder")
	e.mustAdmin("revoke", "sevslaptop", "eow-founder")
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop")
	fc.Advance(time.Hour)
	e.mustAdmin("award", "sevslaptop", "eow-founder")
	wantHeld(t, e, "sevslaptop", "eow-founder")
	wantAt(t, e, "sevslaptop", "eow-founder", fc.Now())
}

// TestAdminEoWMember: the Foundation grants and revokes EoW Member over SSH like its other admin
// badges; a revoke sticks against a restart's sweep and an award restores it. It is not a rule
// badge, so no rule awards it, and the usage names it.
func TestAdminEoWMember(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	e.enroll("sevslaptop", noGPU("sevs-mbp"), "")
	if out := e.mustAdmin("award", "sevslaptop", "eow-member", "joined"); out != "box sevslaptop awarded EoW Member\n" {
		t.Fatalf("award said %q", out)
	}
	wantHeld(t, e, "sevslaptop", "eow-member")
	if out := e.mustAdmin("award", "sevslaptop", "eow-member"); out != "box sevslaptop already holds EoW Member\n" {
		t.Fatalf("second award said %q", out)
	}
	e.mustAdmin("revoke", "sevslaptop", "eow-member")
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop")
	fc.Advance(time.Hour)
	e.mustAdmin("award", "sevslaptop", "eow-member")
	wantHeld(t, e, "sevslaptop", "eow-member")
	if !strings.Contains(AdminUsage, "eow-member") {
		t.Error("the usage does not name eow-member")
	}
	if b, ok := badges.Get("eow-member"); !ok || b.Kind != badges.KindAdmin || rules["eow-member"] != nil {
		t.Errorf("eow-member is %v, %v", b, ok)
	}
}

// TestReleaseDropsAwards: re-enrolling a box keeps its awards; release-name takes them and their
// events with it. A new box under the name starts with none of them: the old box's ledger rows
// count for nothing, and the new box's GPU card earns GPU Contributor dated from the new box's own
// Confirm. The old box's confirmed enrollments stay in the table after the release, so this guards
// gpuRule's check against the box's creation time: without it the award and its event would carry
// the old box's Confirm, a date from before the new box existed.
func TestReleaseDropsAwards(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	e.mustAdmin("award", "sevslaptop", "community-builder")
	e.ledgerRow("old1", "sevslaptop", "k-consumer", fc.Now(), 500, 200, false)
	e.hub.sweepBadges(t.Context())
	want := []string{"gpu-contributor", "community-builder", "compute-provider"}
	wantHeld(t, e, "sevslaptop", want...)
	fc.Advance(time.Minute)
	e.enrollWith("sevslaptop", card, "", proof{ownerKey: en.ownerKey})
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop", want...)

	fc.Advance(time.Minute)
	e.mustAdmin("release-name", "sevslaptop")
	if rows, err := e.st.AwardRows(t.Context(), "sevslaptop"); err != nil || len(rows) != 0 {
		t.Fatalf("award rows after release %+v %v", rows, err)
	}
	if got := e.badgeEvents(); len(got) != 0 {
		t.Fatalf("badge events after release %q", got)
	}
	fc.Advance(time.Minute)
	confirmed := fc.Now()
	e.enroll("sevslaptop", testCard("someone-else"), "")
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e, "sevslaptop", "gpu-contributor")
	wantAt(t, e, "sevslaptop", "gpu-contributor", confirmed)
	want = []string{"sevslaptop gpu-contributor " + confirmed.UTC().Format(time.RFC3339Nano)}
	if got := e.badgeEvents(); !slices.Equal(got, want) {
		t.Fatalf("badge events for the new box %q, want %q", got, want)
	}
}

// TestAdminAwardRules: award grants an admin badge, with an optional note, to a box that exists,
// and refuses a rule badge and an unknown id; revoke takes any badge a box holds; badges lists a
// box's awards, revoked ones marked. The usage names every admin badge.
func TestAdminAwardRules(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	e.enroll("sevslaptop", testCard("sevs-mbp"), "")
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"award"}, "award needs"},
		{[]string{"award", "sevslaptop"}, "award needs"},
		{[]string{"award", "sevslaptop", "compute-provider"}, "compute-provider is a rule badge"},
		{[]string{"award", "sevslaptop", "space-cadet"}, `no badge "space-cadet"`},
		{[]string{"award", "nobody", "eow-founder"}, "no box nobody"},
		{[]string{"revoke", "sevslaptop"}, "revoke needs"},
		{[]string{"revoke", "sevslaptop", "eow-founder", "now"}, "revoke needs"},
		{[]string{"revoke", "sevslaptop", "space-cadet"}, `no badge "space-cadet"`},
		{[]string{"revoke", "nobody", "eow-founder"}, "no box nobody"},
		{[]string{"revoke", "sevslaptop", "eow-founder"}, "box sevslaptop holds no eow-founder"},
		{[]string{"badges"}, "badges needs"},
		{[]string{"badges", "nobody"}, "no box nobody"},
	} {
		out, err := e.admin(tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.msg) || out != "" {
			t.Errorf("admin %q: %q %v, want an error naming %q", tc.args, out, err, tc.msg)
		}
	}
	if out := e.mustAdmin("badges", "sevslaptop"); out != "gpu-contributor (rule) awarded 2027-04-15T08:00:00Z\n" {
		t.Fatalf("badges %q", out)
	}
	fc.Advance(time.Minute)
	if out := e.mustAdmin("award", "sevslaptop", "eow-founder", "first", "producer"); out != "box sevslaptop awarded EoW Founder\n" {
		t.Fatalf("award %q", out)
	}
	if out := e.mustAdmin("award", "sevslaptop", "eow-founder"); out != "box sevslaptop already holds EoW Founder\n" {
		t.Fatalf("award again %q", out)
	}
	fc.Advance(time.Minute)
	e.mustAdmin("award", "sevslaptop", "community-builder")
	fc.Advance(time.Minute)
	if out := e.mustAdmin("revoke", "sevslaptop", "community-builder"); out != "box sevslaptop: Community Builder revoked; award restores it\n" {
		t.Fatalf("revoke %q", out)
	}
	fc.Advance(time.Minute)
	if out := e.mustAdmin("revoke", "sevslaptop", "gpu-contributor"); out != "box sevslaptop: GPU Contributor revoked; the rules leave it revoked\n" {
		t.Fatalf("revoke a rule badge %q", out)
	}
	as, err := e.st.Awards(t.Context(), "sevslaptop")
	if err != nil || len(as) != 1 || as[0].Badge != "eow-founder" || as[0].Note != "first producer" || as[0].Source != store.SourceAdmin {
		t.Fatalf("awards %+v %v", as, err)
	}
	want := "gpu-contributor (rule) awarded 2027-04-15T08:00:00Z, revoked 2027-04-15T08:04:00Z\n" +
		"eow-founder (admin) awarded 2027-04-15T08:01:00Z: first producer\n" +
		"community-builder (admin) awarded 2027-04-15T08:02:00Z, revoked 2027-04-15T08:03:00Z\n"
	if out := e.mustAdmin("badges", "sevslaptop"); out != want {
		t.Fatalf("badges listing %q, want %q", out, want)
	}
	e.enroll("studio", noGPU("studio-host"), "")
	if out := e.mustAdmin("badges", "studio"); out != "box studio holds no badges\n" {
		t.Fatalf("badges for a box with none %q", out)
	}
	for _, b := range badges.All() {
		if b.Kind == badges.KindAdmin && !strings.Contains(AdminUsage, b.ID) {
			t.Errorf("the usage does not name %s", b.ID)
		}
	}
	for _, cmd := range []string{"award NAME BADGE [NOTE]", "revoke NAME BADGE", "badges NAME"} {
		if !strings.Contains(AdminUsage, cmd) {
			t.Errorf("the usage does not list %q", cmd)
		}
	}
	for _, args := range [][]string{{"award", "sevslaptop", "community-builder"}, {"revoke", "sevslaptop", "eow-founder"},
		{"badges", "sevslaptop"}} {
		if err := Admin(t.Context(), e.st, args, failingWriter{}); err == nil || !strings.Contains(err.Error(), "broken pipe") {
			t.Errorf("admin %v with a failing writer: %v", args, err)
		}
	}
}

// TestBadgeSweep: the sweep checks every box once when it starts and again every 10 minutes on the
// hub's clock, and Close stops it.
func TestBadgeSweep(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	e.enroll("sevslaptop", noGPU("sevs-mbp"), "")
	fc.Advance(24 * time.Hour)
	on := fc.Now().Add(-23*time.Hour - 55*time.Minute)
	if _, err := e.st.OpenConnection(t.Context(), "sevslaptop", on); err != nil {
		t.Fatal(err)
	}
	e.hub.StartBadgeSweep(t.Context())
	waitFor(t, "the sweep's next run", func() bool { return fc.Pending() == 1 })
	wantHeld(t, e, "sevslaptop") // 23 h 55 min at the start
	fc.Advance(10 * time.Minute)
	waitFor(t, "Network Node from the second run", func() bool { return len(e.held("sevslaptop")) == 1 })
	wantAt(t, e, "sevslaptop", "network-node", on.Add(24*time.Hour))
	done := make(chan struct{})
	go func() { e.hub.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the sweep")
	}
}

// TestFriendBringerReferralFlow verifies the full producer referral lifecycle: enrolling with a
// valid referred_by persists it on boxes, re-enrolling preserves it, self-referrals and unknown
// referrers cannot trigger awards, owner/error/test calls do not award Friend Bringer, and the
// first non-owner 2xx served call on the referred box immediately awards Friend Bringer to the
// referring box idempotently.
func TestFriendBringerReferralFlow(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub)
	ctx := t.Context()

	// Helper to run the full HTTP enrollment flow with an optional referred_by and owner key.
	enrollRef := func(box string, card proto.Card, ref, ownerKey string) enrolled {
		t.Helper()
		inv := e.invite()
		body := map[string]any{"invite": inv, "box": box, "display_name": box}
		if ref != "" {
			body["referred_by"] = ref
		}
		if ownerKey != "" {
			body["owner_key"] = ownerKey
		}
		var st startJSON
		e.do("POST", "/api/enroll/start", body).want(t, 200).decode(t, &st)
		var rd struct {
			RedeemSecret string `json:"redeem_secret"`
		}
		e.redeem(st.Code, &card).want(t, 200).decode(t, &rd)
		var cf confirmJSON
		e.confirm(st.Code, st.BrowserSecret).want(t, 200).decode(t, &cf)
		var tk tokenJSON
		e.token(st.Code, rd.RedeemSecret).want(t, 200).decode(t, &tk)
		return enrolled{ownerKey: cf.OwnerKey, token: tk.Token}
	}

	// KK enrolls kk-box first.
	e.enroll("kk-box", noGPU("kk-host"), "")
	wantHeld(t, e, "kk-box")

	// Self-referral and unknown referrer are ignored cleanly and cannot award badges.
	selfCard := noGPU("self-host")
	selfEn := enrollRef("self-box", selfCard, "self-box", "")
	if b, err := e.st.GetBox(ctx, "self-box"); err != nil || b.ReferredBy != "" {
		t.Fatalf("self-box referred_by = %q (%v), want empty", b.ReferredBy, err)
	}
	unkEn := enrollRef("unk-box", noGPU("unk-host"), "does-not-exist", "")
	if b, err := e.st.GetBox(ctx, "unk-box"); err != nil || b.ReferredBy != "" {
		t.Fatalf("unk-box referred_by = %q (%v), want empty", b.ReferredBy, err)
	}
	_ = unkEn

	// Friend enrolls pal-box using KK's invite link (mixed-case + whitespace normalized).
	palCard := noGPU("pal-host")
	palEn := enrollRef("pal-box", palCard, "  KK-BOX ", "")
	if b, err := e.st.GetBox(ctx, "pal-box"); err != nil || b.ReferredBy != "kk-box" {
		t.Fatalf("pal-box referred_by = %q (%v), want kk-box", b.ReferredBy, err)
	}

	// Re-enrolling pal-box without referred_by (or with another referrer) keeps kk-box.
	palRe := enrollRef("pal-box", palCard, "self-box", palEn.ownerKey)
	if b, err := e.st.GetBox(ctx, "pal-box"); err != nil || b.ReferredBy != "kk-box" {
		t.Fatalf("pal-box referred_by after re-enroll = %q (%v), want kk-box", b.ReferredBy, err)
	}

	// Connect pal-box and self-box.
	palAgent := e.connectCard("pal-box", palRe.token, true, &palCard)
	selfAgent := e.connectCard("self-box", selfEn.token, true, &selfCard)

	var consumer keyResp
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, 200).decode(t, &consumer)

	// Consumer call on self-box awards compute-provider to self-box, never friend-bringer.
	if got := e.chat("self-box", consumer.Key, selfAgent); got != 200 {
		t.Fatalf("self-box consumer call: %d", got)
	}
	wantHeld(t, e, "self-box", "compute-provider")
	wantHeld(t, e, "kk-box")

	// Owner self-call, non-2xx call, and test row on pal-box must NOT award friend-bringer.
	fc.Advance(time.Minute)
	if got := e.chat("pal-box", palEn.ownerKey, palAgent); got != 200 {
		t.Fatalf("pal-box owner call: %d", got)
	}
	e.ledgerRow("err1", "pal-box", consumer.KeyID, fc.Now(), 100, 503, false)
	e.ledgerRow("tst1", "pal-box", consumer.KeyID, fc.Now(), 100, 200, true)
	e.hub.sweepBadges(ctx)
	wantHeld(t, e, "pal-box")
	wantHeld(t, e, "kk-box")

	// First real consumer 2xx call on pal-box awards compute-provider to pal-box AND friend-bringer to kk-box.
	fc.Advance(time.Minute + 400*time.Millisecond)
	start := fc.Now()
	res := e.postAsync("pal-box", consumer.Key, chatBody("qwen4:35b-a3b", "hi", true))
	req := palAgent.nextReq()
	fc.Advance(250 * time.Millisecond)
	palAgent.answer(req.ID, "hello")
	if r := recv(t, res); r.status != 200 {
		t.Fatalf("pal-box first consumer call: %d %s", r.status, r.body)
	}
	finished := start.Add(250 * time.Millisecond)
	wantHeld(t, e, "pal-box", "compute-provider")
	wantHeld(t, e, "kk-box", "friend-bringer")
	wantAt(t, e, "kk-box", "friend-bringer", finished)

	// Subsequent calls stay idempotent and preserve the original award timestamp.
	fc.Advance(time.Minute)
	if got := e.chat("pal-box", consumer.Key, palAgent); got != 200 {
		t.Fatalf("pal-box second consumer call: %d", got)
	}
	e.hub.sweepBadges(ctx)
	wantHeld(t, e, "kk-box", "friend-bringer")
	wantAt(t, e, "kk-box", "friend-bringer", finished)

	// /api/badges lists friend-bringer and /api/boxes/kk-box includes it.
	var lib []libraryBadgeView
	e.do("GET", "/api/badges", nil).want(t, 200).decode(t, &lib)
	if !slices.ContainsFunc(lib, func(b libraryBadgeView) bool { return b.ID == "friend-bringer" && b.Kind == badges.KindRule }) {
		t.Fatalf("/api/badges does not list rule badge friend-bringer")
	}
	fc.Advance(cardAggTTL)
	var card cardView
	e.do("GET", "/api/boxes/kk-box", nil).want(t, 200).decode(t, &card)
	if !slices.ContainsFunc(card.Badges, func(b badgeView) bool { return b.ID == "friend-bringer" }) {
		t.Fatalf("/api/boxes/kk-box badges = %+v, want friend-bringer", card.Badges)
	}
}
