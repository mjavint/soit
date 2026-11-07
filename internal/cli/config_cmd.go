package cli

import (
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/ui"
)

type configView struct {
	Root             string            `json:"root"`
	EnvFile          string            `json:"env_file"`
	MissingEnv       bool              `json:"missing_env"`
	ProjectName      string            `json:"project_name"`
	PostgresUser     string            `json:"postgres_user"`
	PostgresPassword string            `json:"postgres_password"`
	PgVersion        string            `json:"pg_version"`
	ACMEEmail        string            `json:"acme_email"`
	PublicIP         string            `json:"public_ip,omitempty"`
	SharedNetwork    string            `json:"shared_network"`
	Values           map[string]string `json:"values"`
}

func (rt *Runtime) newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show and validate the effective configuration",
		Long: `Show and validate the effective configuration.

Precedence is flags > environment > .env > defaults. Secrets are always
redacted in the output.`,
		Example: `  soit config show
  soit config show -o json
  soit config validate`,
	}
	cmd.AddCommand(rt.newConfigShowCmd(), rt.newConfigValidateCmd())
	return cmd
}

func (rt *Runtime) newConfigShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show effective configuration with secrets redacted",
		Long: `Show the configuration that commands will actually use, including the
resolved root, env file, project name and shared network. Secrets are shown
as "(set)" or "***redacted***".`,
		Example: "  soit config show\n  soit config show -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			password := "(empty)"
			if a.Cfg.PostgresPassword != "" {
				password = "(set)"
			}
			view := configView{
				Root:             a.Layout.Root,
				EnvFile:          a.Cfg.EnvFile,
				MissingEnv:       a.Cfg.MissingEnv,
				ProjectName:      a.Cfg.ProjectName,
				PostgresUser:     a.Cfg.PostgresUser,
				PostgresPassword: password,
				PgVersion:        a.Cfg.PgVersion,
				ACMEEmail:        a.Cfg.ACMEEmail,
				PublicIP:         a.Cfg.PublicIP,
				SharedNetwork:    a.Cfg.SharedNetwork(),
				Values:           a.Cfg.Redacted(),
			}
			if rt.json() {
				return rt.UI.PrintJSON(view)
			}
			rt.UI.Table([]string{"setting", "value"}, [][]string{
				{"root", view.Root},
				{"env_file", view.EnvFile},
				{"project_name", view.ProjectName},
				{"postgres_user", view.PostgresUser},
				{"postgres_password", view.PostgresPassword},
				{"pg_version", view.PgVersion},
				{"acme_email", view.ACMEEmail},
				{"public_ip", view.PublicIP},
				{"shared_network", view.SharedNetwork},
			})
			if len(view.Values) > 0 {
				keys := make([]string, 0, len(view.Values))
				for k := range view.Values {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				rt.UI.Printf("\n.env values (redacted):\n")
				for _, k := range keys {
					rt.UI.Printf("  %s=%s\n", k, view.Values[k])
				}
			}
			return nil
		},
	}
}

func (rt *Runtime) newConfigValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Validate the configuration and required paths",
		Long: `Validate required settings and paths without touching Docker.

Missing optional paths are reported as warnings (they are created on first
use); missing required settings exit 1.`,
		Example: "  soit config validate\n  soit config validate -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			var failures int
			rows := [][]string{}
			add := func(name, status, detail string) {
				rows = append(rows, []string{name, status, detail})
				if status == statusError {
					failures++
				}
			}
			if err := a.Cfg.Require(); err != nil {
				add("env", statusError, err.Error())
			} else {
				add("env", statusOK, "required variables present")
			}
			for name, path := range map[string]string{
				"infra-compose": a.Layout.InfraCompose,
				"stacks-dir":    a.Layout.StacksDir,
				"nginx-conf.d":  a.Layout.NginxConfDir,
				"certbot-live":  a.Layout.CertbotLiveDir,
			} {
				if _, err := os.Stat(path); err != nil {
					add(name, statusWarn, path+" is missing (created on first use)")
				} else {
					add(name, statusOK, path)
				}
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
			if rt.json() {
				if err := rt.UI.PrintJSON(rows); err != nil {
					return err
				}
			} else {
				rt.UI.Table([]string{"check", "status", "detail"}, rows)
			}
			if failures > 0 {
				return ui.Exitf(ui.ExitFailure, "configuration is invalid")
			}
			rt.UI.Success("configuration is valid")
			return nil
		},
	}
}
