//go:build !windows

package privfile

import "os"

// restrict makes f readable and writable by its owner alone: mode 0600.
func restrict(f *os.File) error { return f.Chmod(0o600) }
