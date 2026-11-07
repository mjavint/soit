package ui

import (
	"errors"
	"fmt"
	"io"
)

// HintError attaches actionable suggestions to an error. The hints are
// printed by main after the error message, so they never pollute tables or
// JSON output on stdout.
type HintError struct {
	Err   error
	Hints []string
}

func (e *HintError) Error() string { return e.Err.Error() }
func (e *HintError) Unwrap() error { return e.Err }

// WithHints wraps err with one or more suggestions. It is safe to wrap an
// error that already carries hints: the new hints are appended instead of
// replacing the previous ones.
func WithHints(err error, hints ...string) error {
	if err == nil || len(hints) == 0 {
		return err
	}
	var existing *HintError
	if errors.As(err, &existing) {
		existing.Hints = append(existing.Hints, hints...)
		return err
	}
	return &HintError{Err: err, Hints: hints}
}

// Hints returns the suggestions attached to err, if any.
func Hints(err error) []string {
	var hinted *HintError
	if errors.As(err, &hinted) {
		return hinted.Hints
	}
	return nil
}

// PrintHints writes the suggestions attached to err, one per line.
func PrintHints(w io.Writer, err error) {
	for _, hint := range Hints(err) {
		fmt.Fprintln(w, "  → "+hint)
	}
}
