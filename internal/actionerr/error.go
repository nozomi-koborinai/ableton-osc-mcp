// Package actionerr provides structured domain errors carrying a machine-readable
// code, a human message, an actionable next step, and an optional wrapped cause.
package actionerr

import (
	"errors"
	"strings"
)

// Error is a structured failure with a concrete next manual step for the
// agent/user when automation cannot finish the job.
type Error struct {
	Code     string // stable machine-readable code, e.g. "unsupported_live_version"
	Message  string // what failed
	NextStep string // one concrete action a human (or agent) should take next
	Err      error  // optional underlying cause for errors.Is / errors.As
}

// New constructs an actionable Error with no underlying wrapped error.
func New(code, message, nextStep string) error {
	return &Error{Code: code, Message: message, NextStep: nextStep}
}

// Wrap upgrades a plain error with a code and next step when err is not
// already an actionable Error, preserving err for errors.Is / errors.As.
func Wrap(err error, code, nextStep string) error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		return err
	}
	return &Error{Code: code, Message: err.Error(), NextStep: nextStep, Err: err}
}

// Unwrap returns the underlying cause wrapped by this Error, if any.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ActionableFields exposes structured error fields without coupling callers to
// the MCP transport layer.
func (e *Error) ActionableFields() (code, message, nextStep string) {
	if e == nil {
		return "", "", ""
	}
	return e.Code, e.Message, e.NextStep
}

// Error formats the error for logs and fallback string responses.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	if e.Code != "" {
		b.WriteString(e.Code)
		b.WriteString(": ")
	}
	b.WriteString(e.Message)
	if e.NextStep != "" {
		b.WriteString(" | next: ")
		b.WriteString(e.NextStep)
	}
	return b.String()
}
