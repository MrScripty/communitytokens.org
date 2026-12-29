package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// hiddenLine returns what reads one line from the terminal in without showing it, nil when in is no
// terminal the command opened.
func hiddenLine(in io.Reader) func(context.Context) (string, error) {
	f, ok := in.(*os.File)
	if !ok || f == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) { return readHidden(ctx, f) }
}

// readHidden turns the terminal's echo off, reads one line and puts the terminal back as it was. It
// does so as well when ctx ends first, as Ctrl-C ends it. A terminal that cannot hide what is typed
// is refused.
func readHidden(ctx context.Context, f *os.File) (string, error) {
	restore, err := echoOff(f)
	if err != nil {
		return "", fmt.Errorf("this terminal cannot hide what you type: %w", err)
	}
	defer restore()
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := readLine(f)
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", errors.New("stopped")
	case a := <-got:
		return a.line, a.err
	}
}

// readLine reads up to the end of the line and nothing after it, which the next prompt reads.
func readLine(r io.Reader) (string, error) {
	var line strings.Builder
	b := make([]byte, 1)
	for line.Len() < maxSecretLine {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			line.WriteByte(b[0])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return strings.TrimSuffix(line.String(), "\r"), nil
}
