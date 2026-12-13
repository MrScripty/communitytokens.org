package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// TestPeerVouchingAndVouchedOnly exercises the full zero-PII peer vouching lifecycle:
// owner-key authentication, reserved steward name, self-vouch rejection, consumer-key vouching by
// public label, ambiguous label rejection, card vouches count and vouched_only flag, Proxy 403
// gating for unvouched keys, revocation, disabled-voucher invalidation, and admin CLI commands.
func TestPeerVouchingAndVouchedOnly(t *testing.T) {
	e := newGatewayEnv(t, nil, func(g *Gateway) { g.Chat = echoChat })
	if !reservedNames[store.VoucherSteward] {
		t.Fatal("steward must be a reserved box name")
	}

	aliceCard := testCard("alice-host")
	aliceEn := e.enroll("alice", aliceCard, "Alice Rig")

	bobCard := testCard("bob-host")
	bobCard.VouchedOnly = true
	bobEn := e.enroll("bob", bobCard, "Bob Vouched Rig")

	// Connect bob in --vouched-only mode.
	bobConn := e.connectCard("bob", bobEn.token, true, &bobCard)
	defer func() { _ = bobConn.ws.CloseNow() }()

	// Issue consumer keys, including a unique public ledger label and a colliding label pair.
	now := time.Now().UTC()
	e.addKey("key_unvouched", "ctk_unvouched", "", false)
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_friend", Label: "fr1234", Hash: hashSecret("ctk_friend_key"), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_dup_a", Label: "dup888", Hash: hashSecret("ctk_dup_a"), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_dup_b", Label: "dup888", Hash: hashSecret("ctk_dup_b"), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	e.addKey("key_disabled", "ctk_disabled_key", "", true)

	postJSON := func(path, bearerKey, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		if bearerKey != "" {
			r.Header.Set("Authorization", "Bearer "+bearerKey)
		}
		return e.serve(r)
	}

	// 1. Regular consumer keys cannot vouch (403); missing key is 401.
	postJSON("/api/vouches", "", `{"subject_type":"box","subject_id":"bob"}`).wantError(t, 401, "invalid key")
	postJSON("/api/vouches", "ctk_unvouched", `{"subject_type":"box","subject_id":"bob"}`).wantError(t, 403, "only an enrolled box owner key can vouch")

	// 2. Self-vouching is refused for both own box and own owner key (400).
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"box","subject_id":"alice"}`).wantError(t, 400, "cannot vouch for your own box")
	aliceKey, err := e.st.KeyByHash(t.Context(), hashSecret(aliceEn.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"key","subject_id":"`+aliceKey.ID+`"}`).wantError(t, 400, "cannot vouch for your own key")

	// 3. Ambiguous 6-char public label returns 400 without leaking key ids; revoking non-existent vouch returns 404.
	ambResp := postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"key","subject_id":"dup888"}`)
	ambResp.wantError(t, 400, "multiple keys")
	if strings.Contains(string(ambResp.body), "key_dup_a") || strings.Contains(string(ambResp.body), "key_dup_b") {
		t.Fatalf("ambiguous label error leaked key ids: %s", string(ambResp.body))
	}
	postJSON("/api/vouches/revoke", aliceEn.ownerKey, `{"subject_type":"box","subject_id":"bob"}`).wantError(t, 404, "vouch not found")

	// 4. Alice vouches for Bob's box (twice, idempotent) -> Bob's card reflects vouches=1 and vouched_only=true.
	var vr vouchResp
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"box","subject_id":"bob"}`).want(t, 200).decode(t, &vr)
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"box","subject_id":"bob"}`).want(t, 200).decode(t, &vr)
	if vr.Count != 1 || !slices.Equal(vr.Vouchers, []string{"alice"}) {
		t.Fatalf("box vouch resp: %+v", vr)
	}
	var bobView cardView
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/boxes/bob", nil)
	r.Host = "communitytokens.org"
	e.serve(r).want(t, 200).decode(t, &bobView)
	if bobView.Vouches != 1 || !bobView.VouchedOnly {
		t.Fatalf("bob card: vouches=%d vouched_only=%v", bobView.Vouches, bobView.VouchedOnly)
	}

	// 5. Unvouched consumer key is refused with 403 on Bob's --vouched-only box.
	chat := chatBody("qwen4:35b-a3b", "hello", false)
	if res := e.post("bob", "ctk_unvouched", chat); res.status != 403 || !strings.Contains(res.body, "This box takes vouched keys and box owners only.") {
		t.Fatalf("unvouched caller: got %d %s, want 403", res.status, res.body)
	}

	// 6. Active enrolled box owner (Alice) is allowed on Bob's --vouched-only box.
	ch := e.postAsync("bob", aliceEn.ownerKey, chat)
	bobConn.answer(bobConn.nextReq().ID, "welcome alice")
	if res := recv(t, ch); res.status != 200 {
		t.Fatalf("owner caller on vouched-only box: %d %s", res.status, res.body)
	}

	// 7. Alice vouches for friend's consumer key by its 6-char public ledger label -> friend is allowed on Bob's box.
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"key","subject_id":"fr1234"}`).want(t, 200).decode(t, &vr)
	if vr.Count != 1 || !slices.Equal(vr.Vouchers, []string{"alice"}) {
		t.Fatalf("key vouch resp: %+v", vr)
	}
	ch = e.postAsync("bob", "ctk_friend_key", chat)
	bobConn.answer(bobConn.nextReq().ID, "welcome friend")
	if res := recv(t, ch); res.status != 200 {
		t.Fatalf("vouched consumer on vouched-only box: %d %s", res.status, res.body)
	}

	// 8. Public GET /api/vouches by label does not disclose internal key_id, and disabled keys return 404.
	getR := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/vouches?subject_type=key&subject_id=fr1234", nil)
	getR.Host = "communitytokens.org"
	e.serve(getR).want(t, 200).decode(t, &vr)
	if vr.SubjectID != "fr1234" || vr.Count != 1 || !slices.Equal(vr.Vouchers, []string{"alice"}) {
		t.Fatalf("GET /api/vouches: %+v", vr)
	}
	disR := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/vouches?subject_type=key&subject_id=key_disabled", nil)
	disR.Host = "communitytokens.org"
	e.serve(disR).wantError(t, 404, "unknown key")

	// 9. Disabling voucher box Alice immediately invalidates Alice's vouches and blocks Alice's owner key.
	if err := e.st.DisableBox(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if res := e.post("bob", "ctk_friend_key", chat); res.status != 403 || !strings.Contains(res.body, "This box takes vouched keys and box owners only.") {
		t.Fatalf("after disabling voucher box alice: got %d %s, want 403", res.status, res.body)
	}
	if res := e.post("bob", aliceEn.ownerKey, chat); res.status != 403 || !strings.Contains(res.body, "This box takes vouched keys and box owners only.") {
		t.Fatalf("disabled box owner on vouched-only box: got %d %s, want 403", res.status, res.body)
	}
	postJSON("/api/vouches", aliceEn.ownerKey, `{"subject_type":"box","subject_id":"bob"}`).wantError(t, 403, "box is disabled")

	// 10. Admin CLI steward vouch grants access, and revoke-vouch removes it (even revoking disabled alice's vouch works).
	var out bytes.Buffer
	if err := Admin(t.Context(), e.st, []string{"revoke-vouch", "key", "fr1234", "alice"}, &out); err != nil {
		t.Fatalf("admin revoke-vouch for disabled voucher box: %v", err)
	}
	out.Reset()
	if err := Admin(t.Context(), e.st, []string{"vouch", "key", "fr1234"}, &out); err != nil {
		t.Fatalf("admin vouch: %v", err)
	}
	if !strings.Contains(out.String(), "vouched key key_friend by steward") {
		t.Errorf("admin vouch output: %q", out.String())
	}
	ch = e.postAsync("bob", "ctk_friend_key", chat)
	bobConn.answer(bobConn.nextReq().ID, "welcome steward-vouched friend")
	if res := recv(t, ch); res.status != 200 {
		t.Fatalf("steward-vouched consumer: %d %s", res.status, res.body)
	}
	out.Reset()
	if err := Admin(t.Context(), e.st, []string{"revoke-vouch", "key", "fr1234"}, &out); err != nil {
		t.Fatalf("admin revoke-vouch: %v", err)
	}
	if res := e.post("bob", "ctk_friend_key", chat); res.status != 403 || !strings.Contains(res.body, "This box takes vouched keys and box owners only.") {
		t.Fatalf("after revoke: got %d %s, want 403", res.status, res.body)
	}
}

// TestVouchedOnlyRefusalNamesLabel: a vouched-only box refuses a caller without a vouch with a
// message that names the caller's own key label, which is public, and says how to get vouched. The
// key itself never comes back. A key without a label gets the same advice without one.
func TestVouchedOnlyRefusalNamesLabel(t *testing.T) {
	e := newGatewayEnv(t, nil, func(g *Gateway) { g.Chat = echoChat })
	bobCard := testCard("bob-host")
	bobCard.VouchedOnly = true
	bobEn := e.enroll("bob", bobCard, "Bob Vouched Rig")
	bobConn := e.connectCard("bob", bobEn.token, true, &bobCard)
	defer func() { _ = bobConn.ws.CloseNow() }()
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_stranger", Label: "ab2cde", Hash: hashSecret("ctk_ab2cdestrangerkey"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	e.addKey("key_nolabel", "ctk_nolabel", "", false)
	chat := chatBody("qwen4:35b-a3b", "hello", false)
	for _, tc := range []struct{ secret, want string }{
		{"ctk_ab2cdestrangerkey", "This box takes vouched keys and box owners only. Share your key's label, ab2cde, " +
			"with someone who runs a box and ask them to vouch for it."},
		{"ctk_nolabel", "This box takes vouched keys and box owners only. Share your key's label " +
			"with someone who runs a box and ask them to vouch for it."},
	} {
		res := e.post("bob", tc.secret, chat)
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(res.body), &body); err != nil {
			t.Fatalf("%s: answer %q is not JSON: %v", tc.secret, res.body, err)
		}
		if res.status != http.StatusForbidden || body.Error.Message != tc.want {
			t.Errorf("caller %s without a vouch: got %d %q, want 403 %q", tc.secret, res.status, body.Error.Message, tc.want)
		}
		if strings.Contains(res.body, tc.secret) {
			t.Errorf("the refusal echoes the key: %s", res.body)
		}
	}
}

// TestDisabledOwnerKeyVoidsVouches: ct-gateway admin disable-key on a voucher's owner key stops
// its vouches counting, so a consumer key it vouched for is refused on a vouched-only box, and
// re-enabling the key restores them.
func TestDisabledOwnerKeyVoidsVouches(t *testing.T) {
	e := newGatewayEnv(t, nil, func(g *Gateway) { g.Chat = echoChat })
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	bobCard := testCard("bob-host")
	bobCard.VouchedOnly = true
	bobEn := e.enroll("bob", bobCard, "Bob Vouched Rig")
	bobConn := e.connectCard("bob", bobEn.token, true, &bobCard)
	defer func() { _ = bobConn.ws.CloseNow() }()
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_friend", Label: "fr1234", Hash: hashSecret("ctk_friend_key"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	aliceKey, err := e.st.KeyByHash(t.Context(), hashSecret(aliceEn.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/vouches",
		strings.NewReader(`{"subject_type":"key","subject_id":"fr1234"}`))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+aliceEn.ownerKey)
	e.serve(r).want(t, 200)

	chat := chatBody("qwen4:35b-a3b", "hello", false)
	allowed := func(when string) {
		t.Helper()
		ch := e.postAsync("bob", "ctk_friend_key", chat)
		bobConn.answer(bobConn.nextReq().ID, "welcome friend")
		if res := recv(t, ch); res.status != 200 {
			t.Fatalf("%s: got %d %s, want 200", when, res.status, res.body)
		}
	}
	allowed("vouched by alice")

	var out bytes.Buffer
	if err := Admin(t.Context(), e.st, []string{"disable-key", aliceKey.ID}, &out); err != nil {
		t.Fatalf("admin disable-key: %v", err)
	}
	ch := e.postAsync("bob", "ctk_friend_key", chat)
	select {
	case res := <-ch:
		if res.status != 403 || !strings.Contains(res.body, "This box takes vouched keys and box owners only.") {
			t.Fatalf("after disabling alice's owner key: got %d %s, want 403", res.status, res.body)
		}
	case f := <-bobConn.reqs:
		bobConn.answer(f.ID, "relayed")
		res := recv(t, ch)
		t.Fatalf("after disabling alice's owner key: the call reached the box (%d), want 403", res.status)
	case <-time.After(5 * time.Second):
		t.Fatal("after disabling alice's owner key: no response")
	}

	// The admin has no enable-key, so the test re-enables the key in the database.
	e.exec(`UPDATE keys SET disabled=0 WHERE id=?`, aliceKey.ID)
	allowed("alice's owner key enabled again")
}

// TestVouchAnswersKeepKeyIDs: POST /api/vouches and POST /api/vouches/revoke answer a box owner
// who named a consumer key by its ledger label with that label, since a key id goes only to the
// operator and the key holder.
func TestVouchAnswersKeepKeyIDs(t *testing.T) {
	e := newGatewayEnv(t, nil)
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_friend", Label: "fr1234", Hash: hashSecret("ctk_friend_key"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/vouches", "/api/vouches/revoke"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path,
			strings.NewReader(`{"subject_type":"key","subject_id":" fr1234 "}`))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+aliceEn.ownerKey)
		resp := e.serve(r).want(t, 200)
		var vr vouchResp
		resp.decode(t, &vr)
		if vr.SubjectID != "fr1234" || strings.Contains(string(resp.body), "key_friend") {
			t.Errorf("%s answered %s, want subject_id fr1234 and no key id", path, resp.body)
		}
	}
}

// TestAdminVouchByDisabledOwnerKey: ct-gateway admin vouch refuses a BY box whose owner key is
// disabled, since that box's vouches do not count, and records nothing. Once the key is enabled
// again the same command records a vouch that counts.
func TestAdminVouchByDisabledOwnerKey(t *testing.T) {
	e := newGatewayEnv(t, nil)
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_friend", Label: "fr1234", Hash: hashSecret("ctk_friend_key"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	aliceKey, err := e.st.KeyByHash(t.Context(), hashSecret(aliceEn.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Admin(t.Context(), e.st, []string{"disable-key", aliceKey.ID}, &out); err != nil {
		t.Fatalf("admin disable-key: %v", err)
	}
	out.Reset()
	err = Admin(t.Context(), e.st, []string{"vouch", "key", "fr1234", "alice"}, &out)
	if err == nil || !strings.Contains(err.Error(), "owner key") {
		t.Fatalf("admin vouch BY a box whose owner key is disabled: got %v (%q), want an error naming the owner key", err, out.String())
	}

	// The admin has no enable-key, so the test re-enables the key in the database. A row left by
	// the refused command would count from here on.
	e.exec(`UPDATE keys SET disabled=0 WHERE id=?`, aliceKey.ID)
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectKey, "key_friend"); err != nil || n != 0 {
		t.Fatalf("after the refused vouch: key_friend count %d %v, want 0", n, err)
	}
	if err := Admin(t.Context(), e.st, []string{"vouch", "key", "fr1234", "alice"}, &out); err != nil {
		t.Fatalf("admin vouch BY alice with her owner key enabled: %v", err)
	}
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectKey, "key_friend"); err != nil || n != 1 {
		t.Fatalf("key_friend count %d %v, want 1", n, err)
	}
}

// TestMyVouches: GET /api/vouches/mine answers a box owner with the vouches their box has given
// that stand, newest first: each subject's type, the box name or the key's 6-character label, and
// when the vouch was given. It leaves out revoked vouches, other boxes' and the steward's vouches,
// and subjects that are disabled, and never answers a key id. A missing, unknown or disabled key
// gets 401, and so does a consumer key, which has no box to vouch with.
func TestMyVouches(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	bobEn := e.enroll("bob", testCard("bob-host"), "Bob Rig")
	e.enroll("carol", testCard("carol-host"), "Carol Rig")
	daveEn := e.enroll("dave", testCard("dave-host"), "Dave Rig")
	for _, k := range []store.Key{
		{ID: "key_friend", Label: "fr2345", Hash: hashSecret("ctk_fr2345friend")},
		{ID: "key_gone", Label: "go6789", Hash: hashSecret("ctk_go6789gone")},
		{ID: "key_off", Label: "of2345", Hash: hashSecret("ctk_of2345off")},
	} {
		k.CreatedAt = fc.Now()
		if err := e.st.InsertKey(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	e.addKey("key_consumer", "ctk_consumer", "", false)
	e.addKey("key_disabled", "ctk_disabled", "", true)

	post := func(path, bearerKey, typ, id string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path,
			strings.NewReader(`{"subject_type":"`+typ+`","subject_id":"`+id+`"}`))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearerKey)
		return e.serve(r)
	}
	mine := func(bearerKey string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/vouches/mine", nil)
		r.Host = "communitytokens.org"
		if bearerKey != "" {
			r.Header.Set("Authorization", "Bearer "+bearerKey)
		}
		return e.serve(r)
	}
	vouch := func(by, typ, id string) {
		t.Helper()
		post("/api/vouches", by, typ, id).want(t, http.StatusOK)
		fc.Advance(time.Minute)
	}
	t0 := fc.Now()
	vouch(aliceEn.ownerKey, "box", "bob")
	vouch(aliceEn.ownerKey, "key", "fr2345")
	vouch(aliceEn.ownerKey, "key", "go6789")
	vouch(aliceEn.ownerKey, "box", "carol")
	vouch(aliceEn.ownerKey, "key", "of2345")
	vouch(bobEn.ownerKey, "key", "fr2345")
	post("/api/vouches/revoke", aliceEn.ownerKey, "key", "go6789").want(t, http.StatusOK)
	if _, err := e.admin("vouch", "key", "fr2345"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DisableBox(t.Context(), "carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.admin("disable-key", "key_off"); err != nil {
		t.Fatal(err)
	}

	type given struct {
		SubjectType string    `json:"subject_type"`
		SubjectID   string    `json:"subject_id"`
		VouchedAt   time.Time `json:"vouched_at"`
	}
	var got struct {
		Voucher string  `json:"voucher"`
		Vouches []given `json:"vouches"`
	}
	resp := mine(aliceEn.ownerKey).want(t, http.StatusOK)
	resp.decode(t, &got)
	want := []given{{"key", "fr2345", t0.Add(time.Minute)}, {"box", "bob", t0}}
	if got.Voucher != "alice" || !slices.EqualFunc(got.Vouches, want, func(a, b given) bool {
		return a.SubjectType == b.SubjectType && a.SubjectID == b.SubjectID && a.VouchedAt.Equal(b.VouchedAt)
	}) {
		t.Errorf("alice's vouches: %s, want voucher alice and %+v", resp.body, want)
	}
	if strings.Contains(string(resp.body), "key_") {
		t.Errorf("GET /api/vouches/mine answered a key id: %s", resp.body)
	}

	// A box that has given no vouch gets an empty list.
	resp = mine(daveEn.ownerKey).want(t, http.StatusOK)
	if !strings.Contains(string(resp.body), `"vouches":[]`) {
		t.Errorf("dave's vouches: %s, want an empty list", resp.body)
	}

	mine("").wantError(t, http.StatusUnauthorized, "invalid key")
	mine("ctk_nobody").wantError(t, http.StatusUnauthorized, "invalid key")
	mine("ctk_disabled").wantError(t, http.StatusUnauthorized, "invalid key")
	mine("ctk_consumer").wantError(t, http.StatusUnauthorized, "only an enrolled box owner key can vouch")
}

// TestAdminRotateOwnerKey: ct-gateway admin rotate-owner-key issues a fresh ctk_ owner key for an
// active box, disables the previous owner key, preserves badges, box token and vouches given, and
// lets the new key vouch and view vouches right away while the old key is rejected with 401.
func TestAdminRotateOwnerKey(t *testing.T) {
	e := newGatewayEnv(t, nil)
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	e.mustAdmin("award", "alice", "eow-founder", "founder")
	e.addKey("key_friend", "ctk_fr3456friendkey", "", false)
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_friend", "alice", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	before, err := e.st.GetBox(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	beforeAwards, err := e.st.Awards(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Admin(t.Context(), e.st, []string{"rotate-owner-key", "alice"}, &out); err != nil {
		t.Fatalf("rotate-owner-key: %v", err)
	}
	newOwnerKey := strings.TrimSpace(out.String())
	if !keyRE.MatchString(newOwnerKey) || newOwnerKey == aliceEn.ownerKey {
		t.Fatalf("rotated owner key %q (old %q)", newOwnerKey, aliceEn.ownerKey)
	}

	// Box token, badges and prior vouches survive rotation.
	after, err := e.st.GetBox(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if after.TokenHash != before.TokenHash || after.OwnerKeyID == before.OwnerKeyID {
		t.Fatalf("box token/owner after rotate: before %+v, after %+v", before, after)
	}
	if afterAwards, err := e.st.Awards(t.Context(), "alice"); err != nil || !slices.Equal(afterAwards, beforeAwards) {
		t.Fatalf("alice awards after rotate: got %+v (%v), want %+v", afterAwards, err, beforeAwards)
	}
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectKey, "key_friend"); err != nil || n != 1 {
		t.Fatalf("alice's prior vouch count = %d %v, want 1", n, err)
	}

	// Old owner key is immediately rejected; new owner key can list and add vouches.
	req := func(method, path, bearer, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		return e.serve(r)
	}
	req(http.MethodGet, "/api/vouches/mine", aliceEn.ownerKey, "").wantError(t, http.StatusUnauthorized, "invalid key")
	req(http.MethodPost, "/api/vouches", aliceEn.ownerKey, `{"subject_type":"key","subject_id":"fr3456"}`).wantError(t, http.StatusUnauthorized, "invalid key")

	req(http.MethodGet, "/api/vouches/mine", newOwnerKey, "").want(t, http.StatusOK)
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_second", Label: "se7890", Hash: hashSecret("ctk_se7890secondkey"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	req(http.MethodPost, "/api/vouches", newOwnerKey, `{"subject_type":"key","subject_id":"se7890"}`).want(t, http.StatusOK)

	// Error cases: unknown box, disabled box, missing argument, broken output writer.
	if err := Admin(t.Context(), e.st, []string{"rotate-owner-key", "nobody"}, &out); err == nil || !strings.Contains(err.Error(), "no box") {
		t.Fatalf("unknown box: %v", err)
	}
	if err := Admin(t.Context(), e.st, []string{"rotate-owner-key"}, &out); err == nil {
		t.Fatal("missing argument succeeded")
	}
	if err := Admin(t.Context(), e.st, []string{"rotate-owner-key", "alice"}, failingWriter{}); err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("failing writer: %v", err)
	}
	e.mustAdmin("disable-box", "alice")
	if err := Admin(t.Context(), e.st, []string{"rotate-owner-key", "alice"}, &out); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled box: %v", err)
	}
}

// TestAgentRotateOwnerKey: POST /api/agent/rotate-owner-key lets an enrolled box rotate its own
// owner key using its ctb_ box token (no admin and no previous owner key needed). The old owner
// key is disabled at once, badges and prior vouches survive, and the new owner key can vouch right
// away. Consumer keys, owner keys, mismatched box names, disabled boxes and box-host calls fail.
func TestAgentRotateOwnerKey(t *testing.T) {
	e := newGatewayEnv(t, nil)
	aliceEn := e.enroll("alice", testCard("alice-host"), "Alice Rig")
	e.mustAdmin("award", "alice", "eow-founder", "founder")
	if err := e.st.InsertKey(t.Context(), store.Key{
		ID: "key_friend", Label: "fr9012", Hash: hashSecret("ctk_fr9012friendkey"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_friend", "alice", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	before, err := e.st.GetBox(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	beforeAwards, err := e.st.Awards(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}

	call := func(host, bearer, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/agent/rotate-owner-key", strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return e.serve(r)
	}

	// Rejects missing token, consumer key, owner key (must be box token), wrong box name, and box host.
	call("communitytokens.org", "", `{"box":"alice"}`).wantError(t, http.StatusUnauthorized, "invalid box token")
	call("communitytokens.org", "ctk_fr9012friendkey", `{"box":"alice"}`).wantError(t, http.StatusUnauthorized, "invalid box token")
	call("communitytokens.org", aliceEn.ownerKey, `{"box":"alice"}`).wantError(t, http.StatusUnauthorized, "invalid box token")
	call("communitytokens.org", aliceEn.token, `{"box":"other"}`).wantError(t, http.StatusBadRequest, "box name")
	call("communitytokens.org", aliceEn.token, `{}`).wantError(t, http.StatusBadRequest, "box name")
	call("alice.communitytokens.org", aliceEn.token, `{"box":"alice"}`).want(t, http.StatusNotFound)

	// Valid box token rotates the owner key without needing the old owner key.
	resp := call("communitytokens.org", aliceEn.token, `{"box":"alice"}`).want(t, http.StatusOK)
	if cc := resp.hdr.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var got struct {
		Box      string `json:"box"`
		OwnerKey string `json:"owner_key"`
		Label    string `json:"label"`
	}
	resp.decode(t, &got)
	if got.Box != "alice" || !keyRE.MatchString(got.OwnerKey) || got.OwnerKey == aliceEn.ownerKey || got.Label != got.OwnerKey[4:10] {
		t.Fatalf("rotate response = %+v (old %q)", got, aliceEn.ownerKey)
	}

	// Box token, badges and prior vouches survive rotation.
	after, err := e.st.GetBox(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if after.TokenHash != before.TokenHash || after.OwnerKeyID == before.OwnerKeyID {
		t.Fatalf("box after agent rotate: before %+v, after %+v", before, after)
	}
	if afterAwards, err := e.st.Awards(t.Context(), "alice"); err != nil || !slices.Equal(afterAwards, beforeAwards) {
		t.Fatalf("alice awards after rotate: got %+v (%v), want %+v", afterAwards, err, beforeAwards)
	}
	if n, err := e.st.CountActiveVouches(t.Context(), store.VouchSubjectKey, "key_friend"); err != nil || n != 1 {
		t.Fatalf("prior vouch count = %d %v, want 1", n, err)
	}

	// Old owner key is immediately rejected; new owner key can view and add vouches.
	vouchCall := func(method, path, bearer, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		return e.serve(r)
	}
	vouchCall(http.MethodGet, "/api/vouches/mine", aliceEn.ownerKey, "").wantError(t, http.StatusUnauthorized, "invalid key")
	vouchCall(http.MethodGet, "/api/vouches/mine", got.OwnerKey, "").want(t, http.StatusOK)

	// Disabled box cannot rotate its owner key.
	e.mustAdmin("disable-box", "alice")
	call("communitytokens.org", aliceEn.token, `{"box":"alice"}`).wantError(t, http.StatusForbidden, "disabled")
}
