//go:build linux

package hw

import (
	"context"
	"os"
)

// MachineID is this computer's /etc/machine-id.
func MachineID(context.Context) (string, error) { return linuxMachineID("/", os.Getenv) }
