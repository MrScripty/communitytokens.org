//go:build windows

package hw

import (
	"context"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// MachineID is this PC's MachineGuid, which Windows makes when it is installed. A 32-bit agent reads
// the 64-bit registry too, where the value is.
func MachineID(context.Context) (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", fmt.Errorf("open the machine id's registry key: %w", err)
	}
	defer func() { _ = k.Close() }()
	guid, _, err := k.GetStringValue("MachineGuid")
	if err != nil {
		return "", fmt.Errorf("read the machine id: %w", err)
	}
	return machineID(guid)
}
