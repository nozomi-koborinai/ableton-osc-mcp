package actionerr

import (
	"errors"
	"testing"
)

func TestErrorFormatAndUnwrap(t *testing.T) {
	t.Parallel()

	err := New("no_clip", "slot empty", "Create a clip first.")
	if got, want := err.Error(), "no_clip: slot empty | next: Create a clip first."; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	sentinel := errors.New("connection refused")
	wrapped := Wrap(sentinel, "query_failed", "Retry.")
	if !errors.Is(wrapped, sentinel) {
		t.Error("errors.Is(Wrap(sentinel), sentinel) = false, want true")
	}
	var ae *Error
	if !errors.As(wrapped, &ae) {
		t.Fatal("errors.As failed")
	}
	code, msg, next := ae.ActionableFields()
	if code != "query_failed" || msg != "connection refused" || next != "Retry." {
		t.Errorf("ActionableFields() = (%q, %q, %q)", code, msg, next)
	}

	// Re-wrapping an already actionable error preserves the original.
	if got := Wrap(err, "other", "other"); got != err {
		t.Errorf("Wrap(actionable) = %v, want original", got)
	}
	if Wrap(nil, "code", "next") != nil {
		t.Error("Wrap(nil) should return nil")
	}

	var nilErr *Error
	if nilErr.Error() != "" || nilErr.Unwrap() != nil {
		t.Error("nil *Error methods should return zero values")
	}
	c, m, n := nilErr.ActionableFields()
	if c != "" || m != "" || n != "" {
		t.Errorf("nil ActionableFields() = (%q, %q, %q)", c, m, n)
	}
}
