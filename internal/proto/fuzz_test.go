package proto

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// FuzzFrameDecode: any message either side receives decodes without a panic, and a frame that
// decodes encodes to a form that decodes to the same encoding again, so a relayed frame keeps its
// meaning.
//
//	go test ./internal/proto/ -run '^$' -fuzz FuzzFrameDecode -fuzztime 20s
func FuzzFrameDecode(f *testing.F) {
	for _, s := range []string{
		`{"t":"ping"}`,
		`{"t":"welcome","h":{"box":"sevslaptop"}}`,
		`{"t":"req","id":3,"m":"POST","p":"/v1/chat/completions","h":{"Content-Type":"application/json"},"b":"eyJtb2RlbCI6InF3ZW4yLjU6MC41YiJ9"}`,
		`{"t":"head","id":3,"s":200,"h":{"Content-Type":"text/event-stream"}}`,
		`{"t":"body","id":3,"b":"ZGF0YTogW0RPTkVdCgo="}`,
		`{"t":"error","id":3,"e":"engine stopped mid-answer"}`,
		`{"t":"end","id":3,"timing":{"engine_sent_ms":2,"engine_first_byte_ms":1500}}`,
		`{"t":"end","id":3,"timing":{"engine_sent_ms":-1,"engine_first_byte_ms":1e30}}`,
		`{"t":"end","id":3,"timing":{}}`,
		`{"t":"cancel","id":18446744073709551615}`,
		`{"t":"hello","card":{"Hostname":"sevslaptop","Hardware":{"Chip":"Apple M4 Pro","MemoryGB":48,"GPU":"Apple M4 Pro","GPUCores":20,"OS":"macOS 15.7.4","Arch":"arm64"},` +
			`"Engine":{"Name":"Ollama","Version":"0.40.21","BaseURL":"http://127.0.0.1:11434"},` +
			`"Models":[{"Name":"qwen4:35b-a3b","Parameters":"56.8B","Quantization":"nvfp4","ContextLength":1048576,"think_off":{"think":false}}],"AgentVersion":"0.1.0"}}`,
		`{"t":"hello","card":{"Models":[{"Name":"m","think_off":null}]}}`,
		`{"t":"hello","card":{"Models":[{"Name":"qwen3-8b","ContextLength":32768,"engine":{"name":"llama.cpp","version":"b1234"},"capabilities":["chat"]},` +
			`{"Name":"flux2","engine":{},"capabilities":[]},{"Name":"x","engine":null,"capabilities":null}],"capabilities":["chat","images"]}}`,
		`{"t":"hello","card":null,"T":"req","ID":1}`,
		`{"t":"body","b":"not base64"}`,
		`{"t":"head","s":-1,"id":-1}`,
		`{"t":"x","h":{"<a>":"&"}}`,
		"{\"t\":\"\xff\xfe\"}",
		`[]`, `null`, `{`, ``,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, msg []byte) {
		fr, err := DecodeFrame(msg)
		if err != nil {
			return
		}
		b1, err := json.Marshal(fr)
		if err != nil {
			t.Fatalf("a decoded frame does not encode: %v (%+v)", err, fr)
		}
		fr2, err := DecodeFrame(b1)
		if err != nil {
			t.Fatalf("an encoded frame does not decode: %v\n%s", err, b1)
		}
		b2, err := json.Marshal(fr2)
		if err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("encoding drifts:\n%s\n%s (%v)", b1, b2, err)
		}
	})
}

// FuzzModelKeyOnce: whenever ModelKeyOnce passes a valid JSON object, the model an engine that
// decodes as Go does (Ollama: keys without regard to case, Unicode folding, the last one winning)
// reads is the value of the exact key "model" the gateway and the agent check.
//
//	go test ./internal/proto/ -run '^$' -fuzz FuzzModelKeyOnce -fuzztime 20s
func FuzzModelKeyOnce(f *testing.F) {
	for _, s := range []string{
		`{"model":"qwen2.5:0.5b","messages":[]}`,
		`{"messages":[],"model":"qwen2.5:0.5b","stream":true}`,
		`{"models":"x","model_name":"y","model":"qwen2.5:0.5b"}`,
		`{"options":{"Model":"x","model":"y"},"model":"qwen2.5:0.5b"}`,
		`{"model":"qwen2.5:0.5b","Model":"llama3.2:3b"}`,
		`{"MODEL":"llama3.2:3b","model":"qwen2.5:0.5b"}`,
		`{"model":"llama3.2:3b","model":"qwen2.5:0.5b"}`,
		"{\"mod\\u0065l\":\"llama3.2:3b\",\"model\":\"qwen2.5:0.5b\"}",
		"{\"model\":\"qwen2.5:0.5b\",\"MODE\u212a\":\"x\"}",
		`{"model":null}`, `{"model":["a"]}`, `{}`, `[]`, `"model"`, `{"model":"a"} {"model":"b"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		ok := ModelKeyOnce(b)
		var top map[string]json.RawMessage
		if json.Unmarshal(b, &top) != nil || top == nil {
			return // the caller's own decode refuses it
		}
		var engine struct {
			Model json.RawMessage `json:"model"`
		}
		if err := json.Unmarshal(b, &engine); err != nil {
			t.Fatalf("an object the map decode took fails as a struct: %v", err)
		}
		if !ok {
			return
		}
		if !bytes.Equal(engine.Model, top["model"]) {
			t.Fatalf("ModelKeyOnce passed %s: the engine reads model %s, the check saw %s", b, engine.Model, top["model"])
		}
		for k := range top {
			if strings.EqualFold(k, "model") && k != "model" {
				t.Fatalf("ModelKeyOnce passed %s with the key %q", b, k)
			}
		}
	})
}

// FuzzDecodeToolFrame: any message the node or the gateway receives decodes without a panic, and a
// frame that decodes encodes to a form that decodes to the same encoding again.
//
//	go test ./internal/proto/ -run '^$' -fuzz FuzzDecodeToolFrame -fuzztime 20s
func FuzzDecodeToolFrame(f *testing.F) {
	for _, s := range []string{
		`{"t":"ping"}`,
		`{"t":"hello","node":{"version":"0.1.0","os":"linux","arch":"amd64","max_calls":4,"plugins":[{"name":"echo","sha256":"ab"}]}}`,
		`{"t":"welcome","name":"sevs-node","key":"AAECAw=="}`,
		`{"t":"call","id":3,"tool":"echo","args":{"q":"hi"},"receipt":"e30=","sig":"AAEC"}`,
		`{"t":"result","id":3,"text":"hi","is_error":true,"e":"busy"}`,
		`{"t":"call","id":18446744073709551615,"args":null}`,
		`{"t":"hello","node":null}`,
		`{"t":"call","sig":"not base64"}`,
		`{"t":"call","args":{"a":`,
		"{\"t\":\"\xff\xfe\"}",
		`[]`, `null`, `{`, ``,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, msg []byte) {
		fr, err := DecodeToolFrame(msg)
		if err != nil {
			return
		}
		b1, err := json.Marshal(fr)
		if err != nil {
			t.Fatalf("a decoded frame does not encode: %v (%+v)", err, fr)
		}
		fr2, err := DecodeToolFrame(b1)
		if err != nil {
			t.Fatalf("an encoded frame does not decode: %v\n%s", err, b1)
		}
		b2, err := json.Marshal(fr2)
		if err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("encoding drifts:\n%s\n%s (%v)", b1, b2, err)
		}
	})
}
