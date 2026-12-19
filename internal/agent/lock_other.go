//go:build !darwin && !linux && !windows

package agent

// lockRun takes no lock where neither flock nor LockFileEx is used; ct-agent ships for macOS, Linux
// and Windows.
func lockRun(string, string) (func(), string, error) { return func() {}, "", nil }
