// Package plugin holds the plugin manifest: its type, its strict parser, its validation rules and
// the check of a call's arguments against the manifest's input schema. It imports nothing from
// the gateway or the store.
package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
)

// Manifest describes one plugin: its tool, the file that implements it, what it may reach and its
// limits.
type Manifest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	SHA256      string          `json:"sha256"`
	Hosts       []Host          `json:"hosts"`
	Secrets     []string        `json:"secrets"`
	Limits      Limits          `json:"limits"`
}

// Host is one origin the plugin may call, with the methods it may use and, optionally, the secret
// the node adds in a header.
type Host struct {
	Scheme       string   `json:"scheme"`
	Host         string   `json:"host"`
	Port         int      `json:"port"`
	Methods      []string `json:"methods"`
	Secret       string   `json:"secret,omitempty"`
	SecretHeader string   `json:"secret_header,omitempty"`
}

// Limits are the ceilings one call runs under.
type Limits struct {
	TimeoutMS        int `json:"timeout_ms"`
	MemoryMB         int `json:"memory_mb"`
	MaxResultBytes   int `json:"max_result_bytes"`
	MaxRequests      int `json:"max_requests"`
	MaxResponseBytes int `json:"max_response_bytes"`
}

const (
	maxSchemaBytes = 16384
	maxSchemaDepth = 32
	maxHosts       = 8
	maxSecrets     = 8
)

var (
	nameRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{2,47}$`)
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	secretRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,47}$`)
	headerRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
	labelRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	tldRe    = regexp.MustCompile(`[a-z]`)

	forbiddenHeaders = []string{"host", "content-length", "transfer-encoding", "connection", "cookie"}
)

// Parse reads one JSON object, refuses unknown fields and anything after the object, then
// validates it.
func Parse(b []byte) (Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("manifest: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Manifest{}, errors.New("manifest: more than one JSON value")
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// ValidName reports whether name is a plugin name the manifest rules allow: ^[a-z][a-z0-9_]{2,47}$,
// not starting with ct_, which the directory tools use.
func ValidName(name string) bool { return nameRe.MatchString(name) && !strings.HasPrefix(name, "ct_") }

// ValidSHA256 reports whether s is a module hash as a manifest writes it: 64 lower-case hex
// characters.
func ValidSHA256(s string) bool { return sha256Re.MatchString(s) }

// Validate applies the manifest rules. Each error names the field it refuses.
func (m Manifest) Validate() error {
	if !ValidName(m.Name) {
		return errors.New("name: must match ^[a-z][a-z0-9_]{2,47}$ and not start with ct_")
	}
	if err := checkDescription(m.Description); err != nil {
		return err
	}
	if _, err := m.resolveSchema(); err != nil {
		return fmt.Errorf("input_schema: %w", err)
	}
	if !ValidSHA256(m.SHA256) {
		return errors.New("sha256: must be 64 lower-case hex characters")
	}
	if err := m.checkHosts(); err != nil {
		return err
	}
	if err := m.checkSecrets(); err != nil {
		return err
	}
	return m.checkLimits()
}

func checkDescription(d string) error {
	if len(d) < 1 || len(d) > 1024 {
		return errors.New("description: must be 1 to 1024 bytes")
	}
	if !utf8.ValidString(d) {
		return errors.New("description: must be valid UTF-8")
	}
	if strings.IndexFunc(d, unicode.IsControl) >= 0 {
		return errors.New("description: must hold no control character")
	}
	return nil
}

func (m Manifest) resolveSchema() (*jsonschema.Resolved, error) {
	if len(m.InputSchema) == 0 || len(m.InputSchema) > maxSchemaBytes {
		return nil, fmt.Errorf("must be 1 to %d bytes", maxSchemaBytes)
	}
	if err := boundSchema(m.InputSchema); err != nil {
		return nil, fmt.Errorf("tool %s: %w", m.Name, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(m.InputSchema, &obj); err != nil || obj == nil {
		return nil, errors.New("must be a JSON object")
	}
	if obj["type"] != "object" {
		return nil, errors.New(`type must be "object"`)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(m.InputSchema, &s); err != nil {
		return nil, err
	}
	r, err := s.Resolve(nil)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// refKeys are the schema keywords that point at another schema. A schema that holds none of them
// is a tree, so a check visits each of its nodes at most once for each value in the arguments.
var refKeys = []string{"$ref", "$dynamicRef", "$defs"}

// boundSchema walks the raw schema once, before anything resolves it, and refuses any object key
// that matches refKeys in any case and any nesting deeper than maxSchemaDepth. encoding/json, which
// decodes the schema, matches field names with the folding strings.EqualFold uses, so "$REF" and
// "$def\u017f" decode as the keywords. It reads every key and counts every
// object and array, those under unknown keywords such as x-note included, since the MCP SDK
// re-encodes them all. With no references and the schema held to maxSchemaBytes, CheckArgs costs
// at most the schema's size times the arguments' size, and the caller bounds the arguments: the
// gateway's /mcp handler reads at most maxJSONBody (ADR 0025).
func boundSchema(raw json.RawMessage) error {
	type open struct{ object, wantKey bool } // wantKey: the object's next token is a key or its end
	dec := json.NewDecoder(bytes.NewReader(raw))
	var stack []open
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("must be a JSON object")
		}
		var top *open
		if len(stack) > 0 {
			top = &stack[len(stack)-1]
		}
		if key, ok := tok.(string); ok && top != nil && top.wantKey {
			if slices.ContainsFunc(refKeys, func(k string) bool { return strings.EqualFold(k, key) }) {
				return fmt.Errorf("key %q is refused: a schema holds no reference (ADR 0025)", key)
			}
			top.wantKey = false
			continue
		}
		switch tok {
		case json.Delim('}'), json.Delim(']'):
			stack = stack[:len(stack)-1]
			continue
		}
		if top != nil && top.object {
			top.wantKey = true // this value ends the member; a key or the end comes next
		}
		if d, ok := tok.(json.Delim); ok {
			stack = append(stack, open{object: d == '{', wantKey: d == '{'})
			if len(stack) > maxSchemaDepth {
				return fmt.Errorf("nested deeper than %d levels (maxSchemaDepth)", maxSchemaDepth)
			}
		}
	}
}

func (m Manifest) checkHosts() error {
	if len(m.Hosts) > maxHosts {
		return fmt.Errorf("hosts: at most %d", maxHosts)
	}
	declared := map[string]bool{}
	for _, s := range m.Secrets {
		declared[s] = true
	}
	for i, h := range m.Hosts {
		if h.Scheme != "https" {
			return fmt.Errorf("hosts[%d].scheme: must be https", i)
		}
		if !validHostName(h.Host) {
			return fmt.Errorf("hosts[%d].host: must be a lower-case DNS name with a dot", i)
		}
		if h.Port < 1 || h.Port > 65535 {
			return fmt.Errorf("hosts[%d].port: must be 1 to 65535", i)
		}
		if len(h.Methods) == 0 {
			return fmt.Errorf("hosts[%d].methods: must hold GET or POST", i)
		}
		for _, mt := range h.Methods {
			if mt != "GET" && mt != "POST" {
				return fmt.Errorf("hosts[%d].methods: %q is not GET or POST", i, mt)
			}
		}
		if (h.Secret == "") != (h.SecretHeader == "") {
			return fmt.Errorf("hosts[%d].secret: secret and secret_header are given together", i)
		}
		if h.Secret != "" {
			if !declared[h.Secret] {
				return fmt.Errorf("hosts[%d].secret: %q is not in secrets", i, h.Secret)
			}
			if !headerRe.MatchString(h.SecretHeader) || slices.Contains(forbiddenHeaders, strings.ToLower(h.SecretHeader)) {
				return fmt.Errorf("hosts[%d].secret_header: %q is not allowed", i, h.SecretHeader)
			}
		}
	}
	return nil
}

func validHostName(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return false
		}
	}
	return tldRe.MatchString(labels[len(labels)-1])
}

func (m Manifest) checkSecrets() error {
	if len(m.Secrets) > maxSecrets {
		return fmt.Errorf("secrets: at most %d", maxSecrets)
	}
	seen := map[string]bool{}
	for _, s := range m.Secrets {
		if !secretRe.MatchString(s) {
			return fmt.Errorf("secrets: %q must match ^[A-Z][A-Z0-9_]{1,47}$", s)
		}
		if seen[s] {
			return fmt.Errorf("secrets: %q is listed twice", s)
		}
		seen[s] = true
		if !slices.ContainsFunc(m.Hosts, func(h Host) bool { return h.Secret == s }) {
			return fmt.Errorf("secrets: %q is used by no host", s)
		}
	}
	return nil
}

func (m Manifest) checkLimits() error {
	l := m.Limits
	switch {
	case l.TimeoutMS < 100 || l.TimeoutMS > 30000:
		return errors.New("limits.timeout_ms: must be 100 to 30000")
	case l.MemoryMB < 16 || l.MemoryMB > 256:
		return errors.New("limits.memory_mb: must be 16 to 256")
	case l.MaxResultBytes < 1 || l.MaxResultBytes > 262144:
		return errors.New("limits.max_result_bytes: must be 1 to 262144")
	}
	if !m.Outbound() {
		if l.MaxRequests != 0 {
			return errors.New("limits.max_requests: must be 0 with no hosts")
		}
		if l.MaxResponseBytes != 0 {
			return errors.New("limits.max_response_bytes: must be 0 with no hosts")
		}
		return nil
	}
	if l.MaxRequests < 1 || l.MaxRequests > 16 {
		return errors.New("limits.max_requests: must be 1 to 16")
	}
	if l.MaxResponseBytes < 1 || l.MaxResponseBytes > 4194304 {
		return errors.New("limits.max_response_bytes: must be 1 to 4194304")
	}
	return nil
}

// CheckArgs validates a call's arguments against the input schema. Null or empty arguments count
// as an empty object.
func (m Manifest) CheckArgs(args json.RawMessage) error {
	r, err := m.resolveSchema()
	if err != nil {
		return fmt.Errorf("input_schema: %w", err)
	}
	var v any = map[string]any{}
	if t := bytes.TrimSpace(args); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
		dec := json.NewDecoder(bytes.NewReader(t))
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("arguments: %w", err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return errors.New("arguments: more than one JSON value")
		}
	}
	if err := r.Validate(v); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// Outbound reports whether the manifest names at least one host.
func (m Manifest) Outbound() bool { return len(m.Hosts) > 0 }

// Allows returns the manifest host that matches the method, scheme, host and port exactly.
func (m Manifest) Allows(method, scheme, host string, port int) (Host, bool) {
	for _, h := range m.Hosts {
		if h.Scheme == scheme && h.Host == host && h.Port == port && slices.Contains(h.Methods, method) {
			return h, true
		}
	}
	return Host{}, false
}

// FileSHA256 returns the lower-case hex SHA-256 of b.
func FileSHA256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
