//go:build !darwin && !linux

package main

import "errors"

// readTokenFD refuses where ct-agent does not ship: it is built for macOS and Linux, and a
// Windows handle is no descriptor number.
func readTokenFD(int) (string, error) {
	return "", errors.New("--token-fd works on macOS and Linux; pass the box token with --token-stdin on this system")
}
