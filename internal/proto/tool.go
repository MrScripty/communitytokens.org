package proto

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/coder/websocket"
)

// ToolFrame is one message on the Execution Node connection. T is one of:
// hello welcome call result ping pong.
type ToolFrame struct {
	T              string          `json:"t"`
	ID             uint64          `json:"id,omitempty"`
	Node           *NodeCard       `json:"node,omitempty"`            // hello
	Name           string          `json:"name,omitempty"`            // welcome: the node's name
	Key            []byte          `json:"key,omitempty"`             // welcome: the gateway's Ed25519 public key
	Tool           string          `json:"tool,omitempty"`            // call
	SHA256         string          `json:"sha256,omitempty"`          // call: the approved SHA-256 of the plugin's module
	ManifestSHA256 string          `json:"manifest_sha256,omitempty"` // call: the approved manifest hash (plugin.ManifestHash)
	Args           json.RawMessage `json:"args,omitempty"`            // call
	Receipt        []byte          `json:"receipt,omitempty"`         // call: the signed bytes
	Sig            []byte          `json:"sig,omitempty"`             // call
	Text           string          `json:"text,omitempty"`            // result
	IsError        bool            `json:"is_error,omitempty"`        // result: the tool reported an error
	Err            string          `json:"e,omitempty"`               // result: the node could not run the call
}

// NodeCard is what a node reports in its hello frame.
type NodeCard struct {
	Version  string       `json:"version"`
	OS       string       `json:"os"`
	Arch     string       `json:"arch"`
	MaxCalls int          `json:"max_calls"`
	Plugins  []NodePlugin `json:"plugins"`
}

// NodePlugin names a plugin a node holds, the SHA-256 of its module and the manifest hash of the
// manifest it runs under (plugin.ManifestHash).
type NodePlugin struct {
	Name           string `json:"name"`
	SHA256         string `json:"sha256"`
	ManifestSHA256 string `json:"manifest_sha256"`
}

// Codes a node puts in ToolFrame.Err when it could not run a call.
const (
	ToolErrBusy     = "busy"
	ToolErrUnknown  = "unknown_plugin"
	ToolErrHash     = "hash_mismatch"
	ToolErrReceipt  = "bad_receipt"
	ToolErrTimeout  = "timeout"
	ToolErrSandbox  = "sandbox"
	ToolErrTooLarge = "too_large"
)

// ToolCodec sends and receives ToolFrames as JSON text messages over a websocket.
type ToolCodec struct{ w wire }

func NewToolCodec(c *websocket.Conn) *ToolCodec { return &ToolCodec{w: wire{conn: c}} }

// Send writes one frame. It is safe for concurrent use.
func (c *ToolCodec) Send(ctx context.Context, f ToolFrame) error { return c.w.send(ctx, f) }

// Recv reads the next frame. Only one goroutine should call it at a time.
func (c *ToolCodec) Recv(ctx context.Context) (ToolFrame, error) {
	b, err := c.w.recv(ctx)
	if err != nil {
		return ToolFrame{}, err
	}
	return DecodeToolFrame(b)
}

// DecodeToolFrame decodes one websocket message. The other side may run modified code, so the
// message is untrusted: a malformed one is an error, and the receiver closes the connection.
func DecodeToolFrame(b []byte) (ToolFrame, error) {
	var f ToolFrame
	err := json.Unmarshal(b, &f)
	return f, err
}

// ReceiptVersion is the receipt's v: the gateway writes it, and the node accepts no other.
const ReceiptVersion = 1

// NodeTokenPrefix starts every node token (ADR 0020).
const NodeTokenPrefix = "cte_"

// ValidNodeToken reports whether token has the form the gateway issues: NodeTokenPrefix and 52
// lower-case base32 characters (a to z, 2 to 7), the encoding of 32 random bytes.
func ValidNodeToken(token string) bool {
	rest, ok := strings.CutPrefix(token, NodeTokenPrefix)
	if !ok || len(rest) != 52 {
		return false
	}
	for _, c := range rest {
		if (c < 'a' || c > 'z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

// Receipt is what the gateway signs for one tool call. It holds the hash of the arguments and
// carries none of their text.
type Receipt struct {
	V              int    `json:"v"`               // ReceiptVersion
	Gateway        string `json:"gateway"`         // the gateway's domain
	KeyID          string `json:"kid"`             // GatewayKeyID of the signing key
	Call           string `json:"call"`            // the tool call's id, which is the ledger row's id
	Node           string `json:"node"`            //
	Tool           string `json:"tool"`            //
	PluginSHA256   string `json:"plugin_sha256"`   // the approved SHA-256 of the plugin's module
	ManifestSHA256 string `json:"manifest_sha256"` // the approved manifest hash (plugin.ManifestHash)
	Label          string `json:"key"`             // the caller's key label
	TS             int64  `json:"ts"`              // Unix seconds
	ArgsSHA256     string `json:"args_sha256"`     // of the frame's Args bytes
}

// SignReceipt marshals r and signs the bytes. The node verifies the signature over those exact
// bytes, so body travels as it is.
func SignReceipt(priv ed25519.PrivateKey, r Receipt) (body, sig []byte, err error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, nil, errors.New("receipt: bad private key")
	}
	body, err = json.Marshal(r)
	if err != nil {
		return nil, nil, err
	}
	return body, ed25519.Sign(priv, body), nil
}

// VerifyReceipt checks sig over the exact body bytes, then decodes body strictly: an unknown
// field or trailing data is an error.
func VerifyReceipt(pub ed25519.PublicKey, body, sig []byte) (Receipt, error) {
	if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, body, sig) {
		return Receipt{}, errors.New("receipt: bad signature")
	}
	var r Receipt
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Receipt{}, errors.New("receipt: malformed body")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Receipt{}, errors.New("receipt: trailing data")
	}
	return r, nil
}

// GatewayKeyID is the first 16 hex characters of the SHA-256 of the public key.
func GatewayKeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}
