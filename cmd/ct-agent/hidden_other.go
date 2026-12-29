//go:build !darwin && !linux && !windows

package main

import (
	"errors"
	"os"
)

// echoOff refuses where ct-agent does not ship: it is built for macOS, Linux and Windows.
func echoOff(*os.File) (func(), error) {
	return nil, errors.New("it works on macOS, Linux and Windows")
}
