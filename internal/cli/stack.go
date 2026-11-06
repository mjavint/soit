package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func (rt *Runtime) newStackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "stack",
		Aliases: []string{"stacks"},
		Short:   "Manage the infrastructure and every Odoo stack",
		Long: `Manage docker-compose.infra.yml and stacks/*/docker-compose.yml.

Ordering is deterministic: infra starts first and stops last. Every command is
safe to re-run; docker compose converges to the declared state.`,
	}
	cmd.AddCommand(
		rt.newStackListCmd(),
		rt.newStackUpCmd(),
		rt.newStackDownCmd(),
		rt.newStackStartCmd(),
		rt.newStackStopCmd(),
		rt.newStackRestartCmd(),
		rt.newStackPSCmd(),
		rt.newStackHealthCmd(),
		rt.newStackLogsCmd(),
		rt.newStackPullCmd(),
		rt.newStackUpdateCmd(),
		rt.newStackBuildCmd(),
		rt.newStackExecCmd(),
		rt.newStackComposeCmd(),
	)
	return cmd
}

func (rt *Runtime) selectedStacks(only []string) ([]infra.Stack, error) {
	a, err := rt.app()
	if err != nil {
		return nil, err
	}
	if len(only) == 0 {
		return a.Layout.Stacks()
	}
	seen := map[string]bool{}
	var out []infra.Stack
	for _, name := range only {
		if seen[name] {
			continue
		}
		seen[name] = true
		stack, err := a.Layout.Stack(name)
		if err != nil {
			return nil, err
		}
		out = append(out, stack)
	}
	return out, nil
}

func (rt *Runtime) newStackListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List detected stacks",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := a.Layout.Stacks()
			if err != nil {
				return err
			}
			if rt.json() {
				type row struct {
					Name        string `json:"name"`
					ComposeFile string `json:"compose_file"`
					Database    string `json:"database,omitempty"`
				}
				rows := make([]row, 0, len(stacks))
				for _, s := range stacks {
					rows = append(rows, row{Name: s.Name, ComposeFile: s.ComposeFile, Database: s.Database()})
				}
				return rt.UI.PrintJSON(map[string]any{
					"root":   a.Layout.Root,
					"infra":  a.Layout.InfraCompose,
					"stacks": rows,
				})
			}
			rt.UI.Info("root:  %s", a.Layout.Root)
			rt.UI.Info("infra: %s", a.Layout.InfraCompose)
			if len(stacks) == 0 {
				rt.UI.Warn("no stacks found in %s", a.Layout.StacksDir)
				return nil
			}
			rows := make([][]string, 0, len(stacks))
			for _, s := range stacks {
				rows = append(rows, []string{s.Name, s.Database(), s.ComposeFile})
			}
			rt.UI.Table([]string{"stack", "database", "compose file"}, rows)
			return nil
		},
	}
}

func (rt *Runtime) newStackUpCmd() *cobra.Command {
	var (
		only            []string
		wait            bool
		waitTimeout     time.Duration
		continueOnError bool
	)
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start infra and every stack (infra first)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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
				_ = rt.printStatus(ctx, stacks)
			}
			return errors.Join(errs...)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&wait, "wait", true, "wait until services are healthy")
	f.DurationVar(&waitTimeout, "wait-timeout", 180*time.Second, "health wait timeout")
	f.BoolVar(&continueOnError, "continue-on-error", false, "keep going when a stack fails")
	return markMutating(cmd)
}

func (rt *Runtime) newStackDownCmd() *cobra.Command {
	var (
		only            []string
		volumes         bool
		continueOnError bool
	)
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop and remove stacks (reverse order), then infra",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if volumes && !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.Exitf(ui.ExitUsage, "--volumes removes named volumes; re-run with --yes to confirm")
			}
			stacks, err := rt.selectedStacks(only)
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
	f.BoolVar(&continueOnError, "continue-on-error", false, "keep going when a stack fails")
	return markMutating(cmd)
}

func (rt *Runtime) newStackStopCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop stacks (reverse order), then infra, without removing containers",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

func (rt *Runtime) newStackStartCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start infra, then every stopped stack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

func (rt *Runtime) newStackRestartCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart infra and every stack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

type projectStatus struct {
	Project  string            `json:"project"`
	Services []compose.Service `json:"services"`
	Error    string            `json:"error,omitempty"`
}

func (rt *Runtime) collectStatus(ctx context.Context, stacks []infra.Stack) ([]projectStatus, error) {
	a, err := rt.app()
	if err != nil {
		return nil, err
	}
	projects := []projectStatus{{Project: "infra"}}
	if services, err := a.InfraCompose().PS(ctx); err != nil {
		projects[0].Error = err.Error()
	} else {
		projects[0].Services = services
	}
	for _, s := range stacks {
		project := projectStatus{Project: s.Name}
		if services, err := a.StackCompose(s).PS(ctx); err != nil {
			project.Error = err.Error()
		} else {
			project.Services = services
		}
		projects = append(projects, project)
	}
	return projects, nil
}

func (rt *Runtime) printStatus(ctx context.Context, stacks []infra.Stack) error {
	projects, err := rt.collectStatus(ctx, stacks)
	if err != nil {
		return err
	}
	if rt.json() {
		return rt.UI.PrintJSON(projects)
	}
	var rows [][]string
	for _, p := range projects {
		if p.Error != "" {
			rows = append(rows, []string{p.Project, "-", "error", p.Error, ""})
			continue
		}
		if len(p.Services) == 0 {
			rows = append(rows, []string{p.Project, "-", "not created", "", ""})
			continue
		}
		for _, s := range p.Services {
			rows = append(rows, []string{p.Project, s.Service, s.State, s.HealthStatus(), s.Image})
		}
	}
	rt.UI.Table([]string{"project", "service", "state", "health", "image"}, rows)
	return nil
}

func (rt *Runtime) newStackPSCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ps",
		Aliases: []string{"status"},
		Short:   "Show the state of every service",
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			return rt.printStatus(cmd.Context(), stacks)
		},
	}
}

func (rt *Runtime) newStackHealthCmd() *cobra.Command {
	var (
		wait        bool
		waitTimeout time.Duration
		check       bool
	)
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Consolidated health report (exit 3 with --check when unhealthy)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			deadline := time.Now().Add(waitTimeout)
			for {
				projects, err := rt.collectStatus(ctx, stacks)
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
						_ = rt.printStatus(ctx, stacks)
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

func (rt *Runtime) newStackLogsCmd() *cobra.Command {
	var (
		follow bool
		tail   int
		since  string
	)
	cmd := &cobra.Command{
		Use:   "logs [stack|infra]",
		Short: "Follow logs for all projects or one of them",
		Args:  cobra.MaximumNArgs(1),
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

func (rt *Runtime) newStackPullCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Pull the latest images for infra and every stack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

func (rt *Runtime) newStackUpdateCmd() *cobra.Command {
	var (
		only  []string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Pull images and recreate only the projects whose images changed",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

func updateProject(ctx context.Context, rt *Runtime, name string, client *compose.Client, force bool) error {
	before, beforeErr := client.ImageFingerprint(ctx)
	rt.UI.Step("%s", name)
	rt.UI.Info("pulling images")
	if err := client.Pull(ctx); err != nil {
		return fmt.Errorf("%s: pull: %w", name, err)
	}
	after, afterErr := client.ImageFingerprint(ctx)
	if beforeErr != nil || afterErr != nil {
		rt.UI.Debug("%s: image fingerprint unavailable (%v / %v); recreating", name, beforeErr, afterErr)
	} else if !force && maps.Equal(before, after) {
		rt.UI.Plan("=", "%s: images unchanged", name)
		return nil
	}
	rt.UI.Plan("~", "%s: images changed, recreating services", name)
	if err := client.Up(ctx, compose.UpOptions{Wait: true, WaitTimeout: 180 * time.Second}); err != nil {
		return fmt.Errorf("%s: up: %w", name, err)
	}
	return nil
}

func (rt *Runtime) newStackBuildCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build images for infra and stacks",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stacks, err := rt.selectedStacks(only)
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

func (rt *Runtime) newStackExecCmd() *cobra.Command {
	var (
		noTTY   bool
		user    string
		workdir string
		envs    []string
	)
	cmd := &cobra.Command{
		Use:   "exec <stack> <service> -- <command...>",
		Short: "Run a command inside a stack service",
		Example: `  soit stack exec ydrsoluciones odoo -- odoo shell -d ydr_prod
  soit stack exec ydrsoluciones odoo -- bash`,
		Args: cobra.MinimumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			stack, err := a.Layout.Stack(args[0])
			if err != nil {
				return err
			}
			return a.StackCompose(stack).Exec(cmd.Context(), compose.ExecOptions{
				Service: args[1],
				TTY:     !noTTY,
				User:    user,
				Workdir: workdir,
				Env:     envs,
			}, args[2:])
		},
	}
	f := cmd.Flags()
	f.BoolVar(&noTTY, "no-tty", false, "disable pseudo-TTY allocation")
	f.StringVarP(&user, "user", "u", "", "run as this user")
	f.StringVarP(&workdir, "workdir", "w", "", "working directory inside the container")
	f.StringArrayVarP(&envs, "env", "e", nil, "set environment variables (KEY=VALUE)")
	return cmd
}

func (rt *Runtime) newStackComposeCmd() *cobra.Command {
	return &cobra.Command{
		Use:                "compose <infra|stack> <docker compose args...>",
		Short:              "Pass arguments straight to docker compose for one project",
		Example:            `  soit stack compose infra ps\n  soit stack compose odoo17c restart odoo`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if len(args) < 2 {
				return ui.Exitf(ui.ExitUsage, "usage: soit stack compose <infra|stack> <docker compose args...>")
			}
			target := args[0]
			rest := args[1:]
			if target == "--help" || target == "-h" {
				fmt.Println("usage: soit stack compose <infra|stack> <docker compose args...>")
				return nil
			}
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
			return client.Compose(cmd.Context(), rest)
		},
	}
}
