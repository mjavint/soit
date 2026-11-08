package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/backup"
)

func (rt *Runtime) backupDeps(a *app.App) backup.Deps {
	return backup.Deps{
		Cfg:    a.Cfg,
		Layout: a.Layout,
		UI:     a.UI,
		DB:     a.DB(),
		Runner: a.Runner,
		DryRun: rt.Opts.DryRun,
		Yes:    rt.Opts.Yes,
	}
}

func backupResultTable(rt *Runtime, result backup.FileResult) error {
	if rt.json() {
		return rt.UI.PrintJSON(result)
	}
	rt.UI.Printf("\n")
	rt.UI.Table([]string{"field", "value"}, [][]string{
		{"output", result.Output},
		{"checksum", result.Checksum},
		{"files", fmt.Sprintf("%d", result.Files)},
		{"stacks", fmt.Sprintf("%d", len(result.Stacks))},
	})
	return nil
}

func (rt *Runtime) newBackupCmd() *cobra.Command {
	var (
		outputDir string
		noSecrets bool
	)
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Back up the infrastructure and every stack (config only)",
		Long: `Back up the infrastructure and every stack in one ZIP.

This includes the infra compose file, nginx and certbot configuration,
stacks/.order, and each stack's compose file, odoo.conf and addons/.
It does not include database dumps or filestores: use 'soit db backup' for
those. With --include-data on 'soit stack backup' you can also include the
full data directories.

By default the ZIP contains secrets (.env and certbot keys). Keep it
private (0600) or pass --no-secrets to exclude them.`,
		Example: `  soit backup
  soit backup --no-secrets
  soit backup --output-dir /backups/soit
  soit --dry-run backup`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			names, err := a.Layout.StackNames()
			if err != nil {
				return err
			}
			result, err := backup.BackupFiles(cmd.Context(), rt.backupDeps(a), backup.FileOptions{
				Kind:      "soit",
				Stacks:    names,
				OutputDir: outputDir,
				NoSecrets: noSecrets,
			})
			if err != nil {
				return err
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("+", "backup infrastructure and %d stack(s) to %s", len(names), result.Output)
				return nil
			}
			if !noSecrets {
				rt.UI.Warn("backup contains secrets (.env and certbot keys); keep it private")
			}
			if err := backupResultTable(rt, result); err != nil {
				return err
			}
			rt.UI.Success("backup created")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&outputDir, "output-dir", "", "directory for the ZIP (default: <root>/.soit/backups)")
	f.BoolVar(&noSecrets, "no-secrets", false, "exclude .env and certbot keys")
	return markMutating(cmd)
}

func (rt *Runtime) newInfraBackupCmd() *cobra.Command {
	var (
		outputDir string
		noSecrets bool
	)
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Back up the infrastructure files",
		Long: `Back up the infrastructure files in one ZIP.

This includes docker-compose.infra.yml, nginx and certbot configuration,
certbot www and stacks/.order. By default it also includes .env and the
certbot keys: keep the ZIP private (0600) or pass --no-secrets to exclude
them.`,
		Example: `  soit infra backup
  soit infra backup --no-secrets
  soit infra backup --output-dir /backups/soit`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			result, err := backup.BackupFiles(cmd.Context(), rt.backupDeps(a), backup.FileOptions{
				Kind:      "infra",
				OutputDir: outputDir,
				NoSecrets: noSecrets,
			})
			if err != nil {
				return err
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("+", "backup infrastructure to %s", result.Output)
				return nil
			}
			if !noSecrets {
				rt.UI.Warn("backup contains secrets (.env and certbot keys); keep it private")
			}
			if err := backupResultTable(rt, result); err != nil {
				return err
			}
			rt.UI.Success("backup created")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&outputDir, "output-dir", "", "directory for the ZIP (default: <root>/.soit/backups)")
	f.BoolVar(&noSecrets, "no-secrets", false, "exclude .env and certbot keys")
	return markMutating(cmd)
}

func (rt *Runtime) newStackBackupCmd() *cobra.Command {
	var (
		only        []string
		outputDir   string
		includeData bool
	)
	cmd := &cobra.Command{
		Use:   "backup [stack...]",
		Short: "Back up stack files (config only by default)",
		Long: `Back up stack files in one ZIP.

This includes each stack's docker-compose.yml, odoo.conf and addons/.
It does not include the database dump or the filestore: use 'soit db backup'
for those. Pass --include-data to also include the full data directories
(this can be large).

The infrastructure is not included; use 'soit infra backup' or 'soit backup'.`,
		Example: `  soit stack backup
  soit stack backup odoo18c
  soit stack backup --only odoo18c --only odoo17c
  soit stack backup odoo18c --include-data`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			names := make([]string, 0, len(stacks))
			for _, s := range stacks {
				names = append(names, s.Name)
			}
			result, err := backup.BackupFiles(cmd.Context(), rt.backupDeps(a), backup.FileOptions{
				Kind:        "stack",
				Stacks:      names,
				OutputDir:   outputDir,
				IncludeData: includeData,
			})
			if err != nil {
				return err
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("+", "backup %d stack(s) to %s", len(names), result.Output)
				return nil
			}
			if includeData {
				rt.UI.Warn("backup includes full data directories; it may be large")
			}
			if err := backupResultTable(rt, result); err != nil {
				return err
			}
			rt.UI.Success("backup created")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.StringVar(&outputDir, "output-dir", "", "directory for the ZIP (default: <root>/.soit/backups)")
	f.BoolVar(&includeData, "include-data", false, "also include the full data directories")
	return markMutating(cmd)
}
