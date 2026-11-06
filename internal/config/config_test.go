package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDotenv(t *testing.T) {
	input := `
# comment
export PROJECT_NAME='odoo-infra'
POSTGRES_USER=odoo
POSTGRES_PASSWORD="s3cr#t"
EMAIL=info@example.com # trailing comment
EMPTY=
`
	values, err := ParseDotenv(strings.NewReader(input))
	if err != nil {
		t.Fatalf("ParseDotenv: %v", err)
	}
	cases := map[string]string{
		"PROJECT_NAME":      "odoo-infra",
		"POSTGRES_USER":     "odoo",
		"POSTGRES_PASSWORD": "s3cr#t",
		"EMAIL":             "info@example.com",
		"EMPTY":             "",
	}
	for key, want := range cases {
		if got := values[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestParseDotenvRejectsInvalidLine(t *testing.T) {
	if _, err := ParseDotenv(strings.NewReader("NOT_A_PAIR\n")); err == nil {
		t.Fatal("expected an error for a line without '='")
	}
}

func TestLoadPrecedence(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	if err := os.WriteFile(env, []byte("PROJECT_NAME=from-file\nPOSTGRES_USER=odoo\nPOSTGRES_PASSWORD=file-pass\nACME_EMAIL=file@example.com\nODOO_VERSION=17.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POSTGRES_PASSWORD", "env-pass")

	cfg, err := Load(dir, env, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ProjectName != "from-file" {
		t.Errorf("ProjectName = %q", cfg.ProjectName)
	}
	if cfg.PostgresPassword != "env-pass" {
		t.Errorf("environment should win over .env, got %q", cfg.PostgresPassword)
	}
	if cfg.ACMEEmail != "file@example.com" {
		t.Errorf("ACMEEmail = %q", cfg.ACMEEmail)
	}
	if cfg.SharedNetwork() != "from-file_shared" {
		t.Errorf("SharedNetwork = %q", cfg.SharedNetwork())
	}
	if _, ok := cfg.Redacted()["POSTGRES_PASSWORD"]; !ok {
		t.Fatal("redacted output must include the key")
	}
	if cfg.Redacted()["POSTGRES_PASSWORD"] == "env-pass" {
		t.Fatal("redacted output leaked the password")
	}
}

func TestLoadMissingEnv(t *testing.T) {
	cfg, err := Load(t.TempDir(), "", "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.MissingEnv {
		t.Fatal("expected MissingEnv")
	}
	if err := cfg.Require(); err == nil {
		t.Fatal("Require must fail without .env")
	}
}

func TestRequire(t *testing.T) {
	cfg := &Config{ProjectName: "odoo-infra", PostgresUser: "odoo", PostgresPassword: "x", OdooVersion: "17.0"}
	if err := cfg.Require(); err != nil {
		t.Fatalf("Require: %v", err)
	}
	cfg.PostgresPassword = ""
	if err := cfg.Require(); err == nil {
		t.Fatal("expected password error")
	}
}
