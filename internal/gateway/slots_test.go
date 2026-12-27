package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestPerBoxSlots verifies an agent can lower its box's concurrency to 1 slot via Card.Slots
// (for single-GPU image or audio servers), cannot raise it above Hub.Slots, and that both
// /api/boxes and /_/status report the box's active slot cap.
func TestPerBoxSlots(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil, func(g *Gateway) {
		g.Chat = echoChat
		g.hub.PingEvery = 0
	})

	card1 := testCard("mbp-img")
	card1.Slots = 1
	card1.Models = []proto.Model{{Name: "z-image-turbo"}}
	en1 := e.enroll("img-box", card1, "Image box")
	a1 := e.connectCard("img-box", en1.token, true, &card1)

	cardBig := testCard("greedy")
	cardBig.Slots = 99 // must be clamped to Hub.Slots (2)
	enBig := e.enroll("greedy-box", cardBig, "Greedy box")
	_ = e.connectCard("greedy-box", enBig.token, true, &cardBig)

	e.addKey("k1", "ctk_one", "", false)

	// /api/boxes/{name} and /_/status report 1 slot for img-box and 2 (clamped) for greedy-box.
	checkSlots := func(box string, want int) {
		t.Helper()
		var c struct {
			Slots int `json:"slots"`
		}
		e.do("GET", "/api/boxes/"+box, nil).want(t, 200).decode(t, &c)
		if c.Slots != want {
			t.Errorf("/api/boxes/%s: slots %d, want %d", box, c.Slots, want)
		}
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/_/status", nil)
		r.Host = box + ".communitytokens.org"
		var st boxStatusView
		e.serve(r).want(t, 200).decode(t, &st)
		if st.Slots != want {
			t.Errorf("%s /_/status: slots %d, want %d", box, st.Slots, want)
		}
	}
	checkSlots("img-box", 1)
	checkSlots("greedy-box", 2)

	// Two concurrent calls to img-box: the first occupies the 1 slot, the second waits in the queue.
	body, _ := json.Marshal(map[string]any{"model": "z-image-turbo", "prompt": "sunset"})
	ch1 := make(chan result, 1)
	ch2 := make(chan result, 1)
	go func() {
		r, _ := e.postPath("img-box", "/v1/images/generations", "ctk_one", "application/json", body)
		ch1 <- r
	}()
	f1 := a1.nextReq()

	go func() {
		r, _ := e.postPath("img-box", "/v1/images/generations", "ctk_one", "application/json", body)
		ch2 <- r
	}()
	waitFor(t, "second call queued", func() bool { return e.hub.running("img-box") == 1 && e.hub.Queue("img-box") == 1 })

	// Confirm the second request has NOT been relayed to the agent while slot 1 is busy.
	select {
	case f := <-a1.reqs:
		t.Fatalf("second request bypassed 1-slot limit: %+v", f)
	case <-time.After(80 * time.Millisecond):
	}

	// Finish call 1: call 2 now takes the slot and succeeds.
	a1.send(
		proto.Frame{T: "head", ID: f1.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
		proto.Frame{T: "body", ID: f1.ID, Body: []byte(`{"data":[{"b64_json":"AA=="}]}`)},
		proto.Frame{T: "end", ID: f1.ID},
	)
	if r := recv(t, ch1); r.status != 200 {
		t.Fatalf("call 1: %d %s", r.status, r.body)
	}
	f2 := a1.nextReq()
	a1.send(
		proto.Frame{T: "head", ID: f2.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
		proto.Frame{T: "body", ID: f2.ID, Body: []byte(`{"data":[{"b64_json":"BB=="}]}`)},
		proto.Frame{T: "end", ID: f2.ID},
	)
	if r := recv(t, ch2); r.status != 200 {
		t.Fatalf("call 2: %d %s", r.status, r.body)
	}
}
