//go:build !windows

package main

// ownFD ends fdFlagProblem's refusal of standard output and standard error.
const ownFD = "pass a descriptor of its own, such as 3"

// stdOutOrErr reports whether fd is standard output or standard error.
func stdOutOrErr(fd int) bool { return fd == 1 || fd == 2 }
