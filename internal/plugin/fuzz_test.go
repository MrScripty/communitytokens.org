package plugin

import (
	"encoding/json"
	"testing"
)

// FuzzManifestParse: any manifest document parses without a panic, a manifest that parses
// validates, and its schema checks arguments without a panic.
//
//	go test ./internal/plugin/ -run '^$' -fuzz FuzzManifestParse -fuzztime 20s
func FuzzManifestParse(f *testing.F) {
	for _, s := range []string{
		validManifest,
		`{"name":"abc","description":"d","input_schema":{"type":"object"},"sha256":"` +
			"0000000000000000000000000000000000000000000000000000000000000000" +
			`","hosts":[],"secrets":[],"limits":{"timeout_ms":100,"memory_mb":16,"max_result_bytes":1,"max_requests":0,"max_response_bytes":0}}`,
		`{"name":"abc","input_schema":{"type":"object","properties":{"a":{"$ref":"#"}}}}`,
		`{"hosts":[{"scheme":"https","host":"a.b","port":1,"methods":["GET"]}]}`,
		`{"unknown":1}`,
		"{\"name\":\"\xff\"}",
		`[]`, `null`, `{`, ``, `{} {}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Parse(b)
		if err != nil {
			return
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("a parsed manifest does not validate: %v", err)
		}
		_ = m.Outbound()
		_, _ = m.Allows("GET", "https", "a.example.org", 443, "/a")
		_ = m.CheckArgs(json.RawMessage(`{"a":1}`))
		_ = m.CheckArgs(nil)
	})
}
