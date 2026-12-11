// Package proto defines the frames exchanged between the gateway and a producer agent.
package proto

import (
	"context"
	"encoding/json"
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
	Name          string
	Parameters    string
	Quantization  string
	ContextLength int
	// ThinkOff holds JSON fields the gateway merges into a chat request for this model when the
	// caller sets neither think nor reasoning_effort, e.g. {"think":false} for Qwen4 on Ollama.
	ThinkOff json.RawMessage `json:"think_off,omitempty"`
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
	var f Frame
	_, b, err := c.conn.Read(ctx)
	if err != nil {
		return f, err
	}
	err = json.Unmarshal(b, &f)
	return f, err
}
