// The messenger's slot count after an answer, in headless Chrome against a real gateway, a real
// agent and the stub engine. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run ChatSlots ./test/browser/
package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

// statusHold holds the box host's status answers while it is on: each poll gets the status as it
// was when the poll arrived, and only once the gate opens, as over a slow network.
type statusHold struct {
	mu   sync.Mutex
	on   bool
	gate chan struct{}
	held chan struct{} // a poll is being held
}

func (h *statusHold) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		on, gate := h.on, h.gate
		h.mu.Unlock()
		if !on || r.URL.Path != "/_/status" {
			next.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		select {
		case h.held <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
}

func (h *statusHold) hold() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.on, h.gate = true, make(chan struct{})
}

// open lets the held polls answer and the polls after them through.
func (h *statusHold) open() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on {
		h.on = false
		close(h.gate)
	}
}

// TestChatStatusTimeout: a status poll that never answers, as over a phone's dead Wi-Fi, ends at
// the read timeout, so the status bar stops saying "Connected" over old figures; it says so again
// once the box answers (ruling (e)).
func TestChatStatusTimeout(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	h := &statusHold{held: make(chan struct{}, 1)}
	t.Cleanup(h.open)
	s := startChatSiteWith(t, h.wrap)
	_, p := chatBoxHost(t, chatViewport{name: "timeout-390x844", width: 390, height: 844, scale: 2, mobile: true}, s)
	const status = `document.querySelector("#status")`
	p.wait("the slots", `document.querySelector("#load").textContent === "0 of 2 slots in use, 0 waiting"`, 5*time.Second)
	h.hold()
	select {
	case <-h.held:
	case <-time.After(5 * time.Second):
		t.Fatal("no status poll within 5 s")
	}
	held := time.Now()
	if p.waitOr("the status bar to give up on the held poll", status+`.textContent === "Could not check the box." && `+
		status+`.dataset.state !== "online" && document.querySelector("#load").textContent === ""`, 8*time.Second) {
		t.Logf("the status bar gave up %.1f s after the poll was held", time.Since(held).Seconds())
	} else {
		t.Errorf("8 s after a status poll stopped answering the status bar reads %q, %q", p.text("#status"), p.text("#load"))
	}
	h.open()
	p.wait("connected again", status+`.textContent === "Connected to the Vancouver Community Gateway"`, 10*time.Second)
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pr := range p.problems {
		t.Error(pr)
	}
}

// TestChatSlotsAfterAnswer: when an answer ends while a status poll is on its way, the slot count
// still catches up at once, without waiting the 2 s to the next poll. The poll left before the
// box freed the slot, so it brings back "1 of 2".
func TestChatSlotsAfterAnswer(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	h := &statusHold{held: make(chan struct{}, 1)}
	t.Cleanup(h.open)
	s := startChatSiteWith(t, h.wrap)
	eng, p := chatBoxHost(t, chatViewport{name: "slots-390x844", width: 390, height: 844, scale: 2, mobile: true}, s)
	const load = `document.querySelector("#load").textContent`
	p.wait("no slot in use", load+` === "0 of 2 slots in use, 0 waiting"`, 5*time.Second)

	p.send("Please hold.", false)
	p.wait("one slot in use", load+` === "1 of 2 slots in use, 0 waiting"`, 10*time.Second)
	h.hold()
	select {
	case <-h.held:
	case <-time.After(5 * time.Second):
		t.Fatal("no status poll within 5 s")
	}
	close(eng.release)
	p.waitAnswered(1, 10*time.Second)
	opened := time.Now()
	h.open()
	if !p.waitOr("the slot count after the answer", load+` === "0 of 2 slots in use, 0 waiting"`, time.Second) {
		t.Errorf("1 s after the answer ended and the poll on its way came back, the page reads %q", p.text("#load"))
	} else {
		t.Logf("the page read 0 of 2 %.2f s after the poll on its way came back", time.Since(opened).Seconds())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pr := range p.problems {
		t.Error(pr)
	}
}
