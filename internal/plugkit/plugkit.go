// Package plugkit is the guest side of the plugin interface. A plugin is a
// WASI preview 1 command module: its arguments arrive as JSON on stdin, its
// result leaves as UTF-8 text on stdout, exit code 0 is a result and exit
// code 1 is a tool error whose message is the text on stdout. The one way out
// of the sandbox is Fetch, which asks the host to perform a request.
package plugkit

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
)

// Request is one outbound HTTP request a plugin asks the host to make.
type Request struct {
	Method string
	URL    string
	Header map[string]string
	Body   []byte
}

// Response is the host's answer to a Request.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
}

// FetchError reports a request the host refused or could not make.
type FetchError struct{ Code string }

func (e *FetchError) Error() string { return "fetch refused: " + e.Code }

type wireRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

type wireResponse struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
	Error       string `json:"error"`
}

func encodeRequest(r Request) ([]byte, error) {
	w := wireRequest{Method: r.Method, URL: r.URL, Headers: r.Header}
	if len(r.Body) > 0 {
		w.Body = base64.StdEncoding.EncodeToString(r.Body)
	}
	return json.Marshal(w)
}

// decodeResponse reads the host's answer. A refusal, and an answer that does not decode, is a
// *FetchError.
func decodeResponse(b []byte) (Response, error) {
	var w wireResponse
	if err := json.Unmarshal(b, &w); err != nil {
		return Response{}, &FetchError{Code: "bad_response"}
	}
	if w.Error != "" {
		return Response{}, &FetchError{Code: w.Error}
	}
	body, err := base64.StdEncoding.DecodeString(w.Body)
	if err != nil {
		return Response{}, &FetchError{Code: "bad_response"}
	}
	return Response{Status: w.Status, ContentType: w.ContentType, Body: body}, nil
}

// Run reads the call's arguments from stdin, passes them to handle, writes the
// result to stdout and exits. A handler error prints its text and exits 1.
func Run(handle func(args json.RawMessage) (string, error)) {
	os.Exit(run(os.Stdin, os.Stdout, handle))
}

func run(in io.Reader, out io.Writer, handle func(json.RawMessage) (string, error)) int {
	args, err := io.ReadAll(in)
	if err != nil {
		_, _ = io.WriteString(out, err.Error())
		return 1
	}
	if len(args) == 0 {
		args = []byte("{}")
	}
	text, err := handle(json.RawMessage(args))
	if err != nil {
		_, _ = io.WriteString(out, err.Error())
		return 1
	}
	_, _ = io.WriteString(out, text)
	return 0
}
