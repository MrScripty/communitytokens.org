//go:build !darwin && !linux && !windows

package hw

import (
	"context"
	"errors"
)

// MachineID is not supported on this platform.
func MachineID(context.Context) (string, error) {
	return "", errors.New("the machine id is read on macOS, Linux and Windows only")
}
