// Package cli defines the SOIT command tree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type GlobalOptions struct {
	Root        string
	EnvFile     string
	PublicIP    string
	DryRun      bool
	Yes         bool
	Force       bool
	NoColor     bool
	Verbose     bool
	Quiet       bool
	LogFormat   string
	Output      string
	Timeout     time.Duration
	LockTimeout time.Duration
}

type Runtime struct {
	Opts    GlobalOptions
	App     *app.App
	UI      *ui.UI
	version string
	lock    *infra.Lock
	cancel  context.CancelFunc
}

func (rt *Runtime) app() (*app.App, error) {
	if rt.App == nil {
		return nil, errors.New("internal: application not initialized")
	}
	return rt.App, nil
}

func (rt *Runtime) json() bool { return rt.Opts.Output == "json" }

func (rt *Runtime) close() {
	if rt.cancel != nil {
		rt.cancel()
		rt.cancel = nil
	}
	if rt.lock != nil {
		_ = rt.lock.Release()
		rt.lock = nil
	}
}

// initUI validates output flags and creates the UI. Commands that skip the
// infrastructure prepare step (install, upgrade, infra init) call it directly.
func (rt *Runtime) initUI() error {
	switch rt.Opts.Output {
	case "", "table", "json", "plain":
	default:
		return ui.Exitf(ui.ExitUsage, "invalid --output %q (table|json|plain)", rt.Opts.Output)
	}
	switch rt.Opts.LogFormat {
	case "", "text", "json":
	default:
		return ui.Exitf(ui.ExitUsage, "invalid --log-format %q (text|json)", rt.Opts.LogFormat)
	}
	if rt.UI == nil {
		color := !rt.Opts.NoColor && ui.ColorEnabled(os.Stdout)
		rt.UI = ui.New(ui.Options{
			Out:        os.Stdout,
			Err:        os.Stderr,
			Color:      color,
			Quiet:      rt.Opts.Quiet,
			Verbose:    rt.Opts.Verbose,
			Format:     rt.Opts.LogFormat,
			JSONOutput: rt.json(),
		})
	}
	return nil
}

func (rt *Runtime) prepare(cmd *cobra.Command, _ []string) error {
	if cmd.Annotations["soit/skip-prepare"] == "true" {
		return nil
	}
	if err := rt.initUI(); err != nil {
		return err
	}

	layout, err := infra.Discover(rt.Opts.Root)
	if err != nil {
		return err
	}
	envFile := rt.Opts.EnvFile
	if envFile != "" && !filepath.IsAbs(envFile) {
		envFile = filepath.Join(layout.Root, envFile)
	}
	cfg, err := config.Load(layout.Root, envFile, rt.Opts.PublicIP)
	if err != nil {
		return err
	}
	// Compose must interpolate with the same file the tool read.
	layout.EnvFile = cfg.EnvFile

	local := &runner.Local{DryRun: rt.Opts.DryRun, UI: rt.UI}
	rt.App = app.New(cfg, layout, rt.UI, local, app.Options{
		DryRun: rt.Opts.DryRun,
		Yes:    rt.Opts.Yes,
		Force:  rt.Opts.Force,
	})

	if rt.Opts.Timeout > 0 {
		ctx, cancel := context.WithTimeout(cmd.Context(), rt.Opts.Timeout)
		rt.cancel = cancel
		cmd.SetContext(ctx)
	}

	if cmd.Annotations["soit/mutating"] == "true" && !rt.Opts.DryRun {
		if err := layout.EnsureStateDirs(); err != nil {
			return err
		}
		lock, err := infra.Acquire(filepath.Join(layout.StateDir, "soit.lock"), rt.Opts.LockTimeout)
		if err != nil {
			return err
		}
		rt.lock = lock
	}
	return nil
}

func markMutating(c *cobra.Command) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations["soit/mutating"] = "true"
	return c
}

func skipPrepare(c *cobra.Command) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations["soit/skip-prepare"] = "true"
	return c
}

// NewRootCmd builds the command tree. version, commit and date are injected at
// build time through -ldflags.
func NewRootCmd(version, commit, date string) *cobra.Command {
	rt := &Runtime{version: version}
	root := &cobra.Command{
		Use:           "soit",
		Short:         "Secure Odoo Infra Tools",
		Long:          longDescription,
		Version:       fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return rt.prepare(cmd, args)
		},
	}
	root.SetVersionTemplate("soit {{.Version}}\n")
	root.SuggestionsMinimumDistance = 2
	root.AddGroup(
		&cobra.Group{ID: "start", Title: "Getting started:"},
		&cobra.Group{ID: "infra", Title: "Infrastructure:"},
		&cobra.Group{ID: "instances", Title: "Instances and services:"},
		&cobra.Group{ID: "data", Title: "Data and certificates:"},
		&cobra.Group{ID: "meta", Title: "Other:"},
	)
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return ui.WithHints(err, fmt.Sprintf("run '%s --help' to see valid flags and examples", c.CommandPath()))
	})

	pf := root.PersistentFlags()
	pf.StringVar(&rt.Opts.Root, "root", "", "infrastructure root (default: auto-detect docker-compose.infra.yml)")
	pf.StringVar(&rt.Opts.EnvFile, "env-file", "", "path to .env (default: <root>/.env)")
	pf.StringVar(&rt.Opts.PublicIP, "public-ip", "", "expected public IP for DNS checks (overrides SOIT_PUBLIC_IP)")
	pf.BoolVar(&rt.Opts.DryRun, "dry-run", false, "show what would change without touching anything")
	pf.BoolVarP(&rt.Opts.Yes, "yes", "y", false, "assume yes for destructive confirmations")
	pf.BoolVar(&rt.Opts.Force, "force", false, "overwrite unmanaged files and force certificate reissuance")
	pf.BoolVar(&rt.Opts.NoColor, "no-color", false, "disable colors")
	pf.BoolVarP(&rt.Opts.Verbose, "verbose", "v", false, "verbose diagnostics")
	pf.BoolVarP(&rt.Opts.Quiet, "quiet", "q", false, "only errors")
	pf.StringVar(&rt.Opts.LogFormat, "log-format", "text", "diagnostic format: text|json")
	pf.StringVarP(&rt.Opts.Output, "output", "o", "table", "result format: table|json|plain")
	pf.DurationVar(&rt.Opts.Timeout, "timeout", 0, "overall command timeout (0 = none)")
	pf.DurationVar(&rt.Opts.LockTimeout, "lock-timeout", 15*time.Second, "how long to wait for the run lock")

	cobra.OnFinalize(rt.close)

	root.AddCommand(
		newVersionCmd(version, commit, date),
		rt.newDoctorCmd(),
		rt.newConfigCmd(),
		rt.newBackupCmd(),
		rt.newInfraCmd(),
		rt.newStackCmd(),
		rt.newInstanceCmd(),
		rt.newCertCmd(),
		rt.newServiceCmd(),
		rt.newDBCmd(),
		rt.newInstallCmd(),
		rt.newUpgradeCmd(),
	)
	groups := map[string]string{
		"doctor":   "start",
		"config":   "start",
		"backup":   "start",
		"install":  "start",
		"infra":    "infra",
		"stack":    "infra",
		"instance": "instances",
		"service":  "instances",
		"cert":     "data",
		"db":       "data",
		"upgrade":  "meta",
		"version":  "meta",
	}
	for _, c := range root.Commands() {
		if group, ok := groups[c.Name()]; ok {
			c.GroupID = group
		}
	}
	// Add the built-in help/completion commands now so they also appear in the
	// "Other" group instead of Cobra's "Additional Commands" section.
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		switch c.Name() {
		case "help", "completion":
			c.GroupID = "meta"
		}
	}

	// Hidden migration aliases so existing muscle memory keeps working.
	// They keep the legacy aggregated behavior (infra + stacks).
	root.AddCommand(
		asAlias(rt.newRootUpCmd(), "up"),
		asAlias(rt.newRootDownCmd(), "down"),
		asAlias(rt.newRootStartCmd(), "start"),
		asAlias(rt.newRootStopCmd(), "stop"),
		asAlias(rt.newRootRestartCmd(), "restart"),
		asAlias(rt.newRootPSCmd(), "ps"),
		asAlias(rt.newRootPSCmd(), "status"),
		asAlias(rt.newRootHealthCmd(), "health"),
		asAlias(rt.newRootLogsCmd(), "logs"),
		asAlias(rt.newRootPullCmd(), "pull"),
		asAlias(rt.newRootUpdateCmd(), "update"),
		asAlias(rt.newRootBuildCmd(), "build"),
		asAlias(rt.newStackListCmd(), "list"),
		asAlias(rt.newStackListCmd(), "ls"),
		asAlias(rt.newStackExecCmd(), "exec"),
		asAlias(rt.newCertListCmd(), "certs"),
	)
	return root
}

func asAlias(cmd *cobra.Command, name string) *cobra.Command {
	cmd.Use = name
	cmd.Aliases = nil
	cmd.Hidden = true
	return cmd
}

const longDescription = `SOIT (Secure Odoo Infra Tools) manages an Odoo Docker infrastructure.

Every mutating command is idempotent: it inspects the current state, reports
what would change with --dry-run, writes files atomically with backups and only
reloads nginx when the configuration actually changed.

Configuration precedence: flags > environment (known keys, SOIT_ROOT,
SOIT_PUBLIC_IP) > .env > defaults.
The Odoo version is a per-instance argument (--odoo-version); it is never
read from the infra .env, so different stacks can run different releases.
The tool locates docker-compose.infra.yml automatically from any directory
inside the repository, or via --root/SOIT_ROOT.

Common flows:
  soit doctor
  soit infra up
  soit up
  soit instance create odoo18.example.com --odoo-version 18.0
  soit instance status
  soit stack logs odoo18c --follow=false
  soit infra logs --follow=false
  soit service expose pgadmin.example.com --backend pgadmin:80 --auth-basic
  soit cert renew --simulate
  soit backup
  soit db backup odoo18c --stack odoo18c
  soit db restore dbs/backup.zip --db ydr_prod --stack ydrsoluciones

Help:
  soit help <command>          show the full help for a command
  soit <command> --help        same, from the command itself
  USAGE.md                     complete reference with flows and examples
`
