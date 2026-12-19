//go:build !darwin && !linux && !windows

package hw

import (
	"context"
	"errors"

	"github.com/past5/communitytokens.org/internal/proto"
)

// Detect is not supported on this platform.
func Detect(ctx context.Context) (proto.Hardware, error) {
	return proto.Hardware{}, errors.New("hardware detection supports macOS and Linux only")
}
