package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestRoomStreamHead: a HEAD of a room's stream gets the head of the answer and opens no stream.
func TestRoomStreamHead(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock())
	_, k := newRoomKey(t, e, false)
	var rm roomSnapshot
	e.openRoom(k, `{"title":"Head"}`).want(t, http.StatusOK).decode(t, &rm)
	t.Cleanup(func() { // a stream left open would hold the server's close
		e.gw.rooms.mu.Lock()
		defer e.gw.rooms.mu.Unlock()
		e.gw.rooms.closeLocked(rm.Code)
	})
	c := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}, Timeout: 5 * time.Second}
	t.Cleanup(c.CloseIdleConnections)
	do := func(method, path string) (status int, contentType string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, e.srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "communitytokens.org"
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Content-Type")
	}

	if status, ct := do(http.MethodHead, "/api/rooms/"+rm.Code+"/stream"); status != http.StatusOK || ct != "text/event-stream" {
		t.Fatalf("HEAD of the stream: %d %q, want 200 text/event-stream", status, ct)
	}
	if n := e.roomSubs(rm.Code); n != 0 {
		t.Errorf("the room has %d streams after a HEAD, want 0", n)
	}
	if status, _ := do(http.MethodGet, "/api/rooms/"+rm.Code); status != http.StatusOK {
		t.Fatalf("the next read: %d, want 200", status)
	}
	if status, _ := do(http.MethodHead, "/api/rooms/cedar-22222222/stream"); status != http.StatusNotFound {
		t.Fatalf("HEAD of a stream of no room: %d, want 404", status)
	}
}

// goneReader is a consumer whose connection takes the first writes alone. It keeps the write
// deadline that each write ran under.
type goneReader struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	takes     int // the writes it still takes
	deadline  time.Time
	deadlines []time.Time
}

func (w *goneReader) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deadline = t
	return nil
}

func (w *goneReader) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deadlines = append(w.deadlines, w.deadline)
	w.deadline = time.Time{}
	if w.takes == 0 {
		return 0, errors.New("the reader is gone")
	}
	w.takes--
	return len(b), nil
}

// TestRoomStreamEndsWhenAWriteFails: a stream whose reader takes no more ends at the write that
// fails, the snapshot or a message, and leaves the room. Each write has a deadline.
func TestRoomStreamEndsWhenAWriteFails(t *testing.T) {
	t.Parallel()
	for name, takes := range map[string]int{"the snapshot": 0, "a message": 1} {
		t.Run(name, func(t *testing.T) {
			e := newGatewayEnv(t, newFakeClock())
			_, k := newRoomKey(t, e, false)
			var rm roomSnapshot
			e.openRoom(k, `{"title":"Gone"}`).want(t, http.StatusOK).decode(t, &rm)

			w := &goneReader{ResponseRecorder: httptest.NewRecorder(), takes: takes}
			ended := make(chan struct{})
			start := time.Now()
			go func() {
				defer close(ended)
				e.gw.ServeHTTP(w, roomReq(t, http.MethodGet, "/api/rooms/"+rm.Code+"/stream", "", ""))
			}()
			if takes > 0 {
				waitFor(t, "the stream to open", func() bool { return e.roomSubs(rm.Code) == 1 })
				e.postRoom(rm.Code, k, `{"author":"A","text":"anyone there?"}`).want(t, http.StatusOK)
			}
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Fatal("the stream is still open 5 s after its write failed")
			}
			if n := e.roomSubs(rm.Code); n != 0 {
				t.Errorf("the room has %d streams, want 0", n)
			}
			if len(w.deadlines) != takes+1 {
				t.Errorf("%d writes, want %d", len(w.deadlines), takes+1)
			}
			for i, d := range w.deadlines {
				if d.Before(start) || d.After(time.Now().Add(e.gw.proxy.WriteTimeout)) {
					t.Errorf("write %d has the deadline %v, want one within %v", i, d, e.gw.proxy.WriteTimeout)
				}
			}
		})
	}
}

// TestRoomStreamSendsALargeRoomInPieces: a snapshot goes out in pieces, each with a deadline of its
// own, so a slow reader of a full room gets all of it.
func TestRoomStreamSendsALargeRoomInPieces(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, newFakeClock())
	_, k := newRoomKey(t, e, false)
	var rm roomSnapshot
	e.openRoom(k, `{"title":"Full"}`).want(t, http.StatusOK).decode(t, &rm)
	e.gw.rooms.mu.Lock()
	full := e.gw.rooms.rooms[rm.Code]
	for range maxRoomMessages {
		full.messages = append(full.messages, roomMessage{Text: strings.Repeat("a", maxRoomText)})
	}
	e.gw.rooms.mu.Unlock()

	w := &goneReader{ResponseRecorder: httptest.NewRecorder(), takes: 3}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e.gw.ServeHTTP(w, roomReq(t, http.MethodGet, "/api/rooms/"+rm.Code+"/stream", "", "").WithContext(ctx))
	if len(w.deadlines) != 4 || slices.ContainsFunc(w.deadlines, time.Time.IsZero) {
		t.Fatalf("the snapshot's writes had the deadlines %v, want 4 set ones, the last write failing", w.deadlines)
	}
}

// TestABoxsAnswerHasABody: a chat answer has a body, so a box's status for an answer without one goes
// out as 502, on the box's host and through the pool.
func TestABoxsAnswerHasABody(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNoContent, http.StatusNotModified} {
		for _, host := range []string{"studio.communitytokens.org", "gateway.communitytokens.org"} {
			t.Run(strconv.Itoa(status)+" "+host, func(t *testing.T) {
				e := newGatewayEnv(t, nil)
				c := unifiedCard("studio-host", []string{"qwen3:8b"}, []string{"chat"})
				en := e.enroll("studio", c, "")
				a := e.connectCard("studio", en.token, true, &c)
				serveFakeAgent(t, a, func(proto.Frame) (int, map[string]string, [][]byte) {
					return status, map[string]string{"Content-Type": "application/json"}, [][]byte{nil}
				})
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody("qwen3:8b", "q", false)))
				req.Host = host
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+issueConsumerKey(t, e))
				if got := e.serve(req).status; got != http.StatusBadGateway {
					t.Fatalf("status %d, want 502", got)
				}
			})
		}
	}
}
