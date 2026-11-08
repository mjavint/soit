package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/ui"
)

// Root aliases are hidden migration aliases. They keep the legacy aggregated
// behavior: infra first on up/start/restart, infra last on down/stop.

func (rt *Runtime) newRootUpCmd() *cobra.Command {
	var (
		only            []string
		wait            bool
		waitTimeout     time.Duration
		continueOnError bool
	)
	cmd := &cobra.Command{
		Use:   "up [stack...]",
		Short: "Start infra and every stack (infra first)",
		Long: `Start docker-compose.infra.yml first, then every stack in startup order
(see 'soit stack order').

By default it waits for health checks (--wait). Pass stack names or use
--only to limit the operation to specific stacks, and --continue-on-error to
keep going when one project fails.`,
		Example: `  soit up
  soit up odoo18c
  soit up --only odoo18c --only odoo17c
  soit up --wait=false
  soit --dry-run up`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			opts := compose.UpOptions{Wait: wait, WaitTimeout: waitTimeout}
			var errs []error
			rt.UI.Step("infra")
			if err := a.InfraCompose().Up(ctx, opts); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
				if !continueOnError {
					return errors.Join(errs...)
				}
			}
			for _, s := range stacks {
				rt.UI.Step("stack %s", s.Name)
				if err := a.StackCompose(s).Up(ctx, opts); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
					if !continueOnError {
						return errors.Join(errs...)
					}
				}
			}
			if rt.Opts.DryRun {
				if rt.json() {
					names := make([]string, 0, len(stacks))
					for _, s := range stacks {
						names = append(names, s.Name)
					}
					_ = rt.UI.PrintJSON(map[string]any{
						"dry_run": true,
						"infra":   true,
						"stacks":  names,
					})
				}
				return errors.Join(errs...)
			}
			if !rt.Opts.Quiet {
				_ = rt.printStatus(ctx, stacks, true)
			}
			return errors.Join(errs...)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&wait, "wait", true, "wait until services are healthy")
	f.DurationVar(&waitTimeout, "wait-timeout", 180*time.Second, "health wait timeout")
	f.BoolVar(&continueOnError, "continue-on-error", false, "keep going when a project fails")
	return markMutating(cmd)
}

func (rt *Runtime) newRootDownCmd() *cobra.Command {
	var (
		only            []string
		volumes         bool
		continueOnError bool
	)
	cmd := &cobra.Command{
		Use:   "down [stack...]",
		Short: "Stop and remove stacks (reverse order), then infra",
		Long: `Stop and remove every stack in reverse startup order (see
'soit stack order'), then the infrastructure.

Pass stack names or use --only to limit the operation. Containers and
networks are removed; named volumes are preserved unless --volumes is given.
Because --volumes deletes PostgreSQL data and filestores, it also requires
--yes.`,
		Example: `  soit down
  soit down odoo18c
  soit down --only odoo18c
  soit down --volumes --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if volumes && !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--volumes removes named volumes; re-run with --yes to confirm"),
					"this deletes PostgreSQL data and filestores",
					"if you are sure: soit down --volumes --yes",
				)
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			for i := len(stacks) - 1; i >= 0; i-- {
				s := stacks[i]
				rt.UI.Step("stack %s", s.Name)
				if err := a.StackCompose(s).Down(ctx, volumes); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
					if !continueOnError {
						return errors.Join(errs...)
					}
				}
			}
			rt.UI.Step("infra")
			if err := a.InfraCompose().Down(ctx, volumes); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
			}
			return errors.Join(errs...)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVarP(&volumes, "volumes", "V", false, "also remove named volumes (requires --yes)")
	f.BoolVar(&continueOnError, "continue-on-error", false, "keep going when a project fails")
	return markMutating(cmd)
}

func (rt *Runtime) newRootStartCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "start [stack...]",
		Short: "Start infra, then every stopped stack",
		Long: `Start the infrastructure first, then every stopped stack in startup order
(see 'soit stack order').

This uses the existing containers; it does not recreate them. Use
'soit up' to create missing containers or apply compose changes.`,
		Example: "  soit start\n  soit start odoo18c\n  soit start --only odoo18c",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			rt.UI.Step("infra")
			if err := a.InfraCompose().Start(ctx); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
			}
			for _, s := range stacks {
				rt.UI.Step("stack %s", s.Name)
				if err := a.StackCompose(s).Start(ctx); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
				}
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}

func (rt *Runtime) newRootStopCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "stop [stack...]",
		Short: "Stop stacks (reverse order), then infra, without removing containers",
		Long: `Stop every stack in reverse startup order (see 'soit stack order'), then
the infrastructure.

Containers are kept, so 'soit start' brings them back without recreating
anything. Use 'soit down' to remove them.`,
		Example: "  soit stop\n  soit stop odoo18c\n  soit stop --only odoo18c",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			for i := len(stacks) - 1; i >= 0; i-- {
				rt.UI.Step("stack %s", stacks[i].Name)
				if err := a.StackCompose(stacks[i]).Stop(ctx); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", stacks[i].Name, err))
				}
			}
			rt.UI.Step("infra")
			if err := a.InfraCompose().Stop(ctx); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}

func (rt *Runtime) newRootRestartCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "restart [stack...]",
		Short: "Restart infra and every stack",
		Long: `Restart the infrastructure, then every stack in startup order (see
'soit stack order').

The compose files are not re-read for new containers; use 'soit up' when
you changed a compose file or an image.`,
		Example: "  soit restart\n  soit restart odoo18c\n  soit restart --only odoo18c",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			rt.UI.Step("infra")
			if err := a.InfraCompose().Restart(ctx); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
			}
			for _, s := range stacks {
				rt.UI.Step("stack %s", s.Name)
				if err := a.StackCompose(s).Restart(ctx); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
				}
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}

func (rt *Runtime) newRootPSCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ps",
		Short: "Show the state of every service",
		Long: `Show the state and health of every service in the infrastructure and in each
stack. A project with no containers is reported as "not created".`,
		Example: "  soit ps\n  soit ps -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			return rt.printStatus(cmd.Context(), stacks, true)
		},
	}
}

func (rt *Runtime) newRootHealthCmd() *cobra.Command {
	var (
		wait        bool
		waitTimeout time.Duration
		check       bool
	)
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Consolidated health report (exit 3 with --check when unhealthy)",
		Long: `Report the health of the infrastructure and every stack.

With --check the command exits 3 when any service is unhealthy, which makes
it suitable for CI and monitoring. With --wait it polls until everything is
healthy or --wait-timeout expires.`,
		Example: `  soit health
  soit health --wait --wait-timeout 2m
  soit health --check -q`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			deadline := time.Now().Add(waitTimeout)
			for {
				projects, err := rt.collectStatus(ctx, stacks, true)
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
						_ = rt.printStatus(ctx, stacks, true)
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

func (rt *Runtime) newRootLogsCmd() *cobra.Command {
	var (
		follow bool
		tail   int
		since  string
	)
	cmd := &cobra.Command{
		Use:   "logs [stack|infra]",
		Short: "Follow logs for all projects or one of them",
		Long: `Show logs from the infrastructure or from one stack.

Without a target, logs from every project are merged (and followed in
parallel by default). Use --follow=false for a snapshot, which is the best
first step when diagnosing a failed command.`,
		Example: `  soit logs
  soit logs odoo18c --follow=false --tail 200
  soit logs infra --since 1h`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			if target != "" {
				var client *compose.Client
				if target == "infra" {
					client = a.InfraCompose()
				} else {
					stack, err := a.Layout.Stack(target)
					if err != nil {
						return err
					}
					client = a.StackCompose(stack)
				}
				return client.Logs(ctx, tail, follow, since, nil)
			}
			stacks, err := a.Layout.Stacks()
			if err != nil {
				return err
			}
			clients := []*compose.Client{a.InfraCompose()}
			for _, s := range stacks {
				clients = append(clients, a.StackCompose(s))
			}
			if !follow {
				for _, c := range clients {
					if err := c.Logs(ctx, tail, false, since, nil); err != nil {
						return err
					}
				}
				return nil
			}
			g, gctx := errgroup.WithContext(ctx)
			for _, c := range clients {
				client := c
				g.Go(func() error {
					return client.Logs(gctx, tail, true, since, nil)
				})
			}
			return g.Wait()
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&follow, "follow", "f", true, "follow log output")
	f.IntVar(&tail, "tail", 100, "number of lines to show")
	f.StringVar(&since, "since", "", "show logs since a timestamp or duration")
	return cmd
}

func (rt *Runtime) newRootPullCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "pull [stack...]",
		Short: "Pull the latest images for infra and every stack",
		Long: `Pull the images declared by the infrastructure and every stack.

Pulling does not recreate containers; use 'soit update' to pull and recreate
only the projects whose image IDs changed.`,
		Example: "  soit pull\n  soit pull odoo18c\n  soit pull --only odoo18c",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			rt.UI.Step("infra")
			if err := a.InfraCompose().Pull(ctx); err != nil {
				errs = append(errs, fmt.Errorf("infra: %w", err))
			}
			for _, s := range stacks {
				rt.UI.Step("stack %s", s.Name)
				if err := a.StackCompose(s).Pull(ctx); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
				}
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}

func (rt *Runtime) newRootUpdateCmd() *cobra.Command {
	var (
		only  []string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "update [stack...]",
		Short: "Pull images and recreate only the projects whose images changed",
		Long: `Pull images and recreate only the projects whose image IDs changed.

The command compares the image fingerprint before and after pulling, so
projects with unchanged images are left running. Use --force to recreate
anyway (for example after changing environment variables).`,
		Example: `  soit update
  soit update odoo18c
  soit update --only odoo18c
  soit update --force`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			recreate := force || rt.Opts.Force
			if err := updateProject(ctx, rt, "infra", a.InfraCompose(), recreate); err != nil {
				return err
			}
			for _, s := range stacks {
				if err := updateProject(ctx, rt, s.Name, a.StackCompose(s), recreate); err != nil {
					return err
				}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&force, "force", false, "recreate even when image IDs did not change")
	return markMutating(cmd)
}

func (rt *Runtime) newRootBuildCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "build [stack...]",
		Short: "Build images for infra and stacks",
		Long: `Build the images declared by the infrastructure and every stack.

Use --only to limit the build to specific stacks. This does not start or
recreate containers; pair it with 'soit up'.`,
		Example: "  soit build\n  soit build odoo18c\n  soit build --only odoo18c",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(mergeStackArgs(args, only))
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if err := a.InfraCompose().Build(ctx); err != nil {
				return fmt.Errorf("infra: %w", err)
			}
			for _, s := range stacks {
				if err := a.StackCompose(s).Build(ctx); err != nil {
					return fmt.Errorf("%s: %w", s.Name, err)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}
