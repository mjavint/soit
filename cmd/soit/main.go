package main

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/ydrsoluciones/soit/internal/cli"
	"github.com/ydrsoluciones/soit/internal/ui"
)

// Injected with -ldflags "-X main.version=... -X main.commit=... -X main.date=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	buildVersion, buildCommit, buildDate := buildMetadata()
	root := cli.NewRootCmd(buildVersion, buildCommit, buildDate)
	if err := root.Execute(); err != nil {
		var exitErr *ui.ExitError
		if errors.As(err, &exitErr) {
			if exitErr.Err != nil {
				fmt.Fprintln(os.Stderr, "soit:", exitErr.Err)
			}
			ui.PrintHints(os.Stderr, err)
			os.Exit(exitErr.Code)
		}
		fmt.Fprintln(os.Stderr, "soit:", err)
		ui.PrintHints(os.Stderr, err)
		if isUsageError(err) {
			os.Exit(ui.ExitUsage)
		}
		os.Exit(ui.ExitFailure)
	}
}

// buildMetadata fills the values that -ldflags normally injects. This makes
// `go install github.com/mjavint/soit/cmd/soit@v0.1.0` report the module
// version instead of "dev", which is also what `soit upgrade` compares
// against.
func buildMetadata() (string, string, string) {
	v, c, d := version, commit, date
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return v, c, d
	}
	if v == "" || v == "dev" {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = strings.TrimPrefix(info.Main.Version, "v")
		}
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if c == "" || c == "none" {
				c = setting.Value
			}
		case "vcs.time":
			if d == "" || d == "unknown" {
				d = setting.Value
			}
		}
	}
	return v, c, d
}

// isUsageError maps cobra's argument and flag errors to exit code 2 without
// depending on cobra internals.
func isUsageError(err error) bool {
	msg := err.Error()
	for _, marker := range []string{
		"unknown command", "unknown flag", "unknown shorthand",
		"flag needs an argument", "requires at least", "accepts at most", "accepts between",
		"arg(s), received", "required flag(s)", "invalid argument", "invalid value",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
