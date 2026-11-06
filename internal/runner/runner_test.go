package runner

import (
	"bytes"
	"context"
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
