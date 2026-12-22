package engine

import (
	"context"
	"reflect"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestDetectModelDevice: an OpenAI-compatible server may say, in each /v1/models entry, where it
// runs the model ("device": "cpu", or a GPU kind). Detection reads it into the model, in lower
// case. A device outside the list, or a value that is no string, is left out and the rest of the
// list still reads (ADR 0043).
func TestDetectModelDevice(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[` +
		`{"id":"a","owned_by":"x","device":"cpu"},` +
		`{"id":"b","owned_by":"x","device":" CUDA "},` +
		`{"id":"c","owned_by":"x","device":"npu"},` +
		`{"id":"d","owned_by":"x","device":7},` +
		`{"id":"e","owned_by":"x"}]}`})
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	want := []proto.Model{{Name: "a", Device: "cpu"}, {Name: "b", Device: "cuda"}, {Name: "c"}, {Name: "d"}, {Name: "e"}}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models\n got %+v\nwant %+v", models, want)
	}
}
