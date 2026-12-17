package plugin

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// FuzzManifestParse: any manifest document parses without a panic, a manifest that parses
// validates, and its schema checks any arguments without a panic. Seeds that validate carry
// arguments that pass and arguments that fail, so the corpus starts inside CheckArgs.
//
//	go test ./internal/plugin/ -run '^$' -fuzz '^FuzzManifestParse$' -fuzztime 30s
func FuzzManifestParse(f *testing.F) {
	const minimal = `{"name":"abc","description":"d","input_schema":{"type":"object"},"sha256":"` +
		"0000000000000000000000000000000000000000000000000000000000000000" +
		`","hosts":[],"secrets":[],"limits":{"timeout_ms":100,"memory_mb":16,"max_result_bytes":1,"max_requests":0,"max_response_bytes":0}}`
	recursive := strings.Replace(minimal, `{"type":"object"}`, `{"type":"object","properties":{"a":{"$ref":"#"}}}`, 1)
	for _, s := range []struct{ manifest, args string }{
		{validManifest, `{"city":"Oslo"}`},
		{validManifest, `{"city":5}`},
		{validManifest, `{"a":1}`},
		{minimal, `{"a":[1,{"b":null}]}`},
		{minimal, ``},
		{recursive, `{"a":{"a":{}}}`},
		{`{"hosts":[{"scheme":"https","host":"a.b","port":1,"methods":["GET"]}]}`, `{}`},
		{`{"unknown":1}`, `{}`},
		{"{\"name\":\"\xff\"}", `{}`},
		{`[]`, `null`}, {`null`, `[]`}, {`{`, `{`}, {``, ``}, {`{} {}`, `{} {}`},
	} {
		f.Add([]byte(s.manifest), []byte(s.args))
	}
	f.Fuzz(func(t *testing.T, b, args []byte) {
		m, err := Parse(b)
		if err != nil {
			return
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("a parsed manifest does not validate: %v", err)
		}
		_ = m.Outbound()
		_, _ = m.Allows("GET", "https", "a.example.org", 443, "/a")
		_ = m.CheckArgs(args)
		_ = m.CheckArgs(nil)
	})
}

// schemaCheckBound is the longest Validate, CheckArgs and AddTool may take together on one fuzz
// input. A schema that passes Validate checks small arguments in microseconds; the anyOf ref chain
// in testdata, unrefused, runs for longer than any test.
const schemaCheckBound = 2 * time.Second

// FuzzSchemaArgs: for any input schema and arguments, Validate refuses the schema, or the schema
// checks the arguments and the MCP SDK takes it as a tool's input schema, with no panic and within
// schemaCheckBound (ADR 0023).
//
//	go test ./internal/plugin/ -run '^$' -fuzz '^FuzzSchemaArgs$' -fuzztime 30s
func FuzzSchemaArgs(f *testing.F) {
	for _, s := range []struct{ schema, args string }{
		{`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`, `{"city":"Oslo"}`},
		{`{"type":"object","properties":{"n":{"type":"integer","minimum":0}}}`, `{"n":-1}`},
		{`{"type":"object","properties":{"l":{"type":"array","items":{"type":"string"},"uniqueItems":true}}}`, `{"l":["a","b","a"]}`},
		{`{"type":"object","patternProperties":{"^x":{"anyOf":[{"type":"string"},{"type":"number"}]}}}`, `{"xa":1,"xb":"s"}`},
		{`{"type":"object","properties":{"a":{"oneOf":[{"const":1},{"enum":[1,2]}]}},"not":{"required":["b"]}}`, `{"a":1}`},
		{`{"type":"object","if":{"required":["a"]},"then":{"required":["b"]},"unevaluatedProperties":false}`, `{"a":1}`},
		{string(nestedSchema(maxSchemaDepth)), `{}`},
		{string(nestedSchema(maxSchemaDepth + 1)), `{}`},
		{`{"type":"object","$defs":{"a":{"type":"string"}},"properties":{"a":{"$ref":"#/$defs/a"}}}`, `{"a":"s"}`},
		{`{"type":"object","$REF":"#"}`, `{}`},
	} {
		f.Add([]byte(s.schema), []byte(s.args))
	}
	for _, name := range []string{"schema-self-ref.json", "schema-anyof-ref-chain.json", "schema-x-note-1001-deep.json"} {
		f.Add([]byte(readSchema(f, name)), []byte(`{}`))
	}
	base := mustValid(f)
	f.Fuzz(func(t *testing.T, schema, args []byte) {
		m := base
		m.InputSchema = schema
		done := make(chan struct{})
		go func() {
			defer close(done)
			if m.Validate() != nil {
				return
			}
			_ = m.CheckArgs(args)
			srv := mcp.NewServer(&mcp.Implementation{Name: "fuzz", Version: "0"}, nil)
			srv.AddTool(&mcp.Tool{Name: m.Name, InputSchema: m.InputSchema},
				func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return nil, nil })
		}()
		select {
		case <-done:
		case <-time.After(schemaCheckBound):
			t.Fatalf("Validate, CheckArgs and AddTool ran past %v on schema %.200q", schemaCheckBound, schema)
		}
	})
}
