package gateway

import (
	"bytes"
	"database/sql" //nolint:depguard // the test reads the stored invites through a connection of its own
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// madeInvite is the answer to POST /api/boxes/{name}/invites.
type madeInvite struct {
	ID      string    `json:"id"`
	Code    string    `json:"code"`
	Link    string    `json:"link"`
	MadeAt  time.Time `json:"made_at"`
	EndsAt  time.Time `json:"ends_at"`
	CanMake int       `json:"can_make"`
}

// inviteList is the answer to GET /api/boxes/{name}/invites.
type inviteList struct {
	Box       string `json:"box"`
	InvitedBy *struct {
		Box  string `json:"box"`
		Left bool   `json:"left"`
	} `json:"invited_by"`
	Places  int    `json:"places"`
	Days    int    `json:"days"`
	CanMake int    `json:"can_make"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Open    []struct {
		ID     string    `json:"id"`
		MadeAt time.Time `json:"made_at"`
		EndsAt time.Time `json:"ends_at"`
	} `json:"open"`
	Brought []struct {
		Box         string     `json:"box"`
		JoinedAt    time.Time  `json:"joined_at"`
		WithInvite  bool       `json:"with_invite"`
		FirstCallAt *time.Time `json:"first_call_at"`
		Left        bool       `json:"left"`
		HoldsPlace  bool       `json:"holds_place"`
	} `json:"brought"`
}

// inviteEnv is a gateway with the box kk-box, which has answered a call for another key.
type inviteEnv struct {
	*gwEnv
	fc    *fakeClock
	key   string // kk-box's owner key
	calls int
}

func newInviteEnv(t *testing.T) *inviteEnv {
	t.Helper()
	fc := newFakeClock()
	e := &inviteEnv{gwEnv: newGatewayEnv(t, fc, quietHub), fc: fc}
	e.key = e.enroll("kk-box", noGPU("kk-host"), "KK").ownerKey
	fc.Advance(time.Minute)
	e.firstCall("kk-box")
	return e
}

// firstCall records a call to box for another key than its owner's.
func (e *inviteEnv) firstCall(box string) {
	e.t.Helper()
	e.calls++
	e.ledgerRow(fmt.Sprintf("call-%d", e.calls), box, "k-consumer", e.fc.Now(), 100, 200, false)
}

func (e *inviteEnv) ask(method, box, key, rest string, body any) apiResp {
	e.t.Helper()
	return e.do(method, "/api/boxes/"+box+"/invites"+rest, body, "Authorization", "Bearer "+key)
}

// make asks for an invite a minute after the last request, so the limit a minute stays out of it.
func (e *inviteEnv) make() madeInvite {
	e.t.Helper()
	e.fc.Advance(time.Minute)
	var m madeInvite
	e.ask("POST", "kk-box", e.key, "", struct{}{}).want(e.t, http.StatusOK).decode(e.t, &m)
	return m
}

func (e *inviteEnv) refusedInvite(status int, msg string) {
	e.t.Helper()
	e.fc.Advance(time.Minute)
	e.ask("POST", "kk-box", e.key, "", struct{}{}).wantError(e.t, status, msg)
}

func (e *inviteEnv) list(box, key string) inviteList {
	e.t.Helper()
	var l inviteList
	e.ask("GET", box, key, "", nil).want(e.t, http.StatusOK).decode(e.t, &l)
	return l
}

func (e *inviteEnv) wantRoom(what string, more int, reason string) {
	e.t.Helper()
	if l := e.list("kk-box", e.key); l.CanMake != more || l.Reason != reason || (reason == "") != (l.Message == "") {
		e.t.Fatalf("%s: can make %d, reason %q, message %q; want %d and %q", what, l.CanMake, l.Reason, l.Message, more, reason)
	}
}

// join starts and redeems an enrollment of box with an invite, and returns what Confirm needs.
func (e *inviteEnv) join(invite, box, ref, ownerKey string) startJSON {
	e.t.Helper()
	body := map[string]string{"invite": invite, "box": box}
	if ref != "" {
		body["referred_by"] = ref
	}
	if ownerKey != "" {
		body["owner_key"] = ownerKey
	}
	var st startJSON
	e.do("POST", "/api/enroll/start", body).want(e.t, http.StatusOK).decode(e.t, &st)
	card := noGPU(box + "-host")
	e.redeem(st.Code, &card).want(e.t, http.StatusOK)
	return st
}

func (e *inviteEnv) joined(invite, box, ref, ownerKey string) confirmJSON {
	e.t.Helper()
	st := e.join(invite, box, ref, ownerKey)
	var c confirmJSON
	e.confirm(st.Code, st.BrowserSecret).want(e.t, http.StatusOK).decode(e.t, &c)
	return c
}

func (e *inviteEnv) referredBy(box string) string {
	e.t.Helper()
	b, err := e.st.GetBox(e.t.Context(), box)
	if err != nil {
		e.t.Fatal(err)
	}
	return b.ReferredBy
}

var inviteCodeRE = regexp.MustCompile(`^cti_[a-z2-7]{52}$`)

// TestOwnerInviteWholeWay: an owner makes an invite, whose code is shown once and stored as a hash. A
// friend enrolls with it, and the invite alone says who invited them. The place is free again, and the
// badge comes, once the new box has answered a call for another key.
func TestOwnerInviteWholeWay(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	other := e.enroll("other-box", noGPU("other"), "")
	e.wantRoom("before the first invite", 3, "")

	e.fc.Advance(time.Minute)
	r := e.ask("POST", "kk-box", e.key, "", struct{}{}).want(t, http.StatusOK)
	if got := r.hdr.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q on the answer with the code", got)
	}
	var m madeInvite
	r.decode(t, &m)
	if !inviteCodeRE.MatchString(m.Code) || m.Link != "https://communitytokens.org/?ref=kk-box#invite="+m.Code || m.CanMake != 2 ||
		!m.MadeAt.Equal(e.fc.Now()) || !m.EndsAt.Equal(m.MadeAt.Add(30*24*time.Hour)) || m.ID == "" || strings.Contains(m.Code, m.ID) {
		t.Fatalf("made %+v", m)
	}
	open := e.ask("GET", "kk-box", e.key, "", nil).want(t, http.StatusOK)
	if bytes.Contains(open.body, []byte(m.Code)) || bytes.Contains(open.body, []byte("cti_")) {
		t.Fatalf("the list shows the code again: %s", open.body)
	}
	l := e.list("kk-box", e.key)
	if len(l.Open) != 1 || l.Open[0].ID != m.ID || !l.Open[0].MadeAt.Equal(m.MadeAt) || !l.Open[0].EndsAt.Equal(m.EndsAt) ||
		len(l.Brought) != 0 || l.Places != 3 || l.Days != 30 || l.CanMake != 2 || l.InvitedBy != nil {
		t.Fatalf("list %+v", l)
	}

	// The ?ref of a link that somebody changed stands behind the invite.
	pal := e.joined(m.Code, "pal-box", "other-box", "")
	at := e.fc.Now()
	if got := e.referredBy("pal-box"); got != "kk-box" {
		t.Fatalf("pal-box referred_by %q, want kk-box", got)
	}
	if l := e.list("pal-box", pal.OwnerKey); l.InvitedBy == nil || l.InvitedBy.Box != "kk-box" || l.InvitedBy.Left || l.CanMake != 0 || l.Reason != "no_call_yet" {
		t.Fatalf("the new owner reads %+v", l)
	}
	if l := e.list("other-box", other.ownerKey); l.InvitedBy != nil || len(l.Brought) != 0 {
		t.Fatalf("the box in the link reads %+v", l)
	}
	l = e.list("kk-box", e.key)
	if len(l.Open) != 0 || len(l.Brought) != 1 || l.CanMake != 2 {
		t.Fatalf("after the enrollment %+v", l)
	}
	if b := l.Brought[0]; b.Box != "pal-box" || !b.JoinedAt.Equal(at) || !b.WithInvite || b.FirstCallAt != nil || b.Left || !b.HoldsPlace {
		t.Fatalf("brought %+v", b)
	}

	// Calls with the new box's own key, failed calls and test calls free nothing.
	e.fc.Advance(time.Minute)
	e.ledgerRow("own", "pal-box", e.ownerKeyID("pal-box"), e.fc.Now(), 100, 200, false)
	e.ledgerRow("failed", "pal-box", "k-consumer", e.fc.Now(), 100, 503, false)
	e.ledgerRow("tested", "pal-box", "k-consumer", e.fc.Now(), 100, 200, true)
	e.wantRoom("before the first call", 2, "")
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e.gwEnv, "kk-box", "compute-provider")

	e.fc.Advance(time.Minute)
	e.firstCall("pal-box")
	e.wantRoom("after the first call", 3, "")
	finished := e.fc.Now().Add(100 * time.Millisecond)
	if b := e.list("kk-box", e.key).Brought[0]; b.FirstCallAt == nil || !b.FirstCallAt.Equal(finished) || b.HoldsPlace {
		t.Fatalf("brought %+v, want the first call at %v", b, finished)
	}
	e.hub.sweepBadges(t.Context())
	wantHeld(t, e.gwEnv, "kk-box", "compute-provider", "friend-bringer")
	wantAt(t, e.gwEnv, "kk-box", "friend-bringer", finished)

	// Now the new box may invite too, and the public reads of none of this.
	e.ask("POST", "pal-box", pal.OwnerKey, "", struct{}{}).want(t, http.StatusOK)
	e.fc.Advance(cardAggTTL)
	for _, path := range []string{"/api/boxes", "/api/boxes/pal-box", "/api/boxes/kk-box", "/api/leaderboard", "/api/stats", "/api/activity", "/api/site"} {
		b := e.do("GET", path, nil).want(t, http.StatusOK).body
		for _, word := range []string{"invited_by", "referred_by", "can_make", "brought"} {
			if bytes.Contains(b, []byte(word)) {
				t.Errorf("%s has %s: %s", path, word, b)
			}
		}
	}
}

// TestOwnerInviteWhoMayAsk: every route takes the box's own owner key alone. Another box's key and a
// consumer key hear the same for a box that exists and one that does not.
func TestOwnerInviteWhoMayAsk(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	other := e.enroll("other-box", noGPU("other"), "")
	consumer := issueConsumerKey(t, e.gwEnv)
	m := e.make()
	for _, tc := range []struct{ method, rest string }{{"POST", ""}, {"GET", ""}, {"DELETE", "/" + m.ID}} {
		var body any
		if tc.method == "POST" {
			body = struct{}{}
		}
		for _, k := range []struct {
			name, key string
			status    int
		}{{"an unknown key", newKey(), 401}, {"no key", "", 401}, {"another box's key", other.ownerKey, 403}, {"a consumer key", consumer, 403}} {
			known := e.ask(tc.method, "kk-box", k.key, tc.rest, body).want(t, k.status)
			unknown := e.ask(tc.method, "nobody-box", k.key, tc.rest, body).want(t, k.status)
			if string(known.body) != string(unknown.body) {
				t.Errorf("%s with %s: %s for a box that exists and %s for one that does not", tc.method, k.name, known.body, unknown.body)
			}
		}
	}
	e.do("POST", "/api/boxes/kk-box/invites", struct{}{}, "Authorization", "Bearer "+e.key, "Content-Type", "text/plain").
		want(t, http.StatusUnsupportedMediaType)
	// Another owner takes back none of kk-box's invites, by any address.
	e.ask("DELETE", "other-box", other.ownerKey, "/"+m.ID, nil).wantError(t, http.StatusNotFound, "no open invite")
	e.wantRoom("after the refusals", 2, "")
}

// TestOwnerInvitePlaces: a box invites once it has answered a call for another key, three at a time. An
// invite taken back, one whose 30 days are over and a new box that left each free their place.
func TestOwnerInvitePlaces(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	fresh := e.enroll("fresh-box", noGPU("fresh"), "")
	e.ledgerRow("fresh-own", "fresh-box", e.ownerKeyID("fresh-box"), e.fc.Now(), 100, 200, false)
	e.ask("POST", "fresh-box", fresh.ownerKey, "", struct{}{}).wantError(t, http.StatusForbidden, "once it has answered a call")
	if l := e.list("fresh-box", fresh.ownerKey); l.CanMake != 0 || l.Reason != "no_call_yet" {
		t.Fatalf("a box with no call reads %+v", l)
	}

	first, second := e.make(), e.make()
	e.make()
	e.wantRoom("three open", 0, "full")
	e.refusedInvite(http.StatusConflict, "3 invites")

	e.ask("DELETE", "kk-box", e.key, "/"+first.ID, nil).want(t, http.StatusNoContent)
	e.ask("DELETE", "kk-box", e.key, "/"+first.ID, nil).wantError(t, http.StatusNotFound, "no open invite")
	e.wantRoom("one taken back", 1, "")
	e.start(first.Code, "late-box", "").wantError(t, http.StatusForbidden, "this invite has ended")

	e.joined(second.Code, "pal-box", "", "")
	e.ask("DELETE", "kk-box", e.key, "/"+second.ID, nil).wantError(t, http.StatusNotFound, "no open invite")
	e.wantRoom("one used", 1, "")
	e.make()
	e.refusedInvite(http.StatusConflict, "3 invites")

	if err := e.st.ReleaseBox(t.Context(), "pal-box"); err != nil {
		t.Fatal(err)
	}
	e.wantRoom("the new box left", 1, "")
	if b := e.list("kk-box", e.key).Brought[0]; b.Box != "pal-box" || !b.Left || b.HoldsPlace {
		t.Fatalf("a box that left: %+v", b)
	}
	// Whoever takes the name next came through somebody else.
	e.fc.Advance(time.Minute)
	e.enroll("pal-box", noGPU("stranger"), "")
	if l := e.list("kk-box", e.key); len(l.Brought) != 1 || !l.Brought[0].Left {
		t.Fatalf("the name's next holder counts: %+v", l.Brought)
	}

	e.fc.Advance(30 * 24 * time.Hour)
	e.wantRoom("after 30 days", 3, "")
	if l := e.list("kk-box", e.key); len(l.Open) != 0 {
		t.Fatalf("ended invites are listed as open: %+v", l.Open)
	}
}

// TestOwnerInviteWorksOnce: one invite brings one computer, until its time is over, and an enrollment
// that began with an invite which has ended since is refused at Confirm.
func TestOwnerInviteWorksOnce(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	m := e.make()
	one, two := e.join(m.Code, "one-box", "", ""), e.join(m.Code, "two-box", "", "")
	e.confirm(one.Code, one.BrowserSecret).want(t, http.StatusOK)
	e.confirm(two.Code, two.BrowserSecret).wantError(t, http.StatusConflict, "invite already used")
	e.start(m.Code, "three-box", "").wantError(t, http.StatusForbidden, "invite already used")
	if _, err := e.st.GetBox(t.Context(), "two-box"); err == nil {
		t.Error("one invite made two boxes")
	}

	m = e.make()
	e.fc.set(m.EndsAt.Add(-time.Second))
	late := e.join(m.Code, "late-box", "", "")
	e.fc.set(m.EndsAt)
	e.confirm(late.Code, late.BrowserSecret).wantError(t, http.StatusConflict, "this invite has ended")
	e.start(m.Code, "later-box", "").wantError(t, http.StatusForbidden, "this invite has ended")

	m = e.make()
	back := e.join(m.Code, "back-box", "", "")
	e.ask("DELETE", "kk-box", e.key, "/"+m.ID, nil).want(t, http.StatusNoContent)
	e.confirm(back.Code, back.BrowserSecret).wantError(t, http.StatusConflict, "this invite has ended")
	e.start(prefixInvite+strings.Repeat("a", 52), "odd-box", "").wantError(t, http.StatusForbidden, "does not know this code")
}

// TestOwnerInviteReenroll: enrolling a box again keeps who invited it first and leaves an owner's
// invite open, since the invite is for a new computer. It also gives a disabled box or key no way back,
// which a steward's invite does.
func TestOwnerInviteReenroll(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	pal := e.joined(e.make().Code, "pal-box", "", "")
	e.firstCall("pal-box")
	var fromPal madeInvite
	e.ask("POST", "pal-box", pal.OwnerKey, "", struct{}{}).want(t, http.StatusOK).decode(t, &fromPal)

	if c := e.joined(fromPal.Code, "kk-box", "", e.key); !c.OwnerKeyKept {
		t.Fatalf("kk-box again: %+v", c)
	}
	if got := e.referredBy("kk-box"); got != "" {
		t.Errorf("kk-box is referred by %q after enrolling again with a friend's invite", got)
	}
	own := e.make()
	if c := e.joined(own.Code, "kk-box", "kk-box", e.key); !c.OwnerKeyKept { // with an invite of its own
		t.Fatalf("kk-box again: %+v", c)
	}
	if got := e.referredBy("kk-box"); got != "" {
		t.Errorf("kk-box invited itself: %q", got)
	}
	if c := e.joined(own.Code, "pal-box", "other-box", pal.OwnerKey); !c.OwnerKeyKept || e.referredBy("pal-box") != "kk-box" {
		t.Errorf("pal-box again: %+v, referred by %q", c, e.referredBy("pal-box"))
	}
	if l := e.list("kk-box", e.key); len(l.Open) != 1 || l.Open[0].ID != own.ID || len(l.Brought) != 1 {
		t.Errorf("after enrolling again: %+v", l)
	}
	if l := e.list("pal-box", pal.OwnerKey); len(l.Open) != 1 || l.Open[0].ID != fromPal.ID || len(l.Brought) != 0 {
		t.Errorf("the friend's invite after kk-box used it to enroll again: %+v", l)
	}

	// The owner's own second computer is a box like any other.
	e.joined(own.Code, "second-box", "", "")
	if got := e.referredBy("second-box"); got != "kk-box" {
		t.Errorf("the second computer is referred by %q", got)
	}

	open := e.make()
	st := e.join(open.Code, "pal-box", "", pal.OwnerKey)
	e.mustAdmin("disable-box", "pal-box")
	e.confirm(st.Code, st.BrowserSecret).wantError(t, http.StatusForbidden, "box is disabled")
}

// TestOwnerInviteBesideTheLink: a steward's invite with ?ref credits the box in the link as it did, and
// the owner sees that box too, with no place held.
func TestOwnerInviteBesideTheLink(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	e.joined(e.invite(), "ref-box", " KK-Box ", "")
	if got := e.referredBy("ref-box"); got != "kk-box" {
		t.Fatalf("referred_by %q", got)
	}
	l := e.list("kk-box", e.key)
	if len(l.Brought) != 1 || l.Brought[0].Box != "ref-box" || l.Brought[0].WithInvite || l.Brought[0].HoldsPlace || l.CanMake != 3 {
		t.Fatalf("list %+v", l)
	}
}

// TestStewardHoldsInvites: the steward sets the numbers, 0 turns every owner's invite off at once, the
// open ones included, one box's right goes and comes back, and a box that is disabled, released or
// gone leaves no open invite behind.
func TestStewardHoldsInvites(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	m := e.make()
	started := e.join(m.Code, "pal-box", "", "")

	if out := e.mustAdmin("owner-invites"); !strings.Contains(out, "3 ") || !strings.Contains(out, "30 days") {
		t.Errorf("owner-invites says %q", out)
	}
	e.mustAdmin("owner-invites", "0")
	e.wantRoom("off", 0, "off")
	e.refusedInvite(http.StatusForbidden, "off on this gateway")
	e.start(m.Code, "new-box", "").wantError(t, http.StatusForbidden, "off on this gateway")
	e.confirm(started.Code, started.BrowserSecret).wantError(t, http.StatusConflict, "off on this gateway")
	e.start(e.invite(), "steward-box", "").want(t, http.StatusOK) // the steward's own go on

	e.mustAdmin("owner-invites", "5", "7")
	if l := e.list("kk-box", e.key); l.Places != 5 || l.Days != 7 || l.CanMake != 4 || len(l.Open) != 1 || !l.Open[0].EndsAt.Equal(m.EndsAt) {
		t.Fatalf("with 5 for 7 days: %+v", l)
	}
	if week := e.make(); !week.EndsAt.Equal(week.MadeAt.Add(7 * 24 * time.Hour)) {
		t.Errorf("ends %v after %v", week.EndsAt, week.MadeAt)
	}
	e.mustAdmin("owner-invites", "1") // fewer than are open: they stay, and the days stay
	if l := e.list("kk-box", e.key); l.CanMake != 0 || l.Reason != "full" || len(l.Open) != 2 || l.Days != 7 {
		t.Fatalf("with 1: %+v", l)
	}
	for _, bad := range [][]string{{"-1"}, {"many"}, {"101"}, {"3", "0"}, {"3", "366"}, {"3", "7", "1", "1"}} {
		if _, err := e.admin(append([]string{"owner-invites"}, bad...)...); err == nil {
			t.Errorf("owner-invites %q passed", bad)
		}
	}
	e.mustAdmin("owner-invites", "--clear")
	e.wantRoom("cleared", 1, "")

	if out := e.mustAdmin("invites-off", "kk-box"); !strings.Contains(out, "2 open") || !strings.Contains(out, "void-invites") {
		t.Errorf("invites-off says %q", out)
	}
	e.wantRoom("stopped", 0, "stopped")
	e.refusedInvite(http.StatusForbidden, "stopped")
	e.start(m.Code, "new-box", "").want(t, http.StatusOK) // an open one works until it is void
	e.mustAdmin("invites-on", "kk-box")
	e.wantRoom("given back", 1, "")

	if out := e.mustAdmin("void-invites", "kk-box"); !strings.Contains(out, "2 ") {
		t.Errorf("void-invites says %q", out)
	}
	e.wantRoom("void", 3, "")
	e.start(m.Code, "new-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
	for _, cmd := range []string{"invites-off", "invites-on", "void-invites", "invite-tree"} {
		if _, err := e.admin(cmd, "nobody-box"); err == nil || !strings.Contains(err.Error(), "no box nobody-box") {
			t.Errorf("%s of an unknown box: %v", cmd, err)
		}
	}

	m = e.make()
	e.mustAdmin("disable-box", "kk-box")
	e.start(m.Code, "new-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
	e.ask("GET", "kk-box", e.key, "", nil).wantError(t, http.StatusForbidden, "box is disabled")
	if out := e.mustAdmin("invite-tree", "kk-box"); !strings.HasSuffix(out, ", disabled\n") || strings.Contains(out, "open") {
		t.Errorf("the disabled box: %q", out)
	}

	e.fc.Advance(time.Minute)
	kept := e.enroll("name-box", noGPU("first"), "")
	e.firstCall("name-box")
	e.ask("POST", "name-box", kept.ownerKey, "", struct{}{}).want(t, http.StatusOK).decode(t, &m)
	e.mustAdmin("release-name", "name-box")
	next := e.enroll("name-box", noGPU("next"), "") // in the same second
	e.start(m.Code, "new-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
	if l := e.list("name-box", next.ownerKey); len(l.Open) != 0 || len(l.Brought) != 0 {
		t.Errorf("the name's next holder reads the last one's invites: %+v", l)
	}

	e.firstCall("name-box")
	e.fc.Advance(time.Minute)
	e.ask("POST", "name-box", next.ownerKey, "", struct{}{}).want(t, http.StatusOK).decode(t, &m)
	e.leave("name-box", next.ownerKey, next.token).want(t, http.StatusOK)
	e.start(m.Code, "new-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
}

// TestInviteTree: the steward reads who invited whom, with the dates and the first calls, the boxes of
// an inviter who left, and what is stopped.
func TestInviteTree(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	day := func() string { return e.fc.Now().UTC().Format("2006-01-02") }
	start := day()
	pal := e.joined(e.make().Code, "pal-box", "", "")
	e.firstCall("pal-box")
	e.fc.Advance(24 * time.Hour)
	var m madeInvite
	e.ask("POST", "pal-box", pal.OwnerKey, "", struct{}{}).want(t, http.StatusOK).decode(t, &m)
	e.joined(m.Code, "deep-box", "", "")
	next := day()
	e.joined(e.invite(), "ref-box", "kk-box", "")
	e.make()
	e.mustAdmin("invites-off", "pal-box")

	kk := "kk-box  joined " + start + ", first call " + start + ", 1 invite open\n"
	palLine := "pal-box  joined " + start + " with an invite, first call " + start + ", invites stopped\n"
	deep := "deep-box  joined " + next + " with an invite, no call yet\n"
	want := kk + "  " + palLine + "    " + deep + "  ref-box  joined " + next + " with a link, no call yet\n"
	if got := e.mustAdmin("invite-tree"); got != want {
		t.Errorf("invite-tree\n%s\nwant\n%s", got, want)
	}
	if got, want := e.mustAdmin("invite-tree", "pal-box"), strings.TrimSuffix(palLine, "\n")+", invited by kk-box\n  "+deep; got != want {
		t.Errorf("invite-tree pal-box\n%s\nwant\n%s", got, want)
	}

	e.mustAdmin("release-name", "pal-box")
	e.fc.Advance(24 * time.Hour)
	e.enroll("pal-box", noGPU("stranger"), "")
	e.mustAdmin("disable-box", "ref-box")
	want = kk + "  pal-box  joined " + start + " with an invite, has left\n    " + deep +
		"  ref-box  joined " + next + " with a link, no call yet, disabled\n" +
		"pal-box  joined " + day() + ", no call yet\n"
	if got := e.mustAdmin("invite-tree"); got != want {
		t.Errorf("after pal-box left\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(want, "cti_") {
		t.Error("the tree shows a code")
	}
}

// TestInviteTreeWritesEveryBox: two names that were released and taken again within one second can each
// say that the other invited them, and the tree still writes both, once.
func TestInviteTreeWritesEveryBox(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock(), quietHub)
	for _, b := range [][2]string{{"a-box", "b-box"}, {"b-box", "a-box"}} {
		if err := e.st.InsertBox(t.Context(), store.Box{Name: b[0], ReferredBy: b[1], CreatedAt: e.hub.now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"invite-tree"}, {"invite-tree", "a-box"}} {
		if out := e.mustAdmin(args...); strings.Count(out, "a-box  joined") != 1 || strings.Count(out, "b-box  joined") != 1 {
			t.Errorf("%v\n%s", args, out)
		}
	}
}

// TestOwnerInviteLimits: one owner key asks at most 10 times a minute and 30 times a day, and one
// address at most 20 times a minute.
func TestOwnerInviteLimits(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	from := func(key, box, addr string) apiResp {
		return e.do("POST", "/api/boxes/"+box+"/invites", struct{}{}, "Authorization", "Bearer "+key, "X-Forwarded-For", addr)
	}
	count := func(n int, key, box, addr string, wait time.Duration) {
		t.Helper()
		for i := range n {
			if r := from(key, box, addr); r.status == http.StatusTooManyRequests {
				t.Fatalf("request %d of %d: %s", i+1, n, r.body)
			}
		}
		r := from(key, box, addr)
		r.wantError(t, http.StatusTooManyRequests, "too many invites")
		if got := r.hdr.Get("Retry-After"); got != strconv.Itoa(int(wait.Seconds())) {
			t.Errorf("Retry-After %q, want %v", got, wait)
		}
	}
	count(10, e.key, "kk-box", "203.0.113.1", time.Minute)
	e.fc.Advance(time.Minute)
	count(10, e.key, "kk-box", "203.0.113.2", time.Minute) // the key's limit follows it to another address
	e.fc.Advance(time.Minute)
	count(10, e.key, "kk-box", "203.0.113.3", 24*time.Hour-2*time.Minute) // the day's 30: the first is a day old then
	e.fc.Advance(time.Minute)
	from(e.key, "kk-box", "203.0.113.4").wantError(t, http.StatusTooManyRequests, "too many invites")
	e.fc.Advance(24 * time.Hour)

	a, b := e.enroll("a-box", noGPU("a"), ""), e.enroll("b-box", noGPU("b"), "")
	for range 10 {
		from(a.ownerKey, "a-box", "203.0.113.9")
		from(b.ownerKey, "b-box", "203.0.113.9")
	}
	from(e.key, "kk-box", "203.0.113.9").wantError(t, http.StatusTooManyRequests, "too many invites")
	from(e.key, "kk-box", "203.0.113.10").want(t, http.StatusConflict) // past the limit, and its places are taken
}

// TestOwnerInviteLeavesNoTrace: a code reaches the database as a hash alone, and the log never. An
// answer to a wrong code repeats none of it.
//
// Serial: it replaces the process's log output.
func TestOwnerInviteLeavesNoTrace(t *testing.T) {
	e := newInviteEnv(t)
	var logged lockedLog
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	m := e.make()
	e.joined(m.Code, "pal-box", "", "")
	gone := e.make()
	e.ask("DELETE", "kk-box", e.key, "/"+gone.ID, nil).want(t, http.StatusNoContent)
	refused := e.start(gone.Code, "x-box", "").want(t, http.StatusForbidden).body
	if !bytes.Contains(logged.bytes(), []byte("made invite "+m.ID)) {
		t.Errorf("the log lacks the invite's id: %s", logged.bytes())
	}
	for _, code := range []string{m.Code, gone.Code} {
		if bytes.Contains(logged.bytes(), []byte(code)) || bytes.Contains(refused, []byte(code)) {
			t.Errorf("a code got out: %s %s", logged.bytes(), refused)
		}
		if dump := e.storedInvites(); slices.Contains(dump, code) || !slices.Contains(dump, hashSecret(code)) {
			t.Errorf("stored %q", dump)
		}
	}
}

// openDB is a connection of the test's own to the gateway's database.
func (e *inviteEnv) openDB() *sql.DB {
	e.t.Helper()
	db, err := sql.Open("sqlite", e.dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		e.t.Fatal(err)
	}
	return db
}

// storedInvites is the code column of the owners' invites.
func (e *inviteEnv) storedInvites() []string {
	e.t.Helper()
	db := e.openDB()
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(e.t.Context(), `SELECT code FROM owner_invites`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// TestOwnerInviteFirstCallThroughTheProxy: a call that a consumer makes on the new box, by its own
// address, frees the place and gives the inviter Friend Bringer with no sweep.
func TestOwnerInviteFirstCallThroughTheProxy(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	st := e.join(e.make().Code, "pal-box", "", "")
	e.confirm(st.Code, st.BrowserSecret).want(t, http.StatusOK)
	if _, err := e.st.IssueBoxToken(t.Context(), hashSecret(st.Code), hashSecret("tok-pal"), e.fc.Now()); err != nil {
		t.Fatal(err)
	}
	card := noGPU("pal-box-host")
	a := e.connectCard("pal-box", "tok-pal", true, &card)
	e.wantRoom("before the call", 2, "")
	if got := e.chat("pal-box", issueConsumerKey(t, e.gwEnv), a); got != http.StatusOK {
		t.Fatalf("the call: %d", got)
	}
	waitFor(t, "the place to be free", func() bool { return e.list("kk-box", e.key).CanMake == 3 })
	waitFor(t, "friend-bringer", func() bool { return slices.Contains(e.held("kk-box"), "friend-bringer") })
}
