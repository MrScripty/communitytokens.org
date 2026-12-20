package agent

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

// engineTimer takes the agent's own marks for one relayed call on this computer's clock: when its
// req frame arrived, when the request went to the engine, and when the first byte of the engine's
// answer body came. The engine client's transport (timedTransport) finds it in the request's
// context. It holds times alone, never a byte of the request or the answer.
type engineTimer struct {
	arrived time.Time

	mu          sync.Mutex
	sent, first time.Time
}

type timerKey struct{}

// timed starts a timer for a req frame that has arrived now. It returns ctx carrying the timer, and
// send with the timer's marks put on the request's end frame (proto.Timing). A request answered
// without an engine call, such as a refusal, ends with no timing.
func timed(ctx context.Context, send func(proto.Frame) error) (context.Context, func(proto.Frame) error) {
	tm := &engineTimer{arrived: time.Now()}
	return context.WithValue(ctx, timerKey{}, tm), func(f proto.Frame) error {
		if f.T == "end" {
			f.Timing = tm.timing()
		}
		return send(f)
	}
}

// mark sets *at to now unless it is set already, so only the first engine call of a request counts.
func (tm *engineTimer) mark(at *time.Time) {
	now := time.Now()
	tm.mu.Lock()
	if at.IsZero() {
		*at = now
	}
	tm.mu.Unlock()
}

// timing is the timer's marks in whole milliseconds from the req frame's arrival, or nil when the
// request never went to the engine.
func (tm *engineTimer) timing() *proto.Timing {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if tm.sent.IsZero() {
		return nil
	}
	ms := func(t time.Time) *int {
		v := int(t.Sub(tm.arrived).Milliseconds())
		return &v
	}
	t := &proto.Timing{EngineSentMS: ms(tm.sent)}
	if !tm.first.IsZero() {
		t.EngineFirstByteMS = ms(tm.first)
	}
	return t
}

// timedTransport marks, on the timer in a request's context, when the request went to the engine
// and when the first byte of the engine's answer body came. The body's first byte counts, since an
// engine may send its head before it has read the prompt. A request without a timer passes as it is.
type timedTransport struct{ rt http.RoundTripper }

func (t timedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tm, _ := req.Context().Value(timerKey{}).(*engineTimer)
	if tm == nil {
		return t.rt.RoundTrip(req)
	}
	tm.mark(&tm.sent)
	resp, err := t.rt.RoundTrip(req)
	if err == nil {
		resp.Body = &firstByteBody{ReadCloser: resp.Body, tm: tm}
	}
	return resp, err
}

// firstByteBody is an engine's answer body that marks its first byte on tm.
type firstByteBody struct {
	io.ReadCloser
	tm   *engineTimer
	seen bool
}

func (b *firstByteBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !b.seen {
		b.seen = true
		b.tm.mark(&b.tm.first)
	}
	return n, err
}
