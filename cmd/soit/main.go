package main

import (
	"errors"
	"fmt"
	"os"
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
	root := cli.NewRootCmd(version, commit, date)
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
