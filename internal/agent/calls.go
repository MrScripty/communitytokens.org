package agent

import (
	"context"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/agent/event"
	"github.com/past5/communitytokens.org/internal/proto"
)

// callRecord gathers what the call line says about one relayed call: the frames it sent back and
// the notes the relay left on the way. It holds counts and names; prompt and answer text never.
type callRecord struct {
	mu         sync.Mutex
	endpoint   string
	model      string
	request    int64 // the number in run's log lines; 0 before the call got one
	status     int   // the head frame's status; 0 before one was sent
	reached    bool  // the engine answered the call
	ended      bool  // the end frame went out
	failed     string
	haveTokens bool
	in, out    int
}

type callKey struct{}

// withCall carries rec to the relay's functions along with the call's context.
func withCall(ctx context.Context, rec *callRecord) context.Context {
	return context.WithValue(ctx, callKey{}, rec)
}

// noteCall runs f on the call's record, when the context carries one.
func noteCall(ctx context.Context, f func(*callRecord)) {
	if rec, ok := ctx.Value(callKey{}).(*callRecord); ok {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		f(rec)
	}
}

func noteModel(ctx context.Context, model string) {
	noteCall(ctx, func(c *callRecord) { c.model = model })
}
func noteRequest(ctx context.Context, n int64) { noteCall(ctx, func(c *callRecord) { c.request = n }) }
func noteReached(ctx context.Context)          { noteCall(ctx, func(c *callRecord) { c.reached = true }) }

// noteTokens keeps the engine's token counts, when it reported them.
func noteTokens(ctx context.Context, have bool, in, out int) {
	if have {
		noteCall(ctx, func(c *callRecord) { c.haveTokens, c.in, c.out = true, in, out })
	}
}

// watch wraps send so the record sees each frame that went out: the head's status, and the end
// or error that closed the call.
func (c *callRecord) watch(send func(proto.Frame) error) func(proto.Frame) error {
	return func(f proto.Frame) error {
		err := send(f)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		switch f.T {
		case "head":
			c.status = f.Status
		case "end":
			c.ended = true
		case "error":
			c.failed = f.Err
		}
		return nil
	}
}

func (c *callRecord) isReached() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reached
}

// event is the call line for the record of a call that took took.
func (c *callRecord) event(took time.Duration) *event.Call {
	c.mu.Lock()
	defer c.mu.Unlock()
	ev := &event.Call{Request: c.request, Endpoint: c.endpoint, Model: c.model, Status: c.status,
		DurationMS: took.Milliseconds()}
	switch {
	case c.failed != "":
		ev.Outcome, ev.Error = event.OutcomeFailed, c.failed
	case c.ended && c.reached:
		ev.Outcome = event.OutcomeCompleted
	case c.ended:
		ev.Outcome = event.OutcomeRefused
	default:
		ev.Outcome = event.OutcomeCancelled
	}
	if c.haveTokens {
		in, out := c.in, c.out
		ev.TokensIn, ev.TokensOut = &in, &out
	}
	return ev
}
