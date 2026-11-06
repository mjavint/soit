// Package config loads the infrastructure .env file without executing it and
// resolves configuration with a predictable precedence:
//
//	process environment > .env file > defaults
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ydrsoluciones/soit/internal/naming"
)

var ErrNoEnvFile = errors.New("env file not found")

const (
	DefaultProjectName  = "odoo-infra"
	DefaultPostgresUser = "odoo"
	DefaultPgVersion    = "16"
)

var keyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type Config struct {
	Root       string
	EnvFile    string
	MissingEnv bool
	Values     map[string]string

	ProjectName      string
	PostgresUser     string
	PostgresPassword string
	PgVersion        string
	ACMEEmail        string
	PublicIP         string
}

// Load reads root/.env (or envFile) and applies environment overrides.
func Load(root, envFile, publicIP string) (*Config, error) {
	cfg := &Config{Root: root, EnvFile: envFile, Values: map[string]string{}}
	if cfg.EnvFile == "" {
		cfg.EnvFile = filepath.Join(root, ".env")
	}
	f, err := os.Open(cfg.EnvFile)
	switch {
	case err == nil:
		defer f.Close()
		values, perr := ParseDotenv(f)
		if perr != nil {
			return nil, fmt.Errorf("%s: %w", cfg.EnvFile, perr)
		}
		cfg.Values = values
	case errors.Is(err, os.ErrNotExist):
		cfg.MissingEnv = true
	default:
		return nil, err
	}

	// Known keys are also read from the process environment when the file is
	// missing, so CI can configure the tool without writing secrets to disk.
	// Note: Odoo version is intentionally NOT read from .env/environment; it
	// is a per-instance argument (--odoo-version) so different stacks can run
	// different Odoo releases.
	for _, key := range []string{
		"PROJECT_NAME", "POSTGRES_USER", "POSTGRES_PASSWORD", "PG_VERSION",
		"ACME_EMAIL", "EMAIL", "SOIT_PUBLIC_IP",
	} {
		if v, ok := os.LookupEnv(key); ok {
			cfg.Values[key] = v
		}
	}
	for key := range cfg.Values {
		if v, ok := os.LookupEnv(key); ok {
			cfg.Values[key] = v
		}
	}

	cfg.ProjectName = cfg.Get("PROJECT_NAME", DefaultProjectName)
	cfg.PostgresUser = cfg.Get("POSTGRES_USER", DefaultPostgresUser)
	cfg.PostgresPassword = cfg.Get("POSTGRES_PASSWORD", "")
	cfg.PgVersion = cfg.Get("PG_VERSION", DefaultPgVersion)
	cfg.ACMEEmail = cfg.Get("ACME_EMAIL", cfg.Get("EMAIL", ""))
	cfg.PublicIP = publicIP
	if cfg.PublicIP == "" {
		cfg.PublicIP = cfg.Get("SOIT_PUBLIC_IP", "")
	}
	return cfg, nil
}

// ParseDotenv implements the subset of dotenv syntax used by this project:
// KEY=value, optional quotes, comments and "export " prefixes. It never
// executes or expands anything.
func ParseDotenv(r io.Reader) (map[string]string, error) {
	values := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		raw = strings.TrimPrefix(raw, "export ")
		key, value, ok := strings.Cut(raw, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected KEY=value", line)
		}
		key = strings.TrimSpace(key)
		if !keyRe.MatchString(key) {
			return nil, fmt.Errorf("line %d: invalid key %q", line, key)
		}
		values[key] = parseValue(strings.TrimSpace(value))
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func parseValue(v string) string {
	if len(v) >= 2 {
		switch {
		case v[0] == '\'' && v[len(v)-1] == '\'':
			return v[1 : len(v)-1]
		case v[0] == '"' && v[len(v)-1] == '"':
			inner := v[1 : len(v)-1]
			inner = strings.ReplaceAll(inner, `\"`, `"`)
			inner = strings.ReplaceAll(inner, `\\`, `\`)
			inner = strings.ReplaceAll(inner, `\n`, "\n")
			return inner
		}
	}
	if idx := strings.Index(v, " #"); idx >= 0 {
		v = v[:idx]
	}
	return strings.TrimSpace(v)
}

func (c *Config) Get(key, fallback string) string {
	if v, ok := c.Values[key]; ok && v != "" {
		return v
	}
	return fallback
}

// Require validates the settings needed by commands that touch Docker or DBs.
// Odoo version is not part of the infra .env; it is a per-instance argument
// (--odoo-version) validated by the instance commands themselves.
func (c *Config) Require() error {
	if c.ProjectName == "" || c.PostgresUser == "" || c.PostgresPassword == "" {
		return fmt.Errorf("missing required settings (POSTGRES_USER/POSTGRES_PASSWORD); configure %s or the environment", c.EnvFile)
	}
	if err := naming.ProjectName(c.ProjectName); err != nil {
		return err
	}
	return nil
}

// Redacted returns the effective values with secrets masked.
func (c *Config) Redacted() map[string]string {
	out := map[string]string{}
	for k, v := range c.Values {
		if isSecretKey(k) {
			if v == "" {
				out[k] = ""
			} else {
				out[k] = "***redacted***"
			}
			continue
		}
		out[k] = v
	}
	return out
}

func isSecretKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, part := range []string{"PASSWORD", "SECRET", "TOKEN", "PRIVATE", "APIKEY", "API_KEY"} {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return false
}

// EnvFileMode returns the permission bits of the env file.
func (c *Config) EnvFileMode() (os.FileMode, error) {
	info, err := os.Stat(c.EnvFile)
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

// SharedNetwork is the docker network created by the infra compose project.
func (c *Config) SharedNetwork() string {
	return c.ProjectName + "_shared"
}
