// Package proto defines the frames exchanged between the gateway and a producer agent.
package proto

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// Frame is one message on the agent connection. T is one of:
// hello welcome req head body end error cancel ping pong.
type Frame struct {
	T      string            `json:"t"`
	ID     uint64            `json:"id,omitempty"`
	Method string            `json:"m,omitempty"`
	Path   string            `json:"p,omitempty"`
	Status int               `json:"s,omitempty"`
	Header map[string]string `json:"h,omitempty"`
	Body   []byte            `json:"b,omitempty"`
	Err    string            `json:"e,omitempty"`
	Card   *Card             `json:"card,omitempty"` // hello only
}

// Card describes a producer's computer, engine and shared models.
type Card struct {
	Hostname     string
	Hardware     Hardware
	Engine       EngineInfo
	Models       []Model
	AgentVersion string
}

type Hardware struct {
	Chip     string
	MemoryGB int
	GPU      string
	GPUCores int
	OS       string
	Arch     string
}

type EngineInfo struct {
	Name    string
	Version string
	BaseURL string
}

type Model struct {
	Name         string
	Parameters   string
	Quantization string
	// ContextLength is the context the engine serves the model with when the agent can read it,
	// otherwise the model's maximum; ContextLabel says which ("served" or "model maximum"), and is
	// empty when ContextLength is 0.
	ContextLength int
	ContextLabel  string `json:"context_label,omitempty"`
	// ThinkOff holds JSON fields the gateway merges into a chat request for this model when the
	// caller sets neither think nor reasoning_effort, e.g. {"think":false} for Qwen4 on Ollama. On
	// Ollama the agent serves such a model through its native chat with thinking off.
	ThinkOff json.RawMessage `json:"think_off,omitempty"`
}

// ModelKeyOnce reports whether a chat request body is a JSON object with at most one top-level key
// that matches "model" without regard to case, spelled exactly "model". Ollama decodes keys
// without regard to case and keeps the last value, while the gateway and the agent check the exact
// key; a second spelling, or the key twice, could otherwise run a model neither check saw. Both
// refuse such a body with 400 `request must name the model once, as "model"`.
func ModelKeyOnce(b []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	n := 0
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		if k, _ := t.(string); strings.EqualFold(k, "model") { // the folding encoding/json uses
			if k != "model" {
				return false
			}
			n++
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return false
		}
	}
	return n <= 1
}

// Codec sends and receives Frames as JSON text messages over a websocket.
type Codec struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func NewCodec(c *websocket.Conn) *Codec { return &Codec{conn: c} }

// Send writes one frame. It is safe for concurrent use.
func (c *Codec) Send(ctx context.Context, f Frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.Write(ctx, websocket.MessageText, b)
}

// Recv reads the next frame. Only one goroutine should call it at a time.
func (c *Codec) Recv(ctx context.Context) (Frame, error) {
	_, b, err := c.conn.Read(ctx)
	if err != nil {
		return Frame{}, err
	}
	return DecodeFrame(b)
}

// DecodeFrame decodes one websocket message. The other side may run modified code, so the message
// is untrusted: a malformed one is an error, and the receiver closes the connection.
func DecodeFrame(b []byte) (Frame, error) {
	var f Frame
	err := json.Unmarshal(b, &f)
	return f, err
}
