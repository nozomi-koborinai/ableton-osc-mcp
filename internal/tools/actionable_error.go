package tools

import (
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
)

// ActionableError is a structured failure with a concrete next manual step
// for the agent/user when automation cannot finish the job.
type ActionableError = actionerr.Error

func actionable(code, message, next string) error {
	return actionerr.New(code, message, next)
}

// wrapActionable upgrades a plain error with a code and next step when the
// underlying error is not already actionable, preserving err for Unwrap.
func wrapActionable(err error, code, next string) error {
	return actionerr.Wrap(err, code, next)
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
