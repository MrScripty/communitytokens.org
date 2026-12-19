//go:build !darwin && !linux && !windows

package main

import "errors"

// readFD refuses where ct-agent does not ship: it is built for macOS, Linux and Windows.
func (s secret) readFD(_ int, flag string) (string, error) {
	return "", errors.New(flag + " works on macOS, Linux and Windows" + s.fdElse)
}
