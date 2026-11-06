package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/instance"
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
		Use:   "instance",
		Short: "Create and inspect Odoo instances (stack + DB + TLS)",
	}
	cmd.AddCommand(rt.newInstanceCreateCmd(), rt.newInstanceStatusCmd(), rt.newInstanceListCmd())
	return cmd
}

func (rt *Runtime) newInstanceCreateCmd() *cobra.Command {
	opts := instance.CreateOptions{}
	var noTimer bool
	cmd := &cobra.Command{
		Use:   "create <domain> --odoo-version <version>",
		Short: "Create or converge an Odoo instance with TLS",
		Long: `Create or converge an Odoo instance.

The Odoo version is a per-instance argument (--odoo-version), not an infra
.env value, so different stacks can run different Odoo releases.

The command verifies DNS, creates the stack and database only when missing,
issues a certificate only when needed, configures nginx, initializes Odoo only
on an empty database and waits for health. Re-running it is safe.`,
		Example: "  soit instance create odoo17c.example.com --odoo-version 17.0\n  soit instance create odoo18.example.com --odoo-version 18.0 --dry-run",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			opts.Domain = args[0]
			if opts.OdooVersion == "" {
				return fmt.Errorf("--odoo-version is required (e.g. --odoo-version 17.0); the version is a per-instance argument, not an infra .env value")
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
	f.BoolVar(&opts.SkipInit, "skip-init", false, "do not run odoo --init=base on an empty database")
	f.BoolVar(&noTimer, "no-timer", false, "do not install the certificate reload timer")
	f.IntVar(&opts.TimerEvery, "timer-every", 15, "certificate reload check interval in minutes")
	f.StringVar(&opts.AdminPasswd, "admin-passwd", "", "Odoo admin_passwd (default: SOIT_ODOO_ADMIN_PASSWD or generated)")
	f.IntVar(&opts.Workers, "workers", 4, "Odoo worker processes")
	return markMutating(cmd)
}

func (rt *Runtime) newInstanceStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status [stack]",
		Short: "Show DNS, database, certificate and health for one stack",
		Args:  cobra.MaximumNArgs(1),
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
		Use:   "list",
		Short: "List Odoo stacks with their domain, database and certificate",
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
