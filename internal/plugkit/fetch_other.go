//go:build !wasip1

package plugkit

// Fetch refuses every request outside the sandbox: no host is attached.
func Fetch(Request) (Response, error) {
	return Response{}, &FetchError{Code: "no_host"}
}
