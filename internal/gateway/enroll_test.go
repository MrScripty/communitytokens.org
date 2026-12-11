package gateway

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

type startJSON struct {
	Code          string    `json:"code"`
	BrowserSecret string    `json:"browser_secret"`
	ExpiresAt     time.Time `json:"expires_at"`
	Command       string    `json:"command"`
	Box           string    `json:"box"`
	Taken         bool      `json:"taken"`
}

type statusJSON struct {
	State   string `json:"state"`
	Machine *struct {
		Hostname string `json:"hostname"`
		Hardware struct {
			Chip     string `json:"chip"`
			MemoryGB int    `json:"memory_gb"`
		} `json:"hardware"`
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	} `json:"machine"`
}

type confirmJSON struct {
	Box      string `json:"box"`
	OwnerKey string `json:"owner_key"`
	Address  string `json:"address"`
}

type tokenJSON struct {
	Box   string `json:"box"`
	Token string `json:"token"`
}

// invite makes an invite as the admin CLI does and returns it.
func (e *gwEnv) invite() string {
	e.t.Helper()
	inv := strings.TrimSpace(e.mustAdmin("invite", "for a test"))
	if inv == "" || strings.Contains(inv, " ") {
		e.t.Fatalf("invite output %q", inv)
	}
	return inv
}

func (e *gwEnv) start(invite, box, display string) apiResp {
	e.t.Helper()
	return e.do("POST", "/api/enroll/start", map[string]string{"invite": invite, "box": box, "display_name": display})
}

func (e *gwEnv) redeem(code string, card *proto.Card) apiResp {
	e.t.Helper()
	return e.do("POST", "/api/enroll/redeem", map[string]any{"code": code, "card": card})
}

func (e *gwEnv) status(code, browser string) apiResp {
	e.t.Helper()
	return e.do("GET", "/api/enroll/status?code="+url.QueryEscape(code), nil, "X-Browser-Secret", browser)
}

func (e *gwEnv) confirm(code, browser string) apiResp {
	e.t.Helper()
	return e.do("POST", "/api/enroll/confirm", map[string]string{"code": code}, "X-Browser-Secret", browser)
}

func (e *gwEnv) token(code, redeem string) apiResp {
	e.t.Helper()
	return e.do("GET", "/api/enroll/token?code="+url.QueryEscape(code), nil, "X-Redeem-Secret", redeem)
}

type enrolled struct {
	invite, code, browser, redeem, ownerKey, token string
	started                                        startJSON
}

// begin starts and redeems an enrollment for box with card.
func (e *gwEnv) begin(box string, card proto.Card, display string) enrolled {
	e.t.Helper()
	var en enrolled
	en.invite = e.invite()
	e.start(en.invite, box, display).want(e.t, 200).decode(e.t, &en.started)
	en.code, en.browser = en.started.Code, en.started.BrowserSecret
	var rd struct {
		RedeemSecret string `json:"redeem_secret"`
	}
	e.redeem(en.code, &card).want(e.t, 200).decode(e.t, &rd)
	en.redeem = rd.RedeemSecret
	return en
}

// enroll runs the whole enrollment for box with card: start, redeem, confirm, token.
func (e *gwEnv) enroll(box string, card proto.Card, display string) enrolled {
	e.t.Helper()
	en := e.begin(box, card, display)
	var c confirmJSON
	e.confirm(en.code, en.browser).want(e.t, 200).decode(e.t, &c)
	en.ownerKey = c.OwnerKey
	var tk tokenJSON
	e.token(en.code, en.redeem).want(e.t, 200).decode(e.t, &tk)
	if tk.Box != box || tk.Token == "" {
		e.t.Fatalf("token %+v", tk)
	}
	en.token = tk.Token
	return en
}

func TestEnrollHappyPath(t *testing.T) {
	e := newGatewayEnv(t, nil)
	inv := e.invite()
	before := time.Now()
	var st startJSON
	e.start(inv, "sevslaptop", "Sev's laptop").want(t, 200).decode(t, &st)
	if len(st.Code) != 52 || !strings.HasPrefix(st.BrowserSecret, "cts_") || st.Box != "sevslaptop" || st.Taken {
		t.Fatalf("start %+v", st)
	}
	if st.Command != "curl -fsSL https://communitytokens.org/install.sh | sh -s -- "+st.Code {
		t.Fatalf("command %q", st.Command)
	}
	if d := st.ExpiresAt.Sub(before); d < 9*time.Minute || d > 11*time.Minute {
		t.Fatalf("expires in %v", d)
	}

	var s statusJSON
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.State != "waiting" || s.Machine != nil {
		t.Fatalf("status before redeem %+v", s)
	}

	card := testCard("sevs-mbp")
	var rd struct {
		RedeemSecret string `json:"redeem_secret"`
	}
	e.redeem(st.Code, &card).want(t, 200).decode(t, &rd)
	if !strings.HasPrefix(rd.RedeemSecret, "cts_") {
		t.Fatalf("redeem %+v", rd)
	}
	s = statusJSON{}
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.State != "redeemed" || s.Machine == nil || s.Machine.Hostname != "sevs-mbp" ||
		s.Machine.Hardware.Chip != "Apple M4 Max" || s.Machine.Hardware.MemoryGB != 48 ||
		len(s.Machine.Models) != 1 || s.Machine.Models[0].Name != "qwen4:35b-a3b" {
		t.Fatalf("status after redeem %+v", s)
	}
	e.token(st.Code, rd.RedeemSecret).want(t, 202) // until Confirm

	var c confirmJSON
	e.confirm(st.Code, st.BrowserSecret).want(t, 200).decode(t, &c)
	if c.Box != "sevslaptop" || !keyRE.MatchString(c.OwnerKey) || c.Address != "https://sevslaptop.communitytokens.org" {
		t.Fatalf("confirm %+v", c)
	}
	// Ruling 12: the owner key is issued at Confirm, for this box.
	k, err := e.st.KeyByHash(hashSecret(c.OwnerKey))
	if err != nil || k.OwnerBox != "sevslaptop" || k.Label != c.OwnerKey[4:10] || k.Disabled {
		t.Fatalf("owner key %+v %v", k, err)
	}
	b, err := e.st.GetBox("sevslaptop")
	if err != nil || b.OwnerKeyID != k.ID || b.MachineID != machineID(card) || b.DisplayName != "Sev's laptop" || b.TokenHash != "" {
		t.Fatalf("box %+v %v", b, err)
	}
	s = statusJSON{}
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.State != "confirmed" {
		t.Fatalf("status after confirm %+v", s)
	}

	var tk tokenJSON
	e.token(st.Code, rd.RedeemSecret).want(t, 200).decode(t, &tk)
	if tk.Box != "sevslaptop" || !strings.HasPrefix(tk.Token, "ctt_") {
		t.Fatalf("token %+v", tk)
	}
	if b, _ := e.st.GetBox("sevslaptop"); b.TokenHash != hashSecret(tk.Token) {
		t.Fatal("box token hash not stored")
	}
	e.token(st.Code, rd.RedeemSecret).wantError(t, 410, "already collected")
	e.connectCard("sevslaptop", tk.Token, true, &card) // the box goes live with its token

	in, err := e.st.GetInvite(hashSecret(inv))
	if err != nil || in.UsedAt == nil {
		t.Fatalf("invite %+v %v", in, err)
	}
	e.start(inv, "another", "").wantError(t, 403, "invite already used")

	// Only hashes are stored: no secret appears anywhere in the database files.
	var dbBytes []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(e.dbPath + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		dbBytes = append(dbBytes, b...)
	}
	for name, secret := range map[string]string{"invite": inv, "code": st.Code, "browser secret": st.BrowserSecret,
		"redeem secret": rd.RedeemSecret, "owner key": c.OwnerKey, "box token": tk.Token} {
		if bytes.Contains(dbBytes, []byte(secret)) || bytes.Contains(dbBytes, []byte(strings.ToUpper(secret))) {
			t.Errorf("%s stored in plain text", name)
		}
	}
}

func TestEnrollNeedsBrowserSecret(t *testing.T) {
	e := newGatewayEnv(t, nil)
	en := e.begin("sevslaptop", testCard("sevs-mbp"), "")
	e.do("POST", "/api/enroll/confirm", map[string]string{"code": en.code}).wantError(t, 403, "browser secret")
	e.confirm(en.code, "wrong").wantError(t, 403, "browser secret")
	e.confirm(en.code, en.redeem).wantError(t, 403, "browser secret") // the agent's secret is not the browser's
	e.do("GET", "/api/enroll/status?code="+en.code, nil).wantError(t, 403, "browser secret")
	e.status(en.code, en.redeem).wantError(t, 403, "browser secret")
	if b, err := e.st.GetBox("sevslaptop"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("box created without Confirm: %+v %v", b, err)
	}
	e.token(en.code, en.redeem).want(t, 202)
	e.confirm(en.code, en.browser).want(t, 200)
}

func TestEnrollExpires(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("sevs-mbp")

	var st startJSON
	e.start(e.invite(), "sevslaptop", "").want(t, 200).decode(t, &st)
	if !st.ExpiresAt.Equal(fc.Now().Add(10 * time.Minute)) {
		t.Fatalf("expires %v", st.ExpiresAt)
	}
	fc.Advance(10 * time.Minute)
	e.redeem(st.Code, &card).wantError(t, 410, "expired")
	var s statusJSON
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.State != "expired" {
		t.Fatalf("status %+v", s)
	}

	// Redeemed but not confirmed in time.
	en := e.begin("sevslaptop", card, "")
	fc.Advance(10 * time.Minute)
	e.confirm(en.code, en.browser).wantError(t, 410, "expired")
	e.token(en.code, en.redeem).wantError(t, 410, "expired")

	// Confirmed just in time: the agent has another 10 minutes to collect its token.
	en = e.begin("sevslaptop", card, "")
	fc.Advance(9 * time.Minute)
	e.confirm(en.code, en.browser).want(t, 200)
	fc.Advance(9 * time.Minute)
	e.token(en.code, en.redeem).want(t, 200)

	// Confirmed, token never collected within the window.
	en = e.begin("sevslaptop", card, "")
	e.confirm(en.code, en.browser).want(t, 200)
	fc.Advance(10 * time.Minute)
	e.token(en.code, en.redeem).wantError(t, 410, "expired")
}

func TestEnrollStates(t *testing.T) {
	e := newGatewayEnv(t, nil)
	card := testCard("sevs-mbp")
	inv := e.invite()
	var st startJSON
	e.start(inv, "sevslaptop", "").want(t, 200).decode(t, &st)

	e.token(st.Code, "anything").wantError(t, 403, "redeem secret") // nothing redeemed yet
	e.confirm(st.Code, st.BrowserSecret).wantError(t, 409, "waiting")
	e.redeem(st.Code, nil).wantError(t, 400, "card")
	noModels := card
	noModels.Models = nil
	e.redeem(st.Code, &noModels).wantError(t, 400, "model")
	noHost := card
	noHost.Hostname = ""
	e.redeem(st.Code, &noHost).wantError(t, 400, "hostname")

	var rd struct {
		RedeemSecret string `json:"redeem_secret"`
	}
	e.redeem(st.Code, &card).want(t, 200).decode(t, &rd)
	e.redeem(st.Code, &card).wantError(t, 409, "already used")
	e.token(st.Code, st.BrowserSecret).wantError(t, 403, "redeem secret")
	e.token(st.Code, rd.RedeemSecret).want(t, 202)
	var c confirmJSON
	e.confirm(st.Code, st.BrowserSecret).want(t, 200).decode(t, &c)
	r := e.confirm(st.Code, st.BrowserSecret)
	r.wantError(t, 409, "already confirmed")
	if bytes.Contains(r.body, []byte("ctk_")) {
		t.Fatal("owner key returned twice")
	}
	e.token(st.Code, rd.RedeemSecret).want(t, 200)
	e.token(st.Code, rd.RedeemSecret).wantError(t, 410, "already collected")

	for _, r := range []apiResp{e.redeem("nope", &card), e.status("nope", "x"), e.confirm("nope", "x"), e.token("nope", "x")} {
		r.wantError(t, 404, "unknown enrollment code")
	}

	e.start("not-an-invite", "abc", "").wantError(t, 403, "invalid invite")
	e.start("", "abc", "").wantError(t, 403, "invalid invite")
	e.do("POST", "/api/enroll/start", "not an object").want(t, 400)

	// One invite, two enrollments: the first Confirm uses it.
	inv = e.invite()
	var a, b startJSON
	e.start(inv, "box-a", "").want(t, 200).decode(t, &a)
	e.start(strings.ToUpper(" "+inv+" "), "box-b", "").want(t, 200).decode(t, &b) // typed by hand
	e.redeem(a.Code, &card).want(t, 200)
	other := testCard("other-host")
	e.redeem(b.Code, &other).want(t, 200)
	e.confirm(a.Code, a.BrowserSecret).want(t, 200)
	e.confirm(b.Code, b.BrowserSecret).wantError(t, 409, "invite already used")
	if _, err := e.st.GetBox("box-b"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("box-b created: %v", err)
	}
}

func TestBoxNameRules(t *testing.T) {
	e := newGatewayEnv(t, nil)
	inv := e.invite()
	for name, rule := range map[string]string{
		"ab":                    "3 to 32 characters",
		strings.Repeat("a", 33): "3 to 32 characters",
		"Sev":                   "lowercase letters, digits and hyphens",
		"a--":                   "start and end with a letter or digit",
		"-ab":                   "start and end with a letter or digit",
		"sev laptop":            "lowercase letters, digits and hyphens",
		"www":                   "reserved",
		"api":                   "reserved",
		"admin":                 "reserved",
		"mail":                  "reserved",
		"dl":                    "3 to 32 characters",
		"agent":                 "reserved",
		"status":                "reserved",
	} {
		r := e.start(inv, name, "")
		if r.status != 400 {
			t.Errorf("%q: %d %s", name, r.status, r.body)
			continue
		}
		if msg := errMessage(t, string(r.body)); !strings.Contains(msg, rule) {
			t.Errorf("%q: message %q does not name the rule %q", name, msg, rule)
		}
	}
	for _, name := range []string{"abc", "a-b", "sevslaptop", "test-e2e", strings.Repeat("a", 32), "4090-rig"} {
		e.start(inv, name, "").want(t, 200)
	}

	// A taken name: start says so; another machine cannot redeem or confirm it.
	e.enroll("sevslaptop", testCard("sevs-mbp"), "")
	var st startJSON
	e.start(e.invite(), "sevslaptop", "").want(t, 200).decode(t, &st)
	if !st.Taken {
		t.Fatalf("start on a taken name %+v", st)
	}
	stranger := testCard("strangers-pc")
	e.redeem(st.Code, &stranger).wantError(t, 409, "box name is taken")
	var s statusJSON
	e.status(st.Code, st.BrowserSecret).want(t, 200).decode(t, &s)
	if s.State != "waiting" { // a stranger's redeem does not spend the producer's code
		t.Fatalf("status %+v", s)
	}

	// Two new enrollments race for one free name: the second Confirm finds it taken.
	a := e.begin("free-name", testCard("host-a"), "")
	b := e.begin("free-name", testCard("host-b"), "")
	e.confirm(a.code, a.browser).want(t, 200)
	e.confirm(b.code, b.browser).wantError(t, 409, "box name is taken")
}

func TestMachineID(t *testing.T) {
	base := testCard("sevs-mbp")
	id := machineID(base)
	if len(id) != 64 {
		t.Fatalf("id %q", id)
	}
	same := []func(*proto.Card){
		func(c *proto.Card) { c.Hardware.GPU = "other" },
		func(c *proto.Card) { c.Hardware.GPUCores = 32 },
		func(c *proto.Card) { c.Hardware.Arch = "amd64" },
		func(c *proto.Card) { c.Models = append(c.Models, proto.Model{Name: "qwen2.5:0.5b"}) },
		func(c *proto.Card) { c.AgentVersion = "0.2.0" },
		func(c *proto.Card) { c.Engine = proto.EngineInfo{Name: "lmstudio", Version: "1.2.6"} },
	}
	for i, f := range same {
		c := testCard("sevs-mbp")
		f(&c)
		if machineID(c) != id {
			t.Errorf("change %d changed the machine id", i)
		}
	}
	differ := []func(*proto.Card){
		func(c *proto.Card) { c.Hostname = "sevs-mbp-2" },
		func(c *proto.Card) { c.Hardware.Chip = "Apple M4 Pro" },
		func(c *proto.Card) { c.Hardware.MemoryGB = 64 },
		func(c *proto.Card) { c.Hardware.OS = "macOS 26.2" },
		func(c *proto.Card) { c.Hostname, c.Hardware.Chip = "sevs-mbpApple", "M4 Max" }, // no ambiguity at the seams
	}
	for i, f := range differ {
		c := testCard("sevs-mbp")
		f(&c)
		if machineID(c) == id {
			t.Errorf("change %d kept the machine id", i)
		}
	}
}

func TestReenrollSameMachine(t *testing.T) {
	e := newGatewayEnv(t, nil)
	card := testCard("sevs-mbp")
	first := e.enroll("sevslaptop", card, "Sev's laptop")
	old := e.connectCard("sevslaptop", first.token, true, &card)
	box0, _ := e.st.GetBox("sevslaptop")
	owner0, _ := e.st.KeyByHash(hashSecret(first.ownerKey))
	e.insertUsage("sevslaptop", owner0.ID, 200, intp(10), intp(20))
	e.insertUsage("sevslaptop", "k-consumer", 200, intp(1), intp(2))

	// Same machine, new models and agent version.
	again := testCard("sevs-mbp")
	again.Models = append(again.Models, proto.Model{Name: "qwen2.5:0.5b"})
	again.AgentVersion = "0.1.1"
	second := e.begin("sevslaptop", again, "Sev's MacBook")
	if !second.started.Taken {
		t.Fatal("start did not say the name is taken")
	}
	var c confirmJSON
	e.confirm(second.code, second.browser).want(t, 200).decode(t, &c)
	select { // Confirm revokes the old token, so its connection ends now
	case <-old.done:
	case <-time.After(5 * time.Second):
		t.Fatal("old connection kept")
	}
	var tk tokenJSON
	e.token(second.code, second.redeem).want(t, 200).decode(t, &tk)

	box1, err := e.st.GetBox("sevslaptop")
	if err != nil || !box1.CreatedAt.Equal(box0.CreatedAt) || box1.OwnerKeyID != box0.OwnerKeyID ||
		box1.MachineID != box0.MachineID || box1.DisplayName != "Sev's MacBook" || !strings.Contains(box1.CardJSON, "qwen2.5:0.5b") {
		t.Fatalf("box %+v %v (was %+v)", box1, err, box0)
	}
	owner1, err := e.st.KeyByHash(hashSecret(c.OwnerKey))
	if err != nil || owner1.ID != owner0.ID || owner1.OwnerBox != "sevslaptop" || owner1.Label != c.OwnerKey[4:10] {
		t.Fatalf("owner key %+v %v (was %+v)", owner1, err, owner0)
	}
	if _, err := e.st.KeyByHash(hashSecret(first.ownerKey)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old owner key still works: %v", err)
	}
	if rows, _ := e.st.ListUsage("sevslaptop"); len(rows) != 2 {
		t.Fatalf("usage rows %d", len(rows))
	}
	var card1 cardJSON
	e.do("GET", "/api/boxes/sevslaptop", nil).want(t, 200).decode(t, &card1)
	if card1.Usage.Requests != 2 || len(card1.Models) != 2 {
		t.Fatalf("card after re-enrolling %+v", card1)
	}
	if tk.Token == first.token {
		t.Fatal("same box token issued again")
	}
	if _, resp, err := e.dialAgent(first.token); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("old token: %v %v", resp, err)
	}
	a := e.connectCard("sevslaptop", tk.Token, true, &again)

	// Re-enrolling with no display name keeps the one the box has.
	third := e.enroll("sevslaptop", again, "")
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("connection on the replaced token kept")
	}
	if b, _ := e.st.GetBox("sevslaptop"); b.DisplayName != "Sev's MacBook" || b.TokenHash != hashSecret(third.token) {
		t.Fatalf("display name after an empty one: %+v", b)
	}
	// A new box with no display name shows its name.
	e.enroll("plain-box", testCard("plain-host"), "")
	if b, _ := e.st.GetBox("plain-box"); b.DisplayName != "plain-box" {
		t.Fatalf("default display name %q", b.DisplayName)
	}

	// A different machine cannot take the name.
	var st startJSON
	e.start(e.invite(), "sevslaptop", "").want(t, 200).decode(t, &st)
	moved := testCard("sevs-new-mbp")
	e.redeem(st.Code, &moved).wantError(t, 409, "box name is taken")
}

// TestReleaseName: release-name deletes the box and its token and keeps its usage rows (ruling 10).
func TestReleaseName(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	a := e.connectCard("sevslaptop", en.token, true, &card)
	owner, _ := e.st.KeyByHash(hashSecret(en.ownerKey))
	e.insertUsage("sevslaptop", owner.ID, 200, intp(10), intp(20))
	e.insertUsage("sevslaptop", "k-consumer", 200, nil, nil)

	e.mustAdmin("release-name", "sevslaptop")
	if _, err := e.st.GetBox("sevslaptop"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("box kept: %v", err)
	}
	if _, err := e.st.BoxByTokenHash(hashSecret(en.token)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("token kept: %v", err)
	}
	if rows, _ := e.st.ListUsage("sevslaptop"); len(rows) != 2 {
		t.Fatalf("usage rows %d", len(rows))
	}
	if k, _ := e.st.GetKey(owner.ID); k.OwnerBox != "" {
		t.Fatalf("released owner key keeps owner priority: %+v", k)
	}
	if cs, _ := e.st.ListConnections("sevslaptop"); len(cs) != 0 {
		t.Fatalf("connection history kept: %+v", cs)
	}
	// The serving process drops the released box's agent at its next heartbeat.
	waitFor(t, "heartbeat timer", func() bool { return fc.Pending() == 1 })
	fc.Advance(15 * time.Second)
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("released box still connected")
	}
	req, _ := http.NewRequest("GET", e.internal.URL+"/internal/tls-ask?domain=sevslaptop.communitytokens.org", nil)
	if got := doReq(t, req).status; got != 404 {
		t.Fatalf("tls-ask for a released name: %d", got)
	}

	// Another machine can now enroll the name; its card starts with no history.
	next := e.enroll("sevslaptop", testCard("someone-else"), "")
	k, err := e.st.KeyByHash(hashSecret(next.ownerKey))
	if err != nil || k.ID == owner.ID || k.OwnerBox != "sevslaptop" {
		t.Fatalf("new owner key %+v %v", k, err)
	}
	fc.Advance(time.Second)
	var c cardJSON
	e.do("GET", "/api/boxes/sevslaptop", nil).want(t, 200).decode(t, &c)
	if c.Usage.Requests != 0 || c.HoursOnline != 0 {
		t.Fatalf("new box shows the released box's history: %+v", c)
	}
	if _, err := e.admin("release-name", "nobody"); err == nil {
		t.Fatal("released an unknown name")
	}
}

// TestHeartbeatDropsRevokedToken: a connection on a token that re-enrollment replaced ends at the
// next heartbeat, even when Confirm's own drop missed it.
func TestHeartbeatDropsRevokedToken(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	a := e.connectCard("sevslaptop", en.token, true, &card)
	again := e.begin("sevslaptop", card, "")
	key := newKey() // confirmed in the store directly, so nothing drops the connection at Confirm
	if _, err := e.st.ConfirmEnrollment(store.Confirm{Code: hashSecret(again.code), MachineID: machineID(card),
		OwnerKey:   store.Key{ID: newKeyID(), Label: keyLabel(key), Hash: hashSecret(key), CreatedAt: fc.Now()},
		TokenUntil: fc.Now().Add(enrollTTL), Now: fc.Now()}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.done:
		t.Fatal("dropped before the heartbeat")
	case <-time.After(50 * time.Millisecond):
	}
	waitFor(t, "heartbeat timer", func() bool { return fc.Pending() == 1 })
	fc.Advance(15 * time.Second)
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("connection on a revoked token kept")
	}
}
