package ui

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestWithHintsPreservesWrappedError(t *testing.T) {
	base := errors.New("boom")
	err := WithHints(base, "try this")
	if !errors.Is(err, base) {
		t.Fatal("WithHints must preserve the original error")
	}
	if got := Hints(err); len(got) != 1 || got[0] != "try this" {
		t.Fatalf("Hints = %v", got)
	}

	wrapped := fmt.Errorf("context: %w", err)
	if got := Hints(wrapped); len(got) != 1 || got[0] != "try this" {
		t.Fatalf("Hints through fmt.Errorf = %v", got)
	}

	more := WithHints(wrapped, "and this")
	got := Hints(more)
	if len(got) != 2 || got[0] != "try this" || got[1] != "and this" {
		t.Fatalf("appended Hints = %v", got)
	}
	if !strings.Contains(more.Error(), "context: boom") {
		t.Fatalf("Error() = %q, want the outer context", more.Error())
	}
}

func TestWithHintsIgnoresNilAndEmpty(t *testing.T) {
	if err := WithHints(nil, "x"); err != nil {
		t.Fatalf("WithHints(nil) = %v", err)
	}
	base := errors.New("boom")
	if err := WithHints(base); err != base {
		t.Fatal("WithHints without hints must return the original error")
	}
}

func TestPrintHints(t *testing.T) {
	var buf bytes.Buffer
	PrintHints(&buf, WithHints(errors.New("boom"), "first", "second"))
	got := buf.String()
	for _, want := range []string{"→ first", "→ second"} {
		if !strings.Contains(got, want) {
			t.Fatalf("PrintHints = %q, want %q", got, want)
		}
	}
}
