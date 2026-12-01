package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/mjavint/soit/internal/app"
	"github.com/mjavint/soit/internal/compose"
	"github.com/mjavint/soit/internal/fileutil"
	"github.com/mjavint/soit/internal/infra"
	"github.com/mjavint/soit/internal/ui"
)

func (rt *Runtime) newStackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "stack",
		Aliases: []string{"stacks"},
		Short:   "Manage Odoo stacks (does not touch infra)",
		Long: `Manage only stacks/*/docker-compose.yml. The infrastructure (db, nginx,
certbot) is managed with 'soit infra'.

Ordering is deterministic: stacks start in the order defined by
'soit stack order' (stacks/.order), or by name when no order file exists.
Every command is safe to re-run; docker compose converges to the declared
state.

'up', 'start' and 'restart' require the infrastructure to be running unless
--with-infra is passed. 'down' and 'stop' never touch the infrastructure.

Use 'soit stack ps' to see what is running, 'soit stack logs' to follow logs,
and 'soit stack exec' to run a command inside a service.`,
		Example: `  soit stack up
  soit stack up odoo18c
  soit stack ps
  soit stack logs odoo18c --follow=false --tail 200
  soit stack exec odoo18c odoo -- odoo shell -d odoo18c`,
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
		rt.newStackValidateCmd(),
		rt.newStackRemoveCmd(),
		rt.newStackOrderCmd(),
		rt.newStackBackupCmd(),
		rt.newStackExecCmd(),
		rt.newStackComposeCmd(),
		rt.newStackPasswdCmd(),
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

// mergeStackArgs accepts either a positional stack name or --only. A
// positional name is validated to be a single stack; --only values are kept
// and deduplicated by selectedStacks.
func mergeStackArgs(args, only []string) []string {
	if len(args) == 0 {
		return only
	}
	out := make([]string, 0, len(args)+len(only))
	out = append(out, args...)
	out = append(out, only...)
	return out
}

func stackArgError(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return ui.WithHints(
			ui.Exitf(ui.ExitUsage, "stack %s accepts at most one stack name", cmd.Name()),
			fmt.Sprintf("example: soit stack %s <stack>", cmd.Name()),
			fmt.Sprintf("use --only to operate on multiple stacks: soit stack %s --only a --only b", cmd.Name()),
		)
	}
	return nil
}

// ensureInfraRunning verifies that db and nginx are up before a stack
// operation that needs the shared infrastructure. In dry-run it is skipped
// so plans can be printed without Docker.
func (rt *Runtime) ensureInfraRunning(ctx context.Context) error {
	if rt.Opts.DryRun {
		return nil
	}
	a, err := rt.app()
	if err != nil {
		return err
	}
	services, err := a.InfraCompose().RunningServices(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, s := range services {
		have[s] = true
	}
	var missing []string
	for _, required := range []string{"db", "nginx"} {
		if !have[required] {
			missing = append(missing, required)
		}
	}
	if len(missing) > 0 {
		return ui.WithHints(
			fmt.Errorf("infra is not running (%s)", strings.Join(missing, ", ")),
			"start it with: soit infra up",
			"or: soit stack up --with-infra",
			"check: soit infra ps",
		)
	}
	return nil
}

func formatStackOrder(names []string) []byte {
	var b strings.Builder
	b.WriteString("# managed-by: soit (stack order)\n")
	for _, name := range names {
		b.WriteString(name)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func (rt *Runtime) newStackListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List detected stacks",
		Long: `List every stack found under <root>/stacks, with its database and compose
file. The root and infra compose paths are printed first so it is obvious
which infrastructure is being used.`,
		Example: "  soit stack list\n  soit stack list -o json",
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
		withInfra       bool
	)
	cmd := &cobra.Command{
		Use:   "up [stack...]",
		Short: "Start stacks (requires infra unless --with-infra)",
		Long: `Start every stack in startup order (see 'soit stack order').

The infrastructure is not touched by default: 'soit infra up' must already
have been run (or pass --with-infra to start it first). By default it waits
for health checks (--wait). Pass stack names or use --only to limit the
operation, and --continue-on-error to keep going when one stack fails.`,
		Example: `  soit stack up
  soit stack up odoo18c
  soit stack up --only odoo18c --only odoo17c
  soit stack up --with-infra
  soit stack up --wait=false
  soit --dry-run stack up`,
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
			if withInfra {
				rt.UI.Step("infra")
				if err := a.InfraCompose().Up(ctx, opts); err != nil {
					errs = append(errs, fmt.Errorf("infra: %w", err))
					if !continueOnError {
						return errors.Join(errs...)
					}
				}
			} else if err := rt.ensureInfraRunning(ctx); err != nil {
				return err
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
						"infra":   withInfra,
						"stacks":  names,
					})
				}
				return errors.Join(errs...)
			}
			if !rt.Opts.Quiet {
				_ = rt.printStatus(ctx, stacks, withInfra)
			}
			return errors.Join(errs...)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&wait, "wait", true, "wait until services are healthy")
	f.DurationVar(&waitTimeout, "wait-timeout", 180*time.Second, "health wait timeout")
	f.BoolVar(&continueOnError, "continue-on-error", false, "keep going when a stack fails")
	f.BoolVar(&withInfra, "with-infra", false, "start the infrastructure first (same as 'soit infra up')")
	return markMutating(cmd)
}

func (rt *Runtime) newStackDownCmd() *cobra.Command {
	var (
		only            []string
		volumes         bool
		continueOnError bool
	)
	cmd := &cobra.Command{
		Use:   "down [stack...]",
		Short: "Stop and remove stacks (reverse order)",
		Long: `Stop and remove every stack in reverse startup order (see
'soit stack order'). The infrastructure is not touched.

Pass stack names or use --only to limit the operation. Containers and
networks are removed; named volumes are preserved unless --volumes is given.
Because --volumes deletes PostgreSQL data and filestores, it also requires
--yes.`,
		Example: `  soit stack down
  soit stack down odoo18c
  soit stack down --only odoo18c
  soit stack down --volumes --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if volumes && !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--volumes removes named volumes; re-run with --yes to confirm"),
					"this deletes PostgreSQL data and filestores",
					"if you are sure: soit stack down --volumes --yes",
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
		Use:   "stop [stack...]",
		Short: "Stop stacks (reverse order) without removing containers",
		Long: `Stop every stack in reverse startup order (see 'soit stack order').
The infrastructure is not touched.

Containers are kept, so 'soit stack start' brings them back without
recreating anything. Use 'soit stack down' to remove them.`,
		Example: "  soit stack stop\n  soit stack stop odoo18c\n  soit stack stop --only odoo18c",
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
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}

func (rt *Runtime) newStackStartCmd() *cobra.Command {
	var (
		only      []string
		withInfra bool
	)
	cmd := &cobra.Command{
		Use:   "start [stack...]",
		Short: "Start stopped stacks (requires infra unless --with-infra)",
		Long: `Start every stopped stack in startup order (see 'soit stack order').
The infrastructure is not touched by default; use --with-infra to start it
first.

This uses the existing containers; it does not recreate them. Use
'soit stack up' to create missing containers or apply compose changes.`,
		Example: "  soit stack start\n  soit stack start odoo18c\n  soit stack start --only odoo18c\n  soit stack start --with-infra",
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
			if withInfra {
				rt.UI.Step("infra")
				if err := a.InfraCompose().Start(ctx); err != nil {
					errs = append(errs, fmt.Errorf("infra: %w", err))
				}
			} else if err := rt.ensureInfraRunning(ctx); err != nil {
				return err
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
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&withInfra, "with-infra", false, "start the infrastructure first")
	return markMutating(cmd)
}

func (rt *Runtime) newStackRestartCmd() *cobra.Command {
	var (
		only      []string
		withInfra bool
	)
	cmd := &cobra.Command{
		Use:   "restart [stack...]",
		Short: "Restart stacks (requires infra unless --with-infra)",
		Long: `Restart every stack in startup order (see 'soit stack order').
The infrastructure is not touched by default; use --with-infra to restart it
first.

The compose files are not re-read for new containers; use 'soit stack up'
when you changed a compose file or an image.`,
		Example: "  soit stack restart\n  soit stack restart odoo18c\n  soit stack restart --only odoo18c\n  soit stack restart --with-infra",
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
			if withInfra {
				rt.UI.Step("infra")
				if err := a.InfraCompose().Restart(ctx); err != nil {
					errs = append(errs, fmt.Errorf("infra: %w", err))
				}
			} else if err := rt.ensureInfraRunning(ctx); err != nil {
				return err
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
	f := cmd.Flags()
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	f.BoolVar(&withInfra, "with-infra", false, "restart the infrastructure first")
	return markMutating(cmd)
}

type projectStatus struct {
	Project  string            `json:"project"`
	Services []compose.Service `json:"services"`
	Error    string            `json:"error,omitempty"`
}

func (rt *Runtime) collectStatus(ctx context.Context, stacks []infra.Stack, includeInfra bool) ([]projectStatus, error) {
	a, err := rt.app()
	if err != nil {
		return nil, err
	}
	var projects []projectStatus
	if includeInfra {
		projects = append(projects, projectStatus{Project: "infra"})
		if services, err := a.InfraCompose().PS(ctx); err != nil {
			projects[0].Error = err.Error()
		} else {
			projects[0].Services = services
		}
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

func (rt *Runtime) printStatus(ctx context.Context, stacks []infra.Stack, includeInfra bool) error {
	projects, err := rt.collectStatus(ctx, stacks, includeInfra)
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
		Short:   "Show the state of every stack service",
		Long: `Show the state and health of every service in each stack. A stack
with no containers is reported as "not created".

Use 'soit infra ps' for the infrastructure (db, nginx, certbot).`,
		Example: "  soit stack ps\n  soit stack ps -o json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			return rt.printStatus(cmd.Context(), stacks, false)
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
		Short: "Consolidated health report for stacks (exit 3 with --check when unhealthy)",
		Long: `Report the health of every stack.

With --check the command exits 3 when any service is unhealthy, which makes
it suitable for CI and monitoring. With --wait it polls until everything is
healthy or --wait-timeout expires.

Use 'soit infra health' for the infrastructure.`,
		Example: `  soit stack health
  soit stack health --wait --wait-timeout 2m
  soit stack health --check -q`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stacks, err := rt.selectedStacks(nil)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			deadline := time.Now().Add(waitTimeout)
			for {
				projects, err := rt.collectStatus(ctx, stacks, false)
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
						_ = rt.printStatus(ctx, stacks, false)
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
		Use:   "logs [stack]",
		Short: "Follow logs for one stack (or all stacks)",
		Long: `Show logs from one stack, or from every stack when no target is given.

Logs from multiple stacks are merged (and followed in parallel by default).
Use --follow=false for a snapshot, which is the best first step when
diagnosing a failed command.

Use 'soit infra logs' for the infrastructure logs.`,
		Example: `  soit stack logs
  soit stack logs odoo18c --follow=false --tail 200
  soit stack logs odoo18c --since 1h`,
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
			if target == "infra" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "stack logs does not manage infra logs"),
					"use: soit infra logs",
				)
			}
			if target != "" {
				stack, err := a.Layout.Stack(target)
				if err != nil {
					return err
				}
				return a.StackCompose(stack).Logs(ctx, tail, follow, since, nil)
			}
			stacks, err := a.Layout.Stacks()
			if err != nil {
				return err
			}
			var clients []*compose.Client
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
		Use:   "pull [stack...]",
		Short: "Pull the latest images for stacks",
		Long: `Pull the images declared by the selected stacks (or every stack).

Pulling does not recreate containers; use 'soit stack update' to pull and
recreate only the stacks whose image IDs changed.

Use 'soit infra pull' for the infrastructure images.`,
		Example: "  soit stack pull\n  soit stack pull odoo18c\n  soit stack pull --only odoo18c",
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
		Use:   "update [stack...]",
		Short: "Pull images and recreate only the stacks whose images changed",
		Long: `Pull images and recreate only the selected stacks whose image IDs
changed.

The command compares the image fingerprint before and after pulling, so
stacks with unchanged images are left running. Use --force to recreate
anyway (for example after changing environment variables).

Use 'soit infra update' for the infrastructure images.`,
		Example: `  soit stack update
  soit stack update odoo18c
  soit stack update --only odoo18c
  soit stack update --force`,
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
		Use:   "build [stack...]",
		Short: "Build images for stacks",
		Long: `Build the images declared by the selected stacks (or every stack).

Use --only to limit the build to specific stacks. This does not start or
recreate containers; pair it with 'soit stack up'.

Use 'soit infra build' for the infrastructure images.`,
		Example: "  soit stack build\n  soit stack build odoo18c\n  soit stack build --only odoo18c",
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

func (rt *Runtime) newStackValidateCmd() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "validate [stack...]",
		Short: "Validate stack compose files without starting anything",
		Long: `Validate the selected stack compose files.

This runs 'docker compose config --quiet' for each stack. It is a read-only
check: it does not create or start containers. Use it after editing a compose
file or before 'soit stack up'.

Use 'soit infra validate' for docker-compose.infra.yml.`,
		Example: `  soit stack validate
  soit stack validate odoo18c
  soit stack validate odoo18c odoo17c
  soit stack validate --only odoo18c --only odoo17c
  soit stack validate -o json`,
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
			type row struct {
				Project     string   `json:"project"`
				ComposeFile string   `json:"compose_file"`
				OK          bool     `json:"ok"`
				Services    []string `json:"services,omitempty"`
				Error       string   `json:"error,omitempty"`
			}
			rows := []row{}
			validate := func(project, file string, client *compose.Client) {
				r := row{Project: project, ComposeFile: file, OK: true}
				if _, err := client.Config(ctx); err != nil {
					r.OK = false
					r.Error = err.Error()
				} else if services, err := client.Services(ctx); err == nil {
					r.Services = services
				}
				rows = append(rows, r)
			}
			for _, s := range stacks {
				validate(s.Name, s.ComposeFile, a.StackCompose(s))
			}
			if rt.json() {
				return rt.UI.PrintJSON(rows)
			}
			table := [][]string{}
			for _, r := range rows {
				status := "ok"
				if !r.OK {
					status = "error"
				}
				table = append(table, []string{r.Project, r.ComposeFile, status, strings.Join(r.Services, ", "), r.Error})
			}
			rt.UI.Table([]string{"project", "compose file", "status", "services", "error"}, table)
			for _, r := range rows {
				if r.OK {
					rt.UI.Success("%s is valid", r.Project)
					continue
				}
				return ui.WithHints(
					fmt.Errorf("validate %s: %s", r.Project, r.Error),
					fmt.Sprintf("inspect the full compose error: soit stack compose %s config", r.Project),
					fmt.Sprintf("edit %s and re-run: soit stack validate %s", r.ComposeFile, r.Project),
				)
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return cmd
}

func (rt *Runtime) newStackRemoveCmd() *cobra.Command {
	var (
		volumes bool
		files   bool
	)
	cmd := &cobra.Command{
		Use:   "remove <stack>",
		Short: "Remove one stack (down, optionally volumes/files)",
		Long: `Remove one stack and stop its containers.

By default this only downs that stack; the infrastructure, the database, the
nginx site, the certificate and the files under stacks/<stack>/ are kept. Use
--volumes to also remove named volumes, and --files to delete the
stacks/<stack>/ directory after a successful down. Both require --yes.

For a complete instance removal, also run 'soit service remove <domain>' and
'soit db drop <db> --terminate --yes'.`,
		Example: `  soit stack remove odoo18c
  soit stack remove odoo18c --volumes --yes
  soit --dry-run stack remove odoo18c --files --yes`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "stack remove requires exactly one stack name, e.g. odoo18c"),
					"example: soit stack remove odoo18c",
					"use --files to also delete stacks/<stack>/, or --volumes to also remove named volumes",
				)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if (volumes || files) && !rt.Opts.Yes && !rt.Opts.DryRun {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--volumes/--files are destructive; re-run with --yes to confirm"),
					"--volumes deletes named volumes; --files deletes stacks/<stack>/",
					fmt.Sprintf("if you are sure: soit stack remove %s --yes", args[0]),
				)
			}
			stack, err := a.Layout.Stack(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			rt.UI.Step("stack %s", stack.Name)
			if err := a.StackCompose(stack).Down(ctx, volumes); err != nil {
				return fmt.Errorf("%s: %w", stack.Name, err)
			}
			if !files {
				rt.UI.Success("stack %s removed (containers only; files kept)", stack.Name)
				return nil
			}
			if rt.Opts.DryRun {
				rt.UI.Plan("-", "remove directory %s", stack.Dir)
				return nil
			}
			// Safety: only delete a directory directly under stacks/<name>.
			if filepath.Dir(stack.Dir) != a.Layout.StacksDir || filepath.Base(stack.Dir) != stack.Name {
				return fmt.Errorf("refusing to delete unexpected path %s", stack.Dir)
			}
			if err := os.RemoveAll(stack.Dir); err != nil {
				return err
			}
			if err := rt.removeFromStackOrder(a, stack.Name); err != nil {
				return err
			}
			rt.UI.Success("stack %s removed (including files)", stack.Name)
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&volumes, "volumes", "V", false, "also remove named volumes (requires --yes)")
	f.BoolVar(&files, "files", false, "also delete stacks/<stack>/ after down (requires --yes)")
	return markMutating(cmd)
}

func (rt *Runtime) removeFromStackOrder(a *app.App, name string) error {
	order, err := a.Layout.ReadStackOrder()
	if err != nil {
		return err
	}
	changed := false
	kept := order[:0]
	for _, n := range order {
		if n == name {
			changed = true
			continue
		}
		kept = append(kept, n)
	}
	if !changed {
		return nil
	}
	_, err = a.Writer.Ensure(a.Layout.StackOrderFile(), formatStackOrder(kept), fileutil.Options{
		Marker:         "# managed-by: soit",
		AllowUnmanaged: true,
		Force:          true,
		Mode:           0o644,
	})
	return err
}

func (rt *Runtime) newStackOrderCmd() *cobra.Command {
	var (
		first  string
		reset  bool
		pretty bool
	)
	cmd := &cobra.Command{
		Use:   "order [stack...]",
		Short: "Show or set the default startup order for stacks",
		Long: `Show or set the default startup order for stacks.

Without arguments, prints the effective order. With stack names, writes them
to stacks/.order in that order; 'soit stack up' then starts them in that
sequence. --first moves one stack to the front without rewriting the rest.
--reset removes stacks/.order and restores name order.`,
		Example: `  soit stack order
  soit stack order --first odoo20c
  soit stack order odoo20c odoo18c odoo17c
  soit stack order --reset`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if reset {
				if rt.Opts.DryRun {
					rt.UI.Plan("-", "remove %s", a.Layout.StackOrderFile())
					return nil
				}
				if err := os.Remove(a.Layout.StackOrderFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				rt.UI.Success("stack order reset to name order")
				return nil
			}
			if first != "" && len(args) > 0 {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "--first cannot be combined with positional stack names"),
					"example: soit stack order --first odoo20c",
					"or set the full order: soit stack order odoo20c odoo18c",
				)
			}
			if first != "" || len(args) > 0 {
				if err := rt.setStackOrder(a, args, first); err != nil {
					return err
				}
				stacks, err := a.Layout.Stacks()
				if err != nil {
					return err
				}
				names := make([]string, 0, len(stacks))
				for _, s := range stacks {
					names = append(names, s.Name)
				}
				rt.UI.Info("startup order: %s", strings.Join(names, ", "))
				return nil
			}
			stacks, err := a.Layout.Stacks()
			if err != nil {
				return err
			}
			names := make([]string, 0, len(stacks))
			for _, s := range stacks {
				names = append(names, s.Name)
			}
			if rt.json() {
				return rt.UI.PrintJSON(map[string]any{
					"order_file": a.Layout.StackOrderFile(),
					"stacks":     names,
				})
			}
			if pretty {
				rt.UI.Printf("%s", strings.Join(names, "\n"))
				return nil
			}
			rt.UI.Info("order file: %s", a.Layout.StackOrderFile())
			if len(names) == 0 {
				rt.UI.Warn("no stacks found")
				return nil
			}
			rows := [][]string{}
			for i, n := range names {
				rows = append(rows, []string{fmt.Sprintf("%d", i+1), n})
			}
			rt.UI.Table([]string{"#", "stack"}, rows)
			rt.UI.Hint("set it with: soit stack order <stack> [<stack>...]  ·  first: soit stack order --first <stack>")
			_ = ctx
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&first, "first", "", "move this stack to the front of the startup order")
	f.BoolVar(&reset, "reset", false, "remove stacks/.order and restore name order")
	f.BoolVar(&pretty, "pretty", false, "print one stack per line")
	return markMutating(cmd)
}

func (rt *Runtime) setStackOrder(a *app.App, args []string, first string) error {
	names := args
	if first != "" {
		if _, err := a.Layout.Stack(first); err != nil {
			return err
		}
		current, err := a.Layout.Stacks()
		if err != nil {
			return err
		}
		names = []string{first}
		for _, s := range current {
			if s.Name != first {
				names = append(names, s.Name)
			}
		}
	} else {
		seen := map[string]bool{}
		for _, name := range names {
			if _, err := a.Layout.Stack(name); err != nil {
				return err
			}
			if seen[name] {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "duplicate stack %q in order", name),
					"each stack may appear only once",
				)
			}
			seen[name] = true
		}
	}
	_, err := a.Writer.Ensure(a.Layout.StackOrderFile(), formatStackOrder(names), fileutil.Options{
		Marker:         "# managed-by: soit",
		AllowUnmanaged: true,
		Force:          true,
		Mode:           0o644,
	})
	return err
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
		Long: `Run a command inside a running stack service.

Everything after '--' is passed to the container unchanged. The command uses a
TTY by default; pass --no-tty for scripts and CI.`,
		Example: `  soit stack exec ydrsoluciones odoo -- odoo shell -d ydr_prod
  soit stack exec ydrsoluciones odoo -- bash
  soit stack exec odoo18c odoo --no-tty -- psql -d odoo18c -c '\\dt'`,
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
		Use:   "compose <stack> <docker compose args...>",
		Short: "Pass arguments straight to docker compose for one stack",
		Long: `Pass arguments straight to docker compose for one stack.

The target must be the name of an existing stack. Everything after the
target is forwarded unchanged; this command disables soit's flag parsing,
so use --root/SOIT_ROOT to choose the infrastructure.

Use 'soit infra compose' for the infrastructure project.`,
		Example: `  soit stack compose odoo18c restart odoo
  soit stack compose odoo18c config`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := rt.app()
			if err != nil {
				return err
			}
			if len(args) < 2 {
				return ui.Exitf(ui.ExitUsage, "usage: soit stack compose <stack> <docker compose args...>")
			}
			target := args[0]
			rest := args[1:]
			if target == "--help" || target == "-h" {
				fmt.Println("usage: soit stack compose <stack> <docker compose args...>")
				return nil
			}
			if target == "infra" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "stack compose does not manage infra"),
					"use: soit infra compose <docker compose args...>",
				)
			}
			stack, err := a.Layout.Stack(target)
			if err != nil {
				return err
			}
			client := a.StackCompose(stack)
			return client.Compose(cmd.Context(), rest)
		},
	}
}

func (rt *Runtime) newStackPasswdCmd() *cobra.Command {
	var (
		password string
		all      bool
		only     []string
	)
	cmd := &cobra.Command{
		Use:   "passwd [stack...]",
		Short: "Update the Odoo admin (master) password hashed as Odoo stores it",
		Long: `Update the Odoo administrator password for the selected stacks.

The password is applied inside each stack container through Odoo's own
'--update-admin-password' mechanism, so it is stored hashed exactly as Odoo
establishes. Without arguments every stack is updated; pass stack names or
--only to limit the operation. Use --all to make the intent explicit.

The password is read from --password or, when empty, from
SOIT_ODOO_ADMIN_PASSWD.`,
		Example: `  soit stack passwd --password 'Secreta123!'
  soit stack passwd odoo18c --password 'Secreta123!'
  SOIT_ODOO_ADMIN_PASSWD='Secreta123!' soit stack passwd --all`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if password == "" {
				password = os.Getenv("SOIT_ODOO_ADMIN_PASSWD")
			}
			if password == "" {
				return ui.WithHints(
					ui.Exitf(ui.ExitUsage, "a password is required"),
					"pass --password or set SOIT_ODOO_ADMIN_PASSWD",
				)
			}
			a, err := rt.app()
			if err != nil {
				return err
			}
			var stacks []infra.Stack
			if len(args) == 0 && len(only) == 0 && !all {
				stacks, err = a.Layout.Stacks()
			} else {
				stacks, err = rt.selectedStacks(mergeStackArgs(args, only))
			}
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var errs []error
			for _, s := range stacks {
				rt.UI.Step("stack %s", s.Name)
				db := s.Database()
				res, err := a.StackCompose(s).ExecCapture(ctx, compose.ExecOptions{
					Service: "odoo",
					TTY:     false,
				}, []string{"odoo", "--config", "/etc/odoo/odoo.conf", "--update-admin-password=" + password, "-d", db})
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
					continue
				}
				if res.ExitCode != 0 {
					errs = append(errs, fmt.Errorf("%s: odoo exited %d: %s", s.Name, res.ExitCode, strings.TrimSpace(res.Stderr)))
					continue
				}
				rt.UI.Success("%s: admin password updated", s.Name)
			}
			return errors.Join(errs...)
		},
	}
	f := cmd.Flags()
	f.StringVar(&password, "password", "", "new admin (master) password")
	f.BoolVar(&all, "all", false, "update every stack")
	f.StringArrayVar(&only, "only", nil, "limit to these stacks (repeatable)")
	return markMutating(cmd)
}
