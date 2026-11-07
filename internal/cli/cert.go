package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/certs"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/templates"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) newCertCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "cert",
		Aliases: []string{"certs", "certificate", "certificates"},
		Short:   "Inspect and renew TLS certificates",
		Long: `Inspect, issue and renew TLS certificates with certbot.

The certbot container cannot signal nginx, so a host cron entry calls
'soit cert reload-if-changed' after renewals. Use 'soit cert install-timer'
to install it.`,
		Example: `  soit cert list
  soit cert issue odoo18.example.com --bootstrap
  soit cert renew --simulate
  soit cert install-timer --every-minutes 15`,
	}
	cmd.AddCommand(
		rt.newCertListCmd(),
		rt.newCertStatusCmd(),
		rt.newCertIssueCmd(),
		rt.newCertRenewCmd(),
		rt.newCertReloadCmd(),
		rt.newCertReloadIfChangedCmd(),
		rt.newCertInstallTimerCmd(),
		rt.newCertUninstallTimerCmd(),
	)
	return cmd
}

func (rt *Runtime) newCertListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List certificates with domains and days remaining",
		Long:    `List every certificate under certbot/conf/live with its domains, expiry and issuer.`,
		Example: "  soit cert list\n  soit cert list -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			list, err := a.Certs().List()
			if err != nil {
				return err
			}
			return rt.printCerts(list)
		},
	}
}

func (rt *Runtime) newCertStatusCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show certificate expiry (exit 3 with --check when renewal is due)",
		Long: `Show certificate expiry. With --check it exits 3 when any certificate
expires within the renewal window, which is useful for monitoring and CI.`,
		Example: "  soit cert status\n  soit cert status --check -q",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			list, err := a.Certs().List()
			if err != nil {
				return err
			}
			if err := rt.printCerts(list); err != nil {
				return err
			}
			if !check {
				return nil
			}
			due := 0
			for _, c := range list {
				if c.ExpiresWithin(certs.RenewalWindow, time.Now()) {
					due++
				}
			}
			if due > 0 {
				return ui.Exitf(ui.ExitDrift, "%d certificate(s) expire within %d days", due, int(certs.RenewalWindow.Hours()/24))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "exit 3 when a certificate expires within 30 days")
	return cmd
}

func (rt *Runtime) printCerts(list []*certs.Cert) error {
	if rt.json() {
		return rt.UI.PrintJSON(list)
	}
	if len(list) == 0 {
		rt.UI.Warn("no certificates found")
		return nil
	}
	rows := make([][]string, 0, len(list))
	for _, c := range list {
		rows = append(rows, []string{
			c.Name,
			strings.Join(c.Domains, ", "),
			fmt.Sprintf("%d", c.DaysLeft),
			c.NotAfter.Format("2006-01-02"),
			c.Issuer,
		})
	}
	rt.UI.Table([]string{"name", "domains", "days", "expires", "issuer"}, rows)
	return nil
}

func (rt *Runtime) newCertIssueCmd() *cobra.Command {
	var (
		email         string
		certName      string
		staging       bool
		skipChallenge bool
		bootstrap     bool
		noReload      bool
	)
	cmd := &cobra.Command{
		Use:   "issue <domain>",
		Short: "Issue a certificate if it is missing, expired or does not cover the domain",
		Long: `Request a certificate only when needed.

--bootstrap writes a temporary HTTP-only nginx vhost first, which is required
when the domain has no site configuration yet.`,
		Example: "  soit cert issue odoo18.example.com --bootstrap\n  soit cert issue odoo18.example.com --staging --bootstrap",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			domain := args[0]
			if email == "" {
				email = a.Cfg.ACMEEmail
			}
			n := a.Nginx()
			if !rt.Opts.DryRun {
				if err := n.EnsureRunning(cmd.Context()); err != nil {
					return err
				}
			}
			var bootstrapRes *fileutil.Result
			if bootstrap && !n.IsEnabled(domain) {
				httpConf, err := templates.Render("nginx-http", templates.NginxHTTPData{Domain: domain})
				if err != nil {
					return err
				}
				res, err := n.Apply(cmd.Context(), domain, httpConf, rt.Opts.Force)
				if err != nil {
					return err
				}
				if rt.Opts.DryRun {
					rt.UI.Plan("+", "write temporary HTTP-only vhost for %s", domain)
				} else {
					bootstrapRes = &res
					defer func() {
						if err := n.Rollback(cmd.Context(), *bootstrapRes); err != nil {
							rt.UI.Warn("could not remove the temporary HTTP-only vhost: %v", err)
						}
					}()
					rt.UI.Info("temporary HTTP-only vhost written for %s", domain)
				}
			}
			if !skipChallenge && !rt.Opts.DryRun {
				if err := a.Certs().Challenge(cmd.Context(), domain, 80, 15*time.Second); err != nil {
					return err
				}
				rt.UI.Success("HTTP-01 challenge reachable")
			} else if !skipChallenge {
				rt.UI.Plan("+", "probe the HTTP-01 challenge for %s", domain)
			}
			outcome, err := a.Certs().Ensure(cmd.Context(), certs.IssueOptions{
				Domain:   domain,
				Email:    email,
				CertName: certName,
				Staging:  staging,
				Force:    rt.Opts.Force,
				DryRun:   rt.Opts.DryRun,
			})
			if err != nil {
				return err
			}
			if outcome.Skipped {
				rt.UI.Info("no action needed: %s", outcome.Message)
			} else {
				rt.UI.Success("certificate %s issued", outcome.CertName)
			}
			if rt.json() {
				return rt.UI.PrintJSON(outcome)
			}
			if !noReload && !rt.Opts.DryRun {
				return a.ReloadNginx(cmd.Context())
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&email, "email", "", "ACME email (default: ACME_EMAIL)")
	f.StringVar(&certName, "cert-name", "", "certificate name (default: domain)")
	f.BoolVar(&staging, "staging", false, "use the Let's Encrypt staging environment")
	f.BoolVar(&skipChallenge, "skip-challenge", false, "skip the HTTP-01 reachability probe")
	f.BoolVar(&bootstrap, "bootstrap", false, "write a temporary HTTP-only vhost when the site is missing")
	f.BoolVar(&noReload, "no-reload", false, "do not reload nginx after issuing")
	return markMutating(cmd)
}

func (rt *Runtime) newCertRenewCmd() *cobra.Command {
	var (
		simulate bool
		noReload bool
	)
	cmd := &cobra.Command{
		Use:   "renew [domain]",
		Short: "Renew certificates that are due (or one certificate)",
		Long: `Renew certificates with certbot.

--simulate runs certbot's own --dry-run, which exercises the renewal flow
without consuming rate limits. The global --dry-run instead performs no
external action at all.

With a domain argument only that certificate is renewed; without it, certbot
renews every certificate that is due.`,
		Example: `  soit cert renew --simulate
  soit cert renew
  soit cert renew odoo18.example.com`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			manager := a.Certs()
			if err := manager.Renew(cmd.Context(), target, rt.Opts.Force, simulate); err != nil {
				return err
			}
			if rt.Opts.DryRun {
				rt.UI.Info("dry-run complete; certbot and nginx were not touched")
				return nil
			}
			if simulate {
				rt.UI.Success("certbot dry-run succeeded; automatic renewal will work")
				return nil
			}
			if target != "" {
				if cert, err := manager.Load(target); err == nil {
					rt.UI.Success("certificate %s expires %s (%d days)", target, cert.NotAfter.Format("2006-01-02"), cert.DaysLeft)
				}
			}
			if !noReload {
				if err := a.ReloadNginx(cmd.Context()); err != nil {
					return err
				}
				rt.UI.Success("nginx reloaded")
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&simulate, "simulate", false, "run certbot --dry-run without consuming rate limits")
	f.BoolVar(&noReload, "no-reload", false, "do not reload nginx after renewing")
	return markMutating(cmd)
}

func (rt *Runtime) newCertReloadCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:     "reload",
		Short:   "Reload nginx now",
		Long:    `Reload nginx after verifying its configuration. Use this after changing a certificate or vhost manually.`,
		Example: "  soit cert reload",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if err := a.ReloadNginx(cmd.Context()); err != nil {
				return err
			}
			rt.UI.Success("nginx reloaded")
			return nil
		},
	})
}

func (rt *Runtime) newCertReloadIfChangedCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:   "reload-if-changed",
		Short: "Reload nginx only when a certificate file changed (for cron)",
		Long: `Reload nginx only when a certificate file is newer than the last recorded
reload. This is what the cron timer calls, so it is safe to run frequently.`,
		Example: "  soit cert reload-if-changed\n  soit cert reload-if-changed -q",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			statePath := filepath.Join(a.Layout.StateDir, "cert-reload.json")
			changed, err := a.Certs().ReloadIfChanged(cmd.Context(), statePath, func(ctx context.Context) error {
				return a.ReloadNginx(ctx)
			})
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("certificate change detected; nginx reloaded")
			} else {
				rt.UI.Debug("no certificate change")
			}
			return nil
		},
	})
}

func (rt *Runtime) newCertInstallTimerCmd() *cobra.Command {
	var (
		every     int
		printCron bool
	)
	cmd := &cobra.Command{
		Use:   "install-timer",
		Short: "Install the cron entry that reloads nginx after renewals",
		Long: `Install /etc/cron.d/soit-cert-reload.

The certbot container cannot signal nginx (it has no docker socket), so a host
timer calls "soit cert reload-if-changed" instead. Requires root unless
--print-cron or --dry-run is used.`,
		Example: `  sudo soit cert install-timer
  soit cert install-timer --print-cron
  soit cert install-timer --every-minutes 5 --dry-run`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			binary, err := os.Executable()
			if err != nil {
				return err
			}
			logPath := filepath.Join(a.Layout.LogsDir, "cert-reload.log")
			if printCron {
				content, err := templates.Render("cert-reload.cron", templates.CronData{
					Binary:       binary,
					Root:         a.Layout.Root,
					LogPath:      logPath,
					EveryMinutes: every,
				})
				if err != nil {
					return err
				}
				_, err = os.Stdout.Write(content)
				return err
			}
			if os.Geteuid() != 0 && !rt.Opts.DryRun {
				return ui.Exitf(ui.ExitFailure, "installing %s requires root: sudo soit cert install-timer (or use --print-cron)", app.TimerCronPath)
			}
			changed, err := certs.InstallTimer(app.TimerCronPath, binary, a.Layout.Root, logPath, every, rt.Opts.DryRun)
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("installed %s", app.TimerCronPath)
			} else {
				rt.UI.Info("timer already installed and up to date")
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&every, "every-minutes", 15, "how often to check for renewed certificates")
	f.BoolVar(&printCron, "print-cron", false, "print the cron entry instead of writing it")
	return markMutating(cmd)
}

func (rt *Runtime) newCertUninstallTimerCmd() *cobra.Command {
	return markMutating(&cobra.Command{
		Use:     "uninstall-timer",
		Short:   "Remove the certificate reload cron entry",
		Long:    `Remove /etc/cron.d/soit-cert-reload. Requires root unless --dry-run is used.`,
		Example: "  sudo soit cert uninstall-timer",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Geteuid() != 0 && !rt.Opts.DryRun {
				return ui.Exitf(ui.ExitFailure, "removing %s requires root: sudo soit cert uninstall-timer", app.TimerCronPath)
			}
			changed, err := certs.RemoveTimer(app.TimerCronPath, rt.Opts.DryRun)
			if err != nil {
				return err
			}
			if changed {
				rt.UI.Success("removed %s", app.TimerCronPath)
			} else {
				rt.UI.Info("timer is not installed")
			}
			return nil
		},
	})
}
