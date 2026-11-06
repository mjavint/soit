package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/restore"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) restoreDeps(a *app.App) restore.Deps {
	return restore.Deps{
		Cfg:          a.Cfg,
		Layout:       a.Layout,
		UI:           a.UI,
		Writer:       a.Writer,
		Infra:        a.InfraCompose(),
		StackCompose: a.StackCompose,
		DB:           a.DB(),
		Runner:       a.Runner,
		DryRun:       rt.Opts.DryRun,
		Yes:          rt.Opts.Yes,
	}
}

func (rt *Runtime) newDBCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "db",
		Aliases: []string{"database"},
		Short:   "Manage PostgreSQL databases",
	}
	cmd.AddCommand(
		rt.newDBListCmd(),
		rt.newDBCreateCmd(),
		rt.newDBDropCmd(),
		rt.newDBRestoreCmd(),
	)
	return cmd
}

func (rt *Runtime) newDBListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List databases",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			names, err := a.DB().List(cmd.Context())
			if err != nil {
				return err
			}
			if rt.json() {
				return rt.UI.PrintJSON(names)
			}
			for _, name := range names {
				rt.UI.Printf("%s\n", name)
			}
			return nil
		},
	}
}

func (rt *Runtime) newDBCreateCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:   "create <name>",
		Short: "Create a database if it does not exist",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			name := args[0]
			if err := naming.DBName(name); err != nil {
				return err
			}
			exists, err := a.DB().Exists(cmd.Context(), name)
			if err != nil {
				return err
			}
			if exists {
				rt.UI.Info("database %s already exists (no changes)", name)
				return nil
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("+", "create database %s", name)
				return nil
			}
			if err := a.DB().Create(cmd.Context(), name); err != nil {
				return err
			}
			rt.UI.Success("database %s created", name)
			return nil
		},
	})
}

func (rt *Runtime) newDBDropCmd() *cobra.Command {
	var terminate bool
	cmd := &cobra.Command{
		Use:   "drop <name>",
		Short: "Drop a database (requires --yes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			name := args[0]
			if err := naming.DBName(name); err != nil {
				return err
			}
			exists, err := a.DB().Exists(cmd.Context(), name)
			if err != nil {
				return err
			}
			if !exists {
				rt.UI.Info("database %s does not exist (no changes)", name)
				return nil
			}
			if !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.Exitf(ui.ExitUsage, "dropping %s is destructive; re-run with --yes to confirm", name)
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("-", "drop database %s", name)
				return nil
			}
			if err := a.DB().Drop(cmd.Context(), name, terminate); err != nil {
				return err
			}
			rt.UI.Success("database %s dropped", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&terminate, "terminate", false, "terminate active connections (DROP ... WITH (FORCE))")
	return markMutating(cmd)
}

func (rt *Runtime) newDBRestoreCmd() *cobra.Command {
	opts := restore.Options{}
	cmd := &cobra.Command{
		Use:   "restore <backup.zip>",
		Short: "Restore an Odoo backup (database + filestore) idempotently",
		Long: `Restore an Odoo ZIP backup.

The dump is streamed over stdin into the db container (no fixed filenames, no
password in argv). An existing database is never replaced unless
--on-exists=replace and --yes are given. The filestore is synced with
rsync-like semantics and the odoo.conf db_name is converged.`,
		Example: "  soit db restore dbs/odoo17_ydr_prod.zip --db ydr_prod --stack ydrsoluciones\n  soit db restore backup.zip --db test_db --on-exists=replace --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			opts.Zip = args[0]
			if opts.Database == "" {
				return ui.Exitf(ui.ExitUsage, "--db is required")
			}
			result, err := restore.Restore(cmd.Context(), rt.restoreDeps(a), opts)
			if err != nil {
				return err
			}
			if rt.json() {
				return rt.UI.PrintJSON(result)
			}
			if result.Skipped {
				return nil
			}
			if rt.Opts.DryRun {
				rt.UI.Info("dry-run complete; no changes were applied")
				return nil
			}
			rt.UI.Printf("\n")
			rt.UI.Table([]string{"field", "value"}, [][]string{
				{"database", result.Database},
				{"stack", result.Stack},
				{"dump", fmt.Sprintf("%s (%s)", result.Dump, result.DumpFormat)},
				{"tables", fmt.Sprintf("%d", result.Tables)},
				{"filestore", fmt.Sprintf("%d files (%d removed)", result.Files, result.Removed)},
				{"odoo.conf", fmt.Sprintf("db_name=%s (updated=%t)", result.Database, result.ConfigUpdate)},
				{"health", result.Health},
				{"log", result.LogPath},
			})
			rt.UI.Success("restore completed")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Database, "db", "", "destination database name (required)")
	f.StringVar(&opts.Stack, "stack", "ydrsoluciones", "stack that will use the database")
	f.StringVar(&opts.OdooVersion, "odoo-version", "", "Odoo image version for UID/GID detection (default: inferred from the stack compose file)")
	f.StringVar(&opts.OnExists, "on-exists", "fail", "fail|skip|replace when the database exists")
	f.StringVar(&opts.Filestore, "filestore", "auto", "auto|skip filestore sync")
	f.BoolVar(&opts.PruneFilestore, "prune-filestore", false, "delete destination files that are not in the backup")
	f.IntVar(&opts.UID, "uid", 0, "owner uid for the filestore (default: detected from the Odoo image)")
	f.IntVar(&opts.GID, "gid", 0, "owner gid for the filestore (default: detected from the Odoo image)")
	f.BoolVar(&opts.NoChown, "no-chown", false, "do not change filestore ownership")
	return markMutating(cmd)
}
