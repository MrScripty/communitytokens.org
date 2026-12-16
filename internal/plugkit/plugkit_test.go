package plugkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	t.Run("arguments reach the handler and its text reaches the writer", func(t *testing.T) {
		var got json.RawMessage
		var out bytes.Buffer
		code := run(strings.NewReader(`{"do":"echo","text":"hi"}`), &out, func(a json.RawMessage) (string, error) {
			got = a
			return "hello", nil
		})
		if code != 0 || out.String() != "hello" {
			t.Fatalf("code %d out %q", code, out.String())
		}
		if string(got) != `{"do":"echo","text":"hi"}` {
			t.Fatalf("args %q", got)
		}
	})
	t.Run("a handler error prints its text and exits 1", func(t *testing.T) {
		var out bytes.Buffer
		code := run(strings.NewReader(`{}`), &out, func(json.RawMessage) (string, error) {
			return "", errors.New("boom")
		})
		if code != 1 || out.String() != "boom" {
			t.Fatalf("code %d out %q", code, out.String())
		}
	})
	t.Run("empty stdin reaches the handler as an empty object", func(t *testing.T) {
		var got json.RawMessage
		var out bytes.Buffer
		code := run(strings.NewReader(""), &out, func(a json.RawMessage) (string, error) {
			got = a
			return "", nil
		})
		if code != 0 || string(got) != "{}" {
			t.Fatalf("code %d args %q", code, got)
		}
	})
}

func TestRequestResponseJSON(t *testing.T) {
	body := []byte{0, 1, 2, 0xff, 0xfe, '\n'}
	enc, err := encodeRequest(Request{Method: "POST", URL: "https://example.org/x", Header: map[string]string{"Accept": "text/plain"}, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"method":"POST","url":"https://example.org/x","headers":{"Accept":"text/plain"},"body":"AAEC//4K"}`
	if string(enc) != want {
		t.Fatalf("got %s want %s", enc, want)
	}
	resp, err := decodeResponse([]byte(`{"status":200,"content_type":"application/json","body":"AAEC//4K"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.ContentType != "application/json" || !bytes.Equal(resp.Body, body) {
		t.Fatalf("resp %+v", resp)
	}
}

func TestResponseRefusal(t *testing.T) {
	_, err := decodeResponse([]byte(`{"error":"host_not_allowed"}`))
	var fe *FetchError
	if !errors.As(err, &fe) || fe.Code != "host_not_allowed" {
		t.Fatalf("err %v", err)
	}
	if err.Error() != "fetch refused: host_not_allowed" {
		t.Fatalf("text %q", err.Error())
	}
	// An answer the guest cannot decode is a *FetchError too, so a plugin handles one error type.
	for _, b := range []string{`not json`, `{"status":200,"body":"not base64!"}`, `[]`} {
		_, err := decodeResponse([]byte(b))
		var fe *FetchError
		if !errors.As(err, &fe) || fe.Code != "bad_response" {
			t.Errorf("decodeResponse(%s): err %v, want bad_response", b, err)
		}
	}
}

// The wire files hold one request and one response in ADR 0021's shape. This test pins the guest
// side to them, and the fetch package's TestWireGolden pins the host side to the same files.
func TestWireGolden(t *testing.T) {
	wantReq, err := os.ReadFile("testdata/wire/request.json")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := encodeRequest(Request{
		Method: "POST",
		URL:    "https://api.test.example/v1/in?x=1",
		Header: map[string]string{"Accept": "application/json", "Content-Type": "application/json"},
		Body:   []byte(`{"city":"Kelowna"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(enc) != string(bytes.TrimSpace(wantReq)) {
		t.Fatalf("request\n got %s\nwant %s", enc, bytes.TrimSpace(wantReq))
	}
	resp, err := os.ReadFile("testdata/wire/response.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != 200 || got.ContentType != "application/json" || string(got.Body) != `{"temp":21}` {
		t.Fatalf("response %+v", got)
	}
}

func TestFetchOffHost(t *testing.T) {
	_, err := Fetch(Request{Method: "GET", URL: "https://example.org/"})
	var fe *FetchError
	if !errors.As(err, &fe) || fe.Code != "no_host" {
		t.Fatalf("err %v", err)
	}
}
