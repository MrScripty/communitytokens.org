package agent

import (
	"context"
	"errors"

	"github.com/past5/communitytokens.org/internal/agent/event"
)

// codedError carries the stable code (event.Code*) a supervisor reads in the error line of
// --json and --events json. Its text is the wrapped error's, so the human output stays as it was.
type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

// coded gives err the code, unless err is nil or already carries one.
func coded(code string, err error) error {
	if err == nil {
		return nil
	}
	var c *codedError
	if errors.As(err, &c) {
		return err
	}
	return &codedError{code: code, err: err}
}

// ErrorCode is the stable code of an error from Enroll, Configure, Status or Run: event.Code*,
// event.CodeInternal for an error that carries none, and "" for nil.
func ErrorCode(err error) string {
	var c *codedError
	var f *fatalError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &c):
		return c.code
	case errors.As(err, &f) && f.code != "":
		return f.code
	case errors.Is(err, ErrNotEnrolled):
		return event.CodeNotEnrolled
	case errors.Is(err, context.Canceled):
		return event.CodeStopped
	}
	return event.CodeInternal
}
