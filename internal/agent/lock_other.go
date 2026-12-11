//go:build !darwin && !linux

package agent

// lockRun takes no lock where flock is missing; ct-agent ships for macOS and Linux.
func lockRun(string, string) (func(), string, error) { return func() {}, "", nil }
