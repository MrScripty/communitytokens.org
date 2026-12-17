//go:build wasip1

package plugkit

import "unsafe"

//go:wasmimport ct fetch
func hostFetch(req unsafe.Pointer, reqLen uint32) int32

//go:wasmimport ct fetch_read
func hostFetchRead(out unsafe.Pointer, outCap uint32) int32

// Fetch asks the host to perform one request. The host allows the manifest's
// hosts alone and answers a refusal as a *FetchError.
func Fetch(req Request) (Response, error) {
	enc, err := encodeRequest(req)
	if err != nil {
		return Response{}, err
	}
	if len(enc) == 0 {
		return Response{}, &FetchError{Code: "bad_request"}
	}
	//nolint:gosec // G103: the host reads len(enc) bytes at this address of the guest's own memory
	n := hostFetch(unsafe.Pointer(&enc[0]), uint32(len(enc)))
	if n < 0 {
		return Response{}, &FetchError{Code: "bad_request"}
	}
	buf := make([]byte, n)
	if n > 0 {
		//nolint:gosec // G103: the host writes at most len(buf) bytes at this address of the guest's own memory
		got := hostFetchRead(unsafe.Pointer(&buf[0]), uint32(len(buf)))
		if got < 0 {
			return Response{}, &FetchError{Code: "bad_response"}
		}
		buf = buf[:got]
	}
	return decodeResponse(buf)
}
