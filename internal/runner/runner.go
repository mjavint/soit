// Package runner is the single place where external processes are executed.
// It never uses a shell, supports dry-run and returns structured errors.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"

	"github.com/ydrsoluciones/soit/internal/ui"
)

// maxTailBytes bounds the output kept for streamed commands. It is enough to
// retain a traceback or a compose error without growing with long builds.
const maxTailBytes = 64 * 1024

type Command struct {
	Name   string
	Args   []string
	Dir    string
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// AllowInDryRun is set for read-only commands so --dry-run still reports
	// real state instead of inventing an empty answer.
	AllowInDryRun bool
}

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// tailBuffer keeps the last maxTailBytes written to it. Streamed commands use
// it to preserve the end of stderr, where the real error usually is, while
// still showing output live.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > maxTailBytes {
		t.buf = t.buf[len(t.buf)-maxTailBytes:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

type Runner interface {
	Run(ctx context.Context, c Command) (Result, error)
	Stream(ctx context.Context, c Command) error
}

type Local struct {
	DryRun bool
	UI     *ui.UI
}

func (l *Local) run(ctx context.Context, c Command, stream bool) (Result, error) {
	if l.DryRun {
		if !c.AllowInDryRun {
			l.UI.Plan("+", "%s", Format(c.Name, c.Args))
			if c.Stdin != nil {
				l.UI.Plan("+", "  (stdin streamed from caller)")
			}
			return Result{}, nil
		}
	}
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	if len(c.Env) > 0 {
		cmd.Env = append(cmd.Environ(), c.Env...)
	}
	if c.Stdin != nil {
		cmd.Stdin = c.Stdin
	} else if stream {
		// Streamed commands (docker compose exec, logs) may be interactive;
		// give them the terminal. Non-interactive callers simply never read it.
		cmd.Stdin = os.Stdin
	}
	var stdout, stderr bytes.Buffer
	var streamOut, streamErr *tailBuffer
	if stream {
		cmd.Stdout = c.Stdout
		cmd.Stderr = c.Stderr
		if cmd.Stdout == nil {
			cmd.Stdout = l.UI.Out()
		}
		if cmd.Stderr == nil {
			cmd.Stderr = l.UI.Err()
		}
		// Keep the tail of streamed output so a failed command can explain
		// what happened instead of only reporting its exit code.
		streamOut = &tailBuffer{}
		streamErr = &tailBuffer{}
		cmd.Stdout = io.MultiWriter(cmd.Stdout, streamOut)
		cmd.Stderr = io.MultiWriter(cmd.Stderr, streamErr)
	} else {
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if c.Stdout != nil {
			cmd.Stdout = io.MultiWriter(&stdout, c.Stdout)
		}
		if c.Stderr != nil {
			cmd.Stderr = io.MultiWriter(&stderr, c.Stderr)
		}
	}

	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if streamOut != nil {
		res.Stdout = streamOut.String()
	}
	if streamErr != nil {
		res.Stderr = streamErr.String()
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return res, &Error{
				Command:  Format(c.Name, c.Args),
				ExitCode: res.ExitCode,
				Stdout:   strings.TrimSpace(res.Stdout),
				Stderr:   strings.TrimSpace(res.Stderr),
				Err:      err,
			}
		}
		return res, fmt.Errorf("%s: %w", Format(c.Name, c.Args), err)
	}
	return res, nil
}

func (l *Local) Run(ctx context.Context, c Command) (Result, error) {
	return l.run(ctx, c, false)
}

func (l *Local) Stream(ctx context.Context, c Command) error {
	_, err := l.run(ctx, c, true)
	return err
}

// Error describes a failed command with its exit code and captured stderr.
type Error struct {
	Command  string
	ExitCode int
	Stdout   string
	Stderr   string
	Err      error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s exited with code %d", e.Command, e.ExitCode)
	if detail := e.Detail(); detail != "" {
		msg += ": " + detail
	}
	return msg
}

// Detail returns the most relevant line from the captured output. Stderr is
// considered after stdout so a real error there wins over progress output.
func (e *Error) Detail() string {
	return SummarizeOutput(e.Stdout + "\n" + e.Stderr)
}

func (e *Error) Unwrap() error { return e.Err }

// ExitCodeOf extracts the exit code from a runner error, or -1.
func ExitCodeOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.ExitCode
	}
	return -1
}

var (
	ansiRe              = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	benignFontWarningRe = regexp.MustCompile(`(?i)can't find \.pfb for face`)
)

// SummarizeOutput extracts the line most likely to explain a failure. Docker
// and Odoo print progress and benign warnings (for example ReportLab's
// "Can't find .pfb for face 'Courier'") around the real error; showing the
// first line alone hides the cause.
func SummarizeOutput(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	lines := strings.Split(s, "\n")
	meaningful := make([]string, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || benignFontWarningRe.MatchString(line) {
			continue
		}
		if isProgressLine(line) {
			continue
		}
		meaningful = append(meaningful, line)
	}
	if len(meaningful) == 0 {
		return ""
	}
	for i := len(meaningful) - 1; i >= 0; i-- {
		if looksLikeFailure(meaningful[i]) {
			return truncateLine(meaningful[i], 300)
		}
	}
	return truncateLine(meaningful[len(meaningful)-1], 300)
}

func isProgressLine(line string) bool {
	for _, prefix := range []string{
		"[+]", "✔", "⠿", "Container ", "Network ", "Volume ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func looksLikeFailure(line string) bool {
	lower := strings.ToLower(line)
	for _, marker := range []string{
		"error", "fatal", "panic", "exception", "traceback", "failed",
		"denied", "refused", "does not exist", "could not", "cannot",
		"no such", "unable to", "invalid", "killed", "segmentation",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func truncateLine(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// Format renders a command for logs, quoting arguments with spaces.
func Format(name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, name)
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n\"'$`\\") {
			parts = append(parts, fmt.Sprintf("%q", a))
		} else {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}
