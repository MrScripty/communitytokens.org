//go:build darwin

package hw

import (
	"context"
	"fmt"
	"time"
)

// MachineID is this Mac's IOPlatformUUID, from one run of ioreg.
func MachineID(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := run(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	if err != nil {
		return "", fmt.Errorf("ioreg: %w", err)
	}
	return machineID(parseIORegUUID(out))
}
