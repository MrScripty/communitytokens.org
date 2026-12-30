package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestSessionKeyEnds verifies Issue #255: POST /api/keys with {"accept":true,"session":true}
// mints a 24-hour key whose expires_at is returned in RFC3339 UTC. The session key answers 200 at
// 23h59m and 401 ("session ended") at 24h on both a box host and the unified pool address
// (gateway.<domain>), while a permanent key still answers 200.
func TestSessionKeyEnds(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	fc := clockAt(t0)
	// Disable hub heartbeat so jumping the fake clock forward by 23h59m does not trip OfflineAfter.
	e := newGatewayEnv(t, fc, func(g *Gateway) { g.hub.PingEvery = 0 })

	// session: true still requires accept: true.
	e.do("POST", "/api/keys", map[string]any{"session": true}).wantError(t, http.StatusBadRequest, "accept")

	var sess struct {
		Key       string `json:"key"`
		KeyID     string `json:"key_id"`
		Label     string `json:"label"`
		ExpiresAt string `json:"expires_at"`
	}
	e.do("POST", "/api/keys", map[string]any{"accept": true, "session": true}).want(t, http.StatusOK).decode(t, &sess)
	wantExp := t0.Add(24 * time.Hour).Format(time.RFC3339)
	if sess.ExpiresAt != wantExp {
		t.Fatalf("session expires_at = %q, want %q", sess.ExpiresAt, wantExp)
	}

	var perm struct {
		Key       string `json:"key"`
		KeyID     string `json:"key_id"`
		ExpiresAt string `json:"expires_at"`
	}
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, http.StatusOK).decode(t, &perm)
	if perm.ExpiresAt != "" {
		t.Fatalf("permanent key returned expires_at = %q, want empty", perm.ExpiresAt)
	}

	// Bring one box online so chat calls answer 200 on both box host and unified pool host.
	e.addBox("studio", "tok-studio")
	card := unifiedCard("studio", []string{"m1"}, []string{"chat"})
	a := e.connectCard("studio", "tok-studio", true, &card)
	serveFakeAgent(t, a, func(_ proto.Frame) (int, map[string]string, [][]byte) {
		return http.StatusOK, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`)}
	})

	callHost := func(host, key string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(unifiedChatBody("m1")))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		return e.serve(r)
	}

	// At 23h59m: session key answers 200 on both box host and unified pool address.
	fc.set(t0.Add(23*time.Hour + 59*time.Minute))
	callHost("studio.communitytokens.org", sess.Key).want(t, http.StatusOK)
	callHost("gateway.communitytokens.org", sess.Key).want(t, http.StatusOK)

	// At 24h: session key answers 401 ("session ended") on both hosts; permanent key still works.
	fc.set(t0.Add(24 * time.Hour))
	callHost("studio.communitytokens.org", sess.Key).wantError(t, http.StatusUnauthorized, "session ended")
	callHost("gateway.communitytokens.org", sess.Key).wantError(t, http.StatusUnauthorized, "session ended")
	callHost("studio.communitytokens.org", perm.Key).want(t, http.StatusOK)
	callHost("gateway.communitytokens.org", perm.Key).want(t, http.StatusOK)
}

// TestExpiredSessionKeyRefusedEverywhere verifies that all other KeyByHash lookup sites
// (browser_node x2, enroll ownerKeyProves, showcase, vouch/rooms, and mcp_guard) refuse an
// expired session key.
func TestExpiredSessionKeyRefusedEverywhere(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	fc := clockAt(t0)
	// Disable hub heartbeat so jumping the fake clock forward by 23h59m does not trip OfflineAfter.
	e := newGatewayEnv(t, fc, func(g *Gateway) { g.hub.PingEvery = 0 })

	// Create a permanent owner box and a browser node tab on it so we can test browser-node chat.
	ownerKey := issueConsumerKey(t, e)
	ownerRow, err := e.st.KeyByHash(t.Context(), hashSecret(ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, ownerRow.ID, store.VoucherSteward, t0); err != nil {
		t.Fatal(err)
	}
	tabID, closeTab := connectTestBrowserNode(t, e, ownerKey, "wasm-mini")
	defer closeTab()

	// Issue a session key and vouch for it so any refusal after 24h is strictly due to expiry.
	var sess struct {
		Key   string `json:"key"`
		KeyID string `json:"key_id"`
	}
	e.do("POST", "/api/keys", map[string]any{"accept": true, "session": true}).want(t, http.StatusOK).decode(t, &sess)
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, sess.KeyID, store.VoucherSteward, t0); err != nil {
		t.Fatal(err)
	}

	// Create an enrolled box whose owner key carries an expiry so we can test enroll.ownerKeyProves.
	expAt := t0.Add(24 * time.Hour)
	expOwnerSecret := newKey()
	expOwner := store.Key{
		ID:        newKeyID(),
		Label:     keyLabel(expOwnerSecret),
		Hash:      hashSecret(expOwnerSecret),
		OwnerBox:  "expbox",
		CreatedAt: t0,
		ExpiresAt: &expAt,
	}
	if err := e.st.InsertKey(t.Context(), expOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.st.InsertBox(t.Context(), store.Box{
		Name:       "expbox",
		OwnerKeyID: expOwner.ID,
		CreatedAt:  t0,
	}); err != nil {
		t.Fatal(err)
	}

	// Advance past 24h so both session keys are expired.
	fc.set(t0.Add(24 * time.Hour))

	// 1. browser_node.go: POST /api/browser-nodes/session (verifyBrowserWorkerKeyHash)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/browser-nodes/session",
		strings.NewReader(`{"display_name":"Expired Tab","model":"wasm-mini","engine":"WebAssembly"}`))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+sess.Key)
	e.serve(r).wantError(t, http.StatusUnauthorized, "session ended")

	// 2. browser_node.go: POST /api/browser-nodes/{id}/v1/chat/completions (proxyBrowserNodeChat)
	r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/browser-nodes/"+tabID+"/v1/chat/completions",
		bytes.NewReader(unifiedChatBody("wasm-mini")))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+sess.Key)
	e.serve(r).wantError(t, http.StatusUnauthorized, "session ended")

	// 3. enroll.go: ownerKeyProves (uninvited re-enroll start with expired owner key)
	e.do("POST", "/api/enroll/start", map[string]any{
		"box":       "expbox",
		"owner_key": expOwnerSecret,
	}).wantError(t, http.StatusForbidden, "invalid owner key")

	// 4. showcase.go: POST /api/showcase (authShowcasePublisher -> authKey)
	e.do("POST", "/api/showcase", map[string]any{
		"slug":  "expired-demo",
		"title": "Expired Demo",
		"html":  "<h1>hi</h1>",
	}, "Authorization", "Bearer "+sess.Key).wantError(t, http.StatusUnauthorized, "session ended")

	// 5. vouch.go: POST /api/vouches & GET /api/vouches/mine (authKey) and rooms.go POST /api/rooms
	e.do("GET", "/api/vouches/mine", nil, "Authorization", "Bearer "+expOwnerSecret).
		wantError(t, http.StatusUnauthorized, "session ended")
	e.do("POST", "/api/vouches", map[string]any{
		"subject_type": "box",
		"subject_id":   "expbox",
	}, "Authorization", "Bearer "+expOwnerSecret).wantError(t, http.StatusUnauthorized, "session ended")
	e.do("POST", "/api/rooms", map[string]any{"title": "Expired Room"}, "Authorization", "Bearer "+sess.Key).
		wantError(t, http.StatusUnauthorized, "session ended")

	// 6. mcp_guard.go: POST /mcp with expired session key
	e.do("POST", "/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	}, "Authorization", "Bearer "+sess.Key).wantError(t, http.StatusUnauthorized, "session ended")
}
