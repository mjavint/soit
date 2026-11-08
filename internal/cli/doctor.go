package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/app"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type diagnostic struct {
	Check  string `json:"check"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

const (
	statusOK    = "ok"
	statusWarn  = "warn"
	statusError = "error"
)

func (rt *Runtime) newDoctorCmd() *cobra.Command {
	var strict bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check prerequisites, security posture and infrastructure state",
		Long: `Run read-only diagnostics.

Warnings are advisory; with --strict they make the command exit 3. Hard errors
exit 1. Nothing is modified.

Checks include Docker/Compose, the root and .env permissions, the shared
network, running infra services, certificates, the renewal timer, unpinned
:latest images and secrets stored in clear text.`,
		Example: `  soit doctor
  soit doctor --strict
  soit doctor -o json`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			rows := runDiagnostics(cmd.Context(), a, rt.UI)
			if rt.json() {
				if err := rt.UI.PrintJSON(rows); err != nil {
					return err
				}
			} else {
				table := make([][]string, 0, len(rows))
				errors, warnings := 0, 0
				for _, r := range rows {
					table = append(table, []string{r.Check, r.Status, r.Detail})
					switch r.Status {
					case statusError:
						errors++
					case statusWarn:
						warnings++
					}
				}
				rt.UI.Table([]string{"check", "status", "detail"}, table)
				rt.UI.Printf("\n%d error(s), %d warning(s)\n", errors, warnings)
			}
			var failures, warnings int
			for _, r := range rows {
				switch r.Status {
				case statusError:
					failures++
				case statusWarn:
					warnings++
				}
			}
			if failures > 0 {
				return ui.Exitf(ui.ExitFailure, "%d check(s) failed", failures)
			}
			if strict && warnings > 0 {
				return ui.Exitf(ui.ExitDrift, "%d warning(s) with --strict", warnings)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "treat warnings as failures (exit 3)")
	return cmd
}

func runDiagnostics(ctx context.Context, a *app.App, u *ui.UI) []diagnostic {
	var rows []diagnostic
	add := func(check, status, detail string) {
		rows = append(rows, diagnostic{Check: check, Status: status, Detail: detail})
	}
	// Doctor must observe reality, even when the global --dry-run is set.
	local := &runner.Local{UI: u}

	if res, err := local.Run(ctx, runner.Command{Name: "docker", Args: []string{"version", "--format", "{{.Server.Version}}"}}); err != nil {
		add("docker", statusError, "docker daemon is not reachable: "+err.Error())
	} else {
		add("docker", statusOK, "server "+strings.TrimSpace(res.Stdout))
	}
	if res, err := local.Run(ctx, runner.Command{Name: "docker", Args: []string{"compose", "version", "--short"}}); err != nil {
		add("compose", statusError, "docker compose plugin not available")
	} else {
		add("compose", statusOK, strings.TrimSpace(res.Stdout))
	}

	add("root", statusOK, a.Layout.Root)
	if _, err := os.Stat(a.Layout.StacksDir); err != nil {
		add("stacks", statusWarn, "no stacks directory; run 'soit instance create <domain>'")
	} else {
		names, _ := a.Layout.StackNames()
		add("stacks", statusOK, fmt.Sprintf("%d stack(s)", len(names)))
	}

	if a.Cfg.MissingEnv {
		add("env", statusError, a.Cfg.EnvFile+" is missing")
	} else {
		mode, err := a.Cfg.EnvFileMode()
		if err == nil && mode&0o077 != 0 {
			add("env-permissions", statusWarn, fmt.Sprintf("%s is %04o; run: chmod 600 %s", a.Cfg.EnvFile, mode, a.Cfg.EnvFile))
		} else {
			add("env-permissions", statusOK, "restricted")
		}
		if err := a.Cfg.Require(); err != nil {
			add("env", statusError, err.Error())
		} else {
			add("env", statusOK, "required variables present")
		}
	}

	if res, err := local.Run(ctx, runner.Command{Name: "docker", Args: []string{"network", "inspect", a.Cfg.SharedNetwork()}}); err != nil || strings.TrimSpace(res.Stdout) == "" {
		add("network", statusWarn, fmt.Sprintf("%s does not exist yet (run 'soit infra up')", a.Cfg.SharedNetwork()))
	} else {
		add("network", statusOK, a.Cfg.SharedNetwork())
	}

	if services, err := a.InfraCompose().RunningServices(ctx); err != nil {
		add("infra", statusError, "cannot query infra: "+err.Error())
	} else {
		have := map[string]bool{}
		for _, s := range services {
			have[s] = true
		}
		var missing []string
		for _, required := range []string{"db", "nginx", "certbot"} {
			if !have[required] {
				missing = append(missing, required)
			}
		}
		if len(missing) > 0 {
			add("infra", statusWarn, "not running: "+strings.Join(missing, ", "))
		} else {
			add("infra", statusOK, "db, nginx and certbot running")
		}
	}

	if list, err := a.Certs().List(); err != nil {
		add("certificates", statusWarn, "cannot read certificates: "+err.Error())
	} else if len(list) == 0 {
		add("certificates", statusWarn, "no certificates found")
	} else {
		now := time.Now()
		var expired, soon []string
		for _, c := range list {
			if c.NotAfter.Before(now) {
				expired = append(expired, c.Name)
			} else if c.ExpiresWithin(30*24*time.Hour, now) {
				soon = append(soon, fmt.Sprintf("%s (%d days)", c.Name, c.DaysLeft))
			}
		}
		switch {
		case len(expired) > 0:
			add("certificates", statusError, "expired: "+strings.Join(expired, ", "))
		case len(soon) > 0:
			add("certificates", statusWarn, "expiring soon: "+strings.Join(soon, ", "))
		default:
			add("certificates", statusOK, fmt.Sprintf("%d valid", len(list)))
		}
	}

	if _, err := os.Stat(app.LegacyCronPath); err == nil {
		add("legacy-cron", statusWarn, app.LegacyCronPath+" exists; replace it with 'soit cert install-timer'")
	}
	if _, err := os.Stat(app.TimerCronPath); err == nil {
		add("renewal-timer", statusOK, app.TimerCronPath)
	} else {
		add("renewal-timer", statusWarn, "not installed; run 'sudo soit cert install-timer'")
	}

	rows = append(rows, checkImages(a)...)
	rows = append(rows, checkSecrets(a)...)

	if _, err := os.Stat(a.Layout.StateDir); err != nil {
		add("state-dir", statusWarn, a.Layout.StateDir+" will be created on the first mutating run")
	} else if tmp, err := os.CreateTemp(a.Layout.StateDir, ".doctor-*"); err != nil {
		add("state-dir", statusError, "cannot write "+a.Layout.StateDir+": "+err.Error())
	} else {
		tmp.Close()
		os.Remove(tmp.Name())
		add("state-dir", statusOK, a.Layout.StateDir)
	}
	return rows
}

var latestImageRe = regexp.MustCompile(`(?m)^\s*image:\s*["']?([^\s"']+:latest)`)

func checkImages(a *app.App) []diagnostic {
	files := []string{a.Layout.InfraCompose}
	if stacks, err := a.Layout.Stacks(); err == nil {
		for _, s := range stacks {
			files = append(files, s.ComposeFile)
		}
	}
	var found []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, m := range latestImageRe.FindAllStringSubmatch(string(raw), -1) {
			found = append(found, fmt.Sprintf("%s (%s)", m[1], filepath.Base(filepath.Dir(file))))
		}
	}
	if len(found) > 0 {
		sort.Strings(found)
		return []diagnostic{{Check: "image-tags", Status: statusWarn, Detail: "unpinned :latest images: " + strings.Join(found, ", ")}}
	}
	return []diagnostic{{Check: "image-tags", Status: statusOK, Detail: "no :latest tags"}}
}

var (
	adminPassRe   = regexp.MustCompile(`(?m)^\s*admin_passwd\s*=\s*(\S+)`)
	literalPassRe = regexp.MustCompile(`PASSWORD:\s*["']?[^$\s][^\s"']*`)
)

func checkSecrets(a *app.App) []diagnostic {
	var rows []diagnostic
	if stacks, err := a.Layout.Stacks(); err == nil {
		var weak []string
		for _, s := range stacks {
			raw, err := os.ReadFile(s.ConfFile)
			if err != nil {
				continue
			}
			if m := adminPassRe.FindStringSubmatch(string(raw)); m != nil {
				weak = append(weak, s.Name)
			}
		}
		if len(weak) > 0 {
			rows = append(rows, diagnostic{Check: "admin-passwd", Status: statusWarn, Detail: "admin_passwd is stored in odoo.conf: " + strings.Join(weak, ", ")})
		} else {
			rows = append(rows, diagnostic{Check: "admin-passwd", Status: statusOK, Detail: "not stored in odoo.conf"})
		}
		var literals []string
		for _, s := range stacks {
			raw, err := os.ReadFile(s.ComposeFile)
			if err != nil {
				continue
			}
			if literalPassRe.Match(raw) {
				literals = append(literals, s.Name)
			}
		}
		if len(literals) > 0 {
			rows = append(rows, diagnostic{Check: "literal-passwords", Status: statusError, Detail: "hardcoded PASSWORD in stack compose files: " + strings.Join(literals, ", ")})
		} else {
			rows = append(rows, diagnostic{Check: "literal-passwords", Status: statusOK, Detail: "no hardcoded passwords"})
		}
	}
	if raw, err := os.ReadFile(a.Layout.InfraCompose); err == nil {
		text := string(raw)
		if strings.Contains(text, "5050:80") && !strings.Contains(text, "127.0.0.1:5050") {
			rows = append(rows, diagnostic{Check: "pgadmin-exposure", Status: statusWarn, Detail: "pgadmin publishes port 5050 on all interfaces; bind it to 127.0.0.1 or put it behind nginx"})
		} else {
			rows = append(rows, diagnostic{Check: "pgadmin-exposure", Status: statusOK, Detail: "port 5050 not publicly bound"})
		}
	} else {
		rows = append(rows, diagnostic{Check: "pgadmin-exposure", Status: statusOK, Detail: "infra compose file not readable"})
	}
	return rows
}
