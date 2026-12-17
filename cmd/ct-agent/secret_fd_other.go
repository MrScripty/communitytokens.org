//go:build !darwin && !linux

package main

import "errors"

// readFD refuses where ct-agent does not ship: it is built for macOS and Linux, and a Windows
// handle is no descriptor number.
func (s secret) readFD(_ int, flag string) (string, error) {
	return "", errors.New(flag + " works on macOS and Linux" + s.fdElse)
}
