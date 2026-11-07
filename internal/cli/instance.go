package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/instance"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) instanceDeps(a *app.App) instance.Deps {
	return instance.Deps{
		Cfg:          a.Cfg,
		Layout:       a.Layout,
		UI:           a.UI,
		Writer:       a.Writer,
		Infra:        a.InfraCompose(),
		StackCompose: a.StackCompose,
		Nginx:        a.Nginx(),
		Certs:        a.Certs(),
		DB:           a.DB(),
		DNS:          a.DNS(),
		Runner:       a.Runner,
		DryRun:       rt.Opts.DryRun,
		Yes:          rt.Opts.Yes,
		Force:        rt.Opts.Force,
	}
}

func (rt *Runtime) newInstanceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "instance",
		Aliases: []string{"instances"},
		Short:   "Create and inspect Odoo instances (stack + DB + TLS)",
		Long: `Create and inspect complete Odoo instances.

An instance is a stack (docker-compose.yml + odoo.conf), a PostgreSQL
database, a TLS vhost and the certificate that covers its domain. Creating an
instance is idempotent: existing resources are reused and only missing or
drifted pieces are changed.`,
	}
	cmd.AddCommand(rt.newInstanceCreateCmd(), rt.newInstanceStatusCmd(), rt.newInstanceListCmd())
	return cmd
}

func (rt *Runtime) newInstanceCreateCmd() *cobra.Command {
	opts := instance.CreateOptions{}
	var noTimer bool
	cmd := &cobra.Command{
		Use:     "create <domain> --odoo-version <version>",
		Aliases: []string{"new"},
		Short:   "Create or converge an Odoo instance with TLS",
		Long: `Create or converge an Odoo instance.

The Odoo version is a per-instance argument (--odoo-version), not an infra
.env value, so different stacks can run different Odoo releases.

The command verifies DNS, creates the stack and database only when missing,
issues a certificate only when needed, configures nginx, initializes Odoo only
on an empty database and waits for health. Re-running it is safe.

Use --skip-init when the database will be populated by 'soit db restore'.
Use --skip-tls for private/staging instances that do not need a certificate.
If initialization fails, soit prints the Odoo error and the commands needed to
inspect the stack.`,
		Example: `  # Production instance
  soit instance create odoo18.example.com --odoo-version 18.0

  # Plan only; no changes
  soit instance create odoo18.example.com --odoo-version 18.0 --dry-run

  # Private/staging instance without DNS or TLS
  soit instance create odoo18.internal --odoo-version 18.0 --skip-dns --skip-tls

  # You will restore a backup instead of initializing base
  soit instance create demo.example.com --odoo-version 17.0 --skip-init`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "instance create requires exactly one domain, e.g. odoo18.example.com"),
					"example: soit instance create odoo18.example.com --odoo-version 18.0",
					"run 'soit instance create --help' to see every flag",
				)
			}
			version, _ := cmd.Flags().GetString("odoo-version")
			if version == "" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--odoo-version is required (e.g. --odoo-version 17.0); the version is a per-instance argument, not an infra .env value"),
					"example: soit instance create odoo18.example.com --odoo-version 18.0",
					"run 'soit instance create --help' to see every flag",
				)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Domain = args[0]
			a, err := rt.app()
			if err != nil {
				return err
			}
			opts.InstallTimer = !noTimer
			opts.Force = rt.Opts.Force
			result, err := instance.Create(cmd.Context(), rt.instanceDeps(a), opts)
			if err != nil {
				return err
			}
			if rt.json() {
				return rt.UI.PrintJSON(result)
			}
			rt.UI.Printf("\n")
			rt.UI.Table([]string{"field", "value"}, [][]string{
				{"url", result.URL},
				{"odoo version", result.OdooVersion},
				{"stack", result.Stack},
				{"database", result.Database},
				{"certificate", result.CertName},
				{"health", result.Health},
				{"admin secret", result.AdminSecret},
			})
			if result.DryRun {
				rt.UI.Info("dry-run complete; no changes were applied")
			} else if result.CreatedStack || result.CreatedDB || result.IssuedCert || result.InitializedDB {
				rt.UI.Success("instance converged")
			} else {
				rt.UI.Info("instance already converged (no changes)")
			}
			if !result.DryRun {
				rt.UI.Hint("next: soit instance status %s  ·  soit stack logs %s --follow=false", result.Stack, result.Stack)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.OdooVersion, "odoo-version", "", "Odoo image version (required, e.g. 17.0; per-instance, not read from .env)")
	f.StringVar(&opts.Email, "email", "", "ACME email (default: ACME_EMAIL from .env)")
	f.StringVar(&opts.StackName, "stack", "", "stack name (default: first domain label)")
	f.StringVar(&opts.Database, "db", "", "database name (default: stack name)")
	f.BoolVar(&opts.SkipDNS, "skip-dns", false, "skip DNS verification")
	f.BoolVar(&opts.AllowDNSMismatch, "allow-dns-mismatch", false, "warn instead of failing when DNS does not match")
	f.BoolVar(&opts.SkipTLS, "skip-tls", false, "create stack and database without TLS")
	f.BoolVar(&opts.SkipChallenge, "skip-challenge", false, "do not probe the HTTP-01 path before requesting a certificate")
	f.BoolVar(&opts.SkipInit, "skip-init", false, "skip odoo --init=base; use when restoring a dump with 'soit db restore'")
	f.BoolVar(&noTimer, "no-timer", false, "do not install the certificate reload timer")
	f.IntVar(&opts.TimerEvery, "timer-every", 15, "certificate reload check interval in minutes")
	f.StringVar(&opts.AdminPasswd, "admin-passwd", "", "Odoo admin_passwd (default: SOIT_ODOO_ADMIN_PASSWD or generated)")
	f.IntVar(&opts.Workers, "workers", 4, "Odoo worker processes")
	f.DurationVar(&opts.WaitTimeout, "wait-timeout", 180*time.Second, "how long to wait for the stack to become healthy")
	return markMutating(cmd)
}

func (rt *Runtime) newInstanceStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "status [stack]",
		Aliases: []string{"show"},
		Short:   "Show DNS, database, certificate and health for one stack",
		Long: `Show the state of one instance, or of every instance when no stack is given.

The report includes the domain, pinned Odoo version, database and table count,
certificate expiry and the health reported by docker compose.`,
		Example: `  soit instance status
  soit instance status odoo18c
  soit instance status odoo18c -o json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := a.Layout.Stacks()
			if err != nil {
				return err
			}
			deps := rt.instanceDeps(a)
			var results []instance.Status
			if len(args) == 0 {
				for _, s := range stacks {
					st, err := instance.StatusOf(cmd.Context(), deps, s.Name)
					if err != nil {
						return err
					}
					results = append(results, st)
				}
			} else {
				st, err := instance.StatusOf(cmd.Context(), deps, args[0])
				if err != nil {
					return err
				}
				results = append(results, st)
			}
			return rt.printInstanceStatus(results)
		},
	}
}

func (rt *Runtime) newInstanceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List Odoo stacks with their domain, database and certificate",
		Long: `List every Odoo stack with its domain, pinned Odoo version, database,
certificate and health. Equivalent to 'soit instance status' without a stack.`,
		Example: "  soit instance list\n  soit instance list -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			results, err := instance.List(cmd.Context(), rt.instanceDeps(a))
			if err != nil {
				return err
			}
			return rt.printInstanceStatus(results)
		},
	}
}

func (rt *Runtime) printInstanceStatus(results []instance.Status) error {
	if rt.json() {
		return rt.UI.PrintJSON(results)
	}
	if len(results) == 0 {
		rt.UI.Warn("no stacks found")
		return nil
	}
	rows := make([][]string, 0, len(results))
	for _, st := range results {
		db := st.Database
		if db == "" {
			db = "-"
		}
		tables := fmt.Sprintf("%d", st.Tables)
		cert := "-"
		if st.CertName != "" {
			cert = fmt.Sprintf("%d days", st.CertDays)
		}
		domain := st.Domain
		if domain == "" {
			domain = "-"
		}
		ver := st.OdooVersion
		if ver == "" {
			ver = "-"
		}
		health := st.Health
		if health == "" {
			health = "unknown"
		}
		rows = append(rows, []string{st.Stack, domain, ver, db, tables, cert, health})
	}
	rt.UI.Table([]string{"stack", "domain", "odoo", "database", "tables", "cert", "health"}, rows)
	return nil
}
