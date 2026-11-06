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
	"strings"

	"github.com/ydrsoluciones/soit/internal/ui"
)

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
	if stream {
		cmd.Stdout = c.Stdout
		cmd.Stderr = c.Stderr
		if cmd.Stdout == nil {
			cmd.Stdout = l.UI.Out()
		}
		if cmd.Stderr == nil {
			cmd.Stderr = l.UI.Err()
		}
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
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return res, &Error{Command: Format(c.Name, c.Args), ExitCode: res.ExitCode, Stderr: strings.TrimSpace(res.Stderr), Err: err}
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
	Stderr   string
	Err      error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s exited with code %d", e.Command, e.ExitCode)
	if e.Stderr != "" {
		msg += ": " + firstLine(e.Stderr)
	}
	return msg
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

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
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
