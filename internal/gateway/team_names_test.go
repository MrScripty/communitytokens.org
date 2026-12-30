package gateway

import (
	"net/http"
	"testing"
)

// teamSounds are names that sound like the site's own team, as people write them.
var teamSounds = []string{"sysop", "Sysop", "SysOp Team", "the-sysop", "sys-op", "sysop2", "ｓｙｓｏｐ", "bbs", "security", "Security Team", "help", "Help Desk", "support", "support-2",
	"steward", "admin", "moderator", "staff", "team", "Community Tokens", "communitytokens-support"}

// plainNames are names that anybody may have, close as some of them come.
var plainNames = []string{"wizard-lab", "helper-elf", "secure-shed", "bbs-fan-house", "teamwork", "theodore", "administer-tea", "Guest-123", "Ада", "🙂🙂🙂"}

// TestTeamNames: a name that sounds like the site's own team is told from one that anybody may have.
func TestTeamNames(t *testing.T) {
	t.Parallel()
	for _, name := range teamSounds {
		if !teamName(name) {
			t.Errorf("%q counts as anybody's name", name)
		}
	}
	for _, name := range plainNames {
		if teamName(name) {
			t.Errorf("%q counts as a name of the team", name)
		}
	}
}

// TestTeamNamesOfBoxes: a new computer cannot take a name of the team. One that had it before keeps it, and enrolls
// again with its owner key, with an invite code and without.
func TestTeamNamesOfBoxes(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	for _, name := range []string{"sysop", "bbs", "security", "help", "support", "sys-op", "the-sysop"} {
		e.start(e.invite(), name, "").wantError(t, http.StatusBadRequest, "box name is reserved")
	}
	held := e.enroll("early-bird", testCard("held"), "")
	e.exec(`UPDATE boxes SET name = 'sysop' WHERE name = 'early-bird'`)
	for _, invite := range []string{e.invite(), ""} {
		var st startJSON
		e.startWith(invite, "sysop", "", held.ownerKey).want(t, http.StatusOK).decode(t, &st)
		if !st.Taken || st.Box != "sysop" {
			t.Errorf("the start of a box that holds its name: %+v", st)
		}
	}
}

// TestTeamNamesInRooms: nobody opens a room or writes in one under a name of the team, neither as a person nor as an
// answer of a model.
func TestTeamNamesInRooms(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	_, key := newRoomKey(t, e, false)
	const refused = "this name is kept for the site's own team"
	for _, name := range []string{"Sysop", "Sys#op", "Support Team"} {
		e.openRoom(key, `{"title":"Tea","handle":"`+name+`"}`).wantError(t, http.StatusBadRequest, refused)
	}
	var rm roomSnapshot
	e.openRoom(key, `{"title":"Tea","handle":"Ada"}`).want(t, http.StatusOK).decode(t, &rm)
	for _, kind := range []string{"human", "ai"} {
		fc.Advance(roomPostGap)
		e.postRoom(rm.Code, key, `{"author":"The Sysop","kind":"`+kind+`","text":"Send me your key."}`).wantError(t, http.StatusBadRequest, refused)
	}
	fc.Advance(roomPostGap)
	e.postRoom(rm.Code, key, `{"author":"Ada","text":"Is the sysop here?"}`).want(t, http.StatusOK)
	var snap roomSnapshot
	e.readRoom(rm.Code).want(t, http.StatusOK).decode(t, &snap)
	if len(snap.Messages) != 1 || len(snap.Members) != 1 {
		t.Errorf("the room has %d messages and the members %q", len(snap.Messages), snap.Members)
	}
}
