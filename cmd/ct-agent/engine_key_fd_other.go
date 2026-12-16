//go:build !darwin && !linux

package main

import "errors"

// readEngineKeyFD refuses where ct-agent does not ship: it is built for macOS and Linux, and a
// Windows handle is no descriptor number.
func readEngineKeyFD(int) (string, error) {
	return "", errors.New("--engine-key-fd works on macOS and Linux")
}
