package compose

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type fakeRunner struct {
	cmd runner.Command
}

func (f *fakeRunner) Run(_ context.Context, c runner.Command) (runner.Result, error) {
	f.cmd = c
	return runner.Result{}, nil
}

func (f *fakeRunner) Stream(_ context.Context, c runner.Command) error {
	f.cmd = c
	return nil
}

func TestRunCaptureRoutesDiagnosticsToStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	u := ui.New(ui.Options{Out: &out, Err: &errOut, Format: "text", JSONOutput: true})
	r := &fakeRunner{}
	c := New(r, "/tmp", []string{"compose.yml"}, "proj", u)

	if _, err := c.RunCapture(context.Background(), "odoo", true, "", nil, "odoo", "--version"); err != nil {
		t.Fatal(err)
	}
	if r.cmd.Stdout == nil || r.cmd.Stderr == nil {
		t.Fatal("RunCapture must stream output")
	}
	if r.cmd.Stdout != r.cmd.Stderr {
		t.Fatal("stdout and stderr must share the diagnostic writer")
	}
	if _, err := r.cmd.Stdout.Write([]byte("diagnostic\n")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout was polluted: %q", out.String())
	}
	if !strings.Contains(errOut.String(), "diagnostic") {
		t.Fatalf("stderr did not receive diagnostics: %q", errOut.String())
	}
}
