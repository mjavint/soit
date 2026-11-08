package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) newInfraCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "infra",
		Aliases: []string{"infrastructure"},
		Short:   "Manage the infrastructure (db, nginx, certbot)",
		Long: `Manage only docker-compose.infra.yml and the shared infrastructure:
PostgreSQL, nginx and certbot.

Stacks are managed with 'soit stack'; complete Odoo instances are managed
with 'soit instance'. Use 'soit infra down' or 'soit infra stop' to tear
down the infrastructure; by default they refuse while stacks are running
unless --force is passed.`,
		Example: `  soit infra init ./odoo-infra
  soit infra up
  soit infra ps
  soit infra logs --follow=false --tail 200
  soit infra validate
  soit infra compose ps`,
	}
	cmd.AddCommand(
		rt.newInfraInitCmd(),
		rt.newInfraUpCmd(),
		rt.newInfraDownCmd(),
		rt.newInfraStartCmd(),
		rt.newInfraStopCmd(),
		rt.newInfraRestartCmd(),
		rt.newInfraPSCmd(),
		rt.newInfraHealthCmd(),
		rt.newInfraLogsCmd(),
		rt.newInfraPullCmd(),
		rt.newInfraUpdateCmd(),
		rt.newInfraBuildCmd(),
		rt.newInfraValidateCmd(),
		rt.newInfraBackupCmd(),
		rt.newInfraComposeCmd(),
	)
	return cmd
}

func (rt *Runtime) newInfraUpCmd() *cobra.Command {
	var (
		wait        bool
		waitTimeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start the infrastructure",
		Long: `Start docker-compose.infra.yml (db, nginx and certbot).

By default it waits for health checks (--wait). This does not start or
create any stack; use 'soit stack up' for that.`,
		Example: `  soit infra up
  soit infra up --wait=false
  soit infra up --wait-timeout 5m
  soit --dry-run infra up`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			opts := compose.UpOptions{Wait: wait, WaitTimeout: waitTimeout}
			rt.UI.Step("infra")
			if err := a.InfraCompose().Up(ctx, opts); err != nil {
				return fmt.Errorf("infra: %w", err)
			}
			if !rt.Opts.Quiet {
				_ = rt.printStatus(ctx, nil, true)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&wait, "wait", true, "wait until services are healthy")
	f.DurationVar(&waitTimeout, "wait-timeout", 180*time.Second, "health wait timeout")
	return markMutating(cmd)
}

func (rt *Runtime) runningStackNames(ctx context.Context) ([]string, error) {
	a, err := rt.app()
	if err != nil {
		return nil, err
	}
	stacks, err := a.Layout.Stacks()
	if err != nil {
		return nil, err
	}
	var running []string
	for _, s := range stacks {
		services, err := a.StackCompose(s).RunningServices(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		if len(services) > 0 {
			running = append(running, s.Name)
		}
	}
	return running, nil
}

func (rt *Runtime) ensureNoRunningStacks(ctx context.Context, action string) error {
	if rt.Opts.DryRun || rt.Opts.Force {
		return nil
	}
	running, err := rt.runningStackNames(ctx)
	if err != nil {
		return err
	}
	if len(running) == 0 {
		return nil
	}
	return ui.WithHints(
		fmt.Errorf("stacks are still running: %s", strings.Join(running, ", ")),
		"stop them first: soit stack down",
		fmt.Sprintf("or force the infrastructure %s: soit infra %s --force", action, action),
	)
}

func (rt *Runtime) newInfraDownCmd() *cobra.Command {
	var volumes bool
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop and remove the infrastructure",
		Long: `Stop and remove docker-compose.infra.yml (db, nginx and certbot).

By default it refuses while stacks are running because the shared network
and database would disappear underneath them. Stop the stacks first
('soit stack down') or pass --force. --volumes also removes named volumes
and requires --yes.`,
		Example: `  soit infra down
  soit infra down --force
  soit infra down --volumes --yes
  soit --dry-run infra down`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if volumes && !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--volumes removes named volumes; re-run with --yes to confirm"),
					"this deletes PostgreSQL data and filestores",
					"if you are sure: soit infra down --volumes --yes",
				)
			}
			ctx := cmd.Context()
			if err := rt.ensureNoRunningStacks(ctx, "down"); err != nil {
				return err
			}
			rt.UI.Step("infra")
			return a.InfraCompose().Down(ctx, volumes)
		},
	}
	cmd.Flags().BoolVarP(&volumes, "volumes", "V", false, "also remove named volumes (requires --yes)")
	return markMutating(cmd)
}

func (rt *Runtime) newInfraStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the infrastructure without removing containers",
		Long: `Stop docker-compose.infra.yml without removing containers.

By default it refuses while stacks are running because db and nginx would
disappear underneath them. Stop the stacks first ('soit stack stop') or
pass --force. Use 'soit infra start' to bring the infrastructure back
without recreating containers.`,
		Example: `  soit infra stop
  soit infra stop --force
  soit --dry-run infra stop`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if err := rt.ensureNoRunningStacks(ctx, "stop"); err != nil {
				return err
			}
			rt.UI.Step("infra")
			return a.InfraCompose().Stop(ctx)
		},
	}
	return markMutating(cmd)
}

func (rt *Runtime) newInfraStartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start stopped infrastructure services",
		Long: `Start the stopped infrastructure services (db, nginx and certbot).

This uses the existing containers; it does not recreate them. Use
'soit infra up' to create missing containers or apply compose changes.`,
		Example: `  soit infra start
  soit --dry-run infra start`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			rt.UI.Step("infra")
			return a.InfraCompose().Start(cmd.Context())
		},
	}
	return markMutating(cmd)
}

func (rt *Runtime) newInfraRestartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart the infrastructure",
		Long: `Restart docker-compose.infra.yml (db, nginx and certbot).

The compose file is not re-read for new containers; use 'soit infra up'
when you changed a compose file or an image.`,
		Example: `  soit infra restart
  soit --dry-run infra restart`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			rt.UI.Step("infra")
			return a.InfraCompose().Restart(cmd.Context())
		},
	}
	return markMutating(cmd)
}

func (rt *Runtime) newInfraPSCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ps",
		Aliases: []string{"status"},
		Short:   "Show the state of every infra service",
		Long: `Show the state and health of every service in docker-compose.infra.yml
(db, nginx and certbot).

Use 'soit stack ps' for the Odoo stacks.`,
		Example: "  soit infra ps\n  soit infra ps -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return rt.printStatus(cmd.Context(), nil, true)
		},
	}
}

func (rt *Runtime) newInfraHealthCmd() *cobra.Command {
	var (
		wait        bool
		waitTimeout time.Duration
		check       bool
	)
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Consolidated health report for infra (exit 3 with --check when unhealthy)",
		Long: `Report the health of docker-compose.infra.yml (db, nginx and certbot).

With --check the command exits 3 when any service is unhealthy, which makes
it suitable for CI and monitoring. With --wait it polls until everything is
healthy or --wait-timeout expires.

Use 'soit stack health' for the Odoo stacks.`,
		Example: `  soit infra health
  soit infra health --wait --wait-timeout 2m
  soit infra health --check -q`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			deadline := time.Now().Add(waitTimeout)
			for {
				projects, err := rt.collectStatus(ctx, nil, true)
				if err != nil {
					return err
				}
				unhealthy := 0
				for _, p := range projects {
					if p.Error != "" || len(p.Services) == 0 {
						unhealthy++
						continue
					}
					for _, s := range p.Services {
						if !s.Healthy() && s.HealthStatus() != "starting" {
							unhealthy++
						}
					}
				}
				if !wait || unhealthy == 0 || time.Now().After(deadline) {
					if rt.json() {
						if err := rt.UI.PrintJSON(projects); err != nil {
							return err
						}
					} else {
						_ = rt.printStatus(ctx, nil, true)
					}
					if check && unhealthy > 0 {
						return ui.Exitf(ui.ExitDrift, "%d service(s) are not healthy", unhealthy)
					}
					return nil
				}
				time.Sleep(5 * time.Second)
			}
		},
	}
	f := cmd.Flags()
	f.BoolVar(&wait, "wait", false, "wait until every service is healthy")
	f.DurationVar(&waitTimeout, "wait-timeout", 120*time.Second, "health wait timeout")
	f.BoolVar(&check, "check", false, "exit 3 when something is unhealthy")
	return cmd
}

func (rt *Runtime) newInfraLogsCmd() *cobra.Command {
	var (
		follow bool
		tail   int
		since  string
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Follow logs for the infrastructure",
		Long: `Show logs from docker-compose.infra.yml (db, nginx and certbot).

Use --follow=false for a snapshot, which is the best first step when
diagnosing a failed command. Use 'soit stack logs' for the Odoo stacks.`,
		Example: `  soit infra logs
  soit infra logs --follow=false --tail 200
  soit infra logs --since 1h`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			return a.InfraCompose().Logs(cmd.Context(), tail, follow, since, nil)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&follow, "follow", "f", true, "follow log output")
	f.IntVar(&tail, "tail", 100, "number of lines to show")
	f.StringVar(&since, "since", "", "show logs since a timestamp or duration")
	return cmd
}

func (rt *Runtime) newInfraPullCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Pull the latest images for the infrastructure",
		Long: `Pull the images declared by docker-compose.infra.yml.

Pulling does not recreate containers; use 'soit infra update' to pull and
recreate only when the image IDs changed.`,
		Example: "  soit infra pull",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			rt.UI.Step("infra")
			return a.InfraCompose().Pull(cmd.Context())
		},
	}
	return markMutating(cmd)
}

func (rt *Runtime) newInfraUpdateCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Pull images and recreate infra only when images changed",
		Long: `Pull images and recreate docker-compose.infra.yml only when the image
IDs changed.

The command compares the image fingerprint before and after pulling, so the
infrastructure is left running when nothing changed. Use --force to recreate
anyway (for example after changing environment variables).`,
		Example: "  soit infra update\n  soit infra update --force",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			return updateProject(cmd.Context(), rt, "infra", a.InfraCompose(), force || rt.Opts.Force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "recreate even when image IDs did not change")
	return markMutating(cmd)
}

func (rt *Runtime) newInfraBuildCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build images for the infrastructure",
		Long: `Build the images declared by docker-compose.infra.yml.

This does not start or recreate containers; pair it with 'soit infra up'.`,
		Example: "  soit infra build",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			return a.InfraCompose().Build(cmd.Context())
		},
	}
	return markMutating(cmd)
}

func (rt *Runtime) newInfraValidateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate the infra compose file without starting anything",
		Long: `Validate docker-compose.infra.yml.

This runs 'docker compose config --quiet' for the infrastructure. It is a
read-only check: it does not create or start containers. Use it after editing
the compose file or before 'soit infra up'.

Use 'soit stack validate' for the stack compose files.`,
		Example: "  soit infra validate\n  soit infra validate -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			type row struct {
				Project     string   `json:"project"`
				ComposeFile string   `json:"compose_file"`
				OK          bool     `json:"ok"`
				Services    []string `json:"services,omitempty"`
				Error       string   `json:"error,omitempty"`
			}
			r := row{Project: "infra", ComposeFile: a.Layout.InfraCompose, OK: true}
			if _, err := a.InfraCompose().Config(ctx); err != nil {
				r.OK = false
				r.Error = err.Error()
			} else if services, err := a.InfraCompose().Services(ctx); err == nil {
				r.Services = services
			}
			rows := []row{r}
			if rt.json() {
				return rt.UI.PrintJSON(rows)
			}
			status := "ok"
			if !r.OK {
				status = "error"
			}
			rt.UI.Table([]string{"project", "compose file", "status", "services", "error"}, [][]string{
				{r.Project, r.ComposeFile, status, strings.Join(r.Services, ", "), r.Error},
			})
			if !r.OK {
				return ui.WithHints(
					fmt.Errorf("validate infra: %s", r.Error),
					"inspect the full compose error: soit infra compose config",
					fmt.Sprintf("edit %s and re-run: soit infra validate", r.ComposeFile),
				)
			}
			rt.UI.Success("infra is valid")
			return nil
		},
	}
	return cmd
}

func (rt *Runtime) newInfraComposeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "compose <docker compose args...>",
		Short: "Pass arguments straight to docker compose for the infrastructure",
		Long: `Pass arguments straight to docker compose for the infrastructure.

This command disables soit's flag parsing, so use --root/SOIT_ROOT to choose
the infrastructure. Use 'soit stack compose <stack>' for a stack project.`,
		Example: `  soit infra compose ps
  soit infra compose config
  soit infra compose logs --tail 20 nginx`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				return ui.Exitf(ui.ExitUsage, "usage: soit infra compose <docker compose args...>")
			}
			if args[0] == "--help" || args[0] == "-h" {
				fmt.Println("usage: soit infra compose <docker compose args...>")
				return nil
			}
			return a.InfraCompose().Compose(cmd.Context(), args)
		},
	}
}
