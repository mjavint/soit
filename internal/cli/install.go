package cli

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/selfupdate"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) newInstallCmd() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the running soit binary into a directory on PATH",
		Long: `Copy the running binary to a directory on PATH.

The command never downloads anything and never calls sudo. By default it
chooses /usr/local/bin for root when writable, and ~/.local/bin (or ~/bin when
it is already on PATH) for other users. Use --dir to choose the directory.

An existing regular file is replaced atomically; symlinks and other
non-regular targets require --force. Re-running the command with the same
binary is a no-op.`,
		Example: `  soit install
  soit install --dir ~/.local/bin
  soit install --dir /usr/local/bin
  soit --dry-run install --dir ~/.local/bin`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rt.initUI(); err != nil {
				return err
			}
			result, err := selfupdate.Install(selfupdate.InstallOptions{
				Dir:    dir,
				Force:  rt.Opts.Force,
				DryRun: rt.Opts.DryRun,
			})
			if err != nil {
				hints := []string{
					"choose a user-writable directory: soit install --dir ~/.local/bin",
					"for a system directory, retry with: sudo soit install",
				}
				if errors.Is(err, os.ErrPermission) {
					hints = append([]string{"the target directory is not writable"}, hints...)
				}
				if strings.Contains(err.Error(), "go run") {
					hints = append([]string{"build a real binary first: make build"}, hints...)
				}
				return ui.WithHints(err, hints...)
			}

			if rt.json() {
				return rt.UI.PrintJSON(result)
			}
			switch {
			case result.AlreadyInstalled:
				rt.UI.Success("%s is already installed at %s", result.Source, result.Path)
			case result.DryRun:
				rt.UI.Plan("+", "install %s -> %s", result.Source, result.Path)
			default:
				rt.UI.Success("installed %s at %s", result.Source, result.Path)
			}
			if !result.InPath {
				rt.UI.Hint("add %s to PATH: %s", result.Dir, selfupdate.PATHHint(result.Dir))
				rt.UI.Hint("add that line to ~/.zshrc or ~/.bashrc, then restart the shell")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "target directory (default: auto-detected)")
	return skipPrepare(cmd)
}
