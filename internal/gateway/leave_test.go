package gateway

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

const leaveRefused = "the owner key and the box token must both belong to the box that leaves"

// leave asks for box to leave the network, with an owner key and a box token; "" sends none.
func (e *gwEnv) leave(box, ownerKey, boxToken string, hdr ...string) apiResp {
	e.t.Helper()
	if ownerKey != "" {
		hdr = append(hdr, "Authorization", "Bearer "+ownerKey)
	}
	return e.do("POST", "/api/boxes/"+box+"/leave", map[string]string{"box_token": boxToken}, hdr...)
}

// left reads the route's answer.
type leftJSON struct {
	Box         string `json:"box"`
	Left        bool   `json:"left"`
	AlreadyLeft bool   `json:"already_left"`
}

func (e *gwEnv) wantLeft(r apiResp, box string, already bool) {
	e.t.Helper()
	var got leftJSON
	r.want(e.t, http.StatusOK).decode(e.t, &got)
	if want := (leftJSON{Box: box, Left: true, AlreadyLeft: already}); got != want {
		e.t.Fatalf("the answer %+v, want %+v", got, want)
	}
}

// TestOwnerKeyLeavesNetwork: a box's own owner key and box token remove it as release-name does.
// Its ledger rows and its published page stay, the page moves to the old owner key, that key goes
// on as an ordinary one, the name is free, and its agent is dropped at once. Another box's owner
// key removes neither box.
func TestOwnerKeyLeavesNetwork(t *testing.T) {
	t.Parallel()
	fc := newFakeClock() // it never advances past a heartbeat, so the route alone drops the agent
	e := newGatewayEnv(t, fc)
	card := testCard("sevs-mbp")
	sev := e.enroll("sevslaptop", card, "Sev's laptop")
	apr := e.enroll("apr", testCard("apr-rig"), "April")
	a := e.connectCard("sevslaptop", sev.token, true, &card)
	owner, err := e.st.KeyByHash(t.Context(), hashSecret(sev.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	e.insertUsage("sevslaptop", owner.ID, 200, intp(10), intp(20))
	e.insertUsage("sevslaptop", "k-consumer", 200, nil, nil)
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectBox, "apr", "sevslaptop", fc.Now()); err != nil {
		t.Fatal(err)
	}
	fc.Advance(time.Second)
	e.do("POST", "/api/showcase", map[string]any{"slug": "icons", "title": "Icons", "html": "<h1>first</h1>"},
		"Authorization", "Bearer "+sev.ownerKey).want(t, http.StatusOK)

	e.leave("sevslaptop", apr.ownerKey, sev.token).wantError(t, http.StatusForbidden, leaveRefused)
	e.leave("sevslaptop", apr.ownerKey, apr.token).wantError(t, http.StatusForbidden, leaveRefused)
	if !e.hub.Online("sevslaptop") {
		t.Fatal("a refused leave dropped the agent")
	}

	e.wantLeft(e.leave("sevslaptop", sev.ownerKey, sev.token), "sevslaptop", false)
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent of the box that left is still connected")
	}
	waitFor(t, "the box offline", func() bool { return !e.hub.Online("sevslaptop") })
	if status, _ := e.dialRefused(sev.token); status != http.StatusUnauthorized {
		t.Errorf("the box token still connects: %d", status)
	}
	e.do("GET", "/api/boxes/sevslaptop", nil).want(t, http.StatusNotFound)
	var cards []cardJSON
	e.do("GET", "/api/boxes", nil).want(t, http.StatusOK).decode(t, &cards)
	if len(cards) != 1 || cards[0].Name != "apr" {
		t.Errorf("/api/boxes lists %+v, want apr alone", cards)
	}
	if rows, err := e.st.ListUsage(t.Context(), "sevslaptop"); err != nil || len(rows) != 2 {
		t.Errorf("ledger rows kept: %d %v, want 2", len(rows), err)
	}
	if l := e.do("GET", "/api/ledger", nil).want(t, http.StatusOK); strings.Count(string(l.body), `"box":"sevslaptop","model":`) != 2 {
		t.Errorf("the public ledger: %s", l.body)
	}
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectBox, "apr"); err != nil || n != 0 {
		t.Errorf("the vouch the box gave still counts: %d %v", n, err)
	}
	if sc, err := e.st.GetShowcase(t.Context(), "icons"); err != nil || sc.OwnerID != store.ShowcaseOwnerKey+owner.ID || sc.HTML != "<h1>first</h1>" {
		t.Errorf("the page after the leave: %+v %v", sc, err)
	}
	if k, err := e.st.GetKey(t.Context(), owner.ID); err != nil || k.OwnerBox != "" || k.Disabled {
		t.Errorf("the old owner key: %+v %v, want an ordinary key", k, err)
	}
	if cs, err := e.st.ListConnections(t.Context(), "sevslaptop"); err != nil || len(cs) != 0 {
		t.Errorf("connection history kept: %+v %v", cs, err)
	}

	next := e.enroll("sevslaptop", testCard("someone-else"), "") // the name is free
	e.leave("sevslaptop", sev.ownerKey, sev.token).wantError(t, http.StatusForbidden, leaveRefused)
	e.leave("sevslaptop", sev.ownerKey, next.token).wantError(t, http.StatusForbidden, leaveRefused)
	if b, err := e.st.GetBox(t.Context(), "sevslaptop"); err != nil || b.TokenHash != hashSecret(next.token) {
		t.Errorf("the old secrets changed the next holder's box: %+v %v", b, err)
	}
}

// TestLeaveNeedsBothSecrets: one secret alone removes nothing, and an unknown box and every wrong
// secret get one answer, so the route tells a stranger neither which boxes exist nor which half of
// a guess was right.
func TestLeaveNeedsBothSecrets(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	first := e.enroll("studio", testCard("studio-host"), "")
	now := e.enrollWith("studio", testCard("studio-host"), "", proof{ownerKey: first.ownerKey}) // voids first.token
	other := e.enroll("other", testCard("other-host"), "")
	consumer := issueConsumerKey(t, e)
	var want string
	for i, tc := range []struct{ name, box, key, token string }{
		{"owner key alone", "studio", first.ownerKey, ""},
		{"box token alone", "studio", "", now.token},
		{"unknown key", "studio", newKey(), now.token},
		{"consumer key", "studio", consumer, now.token},
		{"another box's key", "studio", other.ownerKey, now.token},
		{"another box's token", "studio", first.ownerKey, other.token},
		{"a token enrolling again replaced", "studio", first.ownerKey, first.token},
		{"the same with a consumer key", "studio", consumer, first.token},
		{"unknown box", "nobody", first.ownerKey, now.token},
		{"unknown box, no secrets", "nobody", "", ""},
	} {
		r := e.leave(tc.box, tc.key, tc.token)
		got := fmt.Sprintf("%d %s", r.status, r.body)
		if i == 0 {
			want = got
			r.wantError(t, http.StatusForbidden, leaveRefused)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", tc.name, got, want)
		}
	}
	for _, box := range []string{"studio", "other"} {
		if _, err := e.st.GetBox(t.Context(), box); err != nil {
			t.Errorf("%s after the refusals: %v", box, err)
		}
	}
	e.do("POST", "/api/boxes/studio/leave", map[string]string{"box_token": now.token}, "Authorization", "Bearer "+first.ownerKey,
		"Content-Type", "text/plain").want(t, http.StatusUnsupportedMediaType)
	e.wantLeft(e.leave("studio", first.ownerKey, now.token), "studio", false)
}

// TestLeaveAgainAfterALostReply: the same request after the box left says that it left, so an agent
// that never got the answer can finish. The token alone, or a key the gateway does not know, gets
// the refusal every wrong secret gets.
func TestLeaveAgainAfterALostReply(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	other := e.enroll("other", testCard("other-host"), "")
	for _, how := range []string{"leave", "release-name"} {
		en := e.enroll("studio", testCard("studio-host"), "")
		if how == "leave" {
			e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", false)
		} else {
			e.mustAdmin("release-name", "studio")
		}
		e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", true)
		e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", true)
		e.leave("studio", "", en.token).wantError(t, http.StatusForbidden, leaveRefused)
		e.leave("studio", newKey(), en.token).wantError(t, http.StatusForbidden, leaveRefused)
		e.leave("studio", other.ownerKey, en.token).wantError(t, http.StatusForbidden, leaveRefused)
		e.leave("studio", en.ownerKey, "ctt_wrong").wantError(t, http.StatusForbidden, leaveRefused)
		e.leave("elsewhere", en.ownerKey, en.token).wantError(t, http.StatusForbidden, leaveRefused)
	}
}

// TestLeaveClearsWhatTheSiteRemembers: the leaderboard and the card totals are kept for a few
// seconds. A box that left is off the board at once, and the next holder of its name starts with no
// vouch of the old box's.
func TestLeaveClearsWhatTheSiteRemembers(t *testing.T) {
	t.Parallel()
	fc := newFakeClock() // it stands still, so what the site remembers stays fresh
	e := newGatewayEnv(t, fc)
	en := e.enroll("studio", testCard("studio-host"), "")
	e.enroll("apr", testCard("apr-rig"), "")
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectBox, "studio", "apr", fc.Now()); err != nil {
		t.Fatal(err)
	}
	e.insertUsage("studio", "k-consumer", 200, intp(10), intp(20)) // the board lists a box that answered a call
	vouches := func() int {
		t.Helper()
		var card struct {
			Vouches int `json:"vouches"`
		}
		e.do("GET", "/api/boxes/studio", nil).want(t, http.StatusOK).decode(t, &card)
		return card.Vouches
	}
	onBoard := func() bool {
		t.Helper()
		return strings.Contains(string(e.do("GET", "/api/leaderboard", nil).want(t, http.StatusOK).body), `"studio"`)
	}
	if vouches() != 1 || !onBoard() {
		t.Fatalf("before the leave: %d vouches, on the board %v", vouches(), onBoard())
	}
	e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", false)
	if onBoard() {
		t.Error("the box that left is still on the leaderboard")
	}
	e.enroll("studio", testCard("someone-else"), "")
	if n := vouches(); n != 0 {
		t.Errorf("the next holder of the name shows %d vouches of the box that left", n)
	}
}

// TestLeaveTwiceAtOnce: of many leaves at once one removes the box, and the others say it has left.
func TestLeaveTwiceAtOnce(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	en := e.enroll("studio", testCard("studio-host"), "")
	answers := make([]apiResp, 8)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() { answers[i] = e.leave("studio", en.ownerKey, en.token) })
	}
	wg.Wait()
	removed := 0
	for _, r := range answers {
		var got leftJSON
		r.want(t, http.StatusOK).decode(t, &got)
		if !got.AlreadyLeft {
			removed++
		}
	}
	if removed != 1 {
		t.Errorf("%d of the leaves say they removed the box, want 1", removed)
	}
}

// TestLeaveDisabledAndSwitchedOff: a box the operator disabled stays, since leaving would show its
// hidden ledger rows again and free its name. One that is switched off may leave: coming back takes
// a new invite.
func TestLeaveDisabledAndSwitchedOff(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	bad := e.enroll("bad-box", testCard("bad-host"), "")
	e.mustAdmin("disable-box", "bad-box")
	e.leave("bad-box", bad.ownerKey, bad.token).wantError(t, http.StatusForbidden, "box is disabled")
	e.leave("bad-box", newKey(), bad.token).wantError(t, http.StatusForbidden, leaveRefused)
	if b, err := e.st.GetBox(t.Context(), "bad-box"); err != nil || !b.Disabled {
		t.Errorf("the disabled box after a leave: %+v %v", b, err)
	}

	off := e.enroll("off-box", testCard("off-host"), "")
	e.mustAdmin("box-off", "off-box")
	e.wantLeft(e.leave("off-box", off.ownerKey, off.token), "off-box", false)

	keyless := e.enroll("keyless", testCard("keyless-host"), "")
	k, err := e.st.KeyByHash(t.Context(), hashSecret(keyless.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("disable-key", k.ID)
	e.leave("keyless", keyless.ownerKey, keyless.token).wantError(t, http.StatusForbidden, leaveRefused)
}

// TestLeaveDuringACall: a box that leaves in the middle of a call ends that call as a box that went
// offline does, and the call's ledger row stays under the box's name.
func TestLeaveDuringACall(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	card := testCard("studio-host")
	en := e.enroll("studio", card, "")
	a := e.connectCard("studio", en.token, true, &card)
	key := issueConsumerKey(t, e)
	call := e.postAsync("studio", key, `{"model":"qwen4:35b-a3b","messages":[]}`)
	a.nextReq()
	e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", false)
	if r := recv(t, call); r.status != http.StatusBadGateway && r.status != http.StatusServiceUnavailable {
		t.Errorf("the call in flight: %d %s, want the answer of a box that went offline", r.status, r.body)
	}
	waitFor(t, "the call's ledger row", func() bool {
		rows, err := e.st.ListUsage(t.Context(), "studio")
		return err == nil && len(rows) == 1
	})
}

// TestLeaveGuessesAreLimited: failed leaves count in the limiter failed uninvited enrollments use,
// per client address. The owner's own request goes through it.
func TestLeaveGuessesAreLimited(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock())
	en := e.enroll("studio", testCard("studio-host"), "")
	const from = "203.0.113.7"
	for range enrollUninvitedIPPerMinute {
		e.leave("studio", newKey(), "ctt_guess", "X-Forwarded-For", from).want(t, http.StatusForbidden)
	}
	r := e.leave("studio", newKey(), "ctt_guess", "X-Forwarded-For", from)
	r.wantError(t, http.StatusTooManyRequests, "rate limit exceeded")
	if r.hdr.Get("Retry-After") != "60" {
		t.Errorf("Retry-After %q, want 60", r.hdr.Get("Retry-After"))
	}
	e.leave("nobody", newKey(), "ctt_guess", "X-Forwarded-For", "203.0.113.8").want(t, http.StatusForbidden)
	e.wantLeft(e.leave("studio", en.ownerKey, en.token, "X-Forwarded-For", from), "studio", false)
}

// TestLeaveEndsTheBrowserTabToo: a browser tab the owner key shares goes on only while that key may
// share one, so it takes no call once the key's box has left.
func TestLeaveEndsTheBrowserTabToo(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	en := e.enroll("studio", testCard("studio-host"), "")
	auth := []string{"Authorization", "Bearer " + en.ownerKey}
	e.do("POST", "/api/browser-nodes/session", map[string]string{"model": "tiny"}, auth...).want(t, http.StatusCreated)
	e.wantLeft(e.leave("studio", en.ownerKey, en.token), "studio", false)
	e.do("POST", "/api/browser-nodes/session", map[string]string{"model": "tiny"}, auth...).
		wantError(t, http.StatusForbidden, "requires a peer-vouched key")
	if _, _, _, status, _ := e.gw.verifyBrowserWorkerKeyHash(t.Context(), hashSecret(en.ownerKey)); status != http.StatusForbidden {
		t.Errorf("the check a call to an open tab makes: %d, want %d", status, http.StatusForbidden)
	}
}
