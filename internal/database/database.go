// Package database runs psql/pg_restore inside the running db container.
//
// Nothing is passed through a shell, passwords never appear in argv and dumps
// are streamed over stdin instead of bind-mounting fixed filenames.
package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

const (
	Service        = "db"
	MaintenanceDB  = "postgres"
	HealthDatabase = "postgres"
)

type Client struct {
	Compose *compose.Client
	User    string
	UI      *ui.UI
}

func (c *Client) psql(ctx context.Context, database string, readOnly bool, extra ...string) (string, error) {
	args := []string{"psql", "-U", c.User, "-d", database, "-tA", "-v", "ON_ERROR_STOP=1"}
	args = append(args, extra...)
	res, err := c.Compose.ExecCapture(ctx, compose.ExecOptions{Service: Service, TTY: false, ReadOnly: readOnly}, args)
	if err != nil {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg != "" {
			return "", fmt.Errorf("psql: %s", msg)
		}
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// SQL executes a query and returns trimmed stdout.
func (c *Client) SQL(ctx context.Context, database, query string) (string, error) {
	return c.psql(ctx, database, true, "-c", query)
}

// Exists reports whether the database exists.
func (c *Client) Exists(ctx context.Context, name string) (bool, error) {
	if err := naming.DBName(name); err != nil {
		return false, err
	}
	out, err := c.psql(ctx, MaintenanceDB, true, "-c",
		"SELECT 1 FROM pg_database WHERE datname = "+naming.SQLLiteral(name))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "1", nil
}

// Create creates a UTF8 database owned by the configured user. Callers should
// check Exists first; this command is intentionally not "IF NOT EXISTS" so a
// race cannot silently reuse an unexpected database.
func (c *Client) Create(ctx context.Context, name string) error {
	ident, err := naming.SQLIdent(name)
	if err != nil {
		return err
	}
	stmt := fmt.Sprintf("CREATE DATABASE %s WITH OWNER %s TEMPLATE template0 ENCODING 'UTF8'",
		ident, naming.QuoteIdent(c.User))
	_, err = c.psql(ctx, MaintenanceDB, false, "-c", stmt)
	return err
}

// Drop removes a database, optionally terminating active connections.
func (c *Client) Drop(ctx context.Context, name string, force bool) error {
	ident, err := naming.SQLIdent(name)
	if err != nil {
		return err
	}
	stmt := "DROP DATABASE " + ident
	if force {
		stmt += " WITH (FORCE)"
	}
	_, err = c.psql(ctx, MaintenanceDB, false, "-c", stmt)
	return err
}

// List returns non-template databases.
func (c *Client) List(ctx context.Context) ([]string, error) {
	out, err := c.psql(ctx, MaintenanceDB, true, "-c",
		"SELECT datname FROM pg_database WHERE NOT datistemplate ORDER BY datname")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// TableCount counts tables in the public schema.
func (c *Client) TableCount(ctx context.Context, name string) (int, error) {
	if err := naming.DBName(name); err != nil {
		return 0, err
	}
	out, err := c.psql(ctx, name, true, "-c",
		"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public'")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("unexpected table count %q", out)
	}
	return n, nil
}

// InstalledModules returns the first installed Odoo modules.
func (c *Client) InstalledModules(ctx context.Context, name string, limit int) ([]string, error) {
	if err := naming.DBName(name); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	query := fmt.Sprintf("SELECT name FROM ir_module_module WHERE state = 'installed' ORDER BY name LIMIT %d", limit)
	out, err := c.psql(ctx, name, true, "-c", query)
	if err != nil {
		return nil, err
	}
	var mods []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line != "(0 rows)" {
			mods = append(mods, line)
		}
	}
	return mods, nil
}

// Restore streams a dump into the db container. pg_restore exit code 1 is
// treated as a warning (--clean reports missing objects on a fresh database);
// success is ultimately decided by TableCount.
func (c *Client) Restore(ctx context.Context, name string, dump io.Reader, custom bool, logw io.Writer) (int, error) {
	if err := naming.DBName(name); err != nil {
		return -1, err
	}
	var argv []string
	if custom {
		argv = []string{"pg_restore", "-U", c.User, "-d", name, "--no-owner", "--no-acl", "--if-exists", "--clean"}
	} else {
		argv = []string{"psql", "-U", c.User, "-d", name, "-v", "ON_ERROR_STOP=0", "-f", "-"}
	}
	err := c.Compose.Exec(ctx, compose.ExecOptions{
		Service: Service,
		TTY:     false,
		Stdin:   dump,
		Stdout:  logw,
		Stderr:  logw,
	}, argv)
	if err == nil {
		return 0, nil
	}
	code := runner.ExitCodeOf(err)
	if code == 1 {
		return code, nil
	}
	if code < 0 {
		return code, err
	}
	return code, fmt.Errorf("restore process exited with code %d: %w", code, err)
}

// Dump streams pg_dump for name to w. format is "odoo" (plain SQL) or
// "custom" (pg_dump -Fc). Credentials are never passed as argv.
func (c *Client) Dump(ctx context.Context, name, format string, w io.Writer) error {
	if err := naming.DBName(name); err != nil {
		return err
	}
	var argv []string
	switch format {
	case "odoo":
		argv = []string{"pg_dump", "-U", c.User, "-d", name, "-Fp", "--no-owner", "--no-acl", "--encoding=UTF8"}
	case "custom":
		argv = []string{"pg_dump", "-U", c.User, "-d", name, "-Fc", "--no-owner", "--no-acl", "--encoding=UTF8"}
	default:
		return fmt.Errorf("invalid dump format %q (odoo|custom)", format)
	}
	stderr := io.Discard
	if c.UI != nil {
		stderr = c.UI.Err()
	}
	return c.Compose.Exec(ctx, compose.ExecOptions{
		Service: Service,
		TTY:     false,
		Stdout:  w,
		Stderr:  stderr,
	}, argv)
}

// Health checks that the db service is running.
func (c *Client) Health(ctx context.Context) error {
	services, err := c.Compose.RunningServices(ctx)
	if err != nil {
		return err
	}
	for _, s := range services {
		if s == Service {
			return nil
		}
	}
	return errors.New("the db service is not running: run 'soit infra up' first")
}
