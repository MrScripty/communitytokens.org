//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// echoOff stops the console input f from showing what is typed. restore puts it back as it was.
func echoOff(f *os.File) (restore func(), err error) {
	h := windows.Handle(f.Fd())
	var was uint32
	if err := windows.GetConsoleMode(h, &was); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(h, was&^windows.ENABLE_ECHO_INPUT); err != nil {
		return nil, err
	}
	return func() { _ = windows.SetConsoleMode(h, was) }, nil
}
