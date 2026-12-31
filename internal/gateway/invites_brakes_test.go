package gateway

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What holds the owners' invites back (ADR 0086): the steward's numbers and stops, the limits, and what
// ends an invite beside its owner.

// askFrom asks for an invite from one client address.
func (e *inviteEnv) askFrom(box, key, addr string) apiResp {
	e.t.Helper()
	return e.do("POST", "/api/boxes/"+box+"/invites", struct{}{}, "Authorization", "Bearer "+key, "X-Forwarded-For", addr)
}

// bring makes an invite with key, the owner key of from, and enrolls box with it. The new box has
// answered a call for another key.
func (e *inviteEnv) bring(from, key, box string) (ownerKey string) {
	e.t.Helper()
	e.fc.Advance(time.Minute)
	var m madeInvite
	e.ask("POST", from, key, "", struct{}{}).want(e.t, http.StatusOK).decode(e.t, &m)
	c := e.joined(m.Code, box, "", "")
	e.firstCall(box)
	return c.OwnerKey
}

// exec runs a statement on the gateway's database, as another release or a person at the host would.
func (e *inviteEnv) exec(query string, args ...any) {
	e.t.Helper()
	db := e.openDB()
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
}

// TestInvitesOffBranch: the steward stops a box and every box below it at once. Their open invites end,
// an enrollment under way with one is refused, and none of them can bring the first box back in after it
// left. The boxes beside the branch go on.
func TestInvitesOffBranch(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	bad := e.bring("kk-box", e.key, "bad-box")
	two := e.bring("bad-box", bad, "bad-two")
	three := e.bring("bad-two", two, "bad-three")
	side := e.bring("kk-box", e.key, "side-box")
	e.fc.Advance(time.Minute)
	var m madeInvite
	e.ask("POST", "bad-three", three, "", struct{}{}).want(t, http.StatusOK).decode(t, &m)
	st := e.join(m.Code, "bad-four", "", "")

	out := e.mustAdmin("invites-off", "bad-box", "--branch")
	if !strings.Contains(out, "3 boxes") || !strings.Contains(out, "1 invite ended") {
		t.Errorf("invites-off --branch says %q", out)
	}
	e.confirm(st.Code, st.BrowserSecret).wantError(t, http.StatusConflict, "this invite has ended")
	for box, key := range map[string]string{"bad-box": bad, "bad-two": two, "bad-three": three} {
		e.fc.Advance(time.Minute)
		e.ask("POST", box, key, "", struct{}{}).wantError(t, http.StatusForbidden, "stopped")
	}
	e.ask("POST", "side-box", side, "", struct{}{}).want(t, http.StatusOK)
	e.wantRoom("above the branch", 3, "")

	// The middle box leaves, and the branch still reaches the ones under it.
	e.mustAdmin("release-name", "bad-two")
	if out := e.mustAdmin("invites-on", "bad-box", "--branch"); !strings.Contains(out, "2 boxes") {
		t.Errorf("invites-on --branch says %q", out)
	}
	e.ask("POST", "bad-three", three, "", struct{}{}).want(t, http.StatusOK)
	if _, err := e.admin("invites-off", "nobody-box", "--branch"); err == nil || !strings.Contains(err.Error(), "no box nobody-box") {
		t.Errorf("an unknown branch: %v", err)
	}
	if _, err := e.admin("void-invites", "bad-box", "--branch"); err == nil {
		t.Error("void-invites took --branch")
	}
}

// TestInviteTreeKeepsWhoLeft: a box that left stays in the tree with who invited it, so the boxes it
// brought keep their place under the first inviter.
func TestInviteTreeKeepsWhoLeft(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	day := e.fc.Now().UTC().Format("2006-01-02")
	relay := e.bring("kk-box", e.key, "relay-box")
	leaf := e.bring("relay-box", relay, "leaf-box")
	e.bring("leaf-box", leaf, "tip-box")
	e.mustAdmin("release-name", "relay-box")

	kk := "kk-box  joined " + day + ", first call " + day + "\n"
	gone := "relay-box  joined " + day + " with an invite, has left"
	leafLine := "leaf-box  joined " + day + " with an invite, first call " + day
	tip := "tip-box  joined " + day + " with an invite, first call " + day + "\n"
	want := kk + "  " + gone + "\n    " + leafLine + "\n      " + tip
	if got := e.mustAdmin("invite-tree"); got != want {
		t.Errorf("invite-tree\n%s\nwant\n%s", got, want)
	}
	if got, want := e.mustAdmin("invite-tree", "relay-box"), gone+", invited by kk-box\n  "+leafLine+"\n    "+tip; got != want {
		t.Errorf("invite-tree relay-box\n%s\nwant\n%s", got, want)
	}
	if got, want := e.mustAdmin("invite-tree", "leaf-box"), leafLine+", invited by relay-box, which has left\n  "+tip; got != want {
		t.Errorf("invite-tree leaf-box\n%s\nwant\n%s", got, want)
	}

	// The first of the tree leaves too, and somebody else takes its name.
	e.mustAdmin("release-name", "kk-box")
	e.fc.Advance(24 * time.Hour)
	e.enroll("kk-box", noGPU("stranger"), "")
	want = "kk-box  joined " + day + ", has left\n  " + gone + "\n    " + leafLine + "\n      " + tip +
		"kk-box  joined " + e.fc.Now().UTC().Format("2006-01-02") + ", no call yet\n"
	if got := e.mustAdmin("invite-tree"); got != want {
		t.Errorf("after kk-box left\n%s\nwant\n%s", got, want)
	}
}

// TestOwnerInviteNextHolder: whoever takes a name after its box left holds none of the last one's
// invites and is credited with none of its friends, also when the release before this one, which knows
// nothing of invites, took the box off.
func TestOwnerInviteNextHolder(t *testing.T) {
	t.Parallel()
	for _, byOldRelease := range []bool{false, true} {
		t.Run(fmt.Sprintf("by the old release %v", byOldRelease), func(t *testing.T) {
			t.Parallel()
			e := newInviteEnv(t)
			e.joined(e.make().Code, "pal-box", "", "") // holds a place
			open := e.make()
			if byOldRelease {
				e.exec(`DELETE FROM boxes WHERE name='kk-box'`)
			} else {
				e.mustAdmin("release-name", "kk-box")
			}
			e.fc.Advance(time.Minute)
			next := e.enroll("kk-box", noGPU("stranger"), "")
			e.firstCall("kk-box")
			if l := e.list("kk-box", next.ownerKey); len(l.Open) != 0 || len(l.Brought) != 0 || l.CanMake != 3 {
				t.Errorf("the next holder reads %+v", l)
			}
			e.start(open.Code, "ghost-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
			e.ask("DELETE", "kk-box", next.ownerKey, "/"+open.ID, nil).wantError(t, http.StatusNotFound, "no open invite")
		})
	}
}

// TestOwnerInviteKeyGone: an invite is worth what the owner key behind it is. It ends when the steward
// gives the box another key. While the key is disabled it brings nobody, and enable-key brings it back.
func TestOwnerInviteKeyGone(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"disable-key", "rotate-owner-key"} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			e := newInviteEnv(t)
			used, open := e.make(), e.make()
			st := e.join(used.Code, "pal-box", "", "")
			arg := "kk-box"
			if cmd == "disable-key" {
				arg = e.ownerKeyID("kk-box")
			}
			e.mustAdmin(cmd, arg)
			e.confirm(st.Code, st.BrowserSecret).wantError(t, http.StatusConflict, "this invite has ended")
			e.start(open.Code, "thief-box", "").wantError(t, http.StatusForbidden, "this invite has ended")
			if out := e.mustAdmin("invite-tree", "kk-box"); strings.Contains(out, "open") {
				t.Errorf("the tree says %q", out)
			}
			if cmd == "disable-key" {
				e.mustAdmin("enable-key", arg)
				e.joined(open.Code, "friend-box", "", "")
			}
		})
	}
}

// TestOwnerInviteBoxesADay: the owners' invites together bring so many boxes in 24 hours and no more,
// however many owners there are. An invite past that stays good for the next day, and the steward's own
// invites and boxes that enroll again are outside the number.
func TestOwnerInviteBoxesADay(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	if out := e.mustAdmin("owner-invites"); !strings.Contains(out, "50 boxes in 24 hours") {
		t.Errorf("owner-invites says %q", out)
	}
	e.mustAdmin("owner-invites", "5", "30", "2")
	pal := e.bring("kk-box", e.key, "pal-box")
	third := e.make()
	st := e.join(third.Code, "third-box", "", "")
	e.bring("pal-box", pal, "two-box") // the second, from another owner
	e.confirm(st.Code, st.BrowserSecret).wantError(t, http.StatusConflict, "try this one again tomorrow")
	e.start(third.Code, "third-box", "").wantError(t, http.StatusForbidden, "try this one again tomorrow")
	if _, err := e.st.GetBox(t.Context(), "third-box"); err == nil {
		t.Error("a third box joined")
	}
	e.joined(e.invite(), "steward-box", "", "")
	if c := e.joined(third.Code, "pal-box", "", pal); !c.OwnerKeyKept {
		t.Errorf("pal-box again: %+v", c)
	}
	e.fc.Advance(24 * time.Hour)
	e.joined(third.Code, "third-box", "", "")

	for _, bad := range [][]string{{"3", "30", "0"}, {"3", "30", "10001"}, {"3", "30", "x"}, {"3", "30", "5", "5"}} {
		if _, err := e.admin(append([]string{"owner-invites"}, bad...)...); err == nil {
			t.Errorf("owner-invites %q passed", bad)
		}
	}
	if out := e.mustAdmin("owner-invites", "--clear"); !strings.Contains(out, "3 invites") || !strings.Contains(out, "50 boxes") {
		t.Errorf("--clear says %q", out)
	}
}

// TestOwnerInviteAddressLimits: an address may ask 20 times a minute and 100 times a day, an IPv6 one
// with the 64 bits its network gives out. One owner past their own limit uses up nobody else's, and a
// refusal says how long it lasts.
func TestOwnerInviteAddressLimits(t *testing.T) {
	t.Parallel()
	type owner struct{ box, key string }
	setUp := func(t *testing.T, n int) (*inviteEnv, []owner) {
		t.Helper()
		e := newInviteEnv(t)
		var all []owner
		for i := range n {
			box := fmt.Sprintf("own-%d-box", i)
			all = append(all, owner{box, e.enroll(box, noGPU(box), "").ownerKey})
		}
		return e, all
	}
	refused := func(t *testing.T, r apiResp, wait time.Duration) {
		t.Helper()
		r.wantError(t, http.StatusTooManyRequests, "too many invites")
		if got, want := r.hdr.Get("Retry-After"), strconv.Itoa(int(wait.Seconds())); got != want {
			t.Errorf("Retry-After %s, want %s", got, want)
		}
	}
	t.Run("an IPv6 network is one address", func(t *testing.T) {
		t.Parallel()
		e, all := setUp(t, 3)
		for i := range 20 {
			if r := e.askFrom(all[i/10].box, all[i/10].key, fmt.Sprintf("2001:db8:1:1::%x", i+1)); r.status == http.StatusTooManyRequests {
				t.Fatalf("ask %d: %s", i+1, r.body)
			}
		}
		refused(t, e.askFrom(all[2].box, all[2].key, "2001:db8:1:1:ffff::1"), time.Minute)
		if r := e.askFrom(all[2].box, all[2].key, "2001:db8:1:2::1"); r.status == http.StatusTooManyRequests {
			t.Errorf("the network beside it: %s", r.body)
		}
	})
	t.Run("a hundred a day", func(t *testing.T) {
		t.Parallel()
		e, all := setUp(t, 5)
		for i := range 100 {
			if i%10 == 0 {
				e.fc.Advance(time.Minute)
			}
			if r := e.askFrom(all[i/25].box, all[i/25].key, "203.0.113.7"); r.status == http.StatusTooManyRequests {
				t.Fatalf("ask %d: %s", i+1, r.body)
			}
		}
		e.fc.Advance(time.Hour)
		refused(t, e.askFrom(all[4].box, all[4].key, "203.0.113.7"), 24*time.Hour-time.Hour-9*time.Minute)
	})
	t.Run("one owner past their own limit", func(t *testing.T) {
		t.Parallel()
		e, all := setUp(t, 1)
		for i := range 100 {
			if i%20 == 0 {
				e.fc.Advance(time.Minute)
			}
			e.askFrom("kk-box", e.key, "203.0.113.7")
		}
		if r := e.askFrom(all[0].box, all[0].key, "203.0.113.7"); r.status == http.StatusTooManyRequests {
			t.Errorf("a neighbour at the same address: %s", r.body)
		}
	})
}

// TestOwnerInviteReadLimit: reading and taking back, which read the box's calls, have a limit of their
// own for each owner key.
func TestOwnerInviteReadLimit(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	other := e.enroll("other-box", noGPU("other"), "")
	for i := range 30 {
		if i%2 == 0 {
			e.ask("GET", "kk-box", e.key, "", nil).want(t, http.StatusOK)
		} else {
			e.ask("DELETE", "kk-box", e.key, "/abc", nil).want(t, http.StatusNotFound)
		}
	}
	for _, method := range []string{"GET", "DELETE"} {
		rest := map[string]string{"DELETE": "/abc"}[method]
		r := e.ask(method, "kk-box", e.key, rest, nil)
		r.wantError(t, http.StatusTooManyRequests, "too many requests")
		if r.hdr.Get("Retry-After") != "60" {
			t.Errorf("%s: Retry-After %q", method, r.hdr.Get("Retry-After"))
		}
	}
	e.ask("GET", "other-box", other.ownerKey, "", nil).want(t, http.StatusOK)
	e.fc.Advance(time.Minute)
	e.ask("GET", "kk-box", e.key, "", nil).want(t, http.StatusOK)
}

// TestOwnerInviteStarts: one owner's invite starts 10 enrollments a minute and 40 a day, so it cannot
// fill the database.
func TestOwnerInviteStarts(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	m, other := e.make(), e.make()
	for minute := range 4 {
		for i := range 10 {
			e.start(m.Code, fmt.Sprintf("s-%d-%d", minute, i), "").want(t, http.StatusOK)
		}
		r := e.start(m.Code, "more-box", "")
		r.wantError(t, http.StatusTooManyRequests, "too many tries with this invite")
		if r.hdr.Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
		e.fc.Advance(time.Minute)
	}
	e.start(m.Code, "more-box", "").wantError(t, http.StatusTooManyRequests, "too many tries with this invite")
	e.start(other.Code, "more-box", "").want(t, http.StatusOK)
	e.fc.Advance(24 * time.Hour)
	e.start(m.Code, "more-box", "").want(t, http.StatusOK)
}

// TestOwnerInviteForATakenName: an owner's invite counts as none for a name that is taken, so a start
// with it meets what a start with the owner key alone meets, and Confirm lets no disabled or missing key
// back in, which a steward's invite does.
func TestOwnerInviteForATakenName(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	e.mustAdmin("owner-invites", "9") // the invites here stay open
	pal := e.joined(e.make().Code, "pal-box", "", "")
	m := e.make()
	for i := range ownerReenrollPerMinute {
		if r := e.startWith(m.Code, "pal-box", "", pal.OwnerKey); r.status != http.StatusOK {
			t.Fatalf("start %d: %d %s", i+1, r.status, r.body)
		}
	}
	e.startWith(m.Code, "pal-box", "", pal.OwnerKey).wantError(t, http.StatusTooManyRequests, "too many re-enrollment starts")
	e.startWith("", "pal-box", "", pal.OwnerKey).wantError(t, http.StatusTooManyRequests, "too many re-enrollment starts")
	e.startWith(e.invite(), "pal-box", "", pal.OwnerKey).want(t, http.StatusOK)

	for i, breakKey := range []string{`UPDATE keys SET disabled=1 WHERE id=?`, `DELETE FROM keys WHERE id=?`} {
		box := fmt.Sprintf("key-%d-box", i)
		en := e.enroll(box, noGPU(box), "")
		own, stewards := e.join(e.make().Code, box, "", en.ownerKey), e.join(e.invite(), box, "", en.ownerKey)
		e.exec(breakKey, e.ownerKeyID(box))
		e.confirm(own.Code, own.BrowserSecret).wantError(t, http.StatusForbidden, "owner key is disabled")
		e.confirm(stewards.Code, stewards.BrowserSecret).want(t, http.StatusOK)
	}

	e.fc.Advance(time.Minute)
	e.mustAdmin("disable-box", "pal-box")
	e.startWith(m.Code, "pal-box", "", pal.OwnerKey).wantError(t, http.StatusForbidden, "box is disabled")
	e.startWith(e.invite(), "pal-box", "", pal.OwnerKey).want(t, http.StatusOK)
}

// TestDisabledFriendFreesThePlace: a new box that the steward disables before its first call is off the
// network, so it holds its inviter's place no longer.
func TestDisabledFriendFreesThePlace(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	e.joined(e.make().Code, "pal-box", "", "")
	e.joined(e.invite(), "ref-box", "kk-box", "")
	e.wantRoom("before", 2, "")
	e.mustAdmin("disable-box", "pal-box")
	e.mustAdmin("disable-box", "ref-box")
	e.wantRoom("after", 3, "")
	for _, b := range e.list("kk-box", e.key).Brought {
		if !b.Left || b.HoldsPlace {
			t.Errorf("brought %+v", b)
		}
	}
}

// TestVoidInvitesSaysWhereTheBoxStands: the steward reads whether the box may make new ones.
func TestVoidInvitesSaysWhereTheBoxStands(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	if out := e.mustAdmin("void-invites", "kk-box"); !strings.Contains(out, "may make new ones") {
		t.Errorf("a box with its right: %q", out)
	}
	e.mustAdmin("invites-off", "kk-box")
	if out := e.mustAdmin("void-invites", "kk-box"); !strings.Contains(out, "makes no more") || strings.Contains(out, "may make new ones") {
		t.Errorf("a stopped box: %q", out)
	}
}
