package plugin

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"
)

const validManifest = `{
 "name": "weather_lookup",
 "description": "Looks up the weather.",
 "input_schema": {"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false},
 "sha256": "0000000000000000000000000000000000000000000000000000000000000000",
 "hosts": [{"scheme":"https","host":"api.example.org","port":443,"methods":["GET"],"secret":"API_KEY","secret_header":"X-Api-Key"}],
 "secrets": ["API_KEY"],
 "limits": {"timeout_ms":5000,"memory_mb":64,"max_result_bytes":4096,"max_requests":4,"max_response_bytes":65536}
}`

func mustValid(t testing.TB) Manifest {
	t.Helper()
	m, err := Parse([]byte(validManifest))
	if err != nil {
		t.Fatalf("valid manifest refused: %v", err)
	}
	return m
}

func TestManifestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		field  string // empty: valid
	}{
		{"valid", func(m *Manifest) {}, ""},
		{"name too short", func(m *Manifest) { m.Name = "ab" }, "name"},
		{"name uppercase", func(m *Manifest) { m.Name = "Weather" }, "name"},
		{"name leading digit", func(m *Manifest) { m.Name = "1abc" }, "name"},
		{"name too long", func(m *Manifest) { m.Name = "a" + strings.Repeat("b", 48) }, "name"},
		{"name longest", func(m *Manifest) { m.Name = "a" + strings.Repeat("b", 47) }, ""},
		{"name ct prefix", func(m *Manifest) { m.Name = "ct_tool" }, "name"},
		{"description empty", func(m *Manifest) { m.Description = "" }, "description"},
		{"description too long", func(m *Manifest) { m.Description = strings.Repeat("a", 1025) }, "description"},
		{"description longest", func(m *Manifest) { m.Description = strings.Repeat("a", 1024) }, ""},
		{"description bad utf8", func(m *Manifest) { m.Description = "a\xffb" }, "description"},
		{"description control", func(m *Manifest) { m.Description = "a\nb" }, "description"},
		{"schema empty", func(m *Manifest) { m.InputSchema = nil }, "input_schema"},
		{"schema array", func(m *Manifest) { m.InputSchema = json.RawMessage(`[]`) }, "input_schema"},
		{"schema type string", func(m *Manifest) { m.InputSchema = json.RawMessage(`{"type":"string"}`) }, "input_schema"},
		{"schema no type", func(m *Manifest) { m.InputSchema = json.RawMessage(`{}`) }, "input_schema"},
		{"schema unresolvable", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","properties":{"a":{"$ref":"#/$defs/missing"}}}`)
		}, "input_schema"},
		{"schema too big", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","description":"` + strings.Repeat("a", 16384) + `"}`)
		}, "input_schema"},
		{"schema header at root", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","x-mcp-header":"X-City"}`)
		}, "input_schema"},
		{"schema header on a property", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","properties":{"city":{"type":"string","x-mcp-header":"X-City"}}}`)
		}, "input_schema"},
		{"schema header deep", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"array","items":{"type":"object","properties":{"b":{"type":"object","x-mcp-header":"X-B"}}}}}}`)
		}, "input_schema"},
		{"schema header as a property name", func(m *Manifest) {
			m.InputSchema = json.RawMessage(`{"type":"object","properties":{"x-mcp-header":{"type":"string"}}}`)
		}, ""},
		{"sha short", func(m *Manifest) { m.SHA256 = "abc" }, "sha256"},
		{"sha upper", func(m *Manifest) { m.SHA256 = strings.Repeat("A", 64) }, "sha256"},
		{"sha not hex", func(m *Manifest) { m.SHA256 = strings.Repeat("g", 64) }, "sha256"},
		{"hosts nine", func(m *Manifest) {
			m.Hosts = nil
			m.Secrets = nil
			for i := 0; i < 9; i++ {
				m.Hosts = append(m.Hosts, Host{Scheme: "https", Host: "h" + string(rune('a'+i)) + ".example.org", Port: 443, Methods: []string{"GET"}})
			}
		}, "hosts"},
		{"hosts eight", func(m *Manifest) {
			m.Hosts = nil
			m.Secrets = nil
			for i := 0; i < 8; i++ {
				m.Hosts = append(m.Hosts, Host{Scheme: "https", Host: "h" + string(rune('a'+i)) + ".example.org", Port: 443, Methods: []string{"GET"}})
			}
		}, ""},
		{"scheme http", func(m *Manifest) { m.Hosts[0].Scheme = "http" }, "hosts"},
		{"host upper", func(m *Manifest) { m.Hosts[0].Host = "API.example.org" }, "hosts"},
		{"host no dot", func(m *Manifest) { m.Hosts[0].Host = "example" }, "hosts"},
		{"host trailing dot", func(m *Manifest) { m.Hosts[0].Host = "example.org." }, "hosts"},
		{"host ipv4", func(m *Manifest) { m.Hosts[0].Host = "93.184.216.34" }, "hosts"},
		{"host ipv6", func(m *Manifest) { m.Hosts[0].Host = "[::1]" }, "hosts"},
		{"host localhost", func(m *Manifest) { m.Hosts[0].Host = "localhost" }, "hosts"},
		{"host dot localhost", func(m *Manifest) { m.Hosts[0].Host = "a.localhost" }, "hosts"},
		{"host underscore", func(m *Manifest) { m.Hosts[0].Host = "a_b.example.org" }, "hosts"},
		{"host with port", func(m *Manifest) { m.Hosts[0].Host = "example.org:443" }, "hosts"},
		{"host empty label", func(m *Manifest) { m.Hosts[0].Host = "a..org" }, "hosts"},
		{"host leading hyphen", func(m *Manifest) { m.Hosts[0].Host = "-a.example.org" }, "hosts"},
		{"host numeric tld", func(m *Manifest) { m.Hosts[0].Host = "127.0.0.1.1" }, "hosts"},
		{"port zero", func(m *Manifest) { m.Hosts[0].Port = 0 }, "hosts"},
		{"port high", func(m *Manifest) { m.Hosts[0].Port = 65536 }, "hosts"},
		{"port max", func(m *Manifest) { m.Hosts[0].Port = 65535 }, ""},
		{"methods empty", func(m *Manifest) { m.Hosts[0].Methods = nil }, "hosts"},
		{"methods delete", func(m *Manifest) { m.Hosts[0].Methods = []string{"DELETE"} }, "hosts"},
		{"methods lower", func(m *Manifest) { m.Hosts[0].Methods = []string{"get"} }, "hosts"},
		{"methods both", func(m *Manifest) { m.Hosts[0].Methods = []string{"GET", "POST"} }, ""},
		{"secret without header", func(m *Manifest) { m.Hosts[0].SecretHeader = "" }, "hosts"},
		{"header without secret", func(m *Manifest) { m.Hosts[0].Secret = "" }, "hosts"},
		{"secret not declared", func(m *Manifest) { m.Hosts[0].Secret = "OTHER_KEY" }, "hosts"},
		{"header Host", func(m *Manifest) { m.Hosts[0].SecretHeader = "Host" }, "hosts"},
		{"header content-length", func(m *Manifest) { m.Hosts[0].SecretHeader = "content-length" }, "hosts"},
		{"header Transfer-Encoding", func(m *Manifest) { m.Hosts[0].SecretHeader = "Transfer-Encoding" }, "hosts"},
		{"header Connection", func(m *Manifest) { m.Hosts[0].SecretHeader = "CONNECTION" }, "hosts"},
		{"header Cookie", func(m *Manifest) { m.Hosts[0].SecretHeader = "Cookie" }, "hosts"},
		{"header User-Agent", func(m *Manifest) { m.Hosts[0].SecretHeader = "User-Agent" }, "hosts"},
		{"header accept-encoding", func(m *Manifest) { m.Hosts[0].SecretHeader = "accept-encoding" }, "hosts"},
		{"header Expect", func(m *Manifest) { m.Hosts[0].SecretHeader = "Expect" }, "hosts"},
		{"header Upgrade", func(m *Manifest) { m.Hosts[0].SecretHeader = "Upgrade" }, "hosts"},
		{"header TE", func(m *Manifest) { m.Hosts[0].SecretHeader = "TE" }, "hosts"},
		{"header Trailer", func(m *Manifest) { m.Hosts[0].SecretHeader = "Trailer" }, "hosts"},
		{"header Proxy-Authorization", func(m *Manifest) { m.Hosts[0].SecretHeader = "Proxy-Authorization" }, "hosts"},
		{"header Accept", func(m *Manifest) { m.Hosts[0].SecretHeader = "Accept" }, "hosts"},
		{"header Accept-Language", func(m *Manifest) { m.Hosts[0].SecretHeader = "Accept-Language" }, "hosts"},
		{"header Content-Type", func(m *Manifest) { m.Hosts[0].SecretHeader = "Content-Type" }, "hosts"},
		{"path prefix", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1" }, ""},
		{"path prefix deep", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1/forecast-2_x.y~z" }, ""},
		{"path prefix root", func(m *Manifest) { m.Hosts[0].PathPrefix = "/" }, ""},
		{"path prefix relative", func(m *Manifest) { m.Hosts[0].PathPrefix = "v1" }, "hosts"},
		{"path prefix trailing slash", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1/" }, "hosts"},
		{"path prefix dot dot", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1/../admin" }, "hosts"},
		{"path prefix dot", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1/./x" }, "hosts"},
		{"path prefix double slash", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1//x" }, "hosts"},
		{"path prefix escape", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1%2fx" }, "hosts"},
		{"path prefix space", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1 x" }, "hosts"},
		{"path prefix query", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1?x" }, "hosts"},
		{"path prefix fragment", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1#x" }, "hosts"},
		{"path prefix semicolon", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1;x" }, "hosts"},
		{"path prefix backslash", func(m *Manifest) { m.Hosts[0].PathPrefix = "/v1\\x" }, "hosts"},
		{"path prefix longest", func(m *Manifest) { m.Hosts[0].PathPrefix = "/" + strings.Repeat("a", 255) }, ""},
		{"path prefix too long", func(m *Manifest) { m.Hosts[0].PathPrefix = "/" + strings.Repeat("a", 256) }, "hosts"},
		{"header bad char", func(m *Manifest) { m.Hosts[0].SecretHeader = "X Key" }, "hosts"},
		{"header digit first", func(m *Manifest) { m.Hosts[0].SecretHeader = "1Key" }, "hosts"},
		{"header too long", func(m *Manifest) { m.Hosts[0].SecretHeader = "X" + strings.Repeat("a", 64) }, "hosts"},
		{"secrets nine", func(m *Manifest) {
			m.Hosts[0].Secret, m.Hosts[0].SecretHeader = "", ""
			m.Secrets = nil
			for i := 0; i < 9; i++ {
				m.Secrets = append(m.Secrets, "KEY_"+string(rune('A'+i)))
			}
		}, "secrets"},
		{"secret lower", func(m *Manifest) { m.Secrets = []string{"api_key"}; m.Hosts[0].Secret = "api_key" }, "secrets"},
		{"secret one char", func(m *Manifest) { m.Secrets = []string{"A"}; m.Hosts[0].Secret = "A" }, "secrets"},
		{"secret unused", func(m *Manifest) { m.Secrets = []string{"API_KEY", "UNUSED_KEY"} }, "secrets"},
		{"timeout low", func(m *Manifest) { m.Limits.TimeoutMS = 99 }, "limits.timeout_ms"},
		{"timeout min", func(m *Manifest) { m.Limits.TimeoutMS = 100 }, ""},
		{"timeout high", func(m *Manifest) { m.Limits.TimeoutMS = 30001 }, "limits.timeout_ms"},
		{"timeout max", func(m *Manifest) { m.Limits.TimeoutMS = 30000 }, ""},
		{"memory low", func(m *Manifest) { m.Limits.MemoryMB = 15 }, "limits.memory_mb"},
		{"memory min", func(m *Manifest) { m.Limits.MemoryMB = 16 }, ""},
		{"memory high", func(m *Manifest) { m.Limits.MemoryMB = 257 }, "limits.memory_mb"},
		{"result zero", func(m *Manifest) { m.Limits.MaxResultBytes = 0 }, "limits.max_result_bytes"},
		{"result high", func(m *Manifest) { m.Limits.MaxResultBytes = 262145 }, "limits.max_result_bytes"},
		{"result max", func(m *Manifest) { m.Limits.MaxResultBytes = 262144 }, ""},
		{"requests zero with hosts", func(m *Manifest) { m.Limits.MaxRequests = 0 }, "limits.max_requests"},
		{"requests high", func(m *Manifest) { m.Limits.MaxRequests = 17 }, "limits.max_requests"},
		{"requests max", func(m *Manifest) { m.Limits.MaxRequests = 16 }, ""},
		{"response zero with hosts", func(m *Manifest) { m.Limits.MaxResponseBytes = 0 }, "limits.max_response_bytes"},
		{"response high", func(m *Manifest) { m.Limits.MaxResponseBytes = 4194305 }, "limits.max_response_bytes"},
		{"response max", func(m *Manifest) { m.Limits.MaxResponseBytes = 4194304 }, ""},
		{"no hosts, no requests", func(m *Manifest) {
			m.Hosts, m.Secrets = nil, nil
			m.Limits.MaxRequests, m.Limits.MaxResponseBytes = 0, 0
		}, ""},
		{"no hosts, requests set", func(m *Manifest) {
			m.Hosts, m.Secrets = nil, nil
			m.Limits.MaxResponseBytes = 0
		}, "limits.max_requests"},
		{"no hosts, response set", func(m *Manifest) {
			m.Hosts, m.Secrets = nil, nil
			m.Limits.MaxRequests = 0
		}, "limits.max_response_bytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mustValid(t)
			tc.mutate(&m)
			err := m.Validate()
			if tc.field == "" {
				if err != nil {
					t.Fatalf("expected valid, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error naming %q, got none", tc.field)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("error %q does not name %q", err, tc.field)
			}
		})
	}
}

func TestManifestParseStrict(t *testing.T) {
	bad := map[string]string{
		"unknown field":      strings.Replace(validManifest, `"name"`, `"extra":1,"name"`, 1),
		"two objects":        validManifest + validManifest,
		"trailing text":      validManifest + " x",
		"array":              "[" + validManifest + "]",
		"null":               "null",
		"empty":              "",
		"unknown host field": strings.Replace(validManifest, `"scheme"`, `"path":"/","scheme"`, 1),
		"unknown limit":      strings.Replace(validManifest, `"timeout_ms"`, `"cpu":1,"timeout_ms"`, 1),
		"invalid manifest":   strings.Replace(validManifest, `weather_lookup`, `ct_x`, 1),
	}
	for name, in := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(in)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	if _, err := Parse([]byte(validManifest + "\n  \n")); err != nil {
		t.Fatalf("trailing white space refused: %v", err)
	}
}

func TestCheckArgs(t *testing.T) {
	m := mustValid(t)
	tests := []struct {
		name string
		args string
		ok   bool
	}{
		{"valid", `{"city":"Oslo"}`, true},
		{"missing", `{}`, false},
		{"extra", `{"city":"Oslo","x":1}`, false},
		{"wrong type", `{"city":5}`, false},
		{"null", `null`, false},
		{"empty", ``, false},
		{"not json", `{`, false},
		{"array", `[]`, false},
		{"trailing", `{"city":"a"} {}`, false},
		{"duplicate key", `{"city":"Oslo","city":"Bergen"}`, false},
		{"duplicate key once escaped", `{"city":"Oslo","\u0063ity":"Bergen"}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := m.CheckArgs(json.RawMessage(tc.args))
			if (err == nil) != tc.ok {
				t.Fatalf("CheckArgs(%q) = %v, want ok=%v", tc.args, err, tc.ok)
			}
		})
	}
	loose := mustValid(t)
	loose.InputSchema = json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`)
	for _, a := range []string{`null`, ``, `{}`, `{"n":3}`} {
		if err := loose.CheckArgs(json.RawMessage(a)); err != nil {
			t.Errorf("CheckArgs(%q) on a schema with no required field: %v", a, err)
		}
	}
	for _, a := range []string{`{"n":3,"o":{"a":1,"a":2}}`, `{"n":3,"o":[{"a":1},{"b":{"c":1,"c":1}}]}`, `{"n":3,"n":3}`} {
		if err := loose.CheckArgs(json.RawMessage(a)); err == nil {
			t.Errorf("CheckArgs(%q) passed a duplicate key", a)
		}
	}
	for _, a := range []string{`{"mode":"read","Mode":"delete"}`, `{"n":3,"o":{"mode":"read","MODE":"delete"}}`, `{"o":[{"b":{"k":1,"K":2}}]}`,
		`{"mode":1,"\u004dode":2}`, `{"k":1,"\u212a":2}`, "{\"k\":1,\"\u212a\":2}"} {
		if err := loose.CheckArgs(json.RawMessage(a)); err == nil {
			t.Errorf("CheckArgs(%q) passed keys that differ in case alone", a)
		}
	}
	for _, a := range []string{`{"o":{"mode":1},"p":{"Mode":1}}`, `{"o":[{"k":1},{"K":2}]}`} {
		if err := loose.CheckArgs(json.RawMessage(a)); err != nil {
			t.Errorf("CheckArgs(%q): case twins in separate objects are no duplicate: %v", a, err)
		}
	}
	for _, a := range []string{`{"n":3,"o":{"a":1},"p":{"a":1}}`, `{"o":[{"a":1},{"a":2}]}`, `{"o":{"a":{"a":{"a":1}}}}`} {
		if err := loose.CheckArgs(json.RawMessage(a)); err != nil {
			t.Errorf("CheckArgs(%q): the same key in separate objects is no duplicate: %v", a, err)
		}
	}
	if err := loose.CheckArgs(json.RawMessage(`{"n":1.5}`)); err == nil {
		t.Error("a fractional number passed an integer schema")
	}
	broken := mustValid(t)
	broken.InputSchema = json.RawMessage(`{"type":`)
	if err := broken.CheckArgs(json.RawMessage(`{}`)); err == nil {
		t.Error("a broken schema checked an argument")
	}
}

// TestFoldKey: two keys share a foldKey exactly when strings.EqualFold reports them equal.
func TestFoldKey(t *testing.T) {
	keys := []string{"mode", "Mode", "MODE", "k", "K", "\u212a", "σ", "ς", "Σ", "ss", "ß", "straße", "STRASSE", "a", "b", "", "é", "É"}
	for _, a := range keys {
		for _, b := range keys {
			if (foldKey(a) == foldKey(b)) != strings.EqualFold(a, b) {
				t.Errorf("foldKey(%q)==foldKey(%q) is %v, EqualFold is %v", a, b, foldKey(a) == foldKey(b), strings.EqualFold(a, b))
			}
		}
	}
}

// TestScanArgs: nesting depth, a key held twice under case folding, the text rule on decoded keys
// and strings, and an error with what was read so far for anything other than one JSON value.
func TestScanArgs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Args
		err  bool
	}{
		{"empty", ``, Args{}, false},
		{"flat", `{"a":"b"}`, Args{Depth: 1}, false},
		{"nested", `{"a":[{"b":[]}]}`, Args{Depth: 4}, false},
		{"siblings do not add up", `[[1],[2]]`, Args{Depth: 2}, false},
		{"brackets in a string", `{"a":"[[["}`, Args{Depth: 1}, false},
		{"a key held twice", `{"a":1,"a":2}`, Args{Depth: 1, DupKey: true}, false},
		{"an escaped key twin", `{"a":1,"a":2}`, Args{Depth: 1, DupKey: true}, false},
		{"a case twin", `{"k":1,"\u212a":2}`, Args{Depth: 1, DupKey: true}, false},
		{"twins in separate objects", `[{"a":1},{"A":1}]`, Args{Depth: 2}, false},
		{"a value equal to its key", `{"a":"a","b":"a"}`, Args{Depth: 1}, false},
		{"an escaped override in a value", `{"a":"\u202e"}`, Args{Depth: 1, BadText: true}, false},
		{"an escaped control in a key", `{"\u0001":1}`, Args{Depth: 1, BadText: true}, false},
		{"a backspace escape", `["\b"]`, Args{Depth: 1, BadText: true}, false},
		{"a lone escaped surrogate", `{"a":"\ud800"}`, Args{Depth: 1}, false},
		{"a tag sequence left open", "{\"a\":\"\U0001f3f4\U000e0067\"}", Args{Depth: 1, BadText: true}, false},
		{"cut off", `{"a":[`, Args{Depth: 2}, true},
		{"two values", `{} {}`, Args{Depth: 1}, true},
		{"a raw control in a string", "{\"a\":\"\x01\"}", Args{Depth: 1}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ScanArgs([]byte(c.in))
			if got != c.want || (err != nil) != c.err {
				t.Fatalf("ScanArgs(%q) = %+v, %v; want %+v, error %v", c.in, got, err, c.want, c.err)
			}
		})
	}
}

func TestAllows(t *testing.T) {
	m := mustValid(t)
	m.Hosts = append(m.Hosts, Host{Scheme: "https", Host: "post.example.org", Port: 8443, Methods: []string{"GET", "POST"}})
	tests := []struct {
		name                 string
		method, scheme, host string
		port                 int
		ok                   bool
	}{
		{"match", "GET", "https", "api.example.org", 443, true},
		{"method", "POST", "https", "api.example.org", 443, false},
		{"scheme", "GET", "http", "api.example.org", 443, false},
		{"host", "GET", "https", "other.example.org", 443, false},
		{"host upper", "GET", "https", "API.example.org", 443, false},
		{"host suffix", "GET", "https", "x.api.example.org", 443, false},
		{"port", "GET", "https", "api.example.org", 8443, false},
		{"second host post", "POST", "https", "post.example.org", 8443, true},
		{"method lower", "get", "https", "api.example.org", 443, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, ok := m.Allows(tc.method, tc.scheme, tc.host, tc.port, "/any/path")
			if ok != tc.ok {
				t.Fatalf("Allows = %v, want %v", ok, tc.ok)
			}
			if ok && h.Host != tc.host {
				t.Fatalf("returned host %q", h.Host)
			}
		})
	}
	h, _ := m.Allows("GET", "https", "api.example.org", 443, "/")
	if h.Secret != "API_KEY" || h.SecretHeader != "X-Api-Key" {
		t.Fatalf("host lost its secret: %+v", h)
	}
}

// TestAllowsPathPrefix checks the path against a host's path_prefix as decoded, after refusing
// any spelling a server could read as another path.
func TestAllowsPathPrefix(t *testing.T) {
	m := mustValid(t)
	m.Hosts[0].PathPrefix = "/v1"
	m.Hosts = append(m.Hosts, Host{Scheme: "https", Host: "open.example.org", Port: 443, Methods: []string{"GET"}})
	tests := []struct {
		path string
		ok   bool
	}{
		{"/v1", true},
		{"/v1/forecast", true},
		{"/v1/forecast/", true},
		{"/v1/a%20b", true},
		{"/v1/caf%C3%A9", true},
		{"", false},
		{"/", false},
		{"/v1x", false},
		{"/v2/forecast", false},
		{"/V1/forecast", false},
		{"/admin/v1", false},
		{"/v1/../admin", false},
		{"/v1/%2e%2e/admin", false},
		{"/v1/%2E%2E/admin", false},
		{"/v1/./forecast", false},
		{"/v1/..;/admin", false},
		{"/v1/.;x/admin", false},
		{"/v1%2fforecast", false},
		{"/v1/a%2Fb", false},
		{"/v1/a%5cb", false},
		{"/v1/%5c..%5cadmin", false},
		{"/v1//forecast", false},
		{"/v1/a%00b", false},
		{"/v1/a%zzb", false},
		{"/v1/a%", false},
		{"//v1/forecast", false},
		{"/v1/a..b", true},
		{"/v1/.well-known", true},
		{"/v1/%c0%ae%c0%ae/admin", false},
		{"/v1/%ff", false},
		{"/v1/..%20/admin", false},
		{"/v1/.../admin", false},
		{"/v1/%20./admin", false},
		{"/v1/%20%20/admin", false},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			if _, ok := m.Allows("GET", "https", "api.example.org", 443, tc.path); ok != tc.ok {
				t.Fatalf("Allows(%q) = %v, want %v", tc.path, ok, tc.ok)
			}
		})
	}
	// A host with no path_prefix matches every path.
	for _, p := range []string{"", "/", "/v1/../admin", "/a%2Fb"} {
		if _, ok := m.Allows("GET", "https", "open.example.org", 443, p); !ok {
			t.Errorf("open host refused %q", p)
		}
	}
	// A root prefix matches every path that passes the spelling checks.
	m.Hosts[0].PathPrefix = "/"
	for _, tc := range []struct {
		path string
		ok   bool
	}{{"/", true}, {"/anything/here", true}, {"", true}, {"/a/../b", false}} {
		if _, ok := m.Allows("GET", "https", "api.example.org", 443, tc.path); ok != tc.ok {
			t.Errorf("root prefix: Allows(%q) = %v, want %v", tc.path, ok, tc.ok)
		}
	}
}

func TestOutbound(t *testing.T) {
	m := mustValid(t)
	if !m.Outbound() {
		t.Error("manifest with a host is not outbound")
	}
	m.Hosts = nil
	if m.Outbound() {
		t.Error("manifest with no host is outbound")
	}
}

func TestFileSHA256(t *testing.T) {
	if got, want := FileSHA256([]byte("abc")), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"; got != want {
		t.Fatalf("got %s", got)
	}
}

// readSchema returns one of the hostile schemas in testdata: Sev's three review cases on #211 and
// #212, as rebuilt from the review threads.
func readSchema(t testing.TB, name string) json.RawMessage {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return json.RawMessage(bytes.TrimSpace(b))
}

// nestedSchema returns an object schema whose deepest value sits depth levels down, counting the
// schema itself as level 1 and every object and array below it, all inside the unknown keyword
// x-note.
func nestedSchema(depth int) json.RawMessage {
	return json.RawMessage(`{"type":"object","x-note":` + strings.Repeat("[", depth-1) + strings.Repeat("]", depth-1) + `}`)
}

func TestValidateBoundsSchema(t *testing.T) {
	tests := []struct {
		name   string
		schema json.RawMessage
		rule   string // empty: valid
	}{
		{"self-referencing $ref", readSchema(t, "schema-self-ref.json"), `"$ref"`},
		{"anyOf ref chain", readSchema(t, "schema-anyof-ref-chain.json"), `"$`},
		{"1001 deep under x-note", readSchema(t, "schema-x-note-1001-deep.json"), "deeper than 32 levels"},
		{"depth 32", nestedSchema(maxSchemaDepth), ""},
		{"depth 33", nestedSchema(maxSchemaDepth + 1), "deeper than 32 levels"},
		{"depth 33 in properties", json.RawMessage(`{"type":"object","properties":{"a":` +
			strings.Repeat(`{"type":"object","properties":{"a":`, 15) + `{"type":"string"}` +
			strings.Repeat(`}}`, 15) + `}}`), "deeper than 32 levels"},
		{"depth 33 in a default", json.RawMessage(`{"type":"object","default":` +
			strings.Repeat(`{"a":`, 32) + `0` + strings.Repeat(`}`, 32) + `}`), "deeper than 32 levels"},
		{"local $ref", json.RawMessage(`{"type":"object","properties":{"a":{"$ref":"#/properties/b"},"b":{"type":"string"}}}`), `"$ref"`},
		{"$dynamicRef", json.RawMessage(`{"type":"object","$dynamicAnchor":"x","properties":{"a":{"$dynamicRef":"#x"}}}`), `"$dynamicRef"`},
		{"$defs alone", json.RawMessage(`{"type":"object","$defs":{"s":{"type":"string"}}}`), `"$defs"`},
		{"escaped $ref", json.RawMessage(`{"type":"object","properties":{"a":{"\u0024ref":"#"}}}`), `"$ref"`},
		{"$ref under an unknown keyword", json.RawMessage(`{"type":"object","x-note":{"$ref":"#"}}`), `"$ref"`},
		{"$ref as a property name", json.RawMessage(`{"type":"object","properties":{"$ref":{"type":"string"}}}`), `"$ref"`},
		{"$ref as a string value", json.RawMessage(`{"type":"object","properties":{"a":{"const":"$ref"}}}`), ""},
		// encoding/json matches field names in any case, so each spelling below decodes as the keyword.
		{"$REF", json.RawMessage(`{"type":"object","$REF":"#"}`), `"$REF"`},
		{"$DynamicRef", json.RawMessage(`{"type":"object","$dynamicAnchor":"x","properties":{"a":{"$DynamicRef":"#x"}}}`), `"$DynamicRef"`},
		{"$Ref with definitions", json.RawMessage(`{"type":"object","definitions":{"s":{"type":"string"}},"properties":{"a":{"$Ref":"#/definitions/s"}}}`), `"$Ref"`},
		{"$DEFS", json.RawMessage(`{"type":"object","$DEFS":{"s":{"type":"string"}}}`), `"$DEFS"`},
		{"$defs with a long s", json.RawMessage(`{"type":"object","$def\u017f":{"s":{"type":"string"}}}`), "is refused"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mustValid(t)
			m.InputSchema = tc.schema
			err := m.Validate()
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("expected valid, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error naming %q, got none", tc.rule)
			}
			for _, want := range []string{"input_schema", m.Name, tc.rule} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not name %q", err, want)
				}
			}
		})
	}
}
