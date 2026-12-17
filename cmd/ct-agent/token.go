package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxTokenLine bounds what --token-stdin and --token-fd read. A box token is 56 characters.
const maxTokenLine = 4096

// readToken reads the box token from the first line of r, trimmed (ADR 0021). flag and what name
// the source in errors, such as "--token-stdin" and "standard input". Errors leave out what r held.
func readToken(r io.Reader, flag, what string) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxTokenLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%s: reading %s: %w", flag, what, err)
	}
	token := strings.TrimSpace(line)
	switch {
	case token == "":
		return "", fmt.Errorf("%s: %s held no box token on its first line", flag, what)
	case !boxToken(token):
		return "", fmt.Errorf("%s: the first line of %s is no box token; box tokens start with ctt_", flag, what)
	}
	return token, nil
}

// boxToken reports whether s has a box token's shape: ctt_ and then letters and digits (ADR 0005).
func boxToken(s string) bool {
	rest, ok := strings.CutPrefix(s, "ctt_")
	if !ok || rest == "" {
		return false
	}
	for _, c := range rest {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
