package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxEngineKeyLine bounds what --engine-key-fd reads.
const maxEngineKeyLine = 4096

// readEngineKey reads the engine key from the first line of r, without its line ending (ADR 0024).
// what names the source in errors. No error repeats what r held.
func readEngineKey(r io.Reader, what string) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxEngineKeyLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("--engine-key-fd: reading %s: %w", what, err)
	}
	key := strings.TrimRight(line, "\r\n")
	switch {
	case key == "":
		return "", fmt.Errorf("--engine-key-fd: %s held no engine key on its first line", what)
	case !headerToken(key):
		return "", fmt.Errorf("--engine-key-fd: the first line of %s is no engine key; "+
			"a key is visible ASCII with no spaces", what)
	}
	return key, nil
}

// headerToken reports whether s is visible ASCII with no space, so it goes in a bearer header as
// it is.
func headerToken(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
