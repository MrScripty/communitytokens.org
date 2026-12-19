package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxSecretLine bounds what a secret flag reads. A box token is 56 characters.
const maxSecretLine = 4096

// secret describes what a flag reads from the first line of standard input or of a descriptor: the
// box token (ADR 0021) or the engine key (ADR 0022).
type secret struct {
	noun   string              // "box token"
	shape  string              // why a line is refused, after "is no <noun>; "
	trim   func(string) string // how the line is cut down to the secret
	valid  func(string) bool
	fdElse string // added to --*-fd's refusal on systems with neither descriptors nor handles
}

var (
	boxTokenSecret = secret{noun: "box token", shape: "box tokens start with ctt_", trim: strings.TrimSpace, valid: boxToken,
		fdElse: "; pass the box token with --token-stdin on this system"}
	engineKeySecret = secret{noun: "engine key", shape: "a key is visible ASCII with no spaces",
		trim: func(s string) string { return strings.TrimRight(s, "\r\n") }, valid: headerToken}
)

// read reads the secret from the first line of r. flag and what name the source in errors, such as
// "--token-stdin" and "standard input". Errors leave out what r held.
func (s secret) read(r io.Reader, flag, what string) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxSecretLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%s: reading %s: %w", flag, what, err)
	}
	v := s.trim(line)
	switch {
	case v == "":
		return "", fmt.Errorf("%s: %s held no %s on its first line", flag, what, s.noun)
	case !s.valid(v):
		return "", fmt.Errorf("%s: the first line of %s is no %s; %s", flag, what, s.noun, s.shape)
	}
	return v, nil
}

// fdFlagProblem says what is wrong with descriptor fd passed to flag, or "" when nothing is. On
// Windows fd is the value of an inherited handle (secret_fd_windows.go).
func fdFlagProblem(flag string, fd int) string {
	switch {
	case fd < 0:
		return flag + " must be a descriptor number, 0 or more"
	case stdOutOrErr(fd):
		return fmt.Sprintf("%s %d is standard output or standard error; %s", flag, fd, ownFD)
	}
	return ""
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
