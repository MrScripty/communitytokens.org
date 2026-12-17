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
	"net/url"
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

	// ManifestSHA256 is the manifest hash: ManifestHash of the bytes Parse read. It is no field of
	// the file.
	ManifestSHA256 string `json:"-"`
}

// Host is one origin the plugin may call, with the methods it may use and, optionally, the secret
// the node adds in a header and the path prefix every request's path must sit under.
type Host struct {
	Scheme       string   `json:"scheme"`
	Host         string   `json:"host"`
	Port         int      `json:"port"`
	Methods      []string `json:"methods"`
	Secret       string   `json:"secret,omitempty"`
	SecretHeader string   `json:"secret_header,omitempty"`
	PathPrefix   string   `json:"path_prefix,omitempty"`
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
	maxPathPrefix  = 256
)

var (
	nameRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{2,47}$`)
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	secretRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,47}$`)
	headerRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
	labelRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	tldRe    = regexp.MustCompile(`[a-z]`)
	// prefixRe is an absolute path of unreserved and sub-delimiter characters, without ';', with no
	// empty segment and no trailing slash, or "/" alone.
	prefixRe = regexp.MustCompile(`^/([A-Za-z0-9._~!$&'()*+,=:@-]+(/[A-Za-z0-9._~!$&'()*+,=:@-]+)*)?$`)

	// forbiddenHeaders are the names a secret may not travel in: headers that frame or route the
	// request, that the node sets itself, and the three a guest may set.
	forbiddenHeaders = []string{
		"host", "content-length", "transfer-encoding", "connection", "cookie",
		"user-agent", "accept-encoding", "expect", "upgrade", "te", "trailer", "proxy-authorization",
		"accept", "accept-language", "content-type",
	}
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
	m.ManifestSHA256 = ManifestHash(b)
	return m, nil
}

// ManifestHash is the manifest hash of a manifest file: the SHA-256, in lower-case hex, of the
// file's bytes exactly as the steward approved them, with no canonical rewriting. Whitespace, key
// order and escapes count, so the node's <name>.json must be a byte-for-byte copy of the approved
// file (ADR 0023). `shasum -a 256 <name>.json` gives the same value.
func ManifestHash(b []byte) string { return FileSHA256(b) }

// ValidName reports whether name is a plugin name the manifest rules allow: ^[a-z][a-z0-9_]{2,47}$,
// not starting with ct_, which the directory tools use.
func ValidName(name string) bool { return nameRe.MatchString(name) && !strings.HasPrefix(name, "ct_") }

// ValidSecretName reports whether name is a secret name a manifest may list:
// ^[A-Z][A-Z0-9_]{1,47}$.
func ValidSecretName(name string) bool { return secretRe.MatchString(name) }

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
	if holdsHeaderKeyword(obj, false) {
		return nil, errors.New(headerKeyword + " is refused: tool arguments travel in the body alone")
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

// headerKeyword is the MCP schema keyword that copies an argument into a request header. The MCP
// SDK refuses a tool whose schema misuses it, so the manifest refuses it anywhere.
const headerKeyword = "x-mcp-header"

// holdsHeaderKeyword reports whether the decoded schema v uses headerKeyword as a keyword at any
// depth. Inside a properties object the keys are property names, so one named x-mcp-header is
// allowed and its schema is still searched.
func holdsHeaderKeyword(v any, propertyNames bool) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, sub := range t {
			if k == headerKeyword && !propertyNames {
				return true
			}
			if holdsHeaderKeyword(sub, !propertyNames && (k == "properties" || k == "patternProperties" || k == "$defs" || k == "definitions" || k == "dependentSchemas")) {
				return true
			}
		}
	case []any:
		for _, sub := range t {
			if holdsHeaderKeyword(sub, false) {
				return true
			}
		}
	}
	return false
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
		if h.PathPrefix != "" && !validPathPrefix(h.PathPrefix) {
			return fmt.Errorf("hosts[%d].path_prefix: must be an absolute path of at most %d bytes with no dot segment, empty segment, trailing slash, escape or ';'", i, maxPathPrefix)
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

func validPathPrefix(p string) bool {
	if len(p) > maxPathPrefix || !prefixRe.MatchString(p) {
		return false
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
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
		if !ValidSecretName(s) {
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
// as an empty object. Arguments with a duplicate key in any object fail: a decoder keeps the last
// of two equal keys, so the schema would check one reading and a plugin's parser could act on
// another.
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
		a, err := ScanArgs(t)
		if err != nil {
			return fmt.Errorf("arguments: %w", err)
		}
		if a.DupKey {
			return errors.New("arguments: an object holds a key twice") // the key is argument text, kept out of the error
		}
	}
	if err := r.Validate(v); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// Args is what ScanArgs finds in a tool call's arguments.
type Args struct {
	Depth   int  // the deepest nesting of objects and arrays; the top-level object is depth 1
	DupKey  bool // an object holds a key twice
	BadText bool // a key or string value breaks TextScan's rule
}

// ScanArgs walks the tokens of b, one JSON value, once. Keys and strings are read decoded, so an
// escape counts as the character it stands for, and each is a text of its own. Keys compare under
// strings.EqualFold, so "mode" and "Mode" are the same key: Go's encoding/json matches field names
// without regard to case, and a plugin built on it would read the value the schema did not check.
// The decoder reads invalid UTF-8 as U+FFFD, so a caller that refuses it checks the raw bytes. For
// anything other than one JSON value ScanArgs returns an error with what it read up to there.
func ScanArgs(b []byte) (Args, error) {
	type frame struct {
		seen    map[string]bool // nil for an array
		wantKey bool
	}
	var (
		a     Args
		stack []*frame
		done  bool // one whole value has been read
	)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) && len(stack) == 0 {
			return a, nil
		}
		if err == nil && done {
			err = errors.New("more than one JSON value")
		}
		if err != nil {
			return a, err
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if s, ok := tok.(string); ok && !SafeText(s) {
			a.BadText = true
		}
		if top != nil && top.seen != nil && top.wantKey {
			if s, ok := tok.(string); ok {
				key := foldKey(s)
				a.DupKey = a.DupKey || top.seen[key]
				top.seen[key], top.wantKey = true, false
				continue
			}
		}
		if top != nil && top.seen != nil {
			top.wantKey = true // a value ends here, or the object closes below
		}
		switch tok {
		case json.Delim('{'):
			stack = append(stack, &frame{seen: map[string]bool{}, wantKey: true})
		case json.Delim('['):
			stack = append(stack, &frame{})
		case json.Delim('}'), json.Delim(']'):
			stack = stack[:len(stack)-1]
		}
		a.Depth = max(a.Depth, len(stack))
		done = len(stack) == 0
	}
}

// foldKey maps each rune of s to the smallest rune of its simple case-folding orbit, so two
// strings have the same foldKey exactly when strings.EqualFold reports them equal.
func foldKey(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}

// Outbound reports whether the manifest names at least one host.
func (m Manifest) Outbound() bool { return len(m.Hosts) > 0 }

// Allows returns the manifest host that matches the method, scheme, host and port exactly, and
// whose path_prefix, when it has one, holds path. path is the request's path as it is sent, with
// its escapes; a host without a path_prefix matches every path.
func (m Manifest) Allows(method, scheme, host string, port int, path string) (Host, bool) {
	for _, h := range m.Hosts {
		if h.Scheme == scheme && h.Host == host && h.Port == port && slices.Contains(h.Methods, method) &&
			underPrefix(h.PathPrefix, path) {
			return h, true
		}
	}
	return Host{}, false
}

// underPrefix reports whether the escaped path, decoded, is prefix or lies below it. It refuses
// every path a server could read as another.
func underPrefix(prefix, escaped string) bool {
	if prefix == "" {
		return true
	}
	if escaped == "" {
		escaped = "/"
	}
	if low := strings.ToLower(escaped); strings.Contains(low, "%2f") || strings.Contains(low, "%5c") {
		return false
	}
	p, err := url.PathUnescape(escaped)
	if err != nil || !strings.HasPrefix(p, "/") || !utf8.ValidString(p) || strings.ContainsAny(p, "\\%") ||
		strings.IndexFunc(p, func(c rune) bool { return c < 0x20 || c == 0x7f }) >= 0 {
		return false
	}
	segs := strings.Split(p[1:], "/")
	for i, seg := range segs {
		if seg == "" && i < len(segs)-1 {
			return false
		}
		if name, _, _ := strings.Cut(seg, ";"); name != "" && strings.Trim(name, ". ") == "" {
			return false
		}
	}
	return prefix == "/" || p == prefix || strings.HasPrefix(p, prefix+"/")
}

// FileSHA256 returns the lower-case hex SHA-256 of b.
func FileSHA256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
