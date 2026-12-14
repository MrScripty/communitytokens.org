package gateway

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoomsCreatePostStreamAndExpire(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)

	// Create room.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/rooms",
		strings.NewReader(`{"title":"Vancouver Co-Create","handle":"Sev"}`))
	req.Host = "communitytokens.org"
	req.Header.Set("Content-Type", "application/json")
	var created roomSnapshot
	e.serve(req).want(t, http.StatusOK).decode(t, &created)
	if !validRoomCode(created.Code) || created.Title != "Vancouver Co-Create" || len(created.Members) != 1 || created.Members[0] != "Sev" {
		t.Fatalf("created room = %+v", created)
	}

	// Open real SSE stream over httptest.Server to verify live broadcast.
	ts := httptest.NewServer(e.gw)
	t.Cleanup(ts.Close)

	streamCtx, cancelStream := context.WithCancel(t.Context())
	defer cancelStream()
	sreq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/rooms/"+created.Code+"/stream", nil)
	sreq.Host = "communitytokens.org"
	sresp, err := ts.Client().Do(sreq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sresp.Body.Close() }()
	if sresp.StatusCode != http.StatusOK || !strings.HasPrefix(sresp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status=%d ct=%q", sresp.StatusCode, sresp.Header.Get("Content-Type"))
	}

	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(sresp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	waitForLine := func(substr string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("SSE stream closed before seeing %q", substr)
				}
				if strings.Contains(line, substr) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE line containing %q", substr)
			}
		}
	}

	// Initial snapshot event arrives immediately.
	waitForLine("event: snapshot")
	waitForLine("Vancouver Co-Create")

	// Post a human message and confirm live SSE broadcast.
	postMsg := func(body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/rooms/"+created.Code+"/messages", strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		return e.serve(r)
	}
	var m1 roomMessage
	postMsg(`{"author":"April","text":"Let's design a retro badge!\nWith stars."}`).want(t, http.StatusOK).decode(t, &m1)
	if m1.ID != 1 || m1.Kind != "human" || !strings.Contains(m1.Text, "\nWith stars.") {
		t.Fatalf("m1 = %+v", m1)
	}
	waitForLine("event: message")
	waitForLine("Let's design a retro badge!")

	// Rapid follow-up within roomPostGap is rate-limited; after gap an AI reply succeeds.
	postMsg(`{"author":"Sev","text":"too fast"}`).want(t, http.StatusTooManyRequests)
	fc.Advance(roomPostGap)
	var m2 roomMessage
	postMsg(`{"author":"qwen4-64k","kind":"ai","box":"sev","model":"qwen4-64k","text":"Great idea!"}`).want(t, http.StatusOK).decode(t, &m2)
	if m2.ID != 2 || m2.Kind != "ai" || m2.Box != "sev" || m2.Model != "qwen4-64k" {
		t.Fatalf("m2 = %+v", m2)
	}
	waitForLine(`"kind":"ai"`)

	// GET snapshot reflects both messages and both human members.
	greq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/rooms/"+created.Code, nil)
	greq.Host = "communitytokens.org"
	var snap roomSnapshot
	e.serve(greq).want(t, http.StatusOK).decode(t, &snap)
	if len(snap.Messages) != 2 || len(snap.Members) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}

	// After roomTTL idle, room expires cleanly.
	cancelStream()
	fc.Advance(roomTTL + time.Second)
	greq2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/rooms/"+created.Code, nil)
	greq2.Host = "communitytokens.org"
	e.serve(greq2).want(t, http.StatusNotFound)
}
