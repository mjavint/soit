package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/service"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) serviceDeps(a *app.App) service.Deps {
	return service.Deps{
		Cfg:    a.Cfg,
		Layout: a.Layout,
		UI:     a.UI,
		Writer: a.Writer,
		Infra:  a.InfraCompose(),
		Nginx:  a.Nginx(),
		Certs:  a.Certs(),
		DNS:    a.DNS(),
		DryRun: rt.Opts.DryRun,
		Force:  rt.Opts.Force,
	}
}

func (rt *Runtime) newServiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "service",
		Aliases: []string{"services"},
		Short:   "Expose non-Odoo services behind nginx with TLS",
		Long: `Expose non-Odoo backends (pgadmin, portainer, dashboards, ...) behind nginx
with a TLS certificate and optional HTTP basic auth.

Sites are managed files under nginx/conf.d. Removing a site keeps its
certificate; disable/enable toggles the site without deleting it.`,
		Example: `  soit service list
  soit service expose pgadmin.example.com --backend pgadmin:80 --auth-basic
  soit service disable pgadmin.example.com`,
	}
	cmd.AddCommand(
		rt.newServiceListCmd(),
		rt.newServiceExposeCmd(),
		rt.newServiceRemoveCmd(),
		rt.newServiceDisableCmd(),
		rt.newServiceEnableCmd(),
	)
	return cmd
}

func (rt *Runtime) newServiceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List nginx sites, including disabled ones",
		Long: `List every nginx site with its backend, certificate, enabled state and owner.

Owner "soit" means the file has the managed-by marker and can be updated by
this tool; "user" means it was created manually and is left untouched.`,
		Example: "  soit service list\n  soit service list -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			sites, err := service.List(a.Layout)
			if err != nil {
				return err
			}
			if rt.json() {
				return rt.UI.PrintJSON(sites)
			}
			if len(sites) == 0 {
				rt.UI.Warn("no nginx sites found in %s", a.Layout.NginxConfDir)
				return nil
			}
			rows := make([][]string, 0, len(sites))
			for _, s := range sites {
				enabled := "yes"
				if !s.Enabled {
					enabled = "no"
				}
				managed := "user"
				if s.Managed {
					managed = "soit"
				}
				rows = append(rows, []string{s.Domain, s.Backend, s.CertName, enabled, managed})
			}
			rt.UI.Table([]string{"domain", "backend", "certificate", "enabled", "owner"}, rows)
			return nil
		},
	}
}

func (rt *Runtime) newServiceExposeCmd() *cobra.Command {
	opts := service.ExposeOptions{}
	cmd := &cobra.Command{
		Use:     "expose <domain>",
		Aliases: []string{"add"},
		Short:   "Expose a backend with TLS (idempotent)",
		Long: `Expose any backend behind nginx.

The backend is used verbatim (host:port), without assuming an "odoo-" prefix.
Certificates are reused when they already cover the domain. Use --auth-basic
to protect the site; the generated password is printed only once.`,
		Example: `  soit service expose pgadmin.example.com --backend pgadmin:80 --auth-basic
  soit service expose portainer.example.com --backend portainer:9000
  soit service expose odoo18.example.com --backend odoo-odoo18:8069 --websocket odoo-odoo18:8072`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "service expose requires exactly one domain, e.g. pgadmin.example.com"),
					"example: soit service expose pgadmin.example.com --backend pgadmin:80",
					"run 'soit service expose --help' to see every flag",
				)
			}
			backend, _ := cmd.Flags().GetString("backend")
			if backend == "" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--backend is required (host:port)"),
					"example: soit service expose pgadmin.example.com --backend pgadmin:80",
					"the backend is the container/service name and port, without an http:// prefix",
				)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			opts.Domain = args[0]
			opts.Force = rt.Opts.Force
			if opts.Email == "" {
				opts.Email = a.Cfg.ACMEEmail
			}
			if opts.AuthPassword == "" {
				opts.AuthPassword = os.Getenv("SOIT_AUTH_PASSWORD")
			}
			result, err := service.Expose(cmd.Context(), rt.serviceDeps(a), opts)
			if err != nil {
				return err
			}
			if rt.json() {
				return rt.UI.PrintJSON(result)
			}
			rt.UI.Printf("\n")
			rows := [][]string{{"url", result.URL}, {"backend", result.Backend}, {"certificate", result.CertName}, {"conf", result.Conf}}
			if result.WebSocket != "" {
				rows = append(rows, []string{"websocket", result.WebSocket})
			}
			if result.AuthUser != "" {
				rows = append(rows, []string{"basic auth user", result.AuthUser})
			}
			rt.UI.Table([]string{"field", "value"}, rows)
			if result.GeneratedPassword != "" {
				fmt.Fprintf(rt.UI.Out(), "\n  Generated password for %q: %s\n  Store it now; it will not be shown again.\n", result.AuthUser, result.GeneratedPassword)
			}
			if rt.Opts.DryRun {
				rt.UI.Info("dry-run complete; no changes were applied")
			} else if result.Changed {
				rt.UI.Success("site converged")
			} else {
				rt.UI.Info("site already converged (no changes)")
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Backend, "backend", "", "backend as host:port (required)")
	f.StringVar(&opts.WebSocket, "websocket", "", "websocket backend as host:port")
	f.StringVar(&opts.Email, "email", "", "ACME email (default: ACME_EMAIL)")
	f.StringVar(&opts.CertName, "cert-name", "", "certificate name (default: domain)")
	f.StringVar(&opts.SharedCert, "shared-cert", "", "reuse an existing certificate name")
	f.BoolVar(&opts.AuthBasic, "auth-basic", false, "protect the site with HTTP basic auth")
	f.StringVar(&opts.AuthUser, "auth-user", "admin", "basic auth user")
	f.StringVar(&opts.AuthPassword, "auth-password", "", "basic auth password (default: generated or reused)")
	f.BoolVar(&opts.SkipDNS, "skip-dns", false, "skip DNS verification")
	f.BoolVar(&opts.AllowDNSMismatch, "allow-dns-mismatch", false, "warn instead of failing when DNS does not match")
	f.BoolVar(&opts.SkipChallenge, "skip-challenge", false, "skip the HTTP-01 reachability probe")
	_ = cmd.MarkFlagRequired("backend")
	return markMutating(cmd)
}

func (rt *Runtime) newServiceRemoveCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:     "remove <domain>",
		Short:   "Remove an nginx site (certificate is kept)",
		Long:    `Remove an nginx site and reload nginx. The certificate is not deleted, so a later expose can reuse it.`,
		Example: "  soit service remove pgadmin.example.com",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			changed, err := service.Remove(cmd.Context(), rt.serviceDeps(a), args[0])
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("site %s removed", args[0])
			} else {
				rt.UI.Info("site %s is not enabled; nothing to do", args[0])
			}
			return nil
		},
	})
}

func (rt *Runtime) newServiceDisableCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:     "disable <domain>",
		Short:   "Move a site to conf.d/.disabled and reload nginx",
		Long:    `Disable a site without deleting it. The file moves to nginx/conf.d/.disabled and nginx is reloaded.`,
		Example: "  soit service disable pgadmin.example.com",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			changed, err := service.Disable(cmd.Context(), rt.serviceDeps(a), args[0])
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("site %s disabled", args[0])
			} else {
				rt.UI.Info("site %s is already disabled", args[0])
			}
			return nil
		},
	})
}

func (rt *Runtime) newServiceEnableCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:     "enable <domain>",
		Short:   "Restore a site from conf.d/.disabled and reload nginx",
		Long:    `Restore a previously disabled site and reload nginx.`,
		Example: "  soit service enable pgadmin.example.com",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			changed, err := service.Enable(cmd.Context(), rt.serviceDeps(a), args[0])
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("site %s enabled", args[0])
			} else {
				rt.UI.Info("site %s is not disabled; nothing to do", args[0])
			}
			return nil
		},
	})
}
