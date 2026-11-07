package runner

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ydrsoluciones/soit/internal/ui"
)

func TestDryRunDoesNotExecute(t *testing.T) {
	var out, errOut bytes.Buffer
	u := ui.New(ui.Options{Out: &out, Err: &errOut, Format: "text"})
	r := &Local{DryRun: true, UI: u}
	res, err := r.Run(context.Background(), Command{Name: "false"})
	if err != nil {
		t.Fatalf("dry-run must not surface an execution error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d", res.ExitCode)
	}
	if !strings.Contains(out.String(), "false") {
		t.Fatalf("plan output missing command: %q", out.String())
	}
}

func TestAllowInDryRunExecutes(t *testing.T) {
	var out, errOut bytes.Buffer
	u := ui.New(ui.Options{Out: &out, Err: &errOut, Format: "text"})
	r := &Local{DryRun: true, UI: u}
	res, err := r.Run(context.Background(), Command{Name: "echo", Args: []string{"real"}, AllowInDryRun: true})
	if err != nil {
		t.Fatalf("read-only command failed: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "real" {
		t.Fatalf("Stdout = %q", res.Stdout)
	}
}

func TestErrorCarriesExitCode(t *testing.T) {
	var out, errOut bytes.Buffer
	u := ui.New(ui.Options{Out: &out, Err: &errOut, Format: "text"})
	r := &Local{UI: u}
	_, err := r.Run(context.Background(), Command{Name: "false"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if code := ExitCodeOf(err); code != 1 {
		t.Fatalf("ExitCodeOf = %d", code)
	}
}

func TestFormatQuotesSpaces(t *testing.T) {
	got := Format("echo", []string{"hello world", "plain"})
	if !strings.Contains(got, `"hello world"`) {
		t.Fatalf("Format = %q", got)
	}
}

func TestSummarizeOutputPrefersRealError(t *testing.T) {
	output := strings.Join([]string{
		"[+] run 1/1",
		" ✔ Container odoo-infra-odoo18c-odoo-run-2c7d27bdf1e3 Created 0.1s",
		"Warn: Can't find .pfb for face 'Courier'",
		"",
		"Traceback (most recent call last):",
		`psycopg2.OperationalError: connection to server at "db" failed: FATAL: password authentication failed`,
	}, "\n")

	got := SummarizeOutput(output)
	if !strings.Contains(got, "password authentication failed") {
		t.Fatalf("SummarizeOutput = %q, want the real database error", got)
	}
	if strings.Contains(got, "pfb") {
		t.Fatalf("SummarizeOutput = %q, must ignore the benign font warning", got)
	}
}

func TestSummarizeOutputIgnoresOnlyWarnings(t *testing.T) {
	got := SummarizeOutput("Warn: Can't find .pfb for face 'Courier'\n\n")
	if got != "" {
		t.Fatalf("SummarizeOutput = %q, want empty", got)
	}
}

func TestErrorDetailFallsBackToStdout(t *testing.T) {
	e := &Error{
		Stdout: "Warn: Can't find .pfb for face 'Courier'\nreal error: database is locked",
		Stderr: "Warn: Can't find .pfb for face 'Courier'",
	}
	if got := e.Detail(); !strings.Contains(got, "real error") {
		t.Fatalf("Detail() = %q, want the stdout error", got)
	}
}

func TestStreamCapturesStderrTail(t *testing.T) {
	var out, errOut bytes.Buffer
	u := ui.New(ui.Options{Out: &out, Err: &errOut, Format: "text"})
	r := &Local{UI: u}
	err := r.Stream(context.Background(), Command{
		Name: "sh",
		Args: []string{"-c", `echo "Warn: Can't find .pfb for face Courier" >&2; echo "fatal: connection refused" >&2; exit 7`},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	var runErr *Error
	if !errors.As(err, &runErr) {
		t.Fatalf("error type = %T, want *runner.Error", err)
	}
	if runErr.ExitCode != 7 {
		t.Fatalf("ExitCode = %d, want 7", runErr.ExitCode)
	}
	if !strings.Contains(runErr.Stderr, "fatal: connection refused") {
		t.Fatalf("streamed stderr was not captured: %q", runErr.Stderr)
	}
	if !strings.Contains(runErr.Error(), "fatal: connection refused") {
		t.Fatalf("Error() = %q, want the captured cause", runErr.Error())
	}
	if strings.Contains(runErr.Detail(), "pfb") {
		t.Fatalf("Detail() = %q, must not surface the benign warning as the cause", runErr.Detail())
	}
}
