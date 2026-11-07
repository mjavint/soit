// Package compose wraps the docker compose CLI. Every call is an argv slice,
// never a shell string.
package compose

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

const Binary = "docker"

// lockedWriter serializes stdout and stderr when both are routed to the same
// diagnostic writer. os.Stderr is already safe, but tests often use a
// bytes.Buffer, which is not.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

type Client struct {
	R       runner.Runner
	Dir     string
	Files   []string
	Project string
	// EnvFile is passed to compose for ${VAR} interpolation. Container
	// variables still come from each service's env_file.
	EnvFile string
	UI      *ui.UI
}

func New(r runner.Runner, dir string, files []string, project string, u *ui.UI) *Client {
	return &Client{R: r, Dir: dir, Files: files, Project: project, UI: u}
}

func (c *Client) base() []string {
	args := []string{"compose"}
	if c.Project != "" {
		args = append(args, "-p", c.Project)
	}
	if c.EnvFile != "" {
		args = append(args, "--env-file", c.EnvFile)
	}
	for _, f := range c.Files {
		args = append(args, "-f", f)
	}
	return args
}

func (c *Client) cmd(args ...string) runner.Command {
	return runner.Command{Name: Binary, Args: append(c.base(), args...), Dir: c.Dir}
}

func (c *Client) run(ctx context.Context, args ...string) (runner.Result, error) {
	cmd := c.cmd(args...)
	cmd.AllowInDryRun = true
	return c.R.Run(ctx, cmd)
}

func (c *Client) stream(ctx context.Context, stdin io.Reader, args ...string) error {
	return c.streamTo(ctx, stdin, nil, nil, args...)
}

func (c *Client) streamTo(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
	cmd := c.cmd(args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return c.R.Stream(ctx, cmd)
}

type UpOptions struct {
	Services      []string
	Wait          bool
	WaitTimeout   time.Duration
	ForceRecreate bool
	NoDeps        bool
}

func (c *Client) Up(ctx context.Context, opts UpOptions) error {
	args := []string{"up", "-d"}
	if opts.Wait {
		args = append(args, "--wait")
		if opts.WaitTimeout > 0 {
			args = append(args, "--wait-timeout", fmt.Sprintf("%d", int(opts.WaitTimeout.Seconds())))
		}
	}
	if opts.ForceRecreate {
		args = append(args, "--force-recreate")
	}
	if opts.NoDeps {
		args = append(args, "--no-deps")
	}
	return c.stream(ctx, nil, append(args, opts.Services...)...)
}

func (c *Client) Down(ctx context.Context, volumes bool) error {
	args := []string{"down", "--remove-orphans"}
	if volumes {
		args = append(args, "-v")
	}
	return c.stream(ctx, nil, args...)
}

func (c *Client) Stop(ctx context.Context, services ...string) error {
	return c.stream(ctx, nil, append([]string{"stop"}, services...)...)
}

func (c *Client) Start(ctx context.Context, services ...string) error {
	return c.stream(ctx, nil, append([]string{"start"}, services...)...)
}

func (c *Client) Restart(ctx context.Context, services ...string) error {
	return c.stream(ctx, nil, append([]string{"restart"}, services...)...)
}

func (c *Client) Pull(ctx context.Context, services ...string) error {
	return c.stream(ctx, nil, append([]string{"pull"}, services...)...)
}

func (c *Client) Build(ctx context.Context, services ...string) error {
	return c.stream(ctx, nil, append([]string{"build"}, services...)...)
}

func (c *Client) Logs(ctx context.Context, tail int, follow bool, since string, services []string) error {
	args := []string{"logs"}
	if tail > 0 {
		args = append(args, "--tail", fmt.Sprintf("%d", tail))
	}
	if follow {
		args = append(args, "--follow")
	}
	if since != "" {
		args = append(args, "--since", since)
	}
	return c.stream(ctx, nil, append(args, services...)...)
}

type ExecOptions struct {
	Service string
	TTY     bool
	Env     []string
	User    string
	Workdir string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	// ReadOnly keeps the command running under --dry-run (e.g. psql SELECTs,
	// nginx -t). Mutating execs must leave it false.
	ReadOnly bool
}

func (c *Client) execArgs(opts ExecOptions, argv []string) []string {
	args := []string{"exec"}
	if !opts.TTY {
		args = append(args, "-T")
	}
	for _, e := range opts.Env {
		args = append(args, "-e", e)
	}
	if opts.User != "" {
		args = append(args, "-u", opts.User)
	}
	if opts.Workdir != "" {
		args = append(args, "-w", opts.Workdir)
	}
	args = append(args, opts.Service)
	return append(args, argv...)
}

func (c *Client) Exec(ctx context.Context, opts ExecOptions, argv []string) error {
	return c.streamTo(ctx, opts.Stdin, opts.Stdout, opts.Stderr, c.execArgs(opts, argv)...)
}

// ExecCapture runs compose exec and returns captured stdout/stderr.
func (c *Client) ExecCapture(ctx context.Context, opts ExecOptions, argv []string) (runner.Result, error) {
	cmd := c.cmd(c.execArgs(opts, argv)...)
	cmd.AllowInDryRun = opts.ReadOnly
	return c.R.Run(ctx, cmd)
}

func (c *Client) Run(ctx context.Context, service string, noTTY bool, entrypoint string, stdin io.Reader, argv ...string) error {
	return c.stream(ctx, stdin, c.runArgs(service, noTTY, entrypoint, argv)...)
}

// RunCapture behaves like Run but returns the captured output as well. Output
// is still streamed to stderr, so long initializations remain visible without
// mixing with JSON/table results on stdout.
func (c *Client) RunCapture(ctx context.Context, service string, noTTY bool, entrypoint string, stdin io.Reader, argv ...string) (runner.Result, error) {
	cmd := c.cmd(c.runArgs(service, noTTY, entrypoint, argv)...)
	cmd.Stdin = stdin
	if c.UI != nil {
		// One-shot initialization output is diagnostic, not a result: send it
		// to stderr so `-o json` and tables on stdout stay machine-readable.
		// The same writer receives stdout and stderr concurrently.
		diag := &lockedWriter{w: c.UI.Err()}
		cmd.Stdout = diag
		cmd.Stderr = diag
	}
	return c.R.Run(ctx, cmd)
}

func (c *Client) runArgs(service string, noTTY bool, entrypoint string, argv []string) []string {
	args := []string{"run", "--rm"}
	if noTTY {
		args = append(args, "-T")
	}
	if entrypoint != "" {
		args = append(args, "--entrypoint", entrypoint)
	}
	args = append(args, service)
	return append(args, argv...)
}

func (c *Client) Config(ctx context.Context) (runner.Result, error) {
	return c.run(ctx, "config", "--quiet")
}

func (c *Client) Services(ctx context.Context) ([]string, error) {
	res, err := c.run(ctx, "config", "--services")
	if err != nil {
		return nil, err
	}
	return sortedLines(res.Stdout), nil
}

func (c *Client) RunningServices(ctx context.Context) ([]string, error) {
	res, err := c.run(ctx, "ps", "--status", "running", "--services")
	if err != nil {
		return nil, err
	}
	return sortedLines(res.Stdout), nil
}

func (c *Client) ContainerID(ctx context.Context, service string) (string, error) {
	res, err := c.run(ctx, "ps", "-q", service)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

type Service struct {
	ID       string `json:"ID"`
	Name     string `json:"Name"`
	Service  string `json:"Service"`
	State    string `json:"State"`
	Health   string `json:"Health"`
	ExitCode int    `json:"ExitCode"`
	Image    string `json:"Image"`
	Status   string `json:"Status"`
}

// HealthStatus normalizes compose state and health into one value.
func (s Service) HealthStatus() string {
	switch s.Health {
	case "healthy":
		return "healthy"
	case "starting":
		return "starting"
	case "unhealthy":
		return "unhealthy"
	}
	if s.State == "running" {
		return "running"
	}
	if s.State == "exited" && s.ExitCode == 0 {
		return "completed"
	}
	if s.State == "" {
		return "unknown"
	}
	return s.State
}

func (s Service) Healthy() bool {
	st := s.HealthStatus()
	return st == "healthy" || st == "running" || st == "completed"
}

func (c *Client) PS(ctx context.Context) ([]Service, error) {
	res, err := c.run(ctx, "ps", "--all", "--format", "json")
	if err != nil {
		return nil, err
	}
	out := strings.TrimSpace(res.Stdout)
	if out == "" || out == "null" {
		return nil, nil
	}
	var services []Service
	if err := json.Unmarshal([]byte(out), &services); err == nil {
		return services, nil
	}
	// Older compose versions emit one JSON object per line.
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var s Service
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return nil, fmt.Errorf("parse compose ps output: %w", err)
		}
		services = append(services, s)
	}
	return services, nil
}

type Image struct {
	ContainerName string `json:"ContainerName"`
	Repository    string `json:"Repository"`
	Tag           string `json:"Tag"`
	ImageID       string `json:"ImageID"`
}

func (c *Client) Images(ctx context.Context) ([]Image, error) {
	res, err := c.run(ctx, "images", "--format", "json")
	if err != nil {
		return nil, err
	}
	out := strings.TrimSpace(res.Stdout)
	if out == "" {
		return nil, nil
	}
	var images []Image
	if err := json.Unmarshal([]byte(out), &images); err == nil {
		return images, nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var img Image
		if err := json.Unmarshal([]byte(line), &img); err != nil {
			return nil, fmt.Errorf("parse compose images output: %w", err)
		}
		images = append(images, img)
	}
	return images, nil
}

// ImageFingerprint maps "repository:tag" to image ID, used to detect updates.
func (c *Client) ImageFingerprint(ctx context.Context) (map[string]string, error) {
	images, err := c.Images(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, img := range images {
		out[img.Repository+":"+img.Tag] = img.ImageID
	}
	return out, nil
}

// ProjectName returns the compose project name, using the first file as a
// stable fallback.
func (c *Client) ProjectName(ctx context.Context) (string, error) {
	res, err := c.run(ctx, "config", "--format", "json")
	if err != nil {
		return "", err
	}
	var doc struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &doc); err != nil {
		return "", err
	}
	return doc.Name, nil
}

func sortedLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	sort.Strings(out)
	return out
}

// Compose is a passthrough for advanced docker compose arguments. Callers are
// responsible for keeping the argument order valid.
func (c *Client) Compose(ctx context.Context, args []string) error {
	return c.stream(ctx, nil, args...)
}
