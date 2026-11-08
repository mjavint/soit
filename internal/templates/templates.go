// Package templates embeds every file soit generates. Rendering is
// deterministic so idempotency checks can compare bytes.
package templates

import (
	"bytes"
	"embed"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed files/*.tmpl
var fs embed.FS

type StackData struct {
	ProjectName  string
	Name         string
	OdooVersion  string
	PostgresUser string
}

type OdooConfData struct {
	Database     string
	PostgresUser string
	AddonsPath   string
	AdminPasswd  string
	Workers      int
}

type NginxHTTPData struct {
	Domain string
}

type NginxOdooData struct {
	Domain   string
	CertName string
	Stack    string
}

type NginxServiceData struct {
	Domain        string
	CertName      string
	BackendHost   string
	BackendPort   int
	WebSocketHost string
	WebSocketPort int
	BasicAuth     bool
	HTPasswdPath  string
}

type CronData struct {
	Binary       string
	Root         string
	LogPath      string
	EveryMinutes int
}

type InfraComposeData struct {
	ProjectName string
	PgVersion   string
	WithPgadmin bool
}

type EnvData struct {
	ProjectName      string
	PostgresUser     string
	PostgresPassword string
	PgVersion        string
	ACMEEmail        string
	WithPgadmin      bool
	PGAdminEmail     string
	PGAdminPassword  string
}

type EnvExampleData struct {
	ProjectName  string
	PostgresUser string
	PgVersion    string
	WithPgadmin  bool
}

// shellQuote protects a value that will be expanded by cron's shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Render executes a template from the embedded set.
func Render(name string, data any) ([]byte, error) {
	base := name + ".tmpl"
	t, err := template.New(base).
		Option("missingkey=error").
		Funcs(template.FuncMap{
			"shquote": shellQuote,
			"dir":     filepath.Dir,
		}).
		ParseFS(fs, "files/"+base)
	if err != nil {
		return nil, fmt.Errorf("parse template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, base, data); err != nil {
		return nil, fmt.Errorf("render template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}
