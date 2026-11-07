// Package ui centralizes human and machine readable output.
//
// Rules:
//   - diagnostics go to stderr
//   - results (tables, JSON) go to stdout
//   - JSON mode never mixes colors or prose with structured data
package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"text/tabwriter"

	"golang.org/x/term"
)

// Exit codes used across the tool.
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
	ExitDrift   = 3
)

// ExitError carries a process exit code through cobra.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// Exitf builds an ExitError with a formatted message.
func Exitf(code int, format string, args ...any) error {
	return &ExitError{Code: code, Err: fmt.Errorf(format, args...)}
}

// Drift reports a state divergence in --check mode.
func Drift(format string, args ...any) error {
	return Exitf(ExitDrift, format, args...)
}

type Options struct {
	Out        io.Writer
	Err        io.Writer
	Color      bool
	Quiet      bool
	Verbose    bool
	Format     string // diagnostics: text|json
	JSONOutput bool   // result is JSON on stdout; plans must go to stderr
}

type UI struct {
	out        io.Writer
	err        io.Writer
	color      bool
	quiet      bool
	verbose    bool
	format     string
	jsonOutput bool
	mu         sync.Mutex
}

func New(opts Options) *UI {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	return &UI{
		out:        opts.Out,
		err:        opts.Err,
		color:      opts.Color,
		quiet:      opts.Quiet,
		verbose:    opts.Verbose,
		format:     opts.Format,
		jsonOutput: opts.JSONOutput,
	}
}

func (u *UI) Out() io.Writer { return u.out }
func (u *UI) Err() io.Writer { return u.err }
func (u *UI) IsJSON() bool   { return u.format == "json" }
func (u *UI) Quiet() bool    { return u.quiet }
func (u *UI) Verbose() bool  { return u.verbose }

const (
	cReset  = "\x1b[0m"
	cRed    = "\x1b[0;31m"
	cGreen  = "\x1b[0;32m"
	cYellow = "\x1b[0;33m"
	cBlue   = "\x1b[0;34m"
	cCyan   = "\x1b[0;36m"
	cBold   = "\x1b[1m"
)

func (u *UI) paint(code, s string) string {
	if !u.color {
		return s
	}
	return code + s + cReset
}

func (u *UI) writeErr(level, msg string, kv ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.format == "json" {
		rec := map[string]any{"level": level, "msg": msg}
		for i := 0; i+1 < len(kv); i += 2 {
			rec[fmt.Sprint(kv[i])] = kv[i+1]
		}
		b, err := json.Marshal(rec)
		if err == nil {
			fmt.Fprintln(u.err, string(b))
		}
		return
	}
	if u.quiet && level != "error" {
		return
	}
	fmt.Fprintln(u.err, msg)
}

// Step prints a section header.
func (u *UI) Step(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.format != "json" {
		msg = u.paint(cCyan, "── "+msg+" ──")
	}
	u.writeErr("step", msg)
}

func (u *UI) Info(format string, args ...any) {
	u.writeErr("info", u.paint(cBlue, "ℹ ")+fmt.Sprintf(format, args...))
}

func (u *UI) Success(format string, args ...any) {
	u.writeErr("success", u.paint(cGreen, "✓ ")+fmt.Sprintf(format, args...))
}

func (u *UI) Warn(format string, args ...any) {
	u.writeErr("warn", u.paint(cYellow, "! ")+fmt.Sprintf(format, args...))
}

// Hint prints an actionable suggestion. Hints go to stderr and are suppressed
// by --quiet, so scripts can keep using stdout for results.
func (u *UI) Hint(format string, args ...any) {
	u.writeErr("hint", u.paint(cCyan, "→ ")+fmt.Sprintf(format, args...))
}

func (u *UI) Error(format string, args ...any) {
	u.writeErr("error", u.paint(cRed, "✗ ")+fmt.Sprintf(format, args...))
}

func (u *UI) Debug(format string, args ...any) {
	if !u.verbose {
		return
	}
	u.writeErr("debug", u.paint(cBold, "· ")+fmt.Sprintf(format, args...))
}

// Plan prints what a mutating command would do. It is used for dry-run output
// and for "no-op" reporting.
func (u *UI) Plan(symbol, format string, args ...any) {
	if u.format == "json" || u.jsonOutput {
		u.writeErr("plan", fmt.Sprintf(format, args...), "action", symbol)
		return
	}
	var painted string
	switch symbol {
	case "+":
		painted = u.paint(cGreen, "+")
	case "~":
		painted = u.paint(cYellow, "~")
	case "=":
		painted = u.paint(cBlue, "=")
	case "-":
		painted = u.paint(cRed, "-")
	default:
		painted = symbol
	}
	fmt.Fprintf(u.out, "  %s %s\n", painted, fmt.Sprintf(format, args...))
}

// PrintJSON writes an indented JSON document to stdout.
func (u *UI) PrintJSON(v any) error {
	enc := json.NewEncoder(u.out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Table renders an aligned table to stdout.
func (u *UI) Table(headers []string, rows [][]string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	tw := tabwriter.NewWriter(u.out, 0, 4, 2, ' ', 0)
	head := make([]string, len(headers))
	for i, h := range headers {
		head[i] = u.paint(cBold, strings.ToUpper(h))
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	for _, row := range rows {
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	_ = tw.Flush()
}

// Printf writes a plain line to stdout, preserving tables and summaries.
func (u *UI) Printf(format string, args ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintf(u.out, format, args...)
}

// ColorEnabled reports whether the writer is a terminal and colors are wanted.
func ColorEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// IsStdinTerminal reports whether stdin is attached to a terminal.
func IsStdinTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// ErrUnsupported is returned by output modes that a command does not implement.
var ErrUnsupported = errors.New("unsupported output mode")
