package tools

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// ActionableError is a structured failure with a concrete next manual step
// for the agent/user when automation cannot finish the job.
type ActionableError struct {
	Code     string // stable machine-readable code, e.g. "unsupported_live_version"
	Message  string // what failed
	NextStep string // one concrete action a human (or agent) should take next
	Err      error  // optional underlying cause for errors.Is / errors.As
}

// Unwrap returns the underlying error wrapped by this ActionableError, if any.
func (e *ActionableError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ErrorPayload exposes ActionableError's structured fields to mcpserver so
// MCP tool error responses preserve {code, message, next_step} as JSON.
func (e *ActionableError) ErrorPayload() mcpserver.ErrorPayload {
	if e == nil {
		return mcpserver.ErrorPayload{}
	}
	return mcpserver.ErrorPayload{
		Code:     e.Code,
		Message:  e.Message,
		NextStep: e.NextStep,
	}
}

func (e *ActionableError) Error() string {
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

func actionable(code, message, next string) error {
	return &ActionableError{Code: code, Message: message, NextStep: next}
}

// wrapActionable upgrades a plain error with a code and next step when the
// underlying error is not already actionable, preserving err for Unwrap.
func wrapActionable(err error, code, next string) error {
	if err == nil {
		return nil
	}
	var ae *ActionableError
	if errors.As(err, &ae) {
		return err
	}
	return &ActionableError{Code: code, Message: err.Error(), NextStep: next, Err: err}
}

// requireConfirm returns a preview-style actionable error when confirm is false.
func requireConfirm(confirm bool, action string, summary string) error {
	if confirm {
		return nil
	}
	return actionable(
		"confirm_required",
		fmt.Sprintf("preview only — would %s: %s", action, summary),
		fmt.Sprintf("Re-call with confirm=true to execute %s.", action),
	)
}
