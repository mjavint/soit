package cli

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/templates"
	"github.com/ydrsoluciones/soit/internal/ui"
)

var pgVersionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func randomSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (rt *Runtime) newInfraInitCmd() *cobra.Command {
	var (
		projectName      string
		postgresUser     string
		postgresPassword string
		pgVersion        string
		acmeEmail        string
		withPgadmin      bool
	)
	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Create a new infrastructure tree",
		Long: `Create the minimal file layout for a new infrastructure.

This command works without Docker and without an existing
docker-compose.infra.yml: it creates the directory layout, the infra compose
file, .env (0600), .env.example, .gitignore, the certbot SSL files and an
empty stacks/.order.

Existing unmanaged files are left untouched unless --force is passed (in
which case they are backed up to .soit/backups/). An existing .env is never
overwritten, so secrets are not rotated by re-running init.

Use --dry-run to print the plan without writing anything.`,
		Example: `  soit infra init
  soit infra init ./odoo-infra
  soit infra init --project-name acme --acme-email ops@example.com --with-pgadmin
  soit --dry-run infra init ./odoo-infra`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			if err := naming.ProjectName(projectName); err != nil {
				return ui.WithHints(err, "example: soit infra init --project-name acme")
			}
			if err := naming.DBName(postgresUser); err != nil {
				return ui.WithHints(err, "example: soit infra init --postgres-user odoo")
			}
			if !pgVersionRe.MatchString(pgVersion) {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "invalid --pg-version %q (expected e.g. 16 or 16.4)", pgVersion),
					"example: soit infra init --pg-version 16",
				)
			}
			if acmeEmail != "" {
				if err := naming.Email(acmeEmail); err != nil {
					return ui.WithHints(err, "example: soit infra init --acme-email ops@example.com")
				}
			}
			dir := "."
			if rt.Opts.Root != "" {
				if len(args) > 0 {
					return ui.WithHints(
						ui.Exitf(ui.ExitUsage, "--root and [dir] cannot be combined"),
						"example: soit infra init ./odoo-infra",
					)
				}
				dir = rt.Opts.Root
			} else if len(args) > 0 {
				dir = args[0]
			}
			layout, err := infra.LayoutFor(dir)
			if err != nil {
				return err
			}
			if !rt.Opts.DryRun {
				if err := layout.EnsureInfraDirs(); err != nil {
					return err
				}
			}
			writer := &fileutil.Writer{BackupDir: layout.BackupDir, DryRun: rt.Opts.DryRun}
			type fileSpec struct {
				path    string
				content []byte
				mode    os.FileMode
			}
			var specs []fileSpec
			add := func(path string, content []byte, mode os.FileMode) {
				specs = append(specs, fileSpec{path: path, content: content, mode: mode})
			}
			composeBytes, err := templates.Render("infra-compose.yml", templates.InfraComposeData{
				ProjectName: projectName,
				PgVersion:   pgVersion,
				WithPgadmin: withPgadmin,
			})
			if err != nil {
				return err
			}
			add(layout.InfraCompose, composeBytes, 0o644)
			envExampleBytes, err := templates.Render("env.example", templates.EnvExampleData{
				ProjectName:  projectName,
				PostgresUser: postgresUser,
				PgVersion:    pgVersion,
				WithPgadmin:  withPgadmin,
			})
			if err != nil {
				return err
			}
			add(layout.Root+"/.env.example", envExampleBytes, 0o644)
			gitignoreBytes, err := templates.Render("gitignore", nil)
			if err != nil {
				return err
			}
			add(layout.Root+"/.gitignore", gitignoreBytes, 0o644)
			sslOptions, err := templates.Render("options-ssl-nginx.conf", nil)
			if err != nil {
				return err
			}
			add(layout.CertbotConfDir+"/options-ssl-nginx.conf", sslOptions, 0o644)
			dhparams, err := templates.Render("ssl-dhparams.pem", nil)
			if err != nil {
				return err
			}
			add(layout.CertbotConfDir+"/ssl-dhparams.pem", dhparams, 0o644)
			orderContent := []byte("# managed-by: soit (stack order)\n")
			add(layout.StackOrderFile(), orderContent, 0o644)
			for _, spec := range specs {
				res, err := writer.Ensure(spec.path, spec.content, fileutil.Options{
					Marker: "# managed-by: soit",
					Force:  rt.Opts.Force,
					Mode:   spec.mode,
				})
				if errors.Is(err, fileutil.ErrUnmanaged) {
					rt.UI.Warn("%s exists and is not managed by soit; left untouched (use --force to overwrite)", spec.path)
					continue
				}
				if err != nil {
					return err
				}
				if res.Created {
					if rt.Opts.DryRun {
						rt.UI.Plan("+", "create %s", spec.path)
					} else {
						rt.UI.Success("%s created", spec.path)
					}
				} else if res.Changed {
					if rt.Opts.DryRun {
						rt.UI.Plan("~", "update %s", spec.path)
					} else {
						rt.UI.Info("%s updated", spec.path)
					}
				}
			}
			// .env is special: never overwrite an existing file.
			if _, err := os.Stat(layout.EnvFile); err == nil {
				rt.UI.Info("%s already exists (kept)", layout.EnvFile)
			} else if errors.Is(err, os.ErrNotExist) {
				if postgresPassword == "" {
					postgresPassword, err = randomSecret()
					if err != nil {
						return err
					}
				}
				pgadminPassword := ""
				if withPgadmin {
					pgadminPassword, err = randomSecret()
					if err != nil {
						return err
					}
				}
				envBytes, err := templates.Render("env", templates.EnvData{
					ProjectName:      projectName,
					PostgresUser:     postgresUser,
					PostgresPassword: postgresPassword,
					PgVersion:        pgVersion,
					ACMEEmail:        acmeEmail,
					WithPgadmin:      withPgadmin,
					PGAdminEmail:     acmeEmail,
					PGAdminPassword:  pgadminPassword,
				})
				if err != nil {
					return err
				}
				res, err := writer.Ensure(layout.EnvFile, envBytes, fileutil.Options{
					Marker: "# managed-by: soit",
					Mode:   0o600,
				})
				if err != nil {
					return err
				}
				if res.Created {
					if rt.Opts.DryRun {
						rt.UI.Plan("+", "create %s (0600)", layout.EnvFile)
					} else {
						rt.UI.Success("%s created (0600)", layout.EnvFile)
					}
				}
			} else {
				return err
			}
			if rt.json() {
				files := make([]string, 0, len(specs)+1)
				for _, spec := range specs {
					files = append(files, spec.path)
				}
				files = append(files, layout.EnvFile)
				return rt.UI.PrintJSON(map[string]any{
					"root":  layout.Root,
					"files": files,
				})
			}
			rt.UI.Info("next:")
			rt.UI.Printf("  edit %s\n", layout.EnvFile)
			rt.UI.Printf("  soit --root %s infra up\n", layout.Root)
			rt.UI.Printf("  soit --root %s instance create odoo18.example.com --odoo-version 18.0\n", layout.Root)
			if rt.Opts.DryRun {
				rt.UI.Info("dry-run complete; no files were written")
			} else {
				rt.UI.Success("infrastructure initialized at %s", layout.Root)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&projectName, "project-name", config.DefaultProjectName, "compose project prefix")
	f.StringVar(&postgresUser, "postgres-user", config.DefaultPostgresUser, "PostgreSQL user")
	f.StringVar(&postgresPassword, "postgres-password", "", "PostgreSQL password (default: generated)")
	f.StringVar(&pgVersion, "pg-version", config.DefaultPgVersion, "PostgreSQL version (e.g. 16)")
	f.StringVar(&acmeEmail, "acme-email", "", "ACME email for certificates")
	f.BoolVar(&withPgadmin, "with-pgadmin", false, "include the pgAdmin service (localhost only)")
	return skipPrepare(cmd)
}
