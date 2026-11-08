package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/backup"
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

// dbHints adds the usual checks when a PostgreSQL command cannot reach the
// infra db service. It keeps the original error and only adds suggestions.
func dbHints(err error, envFile string) error {
	if err == nil {
		return nil
	}
	return ui.WithHints(err,
		"check PostgreSQL: soit infra ps",
		"start the infrastructure: soit infra up",
		fmt.Sprintf("verify POSTGRES_USER/POSTGRES_PASSWORD in %s: soit config show", envFile),
	)
}

func (rt *Runtime) newDBCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "db",
		Aliases: []string{"database", "databases"},
		Short:   "Manage PostgreSQL databases",
		Long: `Manage PostgreSQL databases inside the infra db container.

All commands use psql without a shell, so passwords never appear in argv.
Use 'soit db backup' to create an Odoo ZIP backup (database + filestore)
and 'soit db restore' to restore one.`,
		Example: `  soit db list
  soit db create staging
  soit db backup staging --stack odoo18c
  soit db restore backup.zip --db staging --stack odoo18c`,
	}
	cmd.AddCommand(
		rt.newDBListCmd(),
		rt.newDBCreateCmd(),
		rt.newDBDropCmd(),
		rt.newDBBackupCmd(),
		rt.newDBRestoreCmd(),
	)
	return cmd
}

func (rt *Runtime) newDBListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List databases",
		Long:    `List non-template PostgreSQL databases in the infra db container.`,
		Example: "  soit db list\n  soit db list -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			names, err := a.DB().List(cmd.Context())
			if err != nil {
				return dbHints(err, a.Cfg.EnvFile)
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
		Use:     "create <name>",
		Short:   "Create a database if it does not exist",
		Long:    `Create a UTF8 database owned by POSTGRES_USER. Re-running is safe: an existing database is left untouched.`,
		Example: "  soit db create staging\n  soit db create staging --dry-run",
		Args:    cobra.ExactArgs(1),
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
				return dbHints(err, a.Cfg.EnvFile)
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
				return dbHints(err, a.Cfg.EnvFile)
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
		Long: `Drop a database. Because this is destructive, it requires --yes.

Use --terminate to disconnect active clients first (DROP ... WITH (FORCE)).
This does not delete filestores or nginx configuration.`,
		Example: `  soit db drop staging --yes
  soit db drop staging --terminate --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			name := args[0]
			if err := naming.DBName(name); err != nil {
				return err
			}
			// Ask for confirmation before touching PostgreSQL: this works
			// even when the db service is down and avoids a misleading
			// "service not running" error for a missing --yes.
			if !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "dropping %s is destructive; re-run with --yes to confirm", name),
					"this deletes the database but keeps filestores and nginx configuration",
					fmt.Sprintf("if you are sure: soit db drop %s --yes", name),
				)
			}
			exists, err := a.DB().Exists(cmd.Context(), name)
			if err != nil {
				return dbHints(err, a.Cfg.EnvFile)
			}
			if !exists {
				rt.UI.Info("database %s does not exist (no changes)", name)
				return nil
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("-", "drop database %s", name)
				return nil
			}
			if err := a.DB().Drop(cmd.Context(), name, terminate); err != nil {
				return dbHints(err, a.Cfg.EnvFile)
			}
			rt.UI.Success("database %s dropped", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&terminate, "terminate", false, "terminate active connections (DROP ... WITH (FORCE))")
	return markMutating(cmd)
}

func (rt *Runtime) newDBBackupCmd() *cobra.Command {
	var (
		stack       string
		output      string
		format      string
		noFilestore bool
	)
	cmd := &cobra.Command{
		Use:   "backup <db>",
		Short: "Back up a database (database + filestore) as a ZIP",
		Long: `Back up a PostgreSQL database and its Odoo filestore in one ZIP.

The dump is streamed from the db container with pg_dump (the password never
appears in argv) and stored as dump.sql (default, Odoo-compatible) or
dump.dump (--format custom, pg_dump -Fc). The filestore of the selected stack
is stored under filestore/<db>/.

The ZIP is written to <root>/dbs/<db>-<timestamp>.zip (0600) with a .sha256
sidecar. If --stack is omitted it is inferred from the stack whose odoo.conf
already points to <db>; pass --no-filestore to back up only the database.

Restore it later with 'soit db restore <zip> --db <db> --stack <stack>'.`,
		Example: `  soit db backup odoo18c --stack odoo18c
  soit db backup ydr_prod --stack ydrsoluciones
  soit db backup staging --no-filestore
  soit db backup staging --format custom --output dbs/staging.zip
  soit --dry-run db backup staging --stack demo`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			result, err := backup.BackupDB(cmd.Context(), rt.backupDeps(a), backup.DBOptions{
				Database:    args[0],
				Stack:       stack,
				Output:      output,
				Format:      format,
				NoFilestore: noFilestore,
			})
			if err != nil {
				return dbHints(err, a.Cfg.EnvFile)
			}
			if rt.json() {
				return rt.UI.PrintJSON(result)
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("+", "backup database %s (%s) to %s", result.Database, result.Format, result.Output)
				return nil
			}
			rt.UI.Printf("\n")
			rt.UI.Table([]string{"field", "value"}, [][]string{
				{"database", result.Database},
				{"stack", result.Stack},
				{"dump", fmt.Sprintf("%s (%s)", result.Dump, result.Format)},
				{"filestore", fmt.Sprintf("%d files", result.Files)},
				{"output", result.Output},
				{"checksum", result.Checksum},
			})
			rt.UI.Success("backup created")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&stack, "stack", "", "stack that owns the filestore (default: inferred from odoo.conf)")
	f.StringVar(&output, "output", "", "ZIP path (default: <root>/dbs/<db>-<timestamp>.zip)")
	f.StringVar(&format, "format", "odoo", "odoo (plain SQL) or custom (pg_dump -Fc)")
	f.BoolVar(&noFilestore, "no-filestore", false, "back up only the database")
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
rsync-like semantics and the odoo.conf db_name is converged.

When the target stack does not exist yet, create it first with --skip-init:
  soit instance create demo.example.com --odoo-version 18.0 --skip-init
  soit db restore backup.zip --db demo --stack demo`,
		Example: `  soit db restore dbs/odoo18_backup.zip --db odoo18c --stack odoo18c
  soit db restore backup.zip --db test_db --on-exists=replace --yes
  soit db restore backup.zip --db demo --stack demo --filestore=skip`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "db restore requires exactly one backup path, e.g. backup.zip"),
					"example: soit db restore backup.zip --db odoo18c --stack odoo18c",
					"run 'soit db restore --help' to see every flag",
				)
			}
			database, _ := cmd.Flags().GetString("db")
			if database == "" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--db is required"),
					"example: soit db restore backup.zip --db odoo18c --stack odoo18c",
					"the database name is the target that will receive the dump",
				)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			opts.Zip = args[0]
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
