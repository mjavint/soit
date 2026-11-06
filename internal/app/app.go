// Package app wires configuration, layout and external clients.
package app

import (
	"context"
	"fmt"
	"os"

	"github.com/ydrsoluciones/soit/internal/certs"
	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/database"
	"github.com/ydrsoluciones/soit/internal/dns"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/nginx"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

const (
	LegacyCronPath = "/etc/cron.d/odoo-nginx-reload"
	TimerCronPath  = "/etc/cron.d/soit-cert-reload"
)

type Options struct {
	DryRun bool
	Yes    bool
	Force  bool
}

type App struct {
	Cfg    *config.Config
	Layout infra.Layout
	UI     *ui.UI
	Runner *runner.Local
	Writer *fileutil.Writer
	Opts   Options
}

func New(cfg *config.Config, layout infra.Layout, u *ui.UI, r *runner.Local, opts Options) *App {
	return &App{
		Cfg:    cfg,
		Layout: layout,
		UI:     u,
		Runner: r,
		Writer: &fileutil.Writer{BackupDir: layout.BackupDir, DryRun: opts.DryRun},
		Opts:   opts,
	}
}

func (a *App) InfraCompose() *compose.Client {
	c := compose.New(a.Runner, a.Layout.Root, []string{a.Layout.InfraCompose}, "", a.UI)
	c.EnvFile = existingFile(a.Layout.EnvFile)
	return c
}

func (a *App) StackCompose(s infra.Stack) *compose.Client {
	c := compose.New(a.Runner, a.Layout.Root, []string{s.ComposeFile}, "", a.UI)
	c.EnvFile = existingFile(a.Layout.EnvFile)
	return c
}

// existingFile avoids passing --env-file to compose when .env is absent, so
// read-only commands (ps, down) keep working in a half-configured tree.
func existingFile(path string) string {
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func (a *App) Nginx() *nginx.Manager {
	return &nginx.Manager{
		Compose:     a.InfraCompose(),
		Runner:      a.Runner,
		ConfDir:     a.Layout.NginxConfDir,
		DisabledDir: a.Layout.DisabledDir,
		Writer:      a.Writer,
		UI:          a.UI,
	}
}

func (a *App) Certs() *certs.Manager {
	return &certs.Manager{
		Compose: a.InfraCompose(),
		LiveDir: a.Layout.CertbotLiveDir,
		WWWDir:  a.Layout.CertbotWWWDir,
		UI:      a.UI,
	}
}

func (a *App) DB() *database.Client {
	return &database.Client{Compose: a.InfraCompose(), User: a.Cfg.PostgresUser, UI: a.UI}
}

func (a *App) DNS() *dns.Verifier {
	return dns.New(0)
}

func (a *App) OdooImage() string {
	return "odoo:" + a.Cfg.OdooVersion
}

// ReloadNginx reloads nginx when it is running. Used after cert operations.
func (a *App) ReloadNginx(ctx context.Context) error {
	m := a.Nginx()
	if err := m.EnsureRunning(ctx); err != nil {
		return err
	}
	return m.Reload(ctx)
}

// EnsureInfraRunning verifies db and nginx before multi-step operations.
func (a *App) EnsureInfraRunning(ctx context.Context) error {
	services, err := a.InfraCompose().RunningServices(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, s := range services {
		have[s] = true
	}
	for _, required := range []string{"db", "nginx"} {
		if !have[required] {
			return fmt.Errorf("infra service %q is not running: run 'soit stack up' first", required)
		}
	}
	return nil
}
