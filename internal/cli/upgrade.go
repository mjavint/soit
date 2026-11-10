package cli

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/selfupdate"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) newUpgradeCmd() *cobra.Command {
	var (
		check      bool
		version    string
		prerelease bool
		target     string
	)
	cmd := &cobra.Command{
		Use:     "upgrade",
		Aliases: []string{"self-update"},
		Short:   "Upgrade the soit binary from GitHub Releases",
		Long: `Download the latest stable release from GitHub, verify its SHA-256
checksum and replace the running binary atomically.

This command updates the soit binary only. To update Docker images for the
infrastructure and stacks, use 'soit update', 'soit infra update' or
'soit stack update'.

Stable releases are used by default. Pass --prerelease to include release
candidates. Use --check to report whether an update is available and exit 3
when it is, without downloading anything. Use --version to pin a specific
release tag (for example v0.1.0). The global --force flag reinstalls the same
version.

The command never executes downloaded code or a shell installer. If the
binary lives in a system directory, run it with sudo.`,
		Example: `  soit upgrade --check
  soit upgrade
  soit upgrade --dry-run
  soit upgrade --prerelease
  soit upgrade --version v0.1.0
  sudo soit upgrade`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rt.initUI(); err != nil {
				return err
			}

			token := os.Getenv("SOIT_GITHUB_TOKEN")
			if token == "" {
				token = os.Getenv("GITHUB_TOKEN")
			}
			client := selfupdate.NewClient(os.Getenv("SOIT_UPDATE_REPO"), token)
			if baseURL := strings.TrimSpace(os.Getenv("SOIT_UPDATE_API_URL")); baseURL != "" {
				client.BaseURL = baseURL
			}

			result, err := selfupdate.Upgrade(cmd.Context(), client, selfupdate.UpgradeOptions{
				Current:    rt.version,
				Version:    version,
				Prerelease: prerelease,
				Force:      rt.Opts.Force,
				DryRun:     rt.Opts.DryRun,
				Check:      check,
				Target:     target,
			})
			if err != nil {
				hints := []string{
					"check your network connection and try again",
					"set GITHUB_TOKEN to avoid GitHub API rate limits",
					"pin a release with: soit upgrade --version v0.1.0",
				}
				if errors.Is(err, selfupdate.ErrNotFound) {
					hints = append([]string{"list available tags at https://github.com/mjavint/soit/releases"}, hints...)
				}
				if errors.Is(err, selfupdate.ErrChecksumMismatch) {
					hints = append([]string{"the download was corrupted or tampered with; retry the command"}, hints...)
				}
				if selfupdate.IsPermissionError(err) {
					hints = append([]string{"the binary is not writable by this user; retry with: sudo soit upgrade"}, hints...)
				}
				if strings.Contains(err.Error(), "go run") {
					hints = append([]string{"build a real binary first: make build"}, hints...)
				}
				return ui.WithHints(err, hints...)
			}

			if rt.json() {
				if err := rt.UI.PrintJSON(result); err != nil {
					return err
				}
			} else {
				switch {
				case check && result.UpdateAvailable:
					rt.UI.Printf("current: %s\nlatest:  %s\nstatus:  update available\n", result.Current, result.Latest)
				case check:
					rt.UI.Printf("current: %s\nlatest:  %s\nstatus:  up to date\n", result.Current, result.Latest)
				case rt.Opts.DryRun && result.UpdateAvailable:
					rt.UI.Plan("~", "upgrade soit %s -> %s (%s)", result.Current, result.Latest, result.Asset)
					rt.UI.Hint("run 'soit upgrade' to apply the update")
				case rt.Opts.DryRun && rt.Opts.Force:
					rt.UI.Plan("~", "reinstall soit %s (%s)", result.Latest, result.Asset)
				case rt.Opts.DryRun:
					rt.UI.Success("soit %s is already up to date", result.Current)
				case result.Updated && result.UpdateAvailable:
					rt.UI.Success("upgraded soit %s -> %s", result.Current, result.Latest)
				case result.Updated:
					rt.UI.Success("reinstalled soit %s", result.Latest)
				default:
					rt.UI.Success("soit %s is already up to date", result.Current)
				}
			}

			if check && result.UpdateAvailable {
				return ui.Exitf(ui.ExitDrift, "soit %s is available (current %s)", result.Latest, result.Current)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&check, "check", false, "report whether an update is available; exit 3 when it is")
	f.StringVar(&version, "version", "", "release tag to install (default: latest stable)")
	f.BoolVar(&prerelease, "prerelease", false, "include prereleases when resolving the latest release")
	f.StringVar(&target, "target", "", "binary path to replace (default: the running binary)")
	return skipPrepare(cmd)
}
